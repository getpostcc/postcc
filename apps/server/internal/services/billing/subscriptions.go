package billing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/milestones"
	"github.com/openpost/backend/internal/services/organizationguard"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/schema"
)

// The subscription stored for an organization follows its payment provider.
// Every change, wherever it was heard of, is applied by asking the provider for
// the subscription as it is now and passing that to applySubscription.

// applySubscription stores a subscription's state for the organization whose
// checkout started it, with the limits of the plan it pays for. One that may
// not become the plan is ended and paid back instead: see returns.go.
func (s *Service) applySubscription(ctx context.Context, state SubscriptionState) error {
	if returned, err := s.isReturned(ctx, state.ID); err != nil || returned {
		return err
	}
	attempt, err := s.checkoutForSubscription(ctx, state)
	var refused refusal
	if errors.As(err, &refused) {
		return s.giveBack(ctx, attempt, state, refused)
	}
	if err != nil {
		return err
	}
	if !state.OfferKnown {
		return fmt.Errorf("subscription %s bills the price %q, which is none of the plans'", state.ID, state.PriceID)
	}
	if state.CustomerID != "" {
		if _, err := s.fetchCustomer(ctx, state.CustomerID); err != nil {
			return err
		}
	}
	subscription := s.subscriptionRecord(attempt, state)
	if s.beforeSubscriptionApply != nil {
		s.beforeSubscriptionApply()
	}
	started := false
	err = s.db.RunInTx(ctx, &sql.TxOptions{}, func(txCtx context.Context, tx bun.Tx) error {
		var err error
		started, err = s.storeSubscription(txCtx, tx, subscription, attempt)
		return err
	})
	if errors.As(err, &refused) {
		return s.giveBack(ctx, attempt, state, refused)
	}
	if err != nil {
		return err
	}
	s.noteTrial(ctx, state.Status, attempt.UserID)
	if started {
		s.closeOpenOrders(ctx, attempt.OrganizationID)
	}
	return nil
}

// noteTrial notes the step for the person whose checkout started the trial.
func (s *Service) noteTrial(ctx context.Context, status, userID string) {
	if status == subscriptionTrialing {
		milestones.Reach(ctx, s.db, userID, milestones.StartedTrial)
	}
}

// findCheckout looks a checkout up by its own ID, and by the subscription it
// started when that is unknown. It returns sql.ErrNoRows when there is none.
func (s *Service) findCheckout(ctx context.Context, checkoutID, subscriptionID string) (models.BillingCheckoutAttempt, error) {
	var attempt models.BillingCheckoutAttempt
	err := sql.ErrNoRows
	for _, key := range []struct{ column, value string }{
		{"checkout_attempt_id", checkoutID}, {"provider_subscription_id", subscriptionID},
	} {
		if key.value == "" {
			continue
		}
		err = s.db.NewSelect().Model(&attempt).
			Where("provider = ? AND ? = ?", s.provider.name, bun.Ident(key.column), key.value).
			OrderExpr("created_at DESC").Limit(1).Scan(ctx)
		if !errors.Is(err, sql.ErrNoRows) {
			return attempt, err
		}
	}
	return attempt, err
}

// checkoutForSubscription finds the checkout that started a subscription. It
// returns a refusal when that checkout was given up, or has another
// subscription already. The checkout of an organization that is gone is only
// known by its cancellation.
func (s *Service) checkoutForSubscription(ctx context.Context, state SubscriptionState) (models.BillingCheckoutAttempt, error) {
	var cancellation models.BillingCheckoutCancellation
	err := s.db.NewSelect().Model(&cancellation).
		Where("checkout_attempt_id = ? AND provider = ?", state.CheckoutID, s.provider.name).Scan(ctx)
	if err == nil {
		return models.BillingCheckoutAttempt{
			CheckoutAttemptID: cancellation.CheckoutAttemptID, OrganizationID: cancellation.OrganizationID,
		}, refusedCanceled
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return models.BillingCheckoutAttempt{}, fmt.Errorf("loading the checkout's cancellation: %w", err)
	}
	attempt, err := s.findCheckout(ctx, state.CheckoutID, state.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return attempt, fmt.Errorf("subscription %s names no checkout of this server", state.ID)
	}
	if err != nil {
		return attempt, fmt.Errorf("loading the checkout of subscription %s: %w", state.ID, err)
	}
	return attempt, anotherOf(attempt, state.ID)
}

// anotherOf refuses a second subscription of a checkout: two of its orders were
// paid. The checkout, and its plan, stay with the first.
func anotherOf(attempt models.BillingCheckoutAttempt, subscriptionID string) error {
	if attempt.ProviderSubscriptionID != "" && attempt.ProviderSubscriptionID != subscriptionID {
		return refusedSecondPayment
	}
	return nil
}

func (s *Service) subscriptionRecord(attempt models.BillingCheckoutAttempt, state SubscriptionState) *models.BillingSubscription {
	now := s.now().UTC()
	subscription := &models.BillingSubscription{
		OrganizationID:         attempt.OrganizationID,
		WorkspaceID:            attempt.WorkspaceID,
		Provider:               s.provider.name,
		ProviderCustomerID:     state.CustomerID,
		ProviderSubscriptionID: state.ID,
		ProviderProductID:      state.ProductID,
		ProviderPriceID:        state.PriceID,
		Status:                 state.Status,
		PlanID:                 state.Offer.PlanID,
		BillingPeriod:          state.Offer.BillingPeriod,
		EntitlementSnapshot:    entitlementSnapshot(s.provider.name, state.Status, state.Offer.PlanID),
		CurrentPeriodEnd:       state.PeriodEnd,
		CancelAtPeriodEnd:      state.CancelAtPeriodEnd,
		ProviderUpdatedAt:      state.UpdatedAt,
		EndedAt:                state.EndedAt,
		RawPayload:             state.Raw,
		CreatedAt:              now,
		UpdatedAt:              now,
	}
	if state.Status == subscriptionPastDue {
		subscription.PastDueSince = state.UpdatedAt
	}
	return subscription
}

// entitlementSnapshot is what is stored as a subscription's entitlement: the
// limits of its plan as the catalogue has them now.
func entitlementSnapshot(provider, status, planID string) string {
	snapshot, _ := json.Marshal(struct {
		Provider string                          `json:"provider"`
		PlanID   string                          `json:"plan_id"`
		Status   string                          `json:"status"`
		Limits   map[entitlements.LimitKey]int64 `json:"limits"`
	}{provider, planID, status, canonicalPlanCatalog[planID].Limits})
	return string(snapshot)
}

// lockCheckout takes the organization's lock and reads the checkout again under
// it: the checkout may have been canceled, or bound to its subscription, since.
// It reports whether this is the first news of the checkout's subscription.
func lockCheckout(ctx context.Context, tx bun.Tx, attempt *models.BillingCheckoutAttempt) (bool, error) {
	if err := organizationguard.LockOrganization(ctx, tx, attempt.OrganizationID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, fmt.Errorf("subscription references a deleted Organization")
		}
		return false, fmt.Errorf("locking Organization for its subscription: %w", err)
	}
	if err := tx.NewSelect().Model(attempt).WherePK().Scan(ctx); err != nil {
		return false, fmt.Errorf("reading the checkout again: %w", err)
	}
	canceled, err := tx.NewSelect().Model((*models.BillingCheckoutCancellation)(nil)).
		Where("checkout_attempt_id = ?", attempt.CheckoutAttemptID).Exists(ctx)
	if err != nil {
		return false, fmt.Errorf("reading the checkout's cancellation again: %w", err)
	}
	firstNews := attempt.ProviderSubscriptionID == ""
	if canceled || (firstNews && attempt.Status == subscriptionCanceled) {
		return firstNews, refusedCanceled
	}
	return firstNews, nil
}

// storeSubscription writes a subscription's state as the organization's plan.
// It reports whether the plan starts with it, and returns a refusal when it may
// not become the plan.
func (s *Service) storeSubscription(ctx context.Context, tx bun.Tx, subscription *models.BillingSubscription, attempt models.BillingCheckoutAttempt) (bool, error) {
	firstNews, err := lockCheckout(ctx, tx, &attempt)
	if err != nil {
		return false, err
	}
	if err := anotherOf(attempt, subscription.ProviderSubscriptionID); err != nil {
		return false, err
	}
	if current, err := ownsPlan(ctx, tx, subscription, firstNews); err != nil || !current {
		return false, err
	}
	if firstNews && subscription.Status == subscriptionTrialing {
		if err := s.claimTrial(ctx, tx, attempt); err != nil {
			return false, err
		}
	}
	applied, err := upsertSubscription(ctx, tx, subscription)
	if err != nil || !applied {
		return false, err
	}
	if subscription.Status == subscriptionTrialing {
		if err := s.rememberTrial(ctx, tx, attempt.OrganizationID, attempt.UserID, subscription.UpdatedAt); err != nil {
			return false, err
		}
	}
	if _, err := tx.NewUpdate().Model((*models.BillingCheckoutAttempt)(nil)).
		Set("status = ?", subscription.Status).
		Set("provider_subscription_id = ?", subscription.ProviderSubscriptionID).
		Set("updated_at = ?", subscription.UpdatedAt).
		Where("checkout_attempt_id = ?", attempt.CheckoutAttemptID).
		Exec(ctx); err != nil {
		return false, fmt.Errorf("updating the checkout: %w", err)
	}
	return firstNews, nil
}

// ownsPlan reports whether news about a subscription is news about the
// organization's plan. It is not when the plan is another subscription: news of
// an earlier one changes nothing any more, and a new one beside a plan that is
// already paid for would charge the customer twice, so it is refused. The
// organization lock fences this comparison and the write.
func ownsPlan(ctx context.Context, tx bun.Tx, incoming *models.BillingSubscription, firstNews bool) (bool, error) {
	var current models.BillingSubscription
	err := tx.NewSelect().Model(&current).Where("organization_id = ?", incoming.OrganizationID).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	switch {
	case current.ProviderSubscriptionID == incoming.ProviderSubscriptionID:
		return true, nil
	case !firstNews:
		// This subscription was the plan once and was replaced since.
		return false, nil
	case paidFor(current):
		return false, refusedSecondPlan
	}
	return incoming.Status == subscriptionActive || incoming.Status == subscriptionTrialing, nil
}

// collectedStatuses are the states in which every payment provider goes on
// collecting. In a phone store a paused subscription charges again by itself.
var collectedStatuses = []string{subscriptionActive, subscriptionTrialing, subscriptionPastDue}

// StillCollected selects the billing subscriptions, under the name they have in
// a query, that somebody gives or still pays for. It is paidFor for a query.
func StillCollected(table string) schema.QueryWithArgs {
	return bun.SafeQuery("(LOWER(?0.status) IN (?1) OR (LOWER(?0.status) = ?2 AND ?0.provider IN (?3)))",
		bun.Ident(table), bun.List(collectedStatuses), subscriptionPaused, bun.List(models.PhoneStores))
}

// paidFor reports whether a payment provider still collects for a
// subscription. A gift is not paid for.
func paidFor(subscription models.BillingSubscription) bool {
	if subscription.Provider == models.BillingProviderAdmin {
		return false
	}
	status := strings.ToLower(subscription.Status)
	return slices.Contains(collectedStatuses, status) || (status == subscriptionPaused && subscription.InPhoneStore())
}

func (s *Service) fetchCustomer(ctx context.Context, customerID string) (CustomerState, error) {
	provider, err := s.payments()
	if err != nil {
		return CustomerState{}, err
	}
	customer, err := provider.Customer(ctx, customerID)
	if err != nil {
		return CustomerState{}, err
	}
	return customer, s.storeCustomer(ctx, customer)
}

func (s *Service) storeCustomer(ctx context.Context, customer CustomerState) error {
	now := s.now().UTC()
	_, err := s.db.NewInsert().Model(&models.BillingCustomer{
		Provider: s.provider.name, ProviderCustomerID: customer.ID,
		Email: customer.Email, Name: customer.Name, RawPayload: customer.Raw,
		CreatedAt: now, UpdatedAt: now,
	}).
		On("CONFLICT (provider, provider_customer_id) DO UPDATE").
		Set("email = EXCLUDED.email").
		Set("name = EXCLUDED.name").
		Set("raw_payload = EXCLUDED.raw_payload").
		Set("updated_at = EXCLUDED.updated_at").
		Exec(ctx)
	if err != nil {
		return fmt.Errorf("recording the customer: %w", err)
	}
	return nil
}

func upsertSubscription(ctx context.Context, tx bun.Tx, subscription *models.BillingSubscription) (bool, error) {
	const targetPrefix = "billing_subscription."
	// PostgreSQL can choose either unique index when concurrent first
	// snapshots conflict on both organization_id and subscription ID. The
	// organization conflict is the one this upsert reconciles, so serialize
	// that organization's snapshots before PostgreSQL enters speculative
	// insertion.
	if _, err := tx.ExecContext(
		ctx,
		"SELECT pg_advisory_xact_lock(hashtextextended('openpost:billing-subscription:' || ?, 0))",
		subscription.OrganizationID,
	); err != nil {
		return false, fmt.Errorf("locking billing subscription reconciliation: %w", err)
	}
	pastDueExpression := fmt.Sprintf(`past_due_since = CASE
		WHEN EXCLUDED.status = 'past_due' THEN
			CASE
				WHEN LOWER(%[1]sstatus) = 'past_due'
					AND %[1]spast_due_since IS NOT NULL
				THEN %[1]spast_due_since
				ELSE EXCLUDED.past_due_since
			END
		ELSE NULL
	END`, targetPrefix)
	// The times of two subscriptions say nothing about each other: which of them
	// is the plan was decided by ownsPlan.
	versionPredicate := fmt.Sprintf("%[1]sprovider_updated_at IS NULL OR %[1]sprovider_updated_at < EXCLUDED.provider_updated_at OR %[1]sprovider_subscription_id <> EXCLUDED.provider_subscription_id", targetPrefix)

	result, err := tx.NewInsert().Model(subscription).
		On("CONFLICT (organization_id) DO UPDATE").
		Set("workspace_id = EXCLUDED.workspace_id").
		Set("provider = EXCLUDED.provider").
		Set("provider_customer_id = EXCLUDED.provider_customer_id").
		Set("provider_subscription_id = EXCLUDED.provider_subscription_id").
		Set("provider_product_id = EXCLUDED.provider_product_id").
		Set("provider_price_id = EXCLUDED.provider_price_id").
		Set("status = EXCLUDED.status").
		Set("plan_id = EXCLUDED.plan_id").
		Set("billing_period = EXCLUDED.billing_period").
		Set("entitlement_snapshot = EXCLUDED.entitlement_snapshot").
		Set("current_period_end = EXCLUDED.current_period_end").
		Set("cancel_at_period_end = EXCLUDED.cancel_at_period_end").
		Set("ended_at = EXCLUDED.ended_at").
		Set("sandbox = EXCLUDED.sandbox").
		Set("provider_updated_at = EXCLUDED.provider_updated_at").
		Set(pastDueExpression).
		Set("raw_payload = EXCLUDED.raw_payload").
		Set("updated_at = EXCLUDED.updated_at").
		Where(versionPredicate).
		Exec(ctx)
	if err != nil {
		return false, fmt.Errorf("upserting billing subscription: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("checking billing subscription reconciliation result: %w", err)
	}
	if rows > 0 {
		return true, nil
	}
	return false, reconcileSkippedSnapshot(ctx, tx, subscription)
}

// reconcileSkippedSnapshot looks at a state that is not newer than the stored
// one. An older one is dropped. One as old has to say the same, except for the
// plan's limits, which are PostCC's and follow the plan catalogue.
func reconcileSkippedSnapshot(ctx context.Context, tx bun.Tx, incoming *models.BillingSubscription) error {
	var current models.BillingSubscription
	if err := tx.NewSelect().Model(&current).
		Where("organization_id = ?", incoming.OrganizationID).Scan(ctx); err != nil {
		return fmt.Errorf("loading the stored subscription after a skipped update: %w", err)
	}
	if !current.ProviderUpdatedAt.Equal(incoming.ProviderUpdatedAt) {
		return nil
	}
	if !sameSubscriptionSnapshot(current, *incoming) {
		return fmt.Errorf("conflicting subscription snapshots share updated_at %s", incoming.ProviderUpdatedAt.Format(time.RFC3339Nano))
	}
	if current.EntitlementSnapshot == incoming.EntitlementSnapshot {
		return nil
	}
	_, err := tx.NewUpdate().Model(incoming).Column("entitlement_snapshot", "updated_at").WherePK().Exec(ctx)
	return err
}

func sameSubscriptionSnapshot(current, incoming models.BillingSubscription) bool {
	return current.OrganizationID == incoming.OrganizationID &&
		current.WorkspaceID == incoming.WorkspaceID &&
		current.Provider == incoming.Provider &&
		current.ProviderCustomerID == incoming.ProviderCustomerID &&
		current.ProviderSubscriptionID == incoming.ProviderSubscriptionID &&
		current.ProviderProductID == incoming.ProviderProductID &&
		current.ProviderPriceID == incoming.ProviderPriceID &&
		current.Status == incoming.Status &&
		current.PlanID == incoming.PlanID &&
		current.BillingPeriod == incoming.BillingPeriod &&
		current.CurrentPeriodEnd.Equal(incoming.CurrentPeriodEnd) &&
		current.CancelAtPeriodEnd == incoming.CancelAtPeriodEnd
}
