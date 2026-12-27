package publisher

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/openpost/backend/internal/deliveryfailure"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/lifecycle"
	"github.com/openpost/backend/internal/services/providerreadiness"
	"github.com/openpost/backend/internal/services/providerwrite"
	"github.com/openpost/backend/internal/services/publicationauth"
	"github.com/openpost/backend/internal/services/reconnectwait"
	"github.com/uptrace/bun"
)

// notReconnectedError ends a wait nobody ended by reconnecting the account. It
// keeps the cause as text only: the failure people see is this one.
type notReconnectedError struct{ cause error }

func (e *notReconnectedError) Error() string {
	return "the account was not reconnected in time: " + e.cause.Error()
}

func (e *notReconnectedError) DeliveryFailure() Failure { return deliveryfailure.NotReconnected() }

// stillWaitingError stops the job of a destination nobody released. It runs
// when the seven days are over. The post is late by then, and a late post never
// goes out by itself, whatever the account can do.
type stillWaitingError struct{}

func (stillWaitingError) Error() string { return "the post still waits for its account" }

func (stillWaitingError) DeliveryFailure() Failure { return deliveryfailure.NotReconnected() }

// notAnsweredError ends the question whether a late post should still go out.
type notAnsweredError struct{}

func (notAnsweredError) Error() string { return "nobody decided whether to still send the late post" }

func (notAnsweredError) DeliveryFailure() Failure { return deliveryfailure.NotAnswered() }

// heldBack is the reason not to send a destination that waits for its account
// or for its author. It is nil once the wait is over.
func heldBack(rendition *models.Rendition) error {
	switch {
	case !rendition.ReconnectAskAt.IsZero():
		return notAnsweredError{}
	case !rendition.ReconnectWaitAt.IsZero():
		return stillWaitingError{}
	default:
		return nil
	}
}

// waitNotSavedError keeps the job alive when the database did not take the
// wait. A moment's trouble there must not fail a post that only has to wait.
// Nothing went out, so the job may run again.
type waitNotSavedError struct{ cause error }

func (e *waitNotSavedError) Error() string {
	return "keeping the post for a reconnection: " + e.cause.Error()
}

func (e *waitNotSavedError) DeliveryFailure() Failure {
	return Failure{
		Kind: FailureReconnectRequired, Code: "reconnect_wait_pending", Retryable: true, Action: FailureActionRetry,
		Message: "Reconnect this account, then publish again.",
	}
}

// needsReconnect reports whether only reconnecting the account can help.
// beforeSending is true when PostCC did not get as far as asking the platform
// to take the post. It trusts typed answers only: a message that happens to
// mention a token would keep a post for a week for nothing.
func needsReconnect(cause error) (beforeSending, needed bool) {
	if _, pending := providerwrite.IsPending(cause); pending || providerwrite.IsAmbiguous(cause) {
		return false, false
	}
	if errors.Is(cause, stillWaitingError{}) {
		return true, true
	}
	var notReady *providerreadiness.NotReadyError
	if errors.As(cause, &notReady) {
		return true, notReady.Decision.State == providerreadiness.EffectiveStateReconnectRequired
	}
	failure := deliveryfailure.Classify(cause)
	if failure.Retryable || (failure.Kind != deliveryfailure.KindAuthExpired && failure.Kind != deliveryfailure.KindReconnectRequired) {
		return false, false
	}
	if credential := (*credentialError)(nil); errors.As(cause, &credential) {
		return true, true
	}
	var answer *platform.HTTPError
	return false, errors.As(cause, &answer)
}

// keepForReconnect lets a planned destination wait instead of failing when its
// account needs reconnecting. A post published right now fails instead: its
// author is there to read why. It returns nil when the destination waits, and
// otherwise the failure to record.
func (s *Service) keepForReconnect(
	ctx context.Context,
	publication *models.Publication,
	rendition *models.Rendition,
	receipt *models.PublicationAuthorization,
	waitingSince string,
	cause error,
) error {
	since, wait, err := s.reconnectWaitSince(ctx, publication, rendition, receipt, waitingSince, cause)
	if err != nil {
		return err
	}
	if !wait {
		return sayReconnect(cause)
	}
	now := time.Now().UTC()
	if err := s.publicationTx(ctx, publication, func(ctx context.Context, tx bun.Tx) error {
		if err := reconnectwait.Start(ctx, tx, reconnectwait.Wait{
			PublicationID: publication.ID, RenditionID: rendition.ID,
			Actor: publicationauth.Actor{
				Origin: receipt.ActorOrigin, UserID: receipt.ActorUserID, SessionID: receipt.ActorSessionID,
				TokenID: receipt.ActorTokenID, ClientID: receipt.ActorClientID, ClientName: receipt.ActorClientName,
			},
			ExecutionIntent: receipt.ExecutionIntent, PlannedAt: receipt.ScheduledAt, Since: since,
		}, now); err != nil {
			return err
		}
		if errors.Is(cause, stillWaitingError{}) {
			return nil
		}
		return s.markNeedsReconnect(ctx, tx, rendition, waitingSince != "", now)
	}); err != nil {
		return &waitNotSavedError{cause: err}
	}
	log.Printf("[Publisher] Rendition %s waits for its account until %s", rendition.ID, reconnectwait.Until(since).Format(time.RFC3339))
	if waitingSince != "" {
		return nil
	}
	s.recordPublicationLifecycleEvent(ctx, publication.WorkspaceID, publication.ID, rendition.ID,
		lifecycle.EventReconnectWait, lifecycle.StatusStarted, "post waits for its account to be reconnected",
		map[string]any{"platform": rendition.Platform, "until": reconnectwait.Until(since).Format(time.RFC3339)})
	return nil
}

// sayReconnect makes a refusal by the readiness check say what helps. Its own
// words would be taken for a problem with the text of the post.
func sayReconnect(cause error) error {
	var notReady *providerreadiness.NotReadyError
	if errors.As(cause, &notReady) && notReady.Decision.State == providerreadiness.EffectiveStateReconnectRequired {
		return &credentialError{operation: "account needs reconnecting", cause: cause}
	}
	return cause
}

// markNeedsReconnect stores that the account is broken, so that nothing takes
// it for one that works again, and tells its people once. It is the break they
// know of when this destination waited before or another one waits already.
func (s *Service) markNeedsReconnect(ctx context.Context, tx bun.Tx, rendition *models.Rendition, waited bool, now time.Time) error {
	accountID := rendition.SocialAccountID
	if !waited {
		others, err := reconnectwait.Accounts(tx).Where("account.id = ? AND rendition.id <> ?", accountID, rendition.ID).Exists(ctx)
		if err != nil {
			return err
		}
		waited = others
	}
	if s.notifications != nil && !waited {
		if err := s.recordCredentialFailureTransition(ctx, tx, accountID, deliveryfailure.KindReconnectRequired, now); err != nil {
			return err
		}
	}
	_, err := tx.NewUpdate().Model((*models.SocialAccount)(nil)).
		Set("preflight_failure = ?", deliveryfailure.KindReconnectRequired).
		Where("id = ? AND COALESCE(preflight_failure, '') NOT IN (?)", accountID, bun.List(providerreadiness.CredentialRejections)).
		Exec(ctx)
	return err
}

// reconnectWaitSince decides whether a failed destination waits and since when.
// The error replaces the cause: the wait is over, or it is not known yet.
func (s *Service) reconnectWaitSince(
	ctx context.Context,
	publication *models.Publication,
	rendition *models.Rendition,
	receipt *models.PublicationAuthorization,
	waitingSince string,
	cause error,
) (since time.Time, wait bool, err error) {
	planned := receipt.PolicyMode == publicationauth.PolicyScheduled || receipt.PolicyMode == publicationauth.PolicyLegacyScheduled
	beforeSending, needed := needsReconnect(cause)
	if !planned || !needed {
		return time.Time{}, false, nil
	}
	since = time.Now().UTC()
	if waitingSince != "" {
		now := since
		if since, err = time.Parse(time.RFC3339Nano, waitingSince); err != nil {
			return time.Time{}, false, nil
		}
		if !now.Before(reconnectwait.Until(since)) {
			return time.Time{}, false, &notReconnectedError{cause: cause}
		}
		// The account looked fine again and still the platform refused the
		// post. Waiting once more would repeat that every quarter of an hour.
		if !beforeSending {
			return time.Time{}, false, nil
		}
	}
	wait, err = s.canWaitForReconnect(ctx, publication, rendition)
	if err != nil {
		return time.Time{}, false, &waitNotSavedError{cause: err}
	}
	return since, wait, nil
}

// canWaitForReconnect leaves out what a later delivery cannot complete: an
// account that was removed, one of a publishing connection, whose own service
// holds the authorization, and a thread that is partly out.
func (s *Service) canWaitForReconnect(ctx context.Context, publication *models.Publication, rendition *models.Rendition) (bool, error) {
	connected, err := s.db.NewSelect().Model((*models.SocialAccount)(nil)).
		Where("id = ? AND workspace_id = ? AND is_active = ?", rendition.SocialAccountID, publication.WorkspaceID, true).
		Where("COALESCE(publishing_connection_id, '') = ''").Exists(ctx)
	if err != nil || !connected {
		return false, err
	}
	begun, err := s.db.NewSelect().Model((*models.RenditionSegment)(nil)).
		Where("rendition_id = ? AND status = ?", rendition.ID, models.RenditionStatusPublished).Exists(ctx)
	return !begun, err
}
