package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	paddle "github.com/PaddleHQ/paddle-go-sdk/v5"
)

// Paddle as a Provider. How prices are found, how a trial is changed and how a
// scheduled cancellation is taken back follow another version of OpenPost,
// named in NOTICE.md.

const (
	// paddlePriceField marks a Paddle price as one of PostCC's, in its custom
	// data. scripts/postcc/paddle-catalog.mjs creates the prices.
	paddlePriceField        = "postcc_price"
	paddleCheckoutField     = "checkout_id"
	paddleOrganizationField = "organization_id"
	// paddlePricesFor is how long the list of prices is believed. Paddle's
	// prices change when the catalogue script runs, which is rare.
	paddlePricesFor = time.Hour
)

// PaddleAPI is the part of Paddle's API this package uses.
type PaddleAPI interface {
	GetSubscription(context.Context, *paddle.GetSubscriptionRequest) (*paddle.Subscription, error)
	CancelSubscription(context.Context, *paddle.CancelSubscriptionRequest) (*paddle.Subscription, error)
	CreateTransaction(context.Context, *paddle.CreateTransactionRequest) (*paddle.Transaction, error)
	GetTransaction(context.Context, *paddle.GetTransactionRequest) (*paddle.Transaction, error)
	UpdateTransaction(context.Context, *paddle.UpdateTransactionRequest) (*paddle.Transaction, error)
	GetCustomer(context.Context, *paddle.GetCustomerRequest) (*paddle.Customer, error)
	CreateCustomerPortalSession(context.Context, *paddle.CreateCustomerPortalSessionRequest) (*paddle.CustomerPortalSession, error)
	PreviewSubscriptionUpdate(context.Context, *paddle.PreviewSubscriptionUpdateRequest) (*paddle.SubscriptionPreview, error)
	UpdateSubscription(context.Context, *paddle.UpdateSubscriptionRequest) (*paddle.Subscription, error)
	CreateAdjustment(context.Context, *paddle.CreateAdjustmentRequest) (*paddle.Adjustment, error)
	// ActivePrices lists every price that can be sold now.
	ActivePrices(context.Context) ([]*paddle.Price, error)
	// SubscriptionTransactions lists the transactions of a subscription with
	// their adjustments.
	SubscriptionTransactions(ctx context.Context, subscriptionID string) ([]*paddle.Transaction, error)
}

type paddleClient struct{ *paddle.SDK }

func (c paddleClient) ActivePrices(ctx context.Context) ([]*paddle.Price, error) {
	pages, err := c.ListPrices(ctx, &paddle.ListPricesRequest{
		Status: []string{string(paddle.StatusActive)}, PerPage: paddle.PtrTo(200),
	})
	if err != nil {
		return nil, err
	}
	var prices []*paddle.Price
	err = pages.IterErr(ctx, func(price *paddle.Price) error {
		prices = append(prices, price)
		return nil
	})
	return prices, err
}

// SubscriptionTransactions asks for all of them: Paddle takes several states as
// one list with commas, and the SDK sends each as a parameter of its own.
func (c paddleClient) SubscriptionTransactions(ctx context.Context, subscriptionID string) ([]*paddle.Transaction, error) {
	pages, err := c.ListTransactions(ctx, &paddle.ListTransactionsRequest{
		SubscriptionID: []string{subscriptionID}, IncludeAdjustments: true,
	})
	if err != nil {
		return nil, err
	}
	var transactions []*paddle.Transaction
	err = pages.IterErr(ctx, func(transaction *paddle.Transaction) error {
		transactions = append(transactions, transaction)
		return nil
	})
	return transactions, err
}

func newPaddleAPI(cfg PaddleConfig) (PaddleAPI, error) {
	connect := paddle.New
	switch strings.ToLower(strings.TrimSpace(cfg.Environment)) {
	case "production":
	case "sandbox":
		connect = paddle.NewSandbox
	default:
		return nil, configurationError("OPENPOST_PADDLE_ENVIRONMENT must be explicitly set to sandbox or production")
	}
	opts := []paddle.Option{}
	if baseURL := strings.TrimRight(strings.TrimSpace(cfg.APIBaseURL), "/"); baseURL != "" {
		opts = append(opts, paddle.WithBaseURL(baseURL))
	}
	sdk, err := connect(strings.TrimSpace(cfg.APIKey), opts...)
	if err != nil {
		return nil, err
	}
	return paddleClient{sdk}, nil
}

type paddleProvider struct {
	api PaddleAPI
	now func() time.Time

	prices struct {
		sync.Mutex
		byKey  map[string]*paddle.Price
		loaded time.Time
	}
}

// PriceID finds the price by the key in its custom data, so no price ID has to
// be copied into the server's settings, and compares it with the plan
// catalogue: a customer is never charged another amount than the one shown.
func (p *paddleProvider) PriceID(ctx context.Context, offer Offer) (string, error) {
	prices, err := p.activePrices(ctx)
	if err != nil {
		return "", err
	}
	price := prices[offer.key()]
	if price == nil {
		return "", configurationError("Paddle has no active price %q: run scripts/postcc/paddle-catalog.mjs", offer.key())
	}
	if problem := paddlePriceProblem(price, offer); problem != "" {
		return "", configurationError("the Paddle price %q (%s) %s, unlike the plan catalogue: run scripts/postcc/paddle-catalog.mjs", offer.key(), price.ID, problem)
	}
	return price.ID, nil
}

func (p *paddleProvider) activePrices(ctx context.Context) (map[string]*paddle.Price, error) {
	p.prices.Lock()
	defer p.prices.Unlock()
	if p.prices.byKey != nil && p.now().Sub(p.prices.loaded) < paddlePricesFor {
		return p.prices.byKey, nil
	}
	listed, err := p.api.ActivePrices(ctx)
	if err != nil {
		return nil, paddleFailure("listing prices", err)
	}
	byKey := map[string]*paddle.Price{}
	for _, price := range listed {
		key := customDataString(price.CustomData, paddlePriceField)
		if key == "" {
			continue
		}
		if twin := byKey[key]; twin != nil {
			return nil, configurationError("Paddle has two active prices %q: %s and %s", key, twin.ID, price.ID)
		}
		byKey[key] = price
	}
	p.prices.byKey, p.prices.loaded = byKey, p.now()
	return byKey, nil
}

// paddlePriceProblem says how a price differs from the plan catalogue.
func paddlePriceProblem(price *paddle.Price, offer Offer) string {
	if want := strconv.Itoa(offer.priceUSD() * 100); price.UnitPrice.CurrencyCode != paddle.CurrencyCodeUSD || price.UnitPrice.Amount != want {
		return fmt.Sprintf("costs %s %s", price.UnitPrice.Amount, price.UnitPrice.CurrencyCode)
	}
	interval := paddle.IntervalMonth
	if offer.BillingPeriod == periodAnnual {
		interval = paddle.IntervalYear
	}
	if price.BillingCycle == nil || price.BillingCycle.Interval != interval || price.BillingCycle.Frequency != 1 {
		return "is billed in another period"
	}
	trial := price.TrialPeriod
	if !offer.Trial {
		if trial != nil {
			return "starts with a trial"
		}
		return ""
	}
	if trial == nil || trial.Interval != paddle.IntervalDay || trial.Frequency != PlanCatalogTrialDays {
		return "starts with another trial"
	}
	if cardRequired := bool(PlanCatalogCardRequired); trial.RequiresPaymentMethod != cardRequired {
		return "asks for the payment method at another time"
	}
	return ""
}

func (p *paddleProvider) OpenOrder(ctx context.Context, order Order) (string, error) {
	priceID, err := p.PriceID(ctx, order.Offer)
	if err != nil {
		return "", err
	}
	transaction, err := p.api.CreateTransaction(ctx, &paddle.CreateTransactionRequest{
		Items: []paddle.CreateTransactionItems{*paddle.NewCreateTransactionItemsTransactionItemFromCatalog(
			&paddle.TransactionItemFromCatalog{PriceID: priceID, Quantity: 1},
		)},
		CustomData: paddle.CustomData{
			paddleCheckoutField:     order.CheckoutID,
			paddleOrganizationField: order.OrganizationID,
		},
	})
	if err != nil {
		return "", paddleFailure("creating a transaction", err)
	}
	if transaction == nil || strings.TrimSpace(transaction.ID) == "" {
		return "", paddleFailure("creating a transaction", errors.New("the answer names no transaction"))
	}
	return transaction.ID, nil
}

// CloseOrder cancels a transaction. Paddle does that until it is paid.
func (p *paddleProvider) CloseOrder(ctx context.Context, orderID string) error {
	_, err := p.api.UpdateTransaction(ctx, &paddle.UpdateTransactionRequest{
		TransactionID: orderID, Status: paddle.NewPatchField(paddle.TransactionStatusCanceled),
	})
	if err == nil {
		return nil
	}
	transaction, readErr := p.api.GetTransaction(ctx, &paddle.GetTransactionRequest{TransactionID: orderID})
	switch {
	case readErr != nil:
	case transaction.Status == paddle.TransactionStatusCanceled:
		return nil
	case transaction.Status == paddle.TransactionStatusPaid || transaction.Status == paddle.TransactionStatusCompleted:
		return errOrderPaid
	}
	return paddleFailure("canceling a transaction", err)
}

func (p *paddleProvider) OrderSubscription(ctx context.Context, orderID string) (string, error) {
	transaction, err := p.api.GetTransaction(ctx, &paddle.GetTransactionRequest{TransactionID: orderID})
	if err != nil {
		return "", paddleFailure("reading a transaction", err)
	}
	return pointerString(transaction.SubscriptionID), nil
}

func (p *paddleProvider) Subscription(ctx context.Context, subscriptionID string) (SubscriptionState, error) {
	subscription, err := p.api.GetSubscription(ctx, &paddle.GetSubscriptionRequest{SubscriptionID: subscriptionID})
	if err != nil {
		return SubscriptionState{}, paddleFailure("reading a subscription", err)
	}
	return paddleSubscriptionState(subscription)
}

func (p *paddleProvider) NextCharge(ctx context.Context, subscriptionID string) (Charge, error) {
	subscription, err := p.api.GetSubscription(ctx, &paddle.GetSubscriptionRequest{
		SubscriptionID: subscriptionID, IncludeNextTransaction: true,
	})
	if err != nil {
		return Charge{}, paddleFailure("reading the next payment", err)
	}
	if subscription == nil || subscription.NextTransaction == nil || subscription.NextBilledAt == nil {
		return Charge{}, nil
	}
	totals := subscription.NextTransaction.Details.Totals
	amount, err := paddleAmount("next payment", totals.GrandTotal)
	if err != nil {
		return Charge{}, err
	}
	return Charge{Amount: amount, Currency: string(totals.CurrencyCode), At: parsePaddleTime(*subscription.NextBilledAt)}, nil
}

// paddleProration charges or credits the rest of the period at once. During a
// trial nothing was paid and nothing is due before it ends, and Paddle takes no
// other mode then.
func paddleProration(trialing bool) *paddle.PatchField[paddle.ProrationBillingMode] {
	if trialing {
		return paddle.NewPatchField(paddle.ProrationBillingModeDoNotBill)
	}
	return paddle.NewPatchField(paddle.ProrationBillingModeProratedImmediately)
}

func (p *paddleProvider) PreviewChange(ctx context.Context, change SubscriptionChange) (ChangePreview, error) {
	item := paddle.NewPreviewSubscriptionUpdateItemsSubscriptionUpdateItemFromCatalog(
		&paddle.SubscriptionUpdateItemFromCatalog{PriceID: change.PriceID, Quantity: 1})
	preview, err := p.api.PreviewSubscriptionUpdate(ctx, &paddle.PreviewSubscriptionUpdateRequest{
		SubscriptionID:       change.SubscriptionID,
		Items:                paddle.NewPatchField([]paddle.PreviewSubscriptionUpdateItems{*item}),
		ProrationBillingMode: paddleProration(change.Trialing),
	})
	if err != nil {
		return ChangePreview{}, paddleChangeError("previewing a change", err)
	}
	if preview == nil {
		return ChangePreview{}, paddleFailure("previewing a change", errors.New("the answer is empty"))
	}
	recurring, err := paddleAmount("recurring total", preview.RecurringTransactionDetails.Totals.Total)
	if err != nil {
		return ChangePreview{}, err
	}
	result := ChangePreview{Action: "none", Currency: string(preview.CurrencyCode), RecurringAmount: recurring}
	if preview.NextBilledAt != nil {
		result.NextBilledAt = parsePaddleTime(*preview.NextBilledAt)
	}
	if summary := preview.UpdateSummary; summary != nil {
		amount, err := paddleAmount("update result", summary.Result.Amount)
		if err != nil {
			return ChangePreview{}, err
		}
		if amount != 0 {
			result.Amount = amount
			result.Action = string(summary.Result.Action)
		}
		if code := string(summary.Result.CurrencyCode); code != "" {
			result.Currency = code
		}
	}
	if result.Action != "none" && result.Action != "charge" && result.Action != "credit" {
		return ChangePreview{}, paddleFailure("previewing a change", fmt.Errorf("unknown result %q", result.Action))
	}
	return result, nil
}

func (p *paddleProvider) Change(ctx context.Context, change SubscriptionChange) (SubscriptionState, error) {
	item := paddle.NewUpdateSubscriptionItemsSubscriptionUpdateItemFromCatalog(
		&paddle.SubscriptionUpdateItemFromCatalog{PriceID: change.PriceID, Quantity: 1})
	updated, err := p.api.UpdateSubscription(ctx, &paddle.UpdateSubscriptionRequest{
		SubscriptionID:       change.SubscriptionID,
		Items:                paddle.NewPatchField([]paddle.UpdateSubscriptionItems{*item}),
		ProrationBillingMode: paddleProration(change.Trialing),
		OnPaymentFailure:     paddle.NewPatchField(paddle.SubscriptionOnPaymentFailurePreventChange),
	})
	if err != nil {
		return SubscriptionState{}, paddleChangeError("changing a subscription", err)
	}
	return paddleSubscriptionState(updated)
}

func (p *paddleProvider) Cancel(ctx context.Context, subscriptionID string, atOnce bool) (SubscriptionState, error) {
	from := paddle.EffectiveFromNextBillingPeriod
	if atOnce {
		from = paddle.EffectiveFromImmediately
	}
	canceled, err := p.api.CancelSubscription(ctx, &paddle.CancelSubscriptionRequest{
		SubscriptionID: subscriptionID, EffectiveFrom: &from,
	})
	if err != nil {
		return SubscriptionState{}, paddleChangeError("canceling a subscription", err)
	}
	return paddleSubscriptionState(canceled)
}

func (p *paddleProvider) Keep(ctx context.Context, subscriptionID string) (SubscriptionState, error) {
	kept, err := p.api.UpdateSubscription(ctx, &paddle.UpdateSubscriptionRequest{
		SubscriptionID:  subscriptionID,
		ScheduledChange: paddle.NewNullPatchField[*paddle.SubscriptionScheduledChange](),
	})
	if err != nil {
		return SubscriptionState{}, paddleChangeError("keeping a subscription", err)
	}
	return paddleSubscriptionState(kept)
}

func (p *paddleProvider) MoveTrialEnd(ctx context.Context, subscriptionID string, endsAt time.Time) (SubscriptionState, error) {
	moved, err := p.api.UpdateSubscription(ctx, &paddle.UpdateSubscriptionRequest{
		SubscriptionID:       subscriptionID,
		NextBilledAt:         paddle.NewPatchField(endsAt.UTC().Format(time.RFC3339)),
		ProrationBillingMode: paddle.NewPatchField(paddle.ProrationBillingModeDoNotBill),
	})
	if err != nil {
		return SubscriptionState{}, paddleChangeError("moving the end of a trial", err)
	}
	return paddleSubscriptionState(moved)
}

// Payments reads the paid transactions of a subscription. Paddle refunds one
// only once it is completed, which takes it a moment after the payment.
func (p *paddleProvider) Payments(ctx context.Context, subscriptionID string) ([]Payment, error) {
	transactions, err := p.api.SubscriptionTransactions(ctx, subscriptionID)
	if err != nil {
		return nil, paddleFailure("listing the payments of a subscription", err)
	}
	payments := make([]Payment, 0, len(transactions))
	for _, transaction := range transactions {
		if transaction.Status != paddle.TransactionStatusPaid && transaction.Status != paddle.TransactionStatusCompleted {
			continue
		}
		amount, err := paddleAmount("grand_total", transaction.Details.Totals.GrandTotal)
		if err != nil {
			return nil, err
		}
		payment := Payment{ID: transaction.ID, Amount: amount, Refundable: transaction.Status == paddle.TransactionStatusCompleted}
		for _, adjustment := range transaction.Adjustments {
			payment.GivenBack = payment.GivenBack || (adjustment.Type == paddle.AdjustmentTypeFull &&
				(adjustment.Action == paddle.AdjustmentActionRefund || adjustment.Action == paddle.AdjustmentActionChargeback) &&
				(adjustment.Status == paddle.AdjustmentStatusPendingApproval || adjustment.Status == paddle.AdjustmentStatusApproved))
		}
		payments = append(payments, payment)
	}
	return payments, nil
}

func (p *paddleProvider) Refund(ctx context.Context, paymentID, reason string) error {
	full := paddle.AdjustmentTypeFull
	_, err := p.api.CreateAdjustment(ctx, &paddle.CreateAdjustmentRequest{
		Action: paddle.AdjustmentActionRefund, Type: &full, TransactionID: paymentID, Reason: reason,
	})
	if err != nil {
		return paddleFailure("refunding a payment", err)
	}
	return nil
}

func (p *paddleProvider) CustomerPage(ctx context.Context, customerID, subscriptionID string, purpose CustomerPortalPurpose) (CustomerPortalResult, error) {
	session, err := p.api.CreateCustomerPortalSession(ctx, &paddle.CreateCustomerPortalSessionRequest{
		CustomerID: customerID, SubscriptionIDs: []string{subscriptionID},
	})
	if err != nil {
		return CustomerPortalResult{}, paddleFailure("opening the customer page", err)
	}
	if session == nil || strings.TrimSpace(session.ID) == "" {
		return CustomerPortalResult{}, paddleFailure("opening the customer page", errors.New("the answer names no session"))
	}
	if strings.TrimSpace(session.CustomerID) != customerID {
		return CustomerPortalResult{}, paddleFailure("opening the customer page", errors.New("the answer is for another customer"))
	}
	address, generic, err := paddlePageURL(session, subscriptionID, purpose)
	if err != nil {
		return CustomerPortalResult{}, err
	}
	return CustomerPortalResult{ID: session.ID, URL: address, Purpose: purpose, UsedGenericFallback: generic}, nil
}

// paddlePageURL picks the page for the purpose, or Paddle's overview when it
// offers none of its own.
func paddlePageURL(session *paddle.CustomerPortalSession, subscriptionID string, purpose CustomerPortalPurpose) (string, bool, error) {
	overview := strings.TrimSpace(session.URLs.General.Overview)
	wanted := ""
	for _, links := range session.URLs.Subscriptions {
		if strings.TrimSpace(links.ID) != subscriptionID {
			continue
		}
		switch purpose {
		case CustomerPortalPurposeUpdatePaymentMethod:
			wanted = strings.TrimSpace(links.UpdateSubscriptionPaymentMethod)
		case CustomerPortalPurposeCancelSubscription:
			wanted = strings.TrimSpace(links.CancelSubscription)
		}
		break
	}
	switch {
	case wanted != "":
		return wanted, false, nil
	case overview != "":
		return overview, purpose != CustomerPortalPurposeManage, nil
	}
	return "", false, paddleFailure("opening the customer page", errors.New("the answer names no page"))
}

func (p *paddleProvider) Customer(ctx context.Context, customerID string) (CustomerState, error) {
	customer, err := p.api.GetCustomer(ctx, &paddle.GetCustomerRequest{CustomerID: customerID})
	if err != nil {
		return CustomerState{}, paddleFailure("reading a customer", err)
	}
	return paddleCustomerState(customer)
}

func paddleCustomerState(customer *paddle.Customer) (CustomerState, error) {
	if customer == nil || strings.TrimSpace(customer.ID) == "" {
		return CustomerState{}, paddleFailure("reading a customer", errors.New("the answer names no customer"))
	}
	raw, _ := json.Marshal(customer)
	return CustomerState{
		ID: customer.ID, Email: strings.TrimSpace(customer.Email), Name: customerName(customer.Name), Raw: string(raw),
	}, nil
}

// paddleSubscriptionState reads a Paddle subscription. The plan and the period
// are those of the price it bills: what a customer can use follows what they
// pay for, whatever a checkout asked for.
func paddleSubscriptionState(subscription *paddle.Subscription) (SubscriptionState, error) {
	if subscription == nil || strings.TrimSpace(subscription.ID) == "" {
		return SubscriptionState{}, fmt.Errorf("paddle subscription payload missing id")
	}
	updatedAt, err := parseRequiredPaddleTime("paddle subscription updated_at", subscription.UpdatedAt)
	if err != nil {
		return SubscriptionState{}, err
	}
	price := paddlePlanPrice(subscription.Items)
	offer, known := offerFromKey(customDataString(price.CustomData, paddlePriceField))
	raw, _ := json.Marshal(subscription)
	state := SubscriptionState{
		ID: subscription.ID, CustomerID: strings.TrimSpace(subscription.CustomerID),
		CheckoutID: customDataString(subscription.CustomData, paddleCheckoutField),
		Status:     strings.ToLower(string(subscription.Status)),
		PriceID:    price.ID, ProductID: price.ProductID, Offer: offer, OfferKnown: known,
		UpdatedAt: updatedAt, Raw: string(raw),
	}
	if period := subscription.CurrentBillingPeriod; period != nil {
		state.PeriodEnd = parsePaddleTime(period.EndsAt)
	}
	switch state.Status {
	case subscriptionCanceled:
		state.EndedAt = parsePaddleTime(pointerString(subscription.CanceledAt))
	case subscriptionPaused:
		state.EndedAt = parsePaddleTime(pointerString(subscription.PausedAt))
	default:
		change := subscription.ScheduledChange
		state.CancelAtPeriodEnd = change != nil && change.Action == paddle.ScheduledChangeActionCancel
		return state, nil
	}
	if state.EndedAt.IsZero() {
		state.EndedAt = updatedAt
	}
	return state, nil
}

// paddlePlanPrice is the price that pays for the plan: the recurring one that
// carries a key of PostCC's, or the first recurring one when none does, so an
// unknown price is still reported as what the subscription bills.
func paddlePlanPrice(items []paddle.SubscriptionItem) paddle.Price {
	var first paddle.Price
	for _, item := range items {
		if !item.Recurring {
			continue
		}
		if _, known := offerFromKey(customDataString(item.Price.CustomData, paddlePriceField)); known {
			return item.Price
		}
		if first.ID == "" {
			first = item.Price
		}
	}
	return first
}

// paddleFailure is a failure of Paddle's that the customer cannot correct.
func paddleFailure(doing string, err error) error {
	return fmt.Errorf("%w: Paddle, %s: %w", errProvider, doing, err)
}

// paddleChangeError tells a refusal the customer can act on from a failure.
func paddleChangeError(doing string, err error) error {
	switch {
	case errors.Is(err, paddle.ErrSubscriptionPaymentDeclined):
		return planChangeRefused(PlanChangePaymentDeclined)
	case errors.Is(err, paddle.ErrSubscriptionUpdateWhenPastDue):
		return planChangeRefused(PlanChangePastDue)
	case errors.Is(err, paddle.ErrSubscriptionNextBilledAtTooSoon),
		errors.Is(err, paddle.ErrSubscriptionLockedPendingChanges),
		errors.Is(err, paddle.ErrSubscriptionLockedRenewal),
		errors.Is(err, paddle.ErrSubscriptionLockedProcessing):
		return planChangeRefused(PlanChangeRenewalDue)
	case errors.Is(err, paddle.ErrSubscriptionScheduledChangeInvalidUpdate):
		return planChangeRefused(PlanChangeCancellationScheduled)
	case errors.Is(err, paddle.ErrSubscriptionUpdateWhenCanceled), errors.Is(err, paddle.ErrSubscriptionIsCanceledActionInvalid):
		return planChangeRefused(PlanChangeNoSubscription)
	}
	return paddleFailure(doing, err)
}

func customDataString(data paddle.CustomData, key string) string {
	text, _ := data[key].(string)
	return strings.TrimSpace(text)
}

func pointerString(value *string) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(*value)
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

func parsePaddleTime(value string) time.Time {
	parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(value))
	if err != nil {
		return time.Time{}
	}
	return parsed.UTC()
}

func parseRequiredPaddleTime(field, value string) (time.Time, error) {
	parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(value))
	if err != nil {
		return time.Time{}, fmt.Errorf("%s must be a valid RFC3339 timestamp", field)
	}
	return parsed.UTC(), nil
}
