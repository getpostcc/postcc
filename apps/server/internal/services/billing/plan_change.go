package billing

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
)

// A paying organization changes its plan or billing period, ends it or keeps
// it on the subscription it already has. During the trial nothing was paid, so
// a change costs nothing and the trial runs on. Afterwards the payment provider
// prorates a change to the minute: time already paid for on the old price is
// credited, the rest of the period on the new price is charged, and the
// difference is collected now or kept as credit toward later bills. The amounts
// shown to the customer are the provider's own preview of that change, never a
// local calculation.

// PlanChangeInput names the plan and billing period an organization moves to.
type PlanChangeInput struct {
	OrganizationID string
	PlanID         string
	BillingPeriod  string
}

// PlanChangeProblem says why a plan cannot be changed now.
type PlanChangeProblem string

const (
	// PlanChangeNoSubscription: nothing is subscribed, so a plan is bought at checkout instead.
	PlanChangeNoSubscription PlanChangeProblem = "no_subscription"
	// PlanChangeSamePlan: the subscription already is on this plan and period.
	PlanChangeSamePlan PlanChangeProblem = "same_plan"
	// PlanChangePastDue: a payment failed; nothing changes until it is recovered.
	PlanChangePastDue PlanChangeProblem = "past_due"
	// PlanChangeCancellationScheduled: the subscription ends with this period.
	PlanChangeCancellationScheduled PlanChangeProblem = "cancellation_scheduled"
	// PlanChangeNotActive: the subscription is paused.
	PlanChangeNotActive PlanChangeProblem = "not_active"
	// PlanChangePaymentDeclined: the charge for the change failed and nothing was changed.
	PlanChangePaymentDeclined PlanChangeProblem = "payment_declined"
	// PlanChangeRenewalDue: the next bill is less than half an hour away.
	PlanChangeRenewalDue PlanChangeProblem = "renewal_due"
	// PlanChangeGifted: the plan is a gift, and nobody is billed for it.
	PlanChangeGifted PlanChangeProblem = "gift"
	// PlanChangeBoughtInApp: a phone store collects for the plan and changes it.
	PlanChangeBoughtInApp PlanChangeProblem = "bought_in_app"
)

// PlanChangeError is a refusal the customer can understand and act on.
type PlanChangeError struct {
	Problem PlanChangeProblem
}

func (e *PlanChangeError) Error() string {
	return "plan change refused: " + string(e.Problem)
}

func planChangeRefused(problem PlanChangeProblem) error {
	return &PlanChangeError{Problem: problem}
}

// PlanChangeQuote is what a change would do, as the provider previews it.
type PlanChangeQuote struct {
	PlanID               string
	BillingPeriod        string
	CurrentPlanID        string
	CurrentBillingPeriod string
	ChangePreview
	// Limits are the new plan's.
	Limits map[entitlements.LimitKey]int64
}

// PlanChangeResult is the subscription after a change.
type PlanChangeResult struct {
	PlanID        string
	BillingPeriod string
}

type planChangeTarget struct {
	subscription models.BillingSubscription
	offer        Offer
	change       SubscriptionChange
}

// paidSubscription loads the subscription the organization pays for, while it
// can still be changed or ended here.
func (s *Service) paidSubscription(ctx context.Context, organizationID string) (models.BillingSubscription, error) {
	var subscription models.BillingSubscription
	organizationID = strings.TrimSpace(organizationID)
	if organizationID == "" {
		return subscription, fmt.Errorf("organization id is required")
	}
	if s.db == nil {
		return subscription, fmt.Errorf("billing database is not configured")
	}
	err := s.db.NewSelect().Model(&subscription).Where("organization_id = ?", organizationID).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return subscription, planChangeRefused(PlanChangeNoSubscription)
	}
	if err != nil {
		return subscription, fmt.Errorf("%w: loading billing subscription: %w", errStorage, err)
	}
	status := strings.ToLower(strings.TrimSpace(subscription.Status))
	switch {
	case status == subscriptionCanceled:
		return subscription, planChangeRefused(PlanChangeNoSubscription)
	case subscription.Provider == models.BillingProviderAdmin:
		return subscription, planChangeRefused(PlanChangeGifted)
	case subscription.InPhoneStore():
		return subscription, planChangeRefused(PlanChangeBoughtInApp)
	case status != subscriptionActive && status != subscriptionTrialing && status != subscriptionPastDue:
		return subscription, planChangeRefused(PlanChangeNotActive)
	}
	return subscription, nil
}

func (s *Service) planChangeTarget(ctx context.Context, input PlanChangeInput) (planChangeTarget, error) {
	provider, err := s.payments()
	if err != nil {
		return planChangeTarget{}, err
	}
	offer, err := offerFor(input.PlanID, input.BillingPeriod)
	if err != nil {
		return planChangeTarget{}, err
	}
	subscription, err := s.paidSubscription(ctx, input.OrganizationID)
	if err != nil {
		return planChangeTarget{}, err
	}
	switch {
	case strings.EqualFold(subscription.Status, subscriptionPastDue):
		return planChangeTarget{}, planChangeRefused(PlanChangePastDue)
	case subscription.CancelAtPeriodEnd:
		return planChangeTarget{}, planChangeRefused(PlanChangeCancellationScheduled)
	case subscription.PlanID == offer.PlanID && subscription.BillingPeriod == offer.BillingPeriod:
		return planChangeTarget{}, planChangeRefused(PlanChangeSamePlan)
	}
	// The price without a trial: a change never starts one, and one that is
	// running goes on.
	priceID, err := provider.PriceID(ctx, offer)
	if err != nil {
		return planChangeTarget{}, err
	}
	return planChangeTarget{
		subscription: subscription, offer: offer,
		change: SubscriptionChange{
			SubscriptionID: subscription.ProviderSubscriptionID, PriceID: priceID,
			Trialing: strings.EqualFold(subscription.Status, subscriptionTrialing),
		},
	}, nil
}

// PreviewPlanChange asks what moving to the plan would charge or credit now and
// bill afterwards. Nothing is changed.
func (s *Service) PreviewPlanChange(ctx context.Context, input PlanChangeInput) (PlanChangeQuote, error) {
	target, err := s.planChangeTarget(ctx, input)
	if err != nil {
		return PlanChangeQuote{}, err
	}
	preview, err := s.provider.PreviewChange(ctx, target.change)
	if err != nil {
		return PlanChangeQuote{}, err
	}
	return PlanChangeQuote{
		PlanID: target.offer.PlanID, BillingPeriod: target.offer.BillingPeriod,
		CurrentPlanID: target.subscription.PlanID, CurrentBillingPeriod: target.subscription.BillingPeriod,
		ChangePreview: preview, Limits: canonicalPlanCatalog[target.offer.PlanID].Limits,
	}, nil
}

// ChangePlan moves the organization's subscription to the plan and period now.
// When what the change costs cannot be collected, nothing is changed.
func (s *Service) ChangePlan(ctx context.Context, input PlanChangeInput) (PlanChangeResult, error) {
	target, err := s.planChangeTarget(ctx, input)
	if err != nil {
		return PlanChangeResult{}, err
	}
	state, err := s.provider.Change(ctx, target.change)
	if err != nil {
		return PlanChangeResult{}, err
	}
	// The change is also reported by webhook. Applying the answer here lets the
	// new limits hold by the time the customer sees the page again.
	if err := s.applySubscription(ctx, state); err != nil {
		return PlanChangeResult{}, fmt.Errorf("recording the changed subscription: %w", err)
	}
	return PlanChangeResult{PlanID: target.offer.PlanID, BillingPeriod: target.offer.BillingPeriod}, nil
}

// CancelPlan ends the plan when what was paid for is over, or with the trial.
// atOnce ends it now instead, which somebody needs who wants to delete the
// organization today. A plan with an unpaid bill has nothing left to use up and
// always ends now. It returns the day the plan ends. Asking twice changes nothing.
func (s *Service) CancelPlan(ctx context.Context, organizationID string, atOnce bool) (time.Time, error) {
	provider, err := s.payments()
	if err != nil {
		return time.Time{}, err
	}
	subscription, err := s.paidSubscription(ctx, organizationID)
	if err != nil {
		return time.Time{}, err
	}
	atOnce = atOnce || subscription.Status == subscriptionPastDue
	if subscription.CancelAtPeriodEnd && !atOnce {
		return subscription.CurrentPeriodEnd, nil
	}
	state, err := provider.Cancel(ctx, subscription.ProviderSubscriptionID, atOnce)
	if err != nil {
		return time.Time{}, err
	}
	ends := state.PeriodEnd
	if !state.EndedAt.IsZero() {
		ends = state.EndedAt
	}
	return ends, s.applySubscription(ctx, state)
}

// KeepPlan takes back a cancellation that has not happened yet.
func (s *Service) KeepPlan(ctx context.Context, organizationID string) error {
	provider, err := s.payments()
	if err != nil {
		return err
	}
	subscription, err := s.paidSubscription(ctx, organizationID)
	if err != nil || !subscription.CancelAtPeriodEnd {
		return err
	}
	state, err := provider.Keep(ctx, subscription.ProviderSubscriptionID)
	if err != nil {
		return err
	}
	return s.applySubscription(ctx, state)
}

type CustomerPortalResult struct {
	ID                  string
	URL                 string
	Purpose             CustomerPortalPurpose
	UsedGenericFallback bool
}

type CustomerPortalPurpose string

const (
	CustomerPortalPurposeManage              CustomerPortalPurpose = "manage"
	CustomerPortalPurposeUpdatePaymentMethod CustomerPortalPurpose = "update_payment_method"
	CustomerPortalPurposeCancelSubscription  CustomerPortalPurpose = "cancel_subscription"
	CustomerPortalPurposeInvoices            CustomerPortalPurpose = "invoices"
	CustomerPortalPurposeBillingDetails      CustomerPortalPurpose = "billing_details"
)

type CreateCustomerPortalInput struct {
	OrganizationID string
	Purpose        CustomerPortalPurpose
}

// CreateCustomerPortalSession opens the payment provider's own page for a
// customer, where the payment method and the invoices are. It also works after
// a plan has ended, because the invoices stay the customer's.
func (s *Service) CreateCustomerPortalSession(ctx context.Context, input CreateCustomerPortalInput) (CustomerPortalResult, error) {
	purpose, err := normalizeCustomerPortalPurpose(input.Purpose)
	if err != nil {
		return CustomerPortalResult{}, err
	}
	provider, err := s.payments()
	if err != nil {
		return CustomerPortalResult{}, err
	}
	if s.db == nil {
		return CustomerPortalResult{}, fmt.Errorf("billing database is not configured")
	}
	var subscription models.BillingSubscription
	err = s.db.NewSelect().Model(&subscription).
		Where("organization_id = ? AND provider = ?", strings.TrimSpace(input.OrganizationID), s.provider.name).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (subscription.ProviderCustomerID == "" || subscription.ProviderSubscriptionID == "")) {
		return CustomerPortalResult{}, planChangeRefused(PlanChangeNoSubscription)
	}
	if err != nil {
		return CustomerPortalResult{}, fmt.Errorf("%w: loading billing subscription: %w", errStorage, err)
	}
	return provider.CustomerPage(ctx, subscription.ProviderCustomerID, subscription.ProviderSubscriptionID, purpose)
}

func normalizeCustomerPortalPurpose(purpose CustomerPortalPurpose) (CustomerPortalPurpose, error) {
	switch purpose {
	case "":
		return CustomerPortalPurposeManage, nil
	case CustomerPortalPurposeManage,
		CustomerPortalPurposeUpdatePaymentMethod,
		CustomerPortalPurposeCancelSubscription,
		CustomerPortalPurposeInvoices,
		CustomerPortalPurposeBillingDetails:
		return purpose, nil
	default:
		return "", fmt.Errorf("unsupported customer portal purpose %q", purpose)
	}
}
