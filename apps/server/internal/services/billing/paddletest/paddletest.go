// Package paddletest is a stand-in for Paddle in tests. It keeps its state in
// memory and is not safe for concurrent changes.
package paddletest

import (
	"context"
	"fmt"
	"time"

	paddle "github.com/PaddleHQ/paddle-go-sdk/v5"
)

// Paddle behaves like Paddle as far as the billing package can tell: it has the
// prices of the plan catalogue, turns a paid transaction into a subscription
// and changes that subscription when asked.
type Paddle struct {
	Now           func() time.Time
	Prices        []*paddle.Price
	Transactions  map[string]*paddle.Transaction
	Subscriptions map[string]*paddle.Subscription
	Preview       *paddle.SubscriptionPreview
	// ChangeErr answers every change to a subscription, PaymentsErr every
	// question about what one has paid and RefundErr every refund.
	ChangeErr, PaymentsErr, RefundErr error

	Previewed *paddle.PreviewSubscriptionUpdateRequest
	Updated   *paddle.UpdateSubscriptionRequest
	Canceled  []*paddle.CancelSubscriptionRequest
	Refunded  []*paddle.CreateAdjustmentRequest
	Portal    *paddle.CreateCustomerPortalSessionRequest
	Listed    int
}

// Plan is a plan of the catalogue: its ID and what it costs in US dollars.
type Plan struct {
	ID              string
	Monthly, Annual int
}

// New returns a Paddle that has the prices of these plans, each by the month
// and by the year, with the trial and without.
func New(now func() time.Time, plans ...Plan) *Paddle {
	fake := &Paddle{Now: now, Transactions: map[string]*paddle.Transaction{}, Subscriptions: map[string]*paddle.Subscription{}}
	for _, plan := range plans {
		for _, trial := range []bool{false, true} {
			fake.Prices = append(fake.Prices,
				newPrice(plan.ID, "monthly", plan.Monthly, paddle.IntervalMonth, trial),
				newPrice(plan.ID, "annual", plan.Annual, paddle.IntervalYear, trial))
		}
	}
	return fake
}

func newPrice(planID, period string, usd int, interval paddle.Interval, trial bool) *paddle.Price {
	key := planID + ":" + period
	price := &paddle.Price{
		ProductID: "pro_" + planID, Status: paddle.StatusActive,
		UnitPrice:    paddle.Money{Amount: fmt.Sprint(usd * 100), CurrencyCode: paddle.CurrencyCodeUSD},
		BillingCycle: &paddle.Duration{Interval: interval, Frequency: 1},
	}
	if trial {
		key += ":trial"
		price.TrialPeriod = &paddle.TrialPeriod{Interval: paddle.IntervalDay, Frequency: 14, RequiresPaymentMethod: true}
	}
	price.ID, price.CustomData = "pri_"+key, paddle.CustomData{"postcc_price": key}
	return price
}

// Price returns a price by its ID: "pri_founder:monthly:trial".
func (f *Paddle) Price(id string) *paddle.Price {
	for _, price := range f.Prices {
		if price.ID == id {
			return price
		}
	}
	return nil
}

func (f *Paddle) ActivePrices(context.Context) ([]*paddle.Price, error) {
	f.Listed++
	return f.Prices, nil
}

func (f *Paddle) CreateTransaction(_ context.Context, input *paddle.CreateTransactionRequest) (*paddle.Transaction, error) {
	price := f.Price(input.Items[0].PriceID)
	transaction := &paddle.Transaction{
		ID: fmt.Sprintf("txn_%d", len(f.Transactions)+1), Status: paddle.TransactionStatusDraft,
		CustomData: input.CustomData, CurrencyCode: paddle.CurrencyCodeUSD,
		Items: []paddle.TransactionItem{{Price: *price, Quantity: 1}},
	}
	f.Transactions[transaction.ID] = transaction
	return transaction, nil
}

func (f *Paddle) GetTransaction(_ context.Context, input *paddle.GetTransactionRequest) (*paddle.Transaction, error) {
	if transaction := f.Transactions[input.TransactionID]; transaction != nil {
		return transaction, nil
	}
	return nil, fmt.Errorf("no transaction %s", input.TransactionID)
}

// UpdateTransaction cancels a transaction nobody has paid.
func (f *Paddle) UpdateTransaction(ctx context.Context, input *paddle.UpdateTransactionRequest) (*paddle.Transaction, error) {
	transaction, err := f.GetTransaction(ctx, &paddle.GetTransactionRequest{TransactionID: input.TransactionID})
	if err != nil {
		return nil, err
	}
	if transaction.Status != paddle.TransactionStatusDraft && transaction.Status != paddle.TransactionStatusReady {
		return nil, paddle.ErrTransactionInvalidStatusChange
	}
	transaction.Status = *input.Status.Value()
	return transaction, nil
}

// SubscriptionTransactions lists what a subscription billed, with what went back.
func (f *Paddle) SubscriptionTransactions(_ context.Context, subscriptionID string) ([]*paddle.Transaction, error) {
	if f.PaymentsErr != nil {
		return nil, f.PaymentsErr
	}
	var billed []*paddle.Transaction
	for _, transaction := range f.Transactions {
		if transaction.SubscriptionID == nil || *transaction.SubscriptionID != subscriptionID {
			continue
		}
		listed := *transaction
		for _, refund := range f.Refunded {
			if refund.TransactionID == transaction.ID {
				listed.Adjustments = append(listed.Adjustments, paddle.Adjustment{
					Action: refund.Action, Type: *refund.Type, Status: paddle.AdjustmentStatusPendingApproval,
				})
			}
		}
		billed = append(billed, &listed)
	}
	return billed, nil
}

// PayAnyway pays a transaction whose payment was on its way when it was
// canceled.
func (f *Paddle) PayAnyway(transactionID string) *paddle.Subscription {
	f.Transactions[transactionID].Status = paddle.TransactionStatusReady
	return f.Pay(transactionID)
}

// Pay is the customer completing the checkout of a transaction.
func (f *Paddle) Pay(transactionID string) *paddle.Subscription {
	transaction := f.Transactions[transactionID]
	if transaction.Status == paddle.TransactionStatusCanceled {
		panic("transaction " + transactionID + " is canceled and cannot be paid")
	}
	price := transaction.Items[0].Price
	now := f.Now()
	stamp := now.Format(time.RFC3339Nano)
	customer, billed := "ctm_1", stamp
	fee := "145"
	subscription := &paddle.Subscription{
		ID: "sub_" + transactionID, CustomerID: customer, Status: paddle.SubscriptionStatusActive,
		CustomData: transaction.CustomData, UpdatedAt: stamp,
		Items: []paddle.SubscriptionItem{{Recurring: true, Quantity: 1, Price: price}},
	}
	ends := now.AddDate(0, 1, 0)
	total := price.UnitPrice.Amount
	if price.TrialPeriod != nil {
		subscription.Status, ends, total, fee = paddle.SubscriptionStatusTrialing, now.AddDate(0, 0, 14), "0", "0"
	}
	next := ends.Format(time.RFC3339Nano)
	subscription.NextBilledAt = &next
	subscription.CurrentBillingPeriod = &paddle.TimePeriod{StartsAt: stamp, EndsAt: next}
	transaction.Status = paddle.TransactionStatusCompleted
	transaction.CustomerID, transaction.SubscriptionID, transaction.BilledAt = &customer, &subscription.ID, &billed
	transaction.Details.Totals = paddle.TransactionTotals{Total: total, GrandTotal: total, GrandTotalTax: "0", Fee: &fee}
	f.Subscriptions[subscription.ID] = subscription
	return subscription
}

func (f *Paddle) GetSubscription(_ context.Context, input *paddle.GetSubscriptionRequest) (*paddle.Subscription, error) {
	if subscription := f.Subscriptions[input.SubscriptionID]; subscription != nil {
		return subscription, nil
	}
	return nil, fmt.Errorf("no subscription %s", input.SubscriptionID)
}

// Touch makes a change to a subscription visible the way Paddle does.
func (f *Paddle) Touch(subscription *paddle.Subscription) *paddle.Subscription {
	last, _ := time.Parse(time.RFC3339, subscription.UpdatedAt)
	at := f.Now()
	if !at.After(last) {
		at = last.Add(time.Millisecond)
	}
	changed := *subscription
	changed.UpdatedAt = at.Format(time.RFC3339Nano)
	f.Subscriptions[changed.ID] = &changed
	return &changed
}

func (f *Paddle) CancelSubscription(_ context.Context, input *paddle.CancelSubscriptionRequest) (*paddle.Subscription, error) {
	f.Canceled = append(f.Canceled, input)
	if f.ChangeErr != nil {
		return nil, f.ChangeErr
	}
	subscription := *f.Subscriptions[input.SubscriptionID]
	if input.EffectiveFrom != nil && *input.EffectiveFrom == paddle.EffectiveFromImmediately {
		at := f.Now().Format(time.RFC3339Nano)
		subscription.Status, subscription.CanceledAt = paddle.SubscriptionStatusCanceled, &at
		subscription.CurrentBillingPeriod, subscription.NextBilledAt, subscription.ScheduledChange = nil, nil, nil
	} else {
		subscription.ScheduledChange = &paddle.SubscriptionScheduledChange{
			Action: paddle.ScheduledChangeActionCancel, EffectiveAt: subscription.CurrentBillingPeriod.EndsAt,
		}
	}
	return f.Touch(&subscription), nil
}

func (f *Paddle) UpdateSubscription(_ context.Context, input *paddle.UpdateSubscriptionRequest) (*paddle.Subscription, error) {
	f.Updated = input
	if f.ChangeErr != nil {
		return nil, f.ChangeErr
	}
	subscription := *f.Subscriptions[input.SubscriptionID]
	switch {
	case input.Items != nil:
		price := f.Price((*input.Items.Value())[0].PriceID)
		subscription.Items = []paddle.SubscriptionItem{{Recurring: true, Quantity: 1, Price: *price}}
	case input.NextBilledAt != nil:
		subscription.NextBilledAt = input.NextBilledAt.Value()
		subscription.CurrentBillingPeriod = &paddle.TimePeriod{EndsAt: *input.NextBilledAt.Value()}
	case input.ScheduledChange != nil:
		subscription.ScheduledChange = nil
	}
	return f.Touch(&subscription), nil
}

func (f *Paddle) PreviewSubscriptionUpdate(_ context.Context, input *paddle.PreviewSubscriptionUpdateRequest) (*paddle.SubscriptionPreview, error) {
	f.Previewed = input
	return f.Preview, f.ChangeErr
}

func (f *Paddle) GetCustomer(_ context.Context, input *paddle.GetCustomerRequest) (*paddle.Customer, error) {
	return &paddle.Customer{ID: input.CustomerID, Email: "owner@example.com"}, nil
}

func (f *Paddle) CreateCustomerPortalSession(_ context.Context, input *paddle.CreateCustomerPortalSessionRequest) (*paddle.CustomerPortalSession, error) {
	f.Portal = input
	session := &paddle.CustomerPortalSession{ID: "cpls_1", CustomerID: input.CustomerID}
	session.URLs.General.Overview = "https://pay.example/overview"
	session.URLs.Subscriptions = []paddle.CustomerPortalSessionSubscriptionURLs{{
		ID: input.SubscriptionIDs[0], UpdateSubscriptionPaymentMethod: "https://pay.example/card",
		CancelSubscription: "https://pay.example/cancel",
	}}
	return session, nil
}

func (f *Paddle) CreateAdjustment(_ context.Context, input *paddle.CreateAdjustmentRequest) (*paddle.Adjustment, error) {
	if f.RefundErr != nil {
		return nil, f.RefundErr
	}
	f.Refunded = append(f.Refunded, input)
	return &paddle.Adjustment{ID: "adj_1", Action: input.Action, TransactionID: input.TransactionID, Status: paddle.AdjustmentStatusPendingApproval}, nil
}
