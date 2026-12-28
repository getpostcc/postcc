package billing

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
)

// A checkout is one attempt to start a plan. The server records it, asks the
// payment provider for an order (a Paddle transaction) and hands the browser
// that order's ID, so what is sold and for how much is never decided in the
// browser. The plan starts when the provider says the order was paid; whether
// that is heard from the browser or from a webhook first makes no difference.

type CreateCheckoutInput struct {
	OrganizationID  string
	WorkspaceID     string
	UserID          string
	CustomerEmail   string
	PlanID          string
	BillingPeriod   string
	ReturnPath      string
	ConfirmationKey string
}

// CheckoutResult is what the browser needs to take the payment.
type CheckoutResult struct {
	URL string
	ID  string
	// TransactionID is the order at the payment provider that the browser opens.
	TransactionID string
	PlanID        string
	BillingPeriod string
	// TrialDays is zero when the trial was used before; the first payment is
	// then due today.
	TrialDays     int
	FirstChargeAt time.Time
	ListPriceUSD  int
	DueTodayUSD   int
	ReturnURL     string
	ClientToken   string
	Environment   string
	CustomerEmail string
	WorkspaceID   string
}

// CheckoutProblem says why a plan cannot be bought now.
type CheckoutProblem string

const (
	// CheckoutAlreadySubscribed: a plan is running, so it is changed instead.
	CheckoutAlreadySubscribed CheckoutProblem = "already_subscribed"
	// CheckoutPastDue: a payment failed; paying it brings the plan back.
	CheckoutPastDue CheckoutProblem = "past_due"
	// CheckoutGifted: the plan is a gift, so there is nothing to pay.
	CheckoutGifted CheckoutProblem = "gift"
	// CheckoutBoughtInApp: a phone store collects for the plan.
	CheckoutBoughtInApp CheckoutProblem = "bought_in_app"
	// CheckoutBoughtByAnother: somebody else in the organization bought the plan
	// in a phone store, and only they can change it there.
	CheckoutBoughtByAnother CheckoutProblem = "bought_by_another_member"
	// CheckoutPaysForAnotherTeam: whoever wants to buy already pays for the plan
	// of another organization in the same phone store. The store would change
	// that plan instead of selling a second one.
	CheckoutPaysForAnotherTeam CheckoutProblem = "pays_for_another_organization"
	// CheckoutOfAnotherTeam: the purchase in the store pays for the plan of
	// another organization.
	CheckoutOfAnotherTeam CheckoutProblem = "another_organization"
	// CheckoutClosed: this checkout was paid, canceled or replaced.
	CheckoutClosed CheckoutProblem = "closed"
)

// CheckoutError is a refusal the customer can understand and act on.
type CheckoutError struct {
	Problem CheckoutProblem
}

func (e *CheckoutError) Error() string {
	return "checkout refused: " + string(e.Problem)
}

// CreateCheckout records a checkout and opens its order.
func (s *Service) CreateCheckout(ctx context.Context, input CreateCheckoutInput) (CheckoutResult, error) {
	if s.db == nil {
		return CheckoutResult{}, fmt.Errorf("billing database is not configured")
	}
	attempt, err := s.recordCheckout(ctx, s.db, input)
	if err != nil {
		return CheckoutResult{}, err
	}
	return s.openCheckout(ctx, &attempt, input.CustomerEmail)
}

// recordCheckout stores the attempt. It asks the payment provider nothing, so
// it can run inside a transaction.
func (s *Service) recordCheckout(ctx context.Context, db bun.IDB, input CreateCheckoutInput) (models.BillingCheckoutAttempt, error) {
	var none models.BillingCheckoutAttempt
	offer, err := offerFor(input.PlanID, input.BillingPeriod)
	if err != nil {
		return none, err
	}
	returnPath, err := normalizeCheckoutReturnPath(input.ReturnPath)
	if err != nil {
		return none, err
	}
	if _, err := s.BrowserCheckoutConfig(); err != nil {
		return none, err
	}
	organizationID := strings.TrimSpace(input.OrganizationID)
	if organizationID == "" {
		return none, fmt.Errorf("organization id is required")
	}
	if strings.TrimSpace(input.CustomerEmail) == "" {
		return none, fmt.Errorf("customer email is required")
	}
	if err := refuseSecondPlan(ctx, db, organizationID); err != nil {
		return none, err
	}
	trialDays, err := s.trialDaysFor(ctx, db, organizationID, input.UserID)
	if err != nil {
		return none, err
	}
	now := s.now().UTC()
	attempt := models.BillingCheckoutAttempt{
		CheckoutAttemptID: "chkat_" + strings.ReplaceAll(uuid.NewString(), "-", ""),
		OrganizationID:    organizationID,
		WorkspaceID:       strings.TrimSpace(input.WorkspaceID),
		UserID:            strings.TrimSpace(input.UserID),
		Provider:          s.provider.name,
		PlanID:            offer.PlanID,
		BillingPeriod:     offer.BillingPeriod,
		TrialDays:         trialDays,
		ConfirmationKey:   strings.TrimSpace(input.ConfirmationKey),
		ReturnPath:        returnPath,
		Status:            checkoutCreated,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	if _, err := db.NewInsert().Model(&attempt).Exec(ctx); err != nil {
		return none, fmt.Errorf("%w: recording checkout attempt: %w", errStorage, err)
	}
	return attempt, nil
}

// checkoutCreated is a checkout nobody paid yet. A paid one takes over the
// status of its subscription.
const checkoutCreated = "created"

// openOrdersClosed is how many of an organization's unpaid orders are taken
// back when its plan starts: the ones somebody may still have in front of them.
const openOrdersClosed = 5

// errOrderPaid says an order cannot be taken back any more.
var errOrderPaid = errors.New("the order was paid")

// openCheckout makes sure the attempt has an order at the payment provider for
// today's price, and describes it for the browser.
func (s *Service) openCheckout(ctx context.Context, attempt *models.BillingCheckoutAttempt, customerEmail string) (CheckoutResult, error) {
	provider, err := s.payments()
	if err != nil {
		return CheckoutResult{}, err
	}
	browser, err := s.BrowserCheckoutConfig()
	if err != nil {
		return CheckoutResult{}, err
	}
	offer := Offer{PlanID: attempt.PlanID, BillingPeriod: attempt.BillingPeriod, Trial: attempt.TrialDays > 0}
	priceID, err := provider.PriceID(ctx, offer)
	if err != nil {
		return CheckoutResult{}, err
	}
	if attempt.ProviderTransactionID == "" || attempt.ProviderPriceID != priceID {
		if err := s.closeOrder(ctx, provider, *attempt); err != nil {
			return CheckoutResult{}, err
		}
		orderID, err := provider.OpenOrder(ctx, Order{
			Offer: offer, CheckoutID: attempt.CheckoutAttemptID, OrganizationID: attempt.OrganizationID,
		})
		if err != nil {
			return CheckoutResult{}, err
		}
		attempt.ProviderPriceID, attempt.ProviderTransactionID, attempt.UpdatedAt = priceID, orderID, s.now().UTC()
		if _, err := s.db.NewUpdate().Model(attempt).
			Column("provider_price_id", "provider_transaction_id", "trial_days", "updated_at").WherePK().Exec(ctx); err != nil {
			return CheckoutResult{}, fmt.Errorf("%w: recording the checkout's order: %w", errStorage, err)
		}
	}
	result := CheckoutResult{
		URL:           s.checkoutURL(attempt.PlanID, attempt.BillingPeriod),
		ID:            attempt.CheckoutAttemptID,
		TransactionID: attempt.ProviderTransactionID,
		PlanID:        attempt.PlanID,
		BillingPeriod: attempt.BillingPeriod,
		TrialDays:     attempt.TrialDays,
		FirstChargeAt: s.now().UTC().AddDate(0, 0, attempt.TrialDays),
		ListPriceUSD:  offer.priceUSD(),
		ReturnURL:     s.returnURL(attempt.CheckoutAttemptID),
		ClientToken:   browser.ClientToken,
		Environment:   browser.Environment,
		CustomerEmail: strings.TrimSpace(customerEmail),
		WorkspaceID:   attempt.WorkspaceID,
	}
	if attempt.TrialDays == 0 {
		result.DueTodayUSD = result.ListPriceUSD
	}
	return result, nil
}

// ResumeCheckout opens a checkout again that was not finished.
func (s *Service) ResumeCheckout(ctx context.Context, attemptID, userID, customerEmail string) (CheckoutResult, error) {
	attempt, err := s.checkoutOf(ctx, attemptID, userID)
	if err != nil {
		return CheckoutResult{}, err
	}
	if attempt.Status != checkoutCreated || attempt.ProviderSubscriptionID != "" {
		return CheckoutResult{}, &CheckoutError{Problem: CheckoutClosed}
	}
	if err := refuseSecondPlan(ctx, s.db, attempt.OrganizationID); err != nil {
		return CheckoutResult{}, err
	}
	// The trial may have been used since, in another tab or organization.
	trialDays, err := s.trialDaysFor(ctx, s.db, attempt.OrganizationID, attempt.UserID)
	if err != nil {
		return CheckoutResult{}, err
	}
	attempt.TrialDays = trialDays
	return s.openCheckout(ctx, &attempt, customerEmail)
}

// closeOrder takes back a checkout's order before another takes its place, so
// only one of them can be paid. When it was paid already, that starts the plan.
func (s *Service) closeOrder(ctx context.Context, provider Provider, attempt models.BillingCheckoutAttempt) error {
	if attempt.ProviderTransactionID == "" {
		return nil
	}
	err := provider.CloseOrder(ctx, attempt.ProviderTransactionID)
	if !errors.Is(err, errOrderPaid) {
		return err
	}
	if err := s.fetchPaidCheckout(ctx, attempt); err != nil {
		return err
	}
	return &CheckoutError{Problem: CheckoutClosed}
}

// closeOpenOrders takes back the orders of an organization that has its plan
// now, such as one opened in another tab. One that cannot be closed and is paid
// all the same is paid back.
func (s *Service) closeOpenOrders(ctx context.Context, organizationID string) {
	var open []models.BillingCheckoutAttempt
	if err := s.db.NewSelect().Model(&open).
		Where("organization_id = ? AND provider = ? AND status = ? AND provider_transaction_id <> ''", organizationID, s.provider.name, checkoutCreated).
		OrderExpr("created_at DESC").Limit(openOrdersClosed).Scan(ctx); err != nil {
		log.Printf("billing: looking for the open orders of organization %s: %v", organizationID, err)
		return
	}
	for _, attempt := range open {
		err := s.provider.CloseOrder(ctx, attempt.ProviderTransactionID)
		if errors.Is(err, errOrderPaid) {
			continue
		}
		if err == nil {
			// Without a price the checkout opens a new order when somebody comes
			// back to it. The old one stays named: it may be paid all the same.
			_, err = s.db.NewUpdate().Model((*models.BillingCheckoutAttempt)(nil)).Set("provider_price_id = ''").
				Where("checkout_attempt_id = ? AND provider_transaction_id = ?", attempt.CheckoutAttemptID, attempt.ProviderTransactionID).Exec(ctx)
		}
		if err != nil {
			log.Printf("billing: closing order %s: %v", attempt.ProviderTransactionID, err)
		}
	}
}

func (s *Service) checkoutOf(ctx context.Context, attemptID, userID string) (models.BillingCheckoutAttempt, error) {
	var attempt models.BillingCheckoutAttempt
	attemptID, userID = strings.TrimSpace(attemptID), strings.TrimSpace(userID)
	if s.db == nil || attemptID == "" || userID == "" {
		return attempt, sql.ErrNoRows
	}
	err := s.db.NewSelect().Model(&attempt).
		Where("checkout_attempt_id = ? AND user_id = ?", attemptID, userID).
		Scan(ctx)
	return attempt, err
}

// refuseSecondPlan keeps an organization from paying twice.
func refuseSecondPlan(ctx context.Context, db bun.IDB, organizationID string) error {
	subscription, err := liveSubscription(ctx, db, organizationID)
	if err != nil || subscription == nil {
		return err
	}
	return secondPlanRefused(*subscription)
}

// secondPlanRefused says why nothing is sold beside a plan.
func secondPlanRefused(subscription models.BillingSubscription) error {
	problem := CheckoutAlreadySubscribed
	switch {
	case subscription.Provider == models.BillingProviderAdmin:
		problem = CheckoutGifted
	case subscription.InPhoneStore():
		problem = CheckoutBoughtInApp
	case strings.EqualFold(subscription.Status, subscriptionPastDue):
		problem = CheckoutPastDue
	}
	return &CheckoutError{Problem: problem}
}

// liveSubscription is the organization's plan while somebody gives it or pays
// for it, a failed payment and a pause in a phone store included. It is nil
// when there is none.
func liveSubscription(ctx context.Context, db bun.IDB, organizationID string) (*models.BillingSubscription, error) {
	var subscription models.BillingSubscription
	err := db.NewSelect().Model(&subscription).
		Where("organization_id = ?", organizationID).
		Where("?", StillCollected("billing_subscription")).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: loading billing subscription: %w", errStorage, err)
	}
	return &subscription, nil
}

type CheckoutReturnResult struct {
	Status, ReturnPath, WorkspaceID, PlanID, BillingPeriod string
	// Consumed says the checkout was answered with success before or now;
	// NewlyConsumed is true for one caller only, the first to hear of it.
	Consumed, NewlyConsumed bool
	// Refused says why a payment did not become a plan, and PaidBack that money
	// was taken and goes back by itself.
	Refused  string
	PaidBack bool
}

// ConfirmCheckout reports whether a checkout's plan has started. It asks the
// payment provider itself while nothing was heard, so the person does not wait
// for a webhook.
func (s *Service) ConfirmCheckout(ctx context.Context, attemptID, userID string) (CheckoutReturnResult, error) {
	attempt, err := s.checkoutOf(ctx, attemptID, userID)
	if err != nil {
		return CheckoutReturnResult{}, err
	}
	if attempt.Status == checkoutCreated && attempt.ProviderTransactionID != "" {
		err := s.fetchPaidCheckout(ctx, attempt)
		if err != nil && !IsProviderError(err) {
			return CheckoutReturnResult{}, err
		}
		if err != nil {
			// The webhook brings the same news; the person keeps waiting.
			log.Printf("billing: asking about checkout %s: %v", attempt.CheckoutAttemptID, err)
		}
	}
	return s.ConsumeCheckoutReturn(ctx, attemptID, userID)
}

func (s *Service) fetchPaidCheckout(ctx context.Context, attempt models.BillingCheckoutAttempt) error {
	provider, err := s.payments()
	if err != nil {
		return err
	}
	subscriptionID, err := provider.OrderSubscription(ctx, attempt.ProviderTransactionID)
	if err != nil || subscriptionID == "" {
		return err
	}
	state, err := provider.Subscription(ctx, subscriptionID)
	if err != nil {
		return err
	}
	if state.CheckoutID == "" {
		state.CheckoutID = attempt.CheckoutAttemptID
	}
	return s.applySubscription(ctx, state)
}

// ConsumeCheckoutReturn answers from what is stored here.
func (s *Service) ConsumeCheckoutReturn(ctx context.Context, attemptID, userID string) (CheckoutReturnResult, error) {
	attempt, err := s.checkoutOf(ctx, attemptID, userID)
	if err != nil {
		return CheckoutReturnResult{}, err
	}
	result := CheckoutReturnResult{
		Status: "pending", Consumed: !attempt.ReturnConsumedAt.IsZero(), WorkspaceID: attempt.WorkspaceID,
		PlanID: attempt.PlanID, BillingPeriod: attempt.BillingPeriod,
	}
	switch strings.ToLower(strings.TrimSpace(attempt.Status)) {
	case subscriptionActive, subscriptionTrialing:
		result.Status = "success"
	case subscriptionCanceled, subscriptionPaused, subscriptionPastDue:
		result.Status = "failed"
		result.Refused, result.PaidBack, err = s.refusedCheckout(ctx, attempt.CheckoutAttemptID)
		return result, err
	default:
		return result, nil
	}
	if result.Consumed {
		return result, nil
	}
	now := s.now().UTC()
	update, err := s.db.NewUpdate().Model((*models.BillingCheckoutAttempt)(nil)).
		Set("return_consumed_at = ?", now).
		Set("updated_at = ?", now).
		Where("checkout_attempt_id = ?", attempt.CheckoutAttemptID).
		Where("return_consumed_at IS NULL").
		Where("LOWER(status) IN ('active', 'trialing')").
		Exec(ctx)
	if err != nil {
		return CheckoutReturnResult{}, fmt.Errorf("consuming checkout return: %w", err)
	}
	result.Consumed = true
	if rows, _ := update.RowsAffected(); rows == 1 {
		result.NewlyConsumed = true
		result.ReturnPath = attempt.ReturnPath
	}
	return result, nil
}

// offerFor reads a plan and billing period somebody asked for.
func offerFor(planID, billingPeriod string) (Offer, error) {
	planID = strings.ToLower(strings.TrimSpace(planID))
	if planID == "" {
		return Offer{}, fmt.Errorf("plan id is required")
	}
	if _, ok := canonicalPlanCatalog[planID]; !ok {
		return Offer{}, fmt.Errorf("unknown billing plan %q", planID)
	}
	return Offer{PlanID: planID, BillingPeriod: normalizeBillingPeriod(billingPeriod)}, nil
}

func normalizeBillingPeriod(value string) string {
	if strings.EqualFold(strings.TrimSpace(value), periodAnnual) || strings.EqualFold(strings.TrimSpace(value), "yearly") {
		return periodAnnual
	}
	return periodMonthly
}

func (s *Service) checkoutURL(planID, period string) string {
	base := strings.TrimRight(strings.TrimSpace(s.paddle.AppURL), "/")
	if base == "" {
		return ""
	}
	values := url.Values{}
	values.Set("plan", planID)
	values.Set("billing_period", period)
	return base + "/checkout?" + values.Encode()
}

func (s *Service) returnURL(attemptID string) string {
	value := strings.TrimSpace(s.paddle.ReturnURL)
	if value == "" {
		base := strings.TrimRight(strings.TrimSpace(s.paddle.AppURL), "/")
		if base == "" {
			return ""
		}
		value = base + "/checkout"
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return ""
	}
	query := parsed.Query()
	query.Set("status", "success")
	query.Set("attempt", attemptID)
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

func normalizeCheckoutReturnPath(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	if len(value) > 2048 || strings.ContainsAny(value, "\r\n") {
		return "", fmt.Errorf("checkout return path must be a same-origin OpenPost route")
	}
	parsed, err := url.ParseRequestURI(value)
	if err != nil || parsed.IsAbs() || parsed.Host != "" || !strings.HasPrefix(parsed.Path, "/") || strings.HasPrefix(parsed.Path, "//") {
		return "", fmt.Errorf("checkout return path must be a same-origin OpenPost route")
	}
	return parsed.String(), nil
}
