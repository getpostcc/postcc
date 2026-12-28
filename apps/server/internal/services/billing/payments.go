package billing

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/openpost/backend/internal/models"
)

// billing_payments are the books: what was collected for plans and what went
// back, as the payment provider reported it. The back office adds them up.

// recordPayment writes one payment or refund. A notice that comes again
// changes nothing, and nothing is written when no money moved, as at the start
// of a trial.
func (s *Service) recordPayment(ctx context.Context, payment models.BillingPayment) error {
	if payment.AmountMinor == 0 && payment.TaxMinor == 0 {
		return nil
	}
	if payment.Provider == "" {
		payment.Provider = s.provider.name
	}
	if err := s.completePayment(ctx, &payment); err != nil {
		return err
	}
	if _, err := s.db.NewInsert().Model(&payment).On("CONFLICT (id) DO NOTHING").Exec(ctx); err != nil {
		return fmt.Errorf("%w: recording payment %s: %w", errStorage, payment.ID, err)
	}
	return nil
}

// completePayment fills in whose money it is from what is stored about its
// payment and its subscription, where the notice did not say.
func (s *Service) completePayment(ctx context.Context, payment *models.BillingPayment) error {
	if payment.ProviderPaymentID != "" {
		var original models.BillingPayment
		err := s.db.NewSelect().Model(&original).Where("id = ?", payment.ProviderPaymentID).Scan(ctx)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: loading payment %s: %w", errStorage, payment.ProviderPaymentID, err)
		}
		if err == nil {
			payment.OrganizationID = original.OrganizationID
			payment.PlanID, payment.BillingPeriod = original.PlanID, original.BillingPeriod
			if payment.ProviderSubscriptionID == "" {
				payment.ProviderSubscriptionID = original.ProviderSubscriptionID
			}
		}
	}
	if payment.OrganizationID == "" && payment.ProviderSubscriptionID != "" {
		err := s.db.NewSelect().Model((*models.BillingCheckoutAttempt)(nil)).Column("organization_id").
			Where("provider = ? AND provider_subscription_id = ?", payment.Provider, payment.ProviderSubscriptionID).
			OrderExpr("created_at DESC").Limit(1).Scan(ctx, &payment.OrganizationID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: finding whose subscription %s is: %w", errStorage, payment.ProviderSubscriptionID, err)
		}
	}
	if payment.OrganizationID == "" {
		return fmt.Errorf("payment %s names no organization of this server", payment.ID)
	}
	return nil
}

// endRefundedPlan ends a plan whose latest payment was given back in full: the
// plan ends with the refund, as the terms say. A refund of an earlier payment
// leaves the plan alone.
func (s *Service) endRefundedPlan(ctx context.Context, paymentID string) error {
	var latest models.BillingPayment
	err := s.db.NewSelect().Model(&latest).
		Where("kind = ?", models.BillingPaymentReceived).
		Where("provider_subscription_id <> ''").
		Where("provider_subscription_id = (SELECT provider_subscription_id FROM billing_payments WHERE id = ?)", paymentID).
		OrderExpr("paid_at DESC, id DESC").Limit(1).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: loading the latest payment: %w", errStorage, err)
	}
	if latest.ID != paymentID {
		return nil
	}
	provider, err := s.payments()
	if err != nil {
		return err
	}
	state, err := provider.Subscription(ctx, latest.ProviderSubscriptionID)
	if err != nil {
		return err
	}
	if state.Status != subscriptionCanceled {
		if state, err = provider.Cancel(ctx, state.ID, true); err != nil {
			return err
		}
	}
	return s.applySubscription(ctx, state)
}

// RefundResult is what a refund gave back.
type RefundResult struct {
	PaymentID      string    `json:"payment_id"`
	OrganizationID string    `json:"organization_id"`
	Currency       string    `json:"currency"`
	Amount         int64     `json:"amount_minor"`
	PaidAt         time.Time `json:"paid_at"`
	PlanEnded      bool      `json:"plan_ended"`
}

// RefundPayment gives back all of a payment, tax included, and ends the plan it
// paid for. Paddle may look at a refund before it pays it out; the plan ends
// now either way.
func (s *Service) RefundPayment(ctx context.Context, paymentID, reason string, confirmed bool) (RefundResult, error) {
	var payment models.BillingPayment
	err := s.db.NewSelect().Model(&payment).
		Where("id = ? AND kind = ?", strings.TrimSpace(paymentID), models.BillingPaymentReceived).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return RefundResult{}, fmt.Errorf("no payment %q is recorded", paymentID)
	}
	if err != nil {
		return RefundResult{}, fmt.Errorf("%w: loading payment: %w", errStorage, err)
	}
	if models.SoldInPhoneStore(payment.Provider) {
		return RefundResult{}, fmt.Errorf("payment %s was taken by %s, which gives it back itself: the customer asks at reportaproblem.apple.com, or it is refunded in the Play Console", payment.ID, payment.Provider)
	}
	provider, err := s.payments()
	if err != nil {
		return RefundResult{}, err
	}
	result := RefundResult{
		PaymentID: payment.ID, OrganizationID: payment.OrganizationID, Currency: payment.Currency,
		Amount: payment.AmountMinor + payment.TaxMinor, PaidAt: payment.PaidAt,
	}
	refunded, err := s.db.NewSelect().Model((*models.BillingPayment)(nil)).
		Where("kind = ? AND provider_payment_id = ?", models.BillingPaymentRefunded, payment.ID).Exists(ctx)
	if err != nil {
		return result, fmt.Errorf("%w: looking for an earlier refund: %w", errStorage, err)
	}
	if refunded {
		return result, fmt.Errorf("payment %s was given back before", payment.ID)
	}
	if !confirmed {
		return result, nil
	}
	if reason = strings.TrimSpace(reason); reason == "" {
		reason = "Refund within 14 days, as the refund policy promises"
	}
	if err := provider.Refund(ctx, payment.ID, reason); err != nil {
		return result, err
	}
	if err := s.endRefundedPlan(ctx, payment.ID); err != nil {
		return result, fmt.Errorf("the money goes back, but the plan did not end: %w", err)
	}
	result.PlanEnded = true
	return result, nil
}
