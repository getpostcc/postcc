package lifecycle

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/openpost/backend/internal/deliveryfailure"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/providerwrite"
	"github.com/uptrace/bun"
)

// Retry eligibility is one rule for REST, MCP, CLI and Workflows: a failed
// destination is resent only when its delivery projection records a
// rejection the provider says is safe to repeat, or when it failed before
// anything was sent.
var (
	ErrRetryNotFailed      = errors.New("only a failed destination can be retried")
	ErrRetryNeedsRecovery  = errors.New("this delivery outcome must be reconciled or resolved manually before another send")
	ErrRetryNoSafeOutcome  = errors.New("this destination has no confirmed safe delivery outcome to retry")
	ErrRetryOutcomeChanged = errors.New("the delivery outcome changed; review it before another send")
)

// retryDecision applies the rule to a destination and its delivery
// projection, which is nil when none was recorded.
func retryDecision(rendition models.Rendition, delivery *models.ProviderDelivery) error {
	switch {
	case rendition.Status != models.RenditionStatusFailed:
		return ErrRetryNotFailed
	case delivery == nil:
		if failedBeforeSending(rendition) {
			return nil
		}
		return ErrRetryNoSafeOutcome
	case providerwrite.DeliveryRecoveryAction(*delivery) != providerwrite.RecoveryRetry:
		return ErrRetryNeedsRecovery
	}
	return nil
}

// failedBeforeSending reports a destination without a delivery whose failure
// another send can fix: an account that has to be reconnected, or a passing
// error. Every provider write records its delivery first, so without one, and
// without a remote ID, the platform never received the post.
func failedBeforeSending(rendition models.Rendition) bool {
	return rendition.ExternalID == "" &&
		(rendition.ErrorAction == deliveryfailure.ActionReconnect || rendition.ErrorAction == deliveryfailure.ActionRetry)
}

// RetryableDelivery returns the delivery that makes a failed destination
// safe to send again, or the reason it is not. The delivery is empty when the
// destination failed before anything was sent.
func RetryableDelivery(ctx context.Context, db bun.IDB, rendition models.Rendition) (models.ProviderDelivery, error) {
	if rendition.Status != models.RenditionStatusFailed {
		return models.ProviderDelivery{}, ErrRetryNotFailed
	}
	var delivery models.ProviderDelivery
	err := db.NewSelect().Model(&delivery).
		Where("rendition_id = ?", rendition.ID).
		Where("target_key = ?", rendition.TargetKey).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return models.ProviderDelivery{}, retryDecision(rendition, nil)
	}
	if err != nil {
		return models.ProviderDelivery{}, fmt.Errorf("load destination delivery outcome: %w", err)
	}
	return delivery, retryDecision(rendition, &delivery)
}

// RequireUnchangedRetry fences a retry inside its transaction: the delivery
// must still be the same safe rejection the caller inspected.
func RequireUnchangedRetry(ctx context.Context, db bun.IDB, rendition models.Rendition, inspected models.ProviderDelivery) error {
	current, err := RetryableDelivery(ctx, db, rendition)
	if errors.Is(err, ErrRetryNeedsRecovery) || errors.Is(err, ErrRetryNoSafeOutcome) ||
		(err == nil && current.CurrentAttemptID != inspected.CurrentAttemptID) {
		return ErrRetryOutcomeChanged
	}
	return err
}

// RetryableFailedRenditions returns the publication's failed destinations
// whose deliveries are safe to send again, in authored order.
func RetryableFailedRenditions(ctx context.Context, db bun.IDB, publicationID string) ([]models.Rendition, error) {
	var failed []models.Rendition
	if err := db.NewSelect().Model(&failed).
		Where("publication_id = ?", publicationID).
		Where("status = ?", models.RenditionStatusFailed).
		Order("position ASC", "id ASC").
		Scan(ctx); err != nil {
		return nil, fmt.Errorf("load failed destinations: %w", err)
	}
	if len(failed) == 0 {
		return failed, nil
	}
	var deliveries []models.ProviderDelivery
	if err := db.NewSelect().Model(&deliveries).
		Where("publication_id = ?", publicationID).
		Scan(ctx); err != nil {
		return nil, fmt.Errorf("load destination delivery outcomes: %w", err)
	}
	byTarget := make(map[[2]string]*models.ProviderDelivery, len(deliveries))
	for index := range deliveries {
		byTarget[[2]string{deliveries[index].RenditionID, deliveries[index].TargetKey}] = &deliveries[index]
	}
	retryable := make([]models.Rendition, 0, len(failed))
	for _, rendition := range failed {
		if retryDecision(rendition, byTarget[[2]string{rendition.ID, rendition.TargetKey}]) == nil {
			retryable = append(retryable, rendition)
		}
	}
	return retryable, nil
}
