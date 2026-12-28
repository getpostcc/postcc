package billing

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/openpost/backend/internal/models"
)

// The back office asks for a longer trial by writing a row; it has no key to
// the payment provider. The server looks for such rows every minute and moves
// the day of the first payment.

const (
	trialExtensionBatch = 20
	// trialExtensionLead keeps away from the half hour before a payment, when
	// Paddle changes nothing any more.
	trialExtensionLead = time.Hour
	// trialExtensionLongest is a guard against a mistyped year.
	trialExtensionLongest = 180 * 24 * time.Hour
)

// ApplyTrialExtensions carries out the requests that wait. One that cannot be
// carried out is refused for good, with the reason; a failure of the payment
// provider is tried again the next minute.
func (s *Service) ApplyTrialExtensions(ctx context.Context) error {
	if s.db == nil || !s.CheckoutAvailable() {
		return nil
	}
	var waiting []models.TrialExtension
	err := s.db.NewSelect().Model(&waiting).
		Where("applied_at IS NULL AND refusal = ''").
		OrderExpr("requested_at ASC, id ASC").Limit(trialExtensionBatch).Scan(ctx)
	if err != nil {
		return fmt.Errorf("%w: loading trial extensions: %w", errStorage, err)
	}
	for _, extension := range waiting {
		refusal, err := s.extendTrial(ctx, extension)
		if err != nil {
			log.Printf("billing: trial extension %s is tried again: %v", extension.ID, err)
			continue
		}
		answer := s.db.NewUpdate().Model((*models.TrialExtension)(nil)).Where("id = ?", extension.ID)
		if refusal != "" {
			answer = answer.Set("refusal = ?", refusal)
		} else {
			answer = answer.Set("applied_at = ?", s.now().UTC())
		}
		if _, err := answer.Exec(ctx); err != nil {
			return fmt.Errorf("%w: answering trial extension %s: %w", errStorage, extension.ID, err)
		}
	}
	return nil
}

func (s *Service) extendTrial(ctx context.Context, extension models.TrialExtension) (string, error) {
	subscription, err := s.paidSubscription(ctx, extension.OrganizationID)
	var refused *PlanChangeError
	if errors.As(err, &refused) {
		return string(refused.Problem), nil
	}
	if err != nil {
		return "", err
	}
	now := s.now().UTC()
	switch {
	case subscription.ProviderSubscriptionID != extension.ProviderSubscriptionID:
		return "another_subscription", nil
	case !strings.EqualFold(subscription.Status, subscriptionTrialing):
		return "not_trialing", nil
	case extension.TrialEndsAt.Before(now.Add(trialExtensionLead)):
		return "date_too_soon", nil
	case extension.TrialEndsAt.After(now.Add(trialExtensionLongest)):
		return "date_too_late", nil
	}
	provider, err := s.payments()
	if err != nil {
		return "", err
	}
	state, err := provider.MoveTrialEnd(ctx, subscription.ProviderSubscriptionID, extension.TrialEndsAt)
	if errors.As(err, &refused) {
		return string(refused.Problem), nil
	}
	if err != nil {
		return "", err
	}
	return "", s.applySubscription(ctx, state)
}
