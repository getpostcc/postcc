package models

import (
	"slices"
	"time"

	"github.com/uptrace/bun"
)

type UsageCounter struct {
	bun.BaseModel `bun:"table:usage_counters"`

	WorkspaceID string    `bun:",pk" json:"workspace_id"`
	Metric      string    `bun:",pk" json:"metric"`
	PeriodStart time.Time `bun:",pk" json:"period_start"`
	Value       int64     `bun:",notnull,default:0" json:"value"`
	CreatedAt   time.Time `bun:",nullzero,notnull,default:current_timestamp" json:"created_at"`
	UpdatedAt   time.Time `bun:",nullzero,notnull,default:current_timestamp" json:"updated_at"`
}

// ProviderUsageEvent is an immutable estimate of a confirmed successful hosted
// provider request. OperationKey makes one confirmed request idempotent without
// retaining post text, provider responses, or credentials.
type ProviderUsageEvent struct {
	bun.BaseModel `bun:"table:provider_usage_events"`

	ID               string    `bun:",pk" json:"id"`
	WorkspaceID      string    `bun:",notnull" json:"workspace_id"`
	Provider         string    `bun:",notnull" json:"provider"`
	Operation        string    `bun:",notnull" json:"operation"`
	OperationKey     string    `bun:",notnull,unique" json:"operation_key"`
	Units            int64     `bun:",notnull" json:"units"`
	UnitCostMicrousd int64     `bun:",notnull" json:"unit_cost_microusd"`
	CostMicrousd     int64     `bun:",notnull" json:"cost_microusd"`
	OccurredAt       time.Time `bun:",notnull" json:"occurred_at"`
	CreatedAt        time.Time `bun:",nullzero,notnull,default:current_timestamp" json:"created_at"`
}

// ProviderUsageReservation holds the bounded cost exposure for an in-flight or
// ambiguous provider request. It is mutable operational state, not billable
// usage, and is removed after a confirmed success or definite failure.
type ProviderUsageReservation struct {
	bun.BaseModel `bun:"table:provider_usage_reservations"`

	OperationKey     string    `bun:",pk" json:"operation_key"`
	WorkspaceID      string    `bun:",notnull" json:"workspace_id"`
	Provider         string    `bun:",notnull" json:"provider"`
	Operation        string    `bun:",notnull" json:"operation"`
	State            string    `bun:",notnull" json:"state"`
	Units            int64     `bun:",notnull" json:"units"`
	UnitCostMicrousd int64     `bun:",notnull" json:"unit_cost_microusd"`
	CostMicrousd     int64     `bun:",notnull" json:"cost_microusd"`
	OccurredAt       time.Time `bun:",notnull" json:"occurred_at"`
	CreatedAt        time.Time `bun:",nullzero,notnull,default:current_timestamp" json:"created_at"`
	UpdatedAt        time.Time `bun:",nullzero,notnull,default:current_timestamp" json:"updated_at"`
}

// ProviderUsagePeriodCounter is a monthly projection of immutable confirmed
// usage events plus active reservations. It can be rebuilt from both sources.
type ProviderUsagePeriodCounter struct {
	bun.BaseModel `bun:"table:provider_usage_period_counters"`

	WorkspaceID        string    `bun:",pk" json:"workspace_id"`
	PeriodStart        time.Time `bun:",pk" json:"period_start"`
	Provider           string    `bun:",pk" json:"provider"`
	Operation          string    `bun:",pk" json:"operation"`
	EventCount         int64     `bun:",notnull,default:0" json:"event_count"`
	Units              int64     `bun:",notnull,default:0" json:"units"`
	CostMicrousd       int64     `bun:",notnull,default:0" json:"cost_microusd"`
	ReservedEventCount int64     `bun:",notnull,default:0" json:"reserved_event_count"`
	ReservedUnits      int64     `bun:",notnull,default:0" json:"reserved_units"`
	ReservedMicrousd   int64     `bun:"reserved_cost_microusd,notnull,default:0" json:"reserved_cost_microusd"`
	CreatedAt          time.Time `bun:",nullzero,notnull,default:current_timestamp" json:"created_at"`
	UpdatedAt          time.Time `bun:",nullzero,notnull,default:current_timestamp" json:"updated_at"`
}

const (
	// BillingProviderPaddle identifies subscriptions managed by Paddle checkout.
	BillingProviderPaddle = "paddle"
	// BillingProviderAdmin identifies plans we give to an organization: nobody
	// is charged and nobody is asked to pay.
	BillingProviderAdmin = "admin"
	// BillingProviderAppStore and BillingProviderGooglePlay are for plans the
	// phone apps sell through their stores.
	BillingProviderAppStore   = "app_store"
	BillingProviderGooglePlay = "google_play"
)

// PhoneStores are the providers that are phone stores. Their customers pay,
// cancel and change the plan there, and nowhere else.
var PhoneStores = []string{BillingProviderAppStore, BillingProviderGooglePlay}

// SoldInPhoneStore reports whether a provider is a phone store.
func SoldInPhoneStore(provider string) bool { return slices.Contains(PhoneStores, provider) }

// InPhoneStore reports whether the plan was bought in a phone store.
func (s BillingSubscription) InPhoneStore() bool { return SoldInPhoneStore(s.Provider) }

// BillingSubscription is an organization's plan. What it allows follows from
// Status and EntitlementSnapshot alone; Provider only says who collects the
// payment, and so where it is changed or cancelled.
type BillingSubscription struct {
	bun.BaseModel `bun:"table:billing_subscriptions"`

	OrganizationID         string `bun:",pk" json:"organization_id"`
	WorkspaceID            string `bun:",nullzero" json:"workspace_id,omitempty"`
	Provider               string `bun:",notnull,default:'paddle'" json:"provider"`
	ProviderCustomerID     string `bun:",notnull" json:"provider_customer_id"`
	ProviderSubscriptionID string `bun:",notnull,unique" json:"provider_subscription_id"`
	ProviderProductID      string `json:"provider_product_id"`
	ProviderPriceID        string `json:"provider_price_id"`
	Status                 string `bun:",notnull" json:"status"`
	PlanID                 string `bun:",notnull,default:''" json:"plan_id"`
	// BillingPeriod is "monthly" or "annual", and empty for a plan nobody is
	// billed for.
	BillingPeriod       string    `bun:",notnull,default:''" json:"billing_period"`
	EntitlementSnapshot string    `bun:",notnull,default:'{}'" json:"entitlement_snapshot"`
	CurrentPeriodEnd    time.Time `bun:",nullzero" json:"current_period_end"`
	CancelAtPeriodEnd   bool      `bun:",notnull,default:false" json:"cancel_at_period_end"`
	ProviderUpdatedAt   time.Time `bun:",nullzero" json:"provider_updated_at"`
	PastDueSince        time.Time `bun:",nullzero" json:"past_due_since"`
	// EndedAt is when the plan stopped for good.
	EndedAt time.Time `bun:"ended_at,nullzero" json:"ended_at"`
	// Sandbox marks a test purchase in a phone store: the plan runs, but nobody
	// paid for it.
	Sandbox    bool      `bun:"sandbox,notnull,default:false" json:"sandbox"`
	RawPayload string    `bun:",notnull,default:'{}'" json:"raw_payload"`
	CreatedAt  time.Time `bun:",nullzero,notnull,default:current_timestamp" json:"created_at"`
	UpdatedAt  time.Time `bun:",nullzero,notnull,default:current_timestamp" json:"updated_at"`
}

// StorePurchase is a plan somebody buys inside a phone app. It is recorded
// before the store takes the payment, and the store carries its ID, so every
// payment names the organization it is for.
type StorePurchase struct {
	bun.BaseModel `bun:"table:store_purchases"`

	ID             string `bun:"id,pk"`
	OrganizationID string `bun:"organization_id,notnull"`
	UserID         string `bun:"user_id,notnull"`
	// Store is BillingProviderAppStore or BillingProviderGooglePlay.
	Store     string `bun:"store,notnull"`
	ProductID string `bun:"product_id,notnull"`
	// SubscriptionID is what the store calls the subscription. It is empty
	// until the purchase was made.
	SubscriptionID string `bun:"subscription_id,notnull"`
	// StoreCustomer is what the store calls who paid. Only Apple says so.
	StoreCustomer string    `bun:"store_customer,notnull"`
	CreatedAt     time.Time `bun:"created_at,notnull"`
}

// BillingPayment is money that came in for a plan, or went back. Amounts are in
// the currency's smallest unit, without tax and after credit; a refund is
// negative.
type BillingPayment struct {
	bun.BaseModel `bun:"table:billing_payments"`

	// ID is the provider's: the payment's own, or the refund's.
	ID                     string `bun:"id,pk"`
	Provider               string `bun:"provider,notnull"`
	Kind                   string `bun:"kind,notnull"`
	OrganizationID         string `bun:"organization_id,notnull"`
	ProviderSubscriptionID string `bun:"provider_subscription_id,notnull"`
	// ProviderPaymentID is the payment a refund gives back.
	ProviderPaymentID string    `bun:"provider_payment_id,notnull"`
	PlanID            string    `bun:"plan_id,notnull"`
	BillingPeriod     string    `bun:"billing_period,notnull"`
	Currency          string    `bun:"currency,notnull"`
	AmountMinor       int64     `bun:"amount_minor,notnull"`
	TaxMinor          int64     `bun:"tax_minor,notnull"`
	FeeMinor          int64     `bun:"fee_minor,notnull"`
	PaidAt            time.Time `bun:"paid_at,notnull"`
}

const (
	BillingPaymentReceived = "payment"
	BillingPaymentRefunded = "refund"
)

// TrialExtension is a longer trial the back office asked for. The server
// carries it out at the payment provider.
type TrialExtension struct {
	bun.BaseModel `bun:"table:trial_extensions"`

	ID                     string    `bun:"id,pk"`
	OrganizationID         string    `bun:"organization_id,notnull"`
	ProviderSubscriptionID string    `bun:"provider_subscription_id,notnull"`
	TrialEndsAt            time.Time `bun:"trial_ends_at,notnull"`
	RequestedAt            time.Time `bun:"requested_at,notnull"`
	AppliedAt              time.Time `bun:"applied_at,nullzero"`
	Refusal                string    `bun:"refusal,notnull"`
}

// DisabledAccountPlan is a plan the server stopped from renewing because every
// owner of its organization is disabled.
type DisabledAccountPlan struct {
	bun.BaseModel `bun:"table:disabled_account_plans"`

	OrganizationID         string    `bun:"organization_id,pk"`
	ProviderSubscriptionID string    `bun:"provider_subscription_id,notnull"`
	CreatedAt              time.Time `bun:"created_at,notnull"`
	// AskedAt is when the payment provider was first asked to stop it. While it
	// is not set, whatever ended the plan was not the server.
	AskedAt time.Time `bun:"asked_at,nullzero"`
	// StoppedAt is when the payment provider agreed.
	StoppedAt time.Time `bun:"stopped_at,nullzero"`
	// Attempts, LastError and RetryAt are about what the provider still has to do.
	Attempts  int       `bun:"attempts,notnull"`
	LastError string    `bun:"last_error,notnull"`
	RetryAt   time.Time `bun:"retry_at,nullzero"`
}

type BillingWebhookEvent struct {
	bun.BaseModel `bun:"table:billing_webhook_events"`

	EventID                   string    `bun:",pk" json:"event_id"`
	Provider                  string    `bun:",notnull,default:'paddle'" json:"provider"`
	EventType                 string    `bun:",notnull" json:"event_type"`
	OccurredAt                time.Time `bun:",nullzero" json:"occurred_at"`
	ProcessedAt               time.Time `bun:",nullzero,notnull,default:current_timestamp" json:"processed_at"`
	DiscordNotificationSentAt time.Time `bun:"discord_notification_sent_at,nullzero" json:"-"`
}

type BillingCheckoutAttempt struct {
	bun.BaseModel `bun:"table:billing_checkout_attempts"`

	CheckoutAttemptID string `bun:",pk" json:"checkout_attempt_id"`
	OrganizationID    string `bun:",notnull" json:"organization_id"`
	// PostCC: a checkout started for the organization names no Workspace. The
	// column references workspaces, so an empty value has to be stored as NULL.
	WorkspaceID            string `bun:"workspace_id,nullzero" json:"workspace_id,omitempty"`
	UserID                 string `json:"user_id,omitempty"`
	Provider               string `bun:",notnull,default:'paddle'" json:"provider"`
	ProviderPriceID        string `bun:",notnull" json:"provider_price_id"`
	ProviderSubscriptionID string `json:"provider_subscription_id,omitempty"`
	// ProviderTransactionID is the Paddle transaction the checkout pays.
	ProviderTransactionID string `bun:"provider_transaction_id,notnull,default:''" json:"provider_transaction_id,omitempty"`
	PlanID                string `bun:",notnull" json:"plan_id"`
	BillingPeriod         string `bun:",notnull" json:"billing_period"`
	// TrialDays is the trial the checkout starts with; zero charges at once.
	TrialDays        int       `bun:"trial_days,notnull,default:0" json:"trial_days"`
	ConfirmationKey  string    `bun:"confirmation_key,notnull,default:''" json:"-"`
	ReturnPath       string    `bun:"return_path,notnull,default:''" json:"-"`
	Status           string    `bun:",notnull,default:'created'" json:"status"`
	ReturnConsumedAt time.Time `bun:"return_consumed_at,nullzero" json:"-"`
	CreatedAt        time.Time `bun:",nullzero,notnull,default:current_timestamp" json:"created_at"`
	UpdatedAt        time.Time `bun:",nullzero,notnull,default:current_timestamp" json:"updated_at"`
}

// BillingCheckoutCancellation is the content-free provider reconciliation
// boundary retained when a checkout is canceled. It deliberately has no
// Organization foreign key so a late Paddle completion can still be canceled
// after the Organization has been removed.
type BillingCheckoutCancellation struct {
	bun.BaseModel `bun:"table:billing_checkout_cancellations"`

	CheckoutAttemptID      string    `bun:",pk" json:"checkout_attempt_id"`
	OrganizationID         string    `bun:",notnull" json:"organization_id"`
	Provider               string    `bun:",notnull,default:'paddle'" json:"provider"`
	ProviderSubscriptionID string    `bun:",notnull,default:''" json:"provider_subscription_id,omitempty"`
	CanceledAt             time.Time `bun:",notnull" json:"canceled_at"`
	ResolvedAt             time.Time `bun:",nullzero" json:"resolved_at,omitempty"`
}

type BillingCustomer struct {
	bun.BaseModel `bun:"table:billing_customers"`

	Provider           string    `bun:",pk,notnull" json:"provider"`
	ProviderCustomerID string    `bun:",pk,notnull" json:"provider_customer_id"`
	Email              string    `bun:",notnull,default:''" json:"email"`
	Name               string    `bun:",notnull,default:''" json:"name"`
	RawPayload         string    `bun:",notnull,default:'{}'" json:"raw_payload"`
	CreatedAt          time.Time `bun:",nullzero,notnull,default:current_timestamp" json:"created_at"`
	UpdatedAt          time.Time `bun:",nullzero,notnull,default:current_timestamp" json:"updated_at"`
}

type MCPToolCall struct {
	bun.BaseModel `bun:"table:mcp_tool_calls"`

	ID                string    `bun:",pk" json:"id"`
	UserID            string    `bun:",notnull" json:"user_id"`
	WorkspaceID       string    `bun:",nullzero" json:"workspace_id"`
	ClientID          string    `bun:",nullzero" json:"client_id"`
	ClientName        string    `json:"client_name"`
	ClientScope       string    `json:"client_scope"`
	ClientTokenPrefix string    `json:"client_token_prefix"`
	ToolName          string    `bun:",notnull" json:"tool_name"`
	Status            string    `bun:",notnull" json:"status"`
	ErrorMessage      string    `json:"error_message"`
	DurationMs        int64     `bun:",notnull,default:0" json:"duration_ms"`
	CreatedAt         time.Time `bun:",nullzero,notnull,default:current_timestamp" json:"created_at"`
}

// BillingReturn is a subscription that was paid for and did not become a plan.
// It is ended and everything it charged goes back; SettledAt is set once both
// have happened.
type BillingReturn struct {
	bun.BaseModel `bun:"table:billing_returns"`

	ProviderSubscriptionID string `bun:"provider_subscription_id,pk"`
	Provider               string `bun:"provider,notnull"`
	OrganizationID         string `bun:"organization_id,notnull"`
	CheckoutAttemptID      string `bun:"checkout_attempt_id,notnull"`
	Reason                 string `bun:"reason,notnull"`
	// Charged says money was taken: a trial takes none.
	Charged         bool      `bun:"charged,notnull"`
	CreatedAt       time.Time `bun:"created_at,notnull"`
	Attempts        int       `bun:"attempts,notnull"`
	NextAttemptAt   time.Time `bun:"next_attempt_at,notnull"`
	LastError       string    `bun:"last_error,notnull"`
	OperatorsToldAt time.Time `bun:"operators_told_at,nullzero"`
	SettledAt       time.Time `bun:"settled_at,nullzero"`
}

// PlanTrial remembers that an organization, and the mailbox of a person who
// paid for it, had a trial. MailboxKey is a keyed one-way hash.
type PlanTrial struct {
	bun.BaseModel `bun:"table:plan_trials"`

	OrganizationID string    `bun:"organization_id,pk"`
	MailboxKey     string    `bun:"mailbox_key,pk"`
	StartedAt      time.Time `bun:"started_at,notnull"`
}

// PlanNotice records a notice about a plan that was sent for a period.
type PlanNotice struct {
	bun.BaseModel `bun:"table:plan_notices"`

	OrganizationID string    `bun:"organization_id,pk"`
	Kind           string    `bun:"kind,pk"`
	Period         string    `bun:"period,pk"`
	CreatedAt      time.Time `bun:"created_at,notnull"`
}

// PlanGiftDue is an organization that was here before sending needed a plan
// and is given one before the hosted service first asks for one.
type PlanGiftDue struct {
	bun.BaseModel `bun:"table:plan_gifts_due"`

	OrganizationID string `bun:"organization_id,pk"`
}
