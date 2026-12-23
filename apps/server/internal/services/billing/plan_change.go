package billing

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	paddle "github.com/PaddleHQ/paddle-go-sdk/v5"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
)

// A paying organization changes plan or billing period on its existing Paddle
// subscription. Paddle applies every such change at once and prorates it to
// the minute: time already paid for on the old price is credited, the rest of
// the period on the new price is charged, and the difference is collected now
// or kept as credit toward later bills. The amounts shown to the customer are
// Paddle's own preview of that change, never a local calculation.

// PlanChangeInput names the plan and billing period an organization moves to,
// and how many units of the plan's add-on it then holds.
type PlanChangeInput struct {
	OrganizationID string
	PlanID         string
	BillingPeriod  string
	// AddOnQuantity sets the units of the plan's add-on. Nil keeps the units
	// held now where the plan moved to offers the same add-on, up to what
	// that plan can hold, and gives them up otherwise.
	AddOnQuantity *int
}

// PlanChangeProblem says why a plan cannot be changed now.
type PlanChangeProblem string

const (
	// PlanChangeNoSubscription: nothing is subscribed, so a plan is bought at checkout instead.
	PlanChangeNoSubscription PlanChangeProblem = "no_subscription"
	// PlanChangeSamePlan: the subscription already is on this plan and period.
	PlanChangeSamePlan PlanChangeProblem = "same_plan"
	// PlanChangePastDue: a payment failed; Paddle changes nothing until it is recovered.
	PlanChangePastDue PlanChangeProblem = "past_due"
	// PlanChangeCancellationScheduled: the subscription ends with this period.
	PlanChangeCancellationScheduled PlanChangeProblem = "cancellation_scheduled"
	// PlanChangeNotActive: the subscription has ended or is paused.
	PlanChangeNotActive PlanChangeProblem = "not_active"
	// PlanChangePaymentDeclined: the charge for the change failed and nothing was changed.
	PlanChangePaymentDeclined PlanChangeProblem = "payment_declined"
	// PlanChangeRenewalDue: the next bill is less than half an hour away.
	PlanChangeRenewalDue PlanChangeProblem = "renewal_due"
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

// PlanChangeQuote is what a change would do, as Paddle previews it.
type PlanChangeQuote struct {
	PlanID               string
	BillingPeriod        string
	CurrentPlanID        string
	CurrentBillingPeriod string
	// Action is "charge" when Amount is collected now, "credit" when it is
	// kept toward later bills, and "none" when the change costs nothing.
	Action   string
	Amount   int64
	Currency string
	// RecurringAmount is each later bill, tax included where Paddle adds it.
	RecurringAmount int64
	NextBilledAt    time.Time
	// AddOn is the add-on units held after the change.
	AddOn SubscriptionAddOn
	// Limits are the limits in force after the change: the plan's, raised by
	// its add-on units.
	Limits map[entitlements.LimitKey]int64
}

// PlanChangeResult is the subscription after a change.
type PlanChangeResult struct {
	PlanID        string
	BillingPeriod string
	AddOn         SubscriptionAddOn
}

type planChangeTarget struct {
	subscription models.BillingSubscription
	planID       string
	period       string
	priceID      string
	plan         PlanConfig
	current      string
	// addOn is the units held after the change, and addOnPriceID what bills them.
	addOn        SubscriptionAddOn
	addOnPriceID string
	limits       map[entitlements.LimitKey]int64
}

// BillingPeriodForPrice names the billing period a configured Paddle price
// bills in, or "" when the price is not one of the plans'.
func (s *Service) BillingPeriodForPrice(providerPriceID string) string {
	_, period := s.planForProviderPrice(providerPriceID)
	return period
}

func (s *Service) planForProviderPrice(providerPriceID string) (string, string) {
	if strings.TrimSpace(providerPriceID) == "" {
		return "", ""
	}
	for planID, plan := range s.paddle.Plans {
		switch providerPriceID {
		case plan.PaddlePriceIDs.Monthly:
			return planID, "monthly"
		case plan.PaddlePriceIDs.Annual:
			return planID, "annual"
		}
	}
	return "", ""
}

func (s *Service) planChangeTarget(ctx context.Context, input PlanChangeInput) (planChangeTarget, error) {
	organizationID := strings.TrimSpace(input.OrganizationID)
	if organizationID == "" {
		return planChangeTarget{}, fmt.Errorf("organization id is required")
	}
	if s.db == nil {
		return planChangeTarget{}, fmt.Errorf("billing database is not configured")
	}
	if err := s.ensureAPI(); err != nil {
		return planChangeTarget{}, err
	}
	planID := strings.ToLower(strings.TrimSpace(input.PlanID))
	period := normalizeBillingPeriod(input.BillingPeriod)
	priceID, err := s.planFor(planID, period)
	if err != nil {
		return planChangeTarget{}, err
	}
	var subscription models.BillingSubscription
	err = s.db.NewSelect().Model(&subscription).
		Where("organization_id = ? AND provider = ?", organizationID, ProviderPaddle).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return planChangeTarget{}, planChangeRefused(PlanChangeNoSubscription)
	}
	if err != nil {
		return planChangeTarget{}, fmt.Errorf("%w: loading billing subscription: %v", errStorage, err)
	}
	switch strings.ToLower(strings.TrimSpace(subscription.Status)) {
	case string(paddle.SubscriptionStatusActive), string(paddle.SubscriptionStatusTrialing):
	case string(paddle.SubscriptionStatusPastDue):
		return planChangeTarget{}, planChangeRefused(PlanChangePastDue)
	case string(paddle.SubscriptionStatusCanceled):
		return planChangeTarget{}, planChangeRefused(PlanChangeNoSubscription)
	default:
		return planChangeTarget{}, planChangeRefused(PlanChangeNotActive)
	}
	if subscription.CancelAtPeriodEnd {
		return planChangeTarget{}, planChangeRefused(PlanChangeCancellationScheduled)
	}
	target := planChangeTarget{
		subscription: subscription, planID: planID, period: period, priceID: priceID,
		plan: s.paddle.Plans[planID], current: s.BillingPeriodForPrice(subscription.ProviderPriceID),
	}
	held := storedAddOn(subscription.EntitlementSnapshot)
	if err := s.planChangeAddOn(&target, held, input.AddOnQuantity); err != nil {
		return planChangeTarget{}, err
	}
	if subscription.ProviderPriceID == priceID && target.addOn.Quantity == held.Quantity {
		return planChangeTarget{}, planChangeRefused(PlanChangeSamePlan)
	}
	return target, nil
}

// planChangeAddOn settles the add-on units the subscription holds after the
// change: the number asked for, or the units held now where the plan moved to
// offers the same add-on and it can be billed in the new period.
func (s *Service) planChangeAddOn(target *planChangeTarget, held SubscriptionAddOn, asked *int) error {
	key, addOn, offered := s.addOnForPlan(target.planID)
	priceID := addOn.priceID(target.period)
	quantity := 0
	switch {
	case asked != nil:
		quantity = *asked
		if quantity < 0 {
			return fmt.Errorf("add-on quantity cannot be negative")
		}
		if quantity > 0 && !offered {
			return fmt.Errorf("billing plan %q has no add-on", target.planID)
		}
		if quantity > addOn.maxQuantity(target.planID) && offered {
			return fmt.Errorf("billing plan %q holds at most %d add-on units", target.planID, addOn.maxQuantity(target.planID))
		}
		if quantity > 0 && priceID == "" {
			return configurationError("the %s add-on has no Paddle price for %s billing", key, target.period)
		}
	case offered && held.Key == key && priceID != "":
		quantity = min(held.Quantity, addOn.maxQuantity(target.planID))
	}
	target.limits = limitsWithAddOn(target.plan, addOn, quantity)
	if quantity > 0 {
		target.addOn = SubscriptionAddOn{Key: key, Quantity: quantity}
		target.addOnPriceID = priceID
	}
	return nil
}

// items is the subscription after the change: the plan's price and, with
// units held, its add-on's. Paddle takes the complete list of items: one left
// out is removed.
func (t planChangeTarget) items() []*paddle.SubscriptionUpdateItemFromCatalog {
	items := []*paddle.SubscriptionUpdateItemFromCatalog{{PriceID: t.priceID, Quantity: 1}}
	if t.addOn.Quantity > 0 {
		items = append(items, &paddle.SubscriptionUpdateItemFromCatalog{PriceID: t.addOnPriceID, Quantity: t.addOn.Quantity})
	}
	return items
}

// PreviewPlanChange asks Paddle what moving to the plan would charge or credit
// now and bill afterwards. Nothing is changed.
func (s *Service) PreviewPlanChange(ctx context.Context, input PlanChangeInput) (PlanChangeQuote, error) {
	target, err := s.planChangeTarget(ctx, input)
	if err != nil {
		return PlanChangeQuote{}, err
	}
	preview, err := s.api.PreviewSubscriptionUpdate(ctx, &paddle.PreviewSubscriptionUpdateRequest{
		SubscriptionID: target.subscription.ProviderSubscriptionID,
		Items: paddle.NewPatchField(mapItems(target.items(), func(item *paddle.SubscriptionUpdateItemFromCatalog) paddle.PreviewSubscriptionUpdateItems {
			return paddle.PreviewSubscriptionUpdateItems{SubscriptionUpdateItemFromCatalog: item}
		})),
		ProrationBillingMode: paddle.NewPatchField(paddle.ProrationBillingModeProratedImmediately),
	})
	if err != nil {
		return PlanChangeQuote{}, planChangeProviderError("previewing", err)
	}
	if preview == nil {
		return PlanChangeQuote{}, fmt.Errorf("paddle returned no preview of the plan change")
	}
	quote := PlanChangeQuote{
		PlanID: target.planID, BillingPeriod: target.period,
		CurrentPlanID: target.subscription.PlanID, CurrentBillingPeriod: target.current,
		Action: "none", AddOn: target.addOn, Limits: target.limits,
	}
	recurring, err := paddleAmount("recurring total", preview.RecurringTransactionDetails.Totals.Total)
	if err != nil {
		return PlanChangeQuote{}, err
	}
	quote.RecurringAmount = recurring
	quote.Currency = string(preview.CurrencyCode)
	if preview.NextBilledAt != nil {
		quote.NextBilledAt = parsePaddleTime(*preview.NextBilledAt)
	}
	if summary := preview.UpdateSummary; summary != nil {
		amount, err := paddleAmount("update result", summary.Result.Amount)
		if err != nil {
			return PlanChangeQuote{}, err
		}
		if amount != 0 {
			quote.Amount = amount
			quote.Action = string(summary.Result.Action)
		}
		if code := string(summary.Result.CurrencyCode); code != "" {
			quote.Currency = code
		}
	}
	if quote.Action != "none" && quote.Action != "charge" && quote.Action != "credit" {
		return PlanChangeQuote{}, fmt.Errorf("paddle previewed an unknown plan change result %q", quote.Action)
	}
	return quote, nil
}

// ChangePlan moves the organization's subscription to the plan and period now.
// When Paddle cannot collect what the change costs, nothing is changed.
func (s *Service) ChangePlan(ctx context.Context, input PlanChangeInput) (PlanChangeResult, error) {
	target, err := s.planChangeTarget(ctx, input)
	if err != nil {
		return PlanChangeResult{}, err
	}
	updated, err := s.api.UpdateSubscription(ctx, &paddle.UpdateSubscriptionRequest{
		SubscriptionID: target.subscription.ProviderSubscriptionID,
		Items: paddle.NewPatchField(mapItems(target.items(), func(item *paddle.SubscriptionUpdateItemFromCatalog) paddle.UpdateSubscriptionItems {
			return paddle.UpdateSubscriptionItems{SubscriptionUpdateItemFromCatalog: item}
		})),
		ProrationBillingMode: paddle.NewPatchField(paddle.ProrationBillingModeProratedImmediately),
		OnPaymentFailure:     paddle.NewPatchField(paddle.SubscriptionOnPaymentFailurePreventChange),
	})
	if err != nil {
		return PlanChangeResult{}, planChangeProviderError("changing", err)
	}
	// Paddle also reports the change by webhook. Applying its answer here lets
	// the new limits hold by the time the customer sees the page again.
	if err := s.reconcileSubscription(ctx, updated, nil); err != nil {
		return PlanChangeResult{}, fmt.Errorf("recording the changed Paddle subscription: %w", err)
	}
	return PlanChangeResult{PlanID: target.planID, BillingPeriod: target.period, AddOn: target.addOn}, nil
}

func mapItems[From, To any](items []From, convert func(From) To) []To {
	converted := make([]To, len(items))
	for index, item := range items {
		converted[index] = convert(item)
	}
	return converted
}

func planChangeProviderError(doing string, err error) error {
	switch {
	case errors.Is(err, paddle.ErrSubscriptionPaymentDeclined):
		return planChangeRefused(PlanChangePaymentDeclined)
	case errors.Is(err, paddle.ErrSubscriptionUpdateWhenPastDue):
		return planChangeRefused(PlanChangePastDue)
	case errors.Is(err, paddle.ErrSubscriptionNextBilledAtTooSoon), errors.Is(err, paddle.ErrSubscriptionLockedPendingChanges):
		return planChangeRefused(PlanChangeRenewalDue)
	case errors.Is(err, paddle.ErrSubscriptionScheduledChangeInvalidUpdate):
		return planChangeRefused(PlanChangeCancellationScheduled)
	}
	return fmt.Errorf("%w: %s the Paddle subscription: %v", errProvider, doing, err)
}

// paddleAmount reads an amount Paddle gives as a string of the currency's
// lowest denomination. An absent amount is zero.
func paddleAmount(field, value string) (int64, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, nil
	}
	amount, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("paddle %s is not an amount: %q", field, value)
	}
	return amount, nil
}
