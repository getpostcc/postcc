package publisher

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/openpost/backend/internal/deliveryfailure"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/organizationguard"
	"github.com/openpost/backend/internal/services/providerwrite"
	"github.com/openpost/backend/internal/services/usage"
	"github.com/uptrace/bun"
)

func (s *Service) providerUsagePolicy(ctx context.Context, db bun.IDB, workspaceID string, metric entitlements.LimitKey) (entitlements.Decision, error) {
	return entitlements.CheckWithDB(ctx, s.quota, db, entitlements.Request{WorkspaceID: workspaceID, Limit: metric, Amount: 1})
}

// providerUsageUnlimited reports whether every one of the limits is unlimited
// for the Workspace, read outside a transaction. It stops at the first limit
// that applies; the caller then admits inside a locked transaction, which
// reads the policies again.
func (s *Service) providerUsageUnlimited(ctx context.Context, workspaceID string, limits ...entitlements.LimitKey) (bool, error) {
	for _, limit := range limits {
		decision, err := s.providerUsagePolicy(ctx, s.db, workspaceID, limit)
		if err != nil {
			return false, err
		}
		if !decision.Unlimited {
			return false, nil
		}
	}
	return true, nil
}

func (s *Service) admitProviderUsage(ctx context.Context, workspaceID string, scope providerWriteScope, withLink bool) error {
	if s.quota == nil || s.usage == nil || workspaceID == "" {
		return nil
	}
	if err := s.requireCoveredAccount(ctx, workspaceID, scope); err != nil {
		return err
	}
	// Stored subscriptions always admit inside the locked transaction below, so
	// only the self-hosted shortcut evaluates the policies up front.
	if !entitlements.RequiresTransactionalAdmission(s.quota) {
		limits := []entitlements.LimitKey{entitlements.LimitProviderWriteCallsMonthly}
		if scope.operation == "publish" {
			limits = append(limits, entitlements.LimitPublishedPostsMonthly, entitlements.LimitXPostsMonthly)
		}
		unlimited, err := s.providerUsageUnlimited(ctx, workspaceID, limits...)
		if err != nil {
			return err
		}
		if unlimited {
			s.recordUsage(ctx, workspaceID, entitlements.LimitProviderWriteCallsMonthly)
			return nil
		}
	}
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := organizationguard.LockWorkspace(ctx, tx, workspaceID); err != nil {
			return err
		}
		now := time.Now().UTC()
		if err := s.reservePublishedQuota(ctx, tx, workspaceID, scope, now); err != nil {
			return err
		}
		if err := s.reserveXPost(ctx, tx, workspaceID, scope, withLink, now); err != nil {
			return err
		}

		decision, err := s.providerUsagePolicy(ctx, tx, workspaceID, entitlements.LimitProviderWriteCallsMonthly)
		if err != nil {
			return err
		}
		_, err = usage.IncrementMonthlyLimitedInTransaction(ctx, tx, workspaceID, entitlements.LimitProviderWriteCallsMonthly, 1, now, decision)
		return err
	})
}

// requireCoveredAccount stops a post to an account the plan does not cover
// before anything is charged or sent.
func (s *Service) requireCoveredAccount(ctx context.Context, workspaceID string, scope providerWriteScope) error {
	if scope.operation != "publish" || scope.deliveryTarget == nil || scope.account == nil {
		return nil
	}
	paused, limit, err := entitlements.PausedAccounts(ctx, s.quota, s.db, workspaceID)
	if err != nil {
		return err
	}
	switch paused[scope.account.ID] {
	case entitlements.PausedPlatform:
		return fmt.Errorf("%s: %s", deliveryfailure.PlatformPausedReason, scope.account.Platform)
	case entitlements.PausedOverLimit:
		return fmt.Errorf("%s: the plan includes %d accounts", deliveryfailure.AccountPausedReason, limit)
	}
	return nil
}

func (s *Service) reservePublishedQuota(ctx context.Context, db bun.IDB, workspaceID string, scope providerWriteScope, now time.Time) error {
	if scope.operation != "publish" {
		return nil
	}
	decision, err := s.providerUsagePolicy(ctx, db, workspaceID, entitlements.LimitPublishedPostsMonthly)
	if err != nil {
		return err
	}
	if decision.Unlimited {
		return nil
	}
	if err := usage.ReserveMonthlyInTransaction(ctx, db, scope.operationID, workspaceID, entitlements.LimitPublishedPostsMonthly, now, decision); err != nil {
		return fmt.Errorf("published post quota: %w", err)
	}
	return nil
}

// xPostReceiptKey names the reservation of one post to X, beside the one of the
// same write that counts posts to every platform.
func xPostReceiptKey(scope providerWriteScope) string {
	return "x:" + scope.operationID
}

// reserveXPost counts a post to X against the plan's, each entry of a thread
// as one: X charges for every one of them. The count is the organization's,
// whichever Workspace sends. X charges many times as much for a post with a
// link, and no plan includes one. A Workspace that sends through its own X app
// pays X itself, so nothing is counted for it.
func (s *Service) reserveXPost(ctx context.Context, tx bun.Tx, workspaceID string, scope providerWriteScope, withLink bool, now time.Time) error {
	if scope.operation != "publish" || scope.providerKey != usage.ProviderX {
		return nil
	}
	decision, err := s.providerUsagePolicy(ctx, tx, workspaceID, entitlements.LimitXPostsMonthly)
	if err != nil || decision.Unlimited {
		return err
	}
	if withLink {
		return errors.New(deliveryfailure.XLinkReason)
	}
	if err := entitlements.LockPlanUsage(ctx, tx, workspaceID); err != nil {
		return err
	}
	elsewhere, err := usage.MonthlyInOtherWorkspaces(ctx, tx, workspaceID, entitlements.LimitXPostsMonthly, now)
	if err != nil {
		return err
	}
	decision.Limit = max(decision.Limit-elsewhere, 0)
	err = usage.ReserveMonthlyInTransaction(ctx, tx, xPostReceiptKey(scope), workspaceID, entitlements.LimitXPostsMonthly, now, decision)
	if errors.Is(err, usage.ErrQuotaExceeded) {
		return errors.New(deliveryfailure.XPostsUsedUpReason)
	}
	return err
}

func (s *Service) settleProviderUsage(ctx context.Context, workspaceID string, scope providerWriteScope) error {
	if s.quota == nil || s.usage == nil || scope.operation != "publish" {
		return nil
	}
	if !entitlements.RequiresTransactionalAdmission(s.quota) {
		unlimited, err := s.providerUsageUnlimited(ctx, workspaceID, entitlements.LimitPublishedPostsMonthly, entitlements.LimitXPostsMonthly)
		if err != nil {
			return err
		}
		if unlimited {
			return nil
		}
	}
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := organizationguard.LockWorkspace(ctx, tx, workspaceID); err != nil {
			return err
		}
		var attempts []models.ProviderWriteAttempt
		if err := tx.NewSelect().Model(&attempts).Where("operation_id = ? AND workspace_id = ?", scope.operationID, workspaceID).Scan(ctx); err != nil {
			return err
		}
		accepted, unresolved := false, false
		for _, attempt := range attempts {
			switch attempt.Status {
			case providerwrite.StatusAccepted:
				accepted = true
			case providerwrite.StatusSending, providerwrite.StatusAmbiguous, providerwrite.StatusPrepared:
				unresolved = true
			}
		}
		if !accepted && unresolved {
			return nil
		}
		if err := usage.SettleMonthlyReservationInTransaction(ctx, tx, xPostReceiptKey(scope), workspaceID, accepted); err != nil {
			return err
		}
		return usage.SettleMonthlyReservationInTransaction(ctx, tx, scope.operationID, workspaceID, accepted)
	})
}
