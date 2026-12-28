package billing

import (
	"context"
	"strings"
	"time"
)

// A Provider collects the payments for plans. PostCC decides what is sold and
// what a plan allows; a provider holds the payment details, charges, retries
// and pays back. Everything this package asks of one goes through this
// interface, in PostCC's own words, so another provider can stand beside Paddle
// without a change anywhere else. billing_subscriptions.provider names the one
// a plan is paid through.
//
// What a provider sends on its own (webhooks) is its own business: Paddle's is
// in paddle_events.go, and ends in the same applySubscription and recordPayment
// calls.
type Provider interface {
	// PriceID finds the provider's price for an offer, and fails when it does
	// not say what the plan catalogue says.
	PriceID(ctx context.Context, offer Offer) (string, error)
	// OpenOrder prepares a payment that the customer completes in the browser.
	OpenOrder(ctx context.Context, order Order) (string, error)
	// CloseOrder makes sure an order can no longer be paid. It returns
	// errOrderPaid when it was paid already.
	CloseOrder(ctx context.Context, orderID string) error
	// OrderSubscription names the subscription a completed payment started. It
	// is empty while the payment is not complete.
	OrderSubscription(ctx context.Context, orderID string) (string, error)
	Subscription(ctx context.Context, subscriptionID string) (SubscriptionState, error)
	// NextCharge is the next payment of a subscription, tax included.
	NextCharge(ctx context.Context, subscriptionID string) (Charge, error)
	PreviewChange(ctx context.Context, change SubscriptionChange) (ChangePreview, error)
	// Change moves a subscription to another offer now. When what it costs
	// cannot be collected nothing changes.
	Change(ctx context.Context, change SubscriptionChange) (SubscriptionState, error)
	// Cancel ends a subscription: at once, or when what was paid for is over.
	Cancel(ctx context.Context, subscriptionID string, atOnce bool) (SubscriptionState, error)
	// Keep takes a cancellation back that has not happened yet.
	Keep(ctx context.Context, subscriptionID string) (SubscriptionState, error)
	// MoveTrialEnd moves the day a running trial ends and is first charged.
	MoveTrialEnd(ctx context.Context, subscriptionID string, endsAt time.Time) (SubscriptionState, error)
	// Payments are the payments a subscription has collected.
	Payments(ctx context.Context, subscriptionID string) ([]Payment, error)
	// Refund gives back all of a payment.
	Refund(ctx context.Context, paymentID, reason string) error
	// CustomerPage opens the provider's own page for the customer.
	CustomerPage(ctx context.Context, customerID, subscriptionID string, purpose CustomerPortalPurpose) (CustomerPortalResult, error)
	Customer(ctx context.Context, customerID string) (CustomerState, error)
}

// Offer is what a price sells: a plan billed by the month or by the year.
type Offer struct {
	PlanID        string
	BillingPeriod string
	// Trial says the first payment waits until the free trial is over.
	Trial bool
}

// key names an offer the way the provider's price carries it.
func (o Offer) key() string {
	key := o.PlanID + ":" + o.BillingPeriod
	if o.Trial {
		key += ":trial"
	}
	return key
}

// offerFromKey reads an offer back from its key. It knows only what the plan
// catalogue sells.
func offerFromKey(key string) (Offer, bool) {
	parts := strings.Split(strings.TrimSpace(key), ":")
	if len(parts) < 2 || len(parts) > 3 || (len(parts) == 3 && parts[2] != "trial") {
		return Offer{}, false
	}
	offer := Offer{PlanID: parts[0], BillingPeriod: parts[1], Trial: len(parts) == 3}
	if _, known := canonicalPlanCatalog[offer.PlanID]; !known || (offer.BillingPeriod != periodMonthly && offer.BillingPeriod != periodAnnual) {
		return Offer{}, false
	}
	return offer, true
}

// priceUSD is what the plan catalogue asks for an offer.
func (o Offer) priceUSD() int {
	plan := canonicalPlanCatalog[o.PlanID]
	if o.BillingPeriod == periodAnnual {
		return plan.AnnualPriceUSD
	}
	return plan.MonthlyPriceUSD
}

// Order is a payment to prepare.
type Order struct {
	Offer          Offer
	CheckoutID     string
	OrganizationID string
}

// Charge is a payment that is still to come. Amounts are in the currency's
// smallest unit and include tax.
type Charge struct {
	Amount   int64
	Currency string
	At       time.Time
}

// Payment is money a provider has collected. Amount includes tax.
type Payment struct {
	ID     string
	Amount int64
	// Refundable is false while the provider still works on the payment.
	Refundable bool
	// GivenBack says a refund of it is made or on its way.
	GivenBack bool
}

// SubscriptionState is a subscription as its provider has it now.
type SubscriptionState struct {
	ID         string
	CustomerID string
	// CheckoutID is the checkout that started it, when the provider was told.
	CheckoutID string
	// Status is one of the subscriptionStatus names.
	Status    string
	PriceID   string
	ProductID string
	// Offer is what the billed price sells. OfferKnown is false when the price
	// is none of PostCC's.
	Offer             Offer
	OfferKnown        bool
	UpdatedAt         time.Time
	PeriodEnd         time.Time
	EndedAt           time.Time
	CancelAtPeriodEnd bool
	Raw               string
}

// What a subscription's status can be, as billing_subscriptions stores it.
// Only an active or trialing one lets an organization publish.
const (
	subscriptionActive   = "active"
	subscriptionTrialing = "trialing"
	subscriptionPastDue  = "past_due"
	subscriptionPaused   = "paused"
	subscriptionCanceled = "canceled"
)

const (
	periodMonthly = "monthly"
	periodAnnual  = "annual"
)

// SubscriptionChange moves a subscription to another offer. Trialing says
// nothing was paid yet, so nothing is due before the trial ends.
type SubscriptionChange struct {
	SubscriptionID string
	PriceID        string
	Trialing       bool
}

// ChangePreview is what a change costs, as the provider works it out.
type ChangePreview struct {
	// Action is "charge" when Amount is collected now, "credit" when it is
	// kept toward later bills, and "none" when the change costs nothing.
	Action   string
	Amount   int64
	Currency string
	// RecurringAmount is each later bill, tax included where it is added.
	RecurringAmount int64
	NextBilledAt    time.Time
}

// CustomerState is a paying customer as the provider has it.
type CustomerState struct {
	ID    string
	Email string
	Name  string
	Raw   string
}
