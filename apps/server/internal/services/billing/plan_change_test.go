package billing

import (
	"encoding/json"
	"testing"
	"time"

	paddle "github.com/PaddleHQ/paddle-go-sdk/v5"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// subscribedForPlanChange is an organization that bought Starter by the month.
func subscribedForPlanChange(t *testing.T) (*Service, *fakePaddleAPI, *bun.DB, time.Time) {
	t.Helper()
	db := newBillingTestDB(t)
	now := time.Now().UTC().Truncate(time.Second)
	_, err := db.NewInsert().Model(&models.BillingCheckoutAttempt{
		CheckoutAttemptID: "chkat_recovery", OrganizationID: "org-1", WorkspaceID: "ws-1", UserID: "user-1",
		Provider: ProviderPaddle, ProviderPriceID: "pri_founder_month", PlanID: "founder", BillingPeriod: "monthly",
		Status: "created", CreatedAt: now, UpdatedAt: now,
	}).Exec(t.Context())
	require.NoError(t, err)
	service := NewService(db, "", PaddleConfig{Plans: testCatalog()})
	api := &fakePaddleAPI{customer: &paddle.Customer{ID: "ctm_1", Email: "owner@example.com"}}
	service.api = api
	require.NoError(t, service.reconcileSubscription(t.Context(), recoverySubscription(now), nil))
	return service, api, db, now
}

func storedSubscription(t *testing.T, db *bun.DB) models.BillingSubscription {
	t.Helper()
	var stored models.BillingSubscription
	require.NoError(t, db.NewSelect().Model(&stored).Where("organization_id = ?", "org-1").Scan(t.Context()))
	return stored
}

func subscriptionOn(priceID string, updatedAt time.Time) *paddle.Subscription {
	subscription := recoverySubscription(updatedAt)
	subscription.Items[0].Price = paddle.Price{ID: priceID, ProductID: "pro_changed"}
	return subscription
}

func TestPlanChangeIsPreviewedAndAppliedOnTheSameSubscription(t *testing.T) {
	t.Parallel()
	service, api, db, now := subscribedForPlanChange(t)
	change := PlanChangeInput{OrganizationID: "org-1", PlanID: "agency", BillingPeriod: "annual"}
	const sentItems = `[{"price_id":"pri_agency_year","quantity":1}]`

	nextBill := now.AddDate(1, 0, 0).Format(time.RFC3339)
	api.preview = &paddle.SubscriptionPreview{
		CurrencyCode: paddle.CurrencyCodeUSD,
		NextBilledAt: &nextBill,
		RecurringTransactionDetails: paddle.TransactionDetailsPreview{
			Totals: paddle.TransactionTotals{Total: "94800"},
		},
		UpdateSummary: &paddle.SubscriptionPreviewUpdateSummary{
			Result: paddle.UpdateSummaryResult{Action: paddle.UpdateSummaryResultActionCharge, Amount: "93540", CurrencyCode: paddle.CurrencyCodeUSD},
		},
	}
	quote, err := service.PreviewPlanChange(t.Context(), change)
	require.NoError(t, err)
	require.Equal(t, PlanChangeQuote{
		PlanID: "agency", BillingPeriod: "annual", CurrentPlanID: "founder", CurrentBillingPeriod: "monthly",
		Action: "charge", Amount: 93540, Currency: "USD", RecurringAmount: 94800,
		NextBilledAt: now.AddDate(1, 0, 0), Limits: testCatalog()["agency"].Limits,
	}, quote)
	asked, err := json.Marshal(api.previewInput)
	require.NoError(t, err)
	require.JSONEq(t, `{"items":`+sentItems+`,"proration_billing_mode":"prorated_immediately"}`, string(asked))
	require.Equal(t, "sub_1", api.previewInput.SubscriptionID)
	require.Equal(t, "founder", storedSubscription(t, db).PlanID, "a preview changes nothing")

	api.updated = subscriptionOn("pri_agency_year", now.Add(time.Minute))
	result, err := service.ChangePlan(t.Context(), change)
	require.NoError(t, err)
	require.Equal(t, PlanChangeResult{PlanID: "agency", BillingPeriod: "annual"}, result)
	sent, err := json.Marshal(api.updateInput)
	require.NoError(t, err)
	require.JSONEq(t, `{"items":`+sentItems+`,"proration_billing_mode":"prorated_immediately","on_payment_failure":"prevent_change"}`, string(sent))
	stored := storedSubscription(t, db)
	require.Equal(t, "agency", stored.PlanID)
	require.Equal(t, "pri_agency_year", stored.ProviderPriceID)
	require.Equal(t, "annual", service.BillingPeriodForPrice(stored.ProviderPriceID))
	var snapshot struct {
		Limits map[entitlements.LimitKey]int64 `json:"limits"`
	}
	require.NoError(t, json.Unmarshal([]byte(stored.EntitlementSnapshot), &snapshot))
	require.Equal(t, testCatalog()["agency"].Limits, snapshot.Limits, "the limits in force are the paid plan's")

	// Paddle reports the same change by webhook afterwards, and later renewals too.
	require.NoError(t, service.reconcileSubscription(t.Context(), subscriptionOn("pri_agency_year", now.Add(2*time.Minute)), nil))
	require.Equal(t, "agency", storedSubscription(t, db).PlanID)
	// A price that is none of the plans' is never taken for one.
	require.Error(t, service.reconcileSubscription(t.Context(), subscriptionOn("pri_unknown", now.Add(3*time.Minute)), nil))
	require.Equal(t, "agency", storedSubscription(t, db).PlanID)
}

func TestPlanChangeIsRefusedWithAReasonAndChangesNothing(t *testing.T) {
	t.Parallel()
	service, api, db, now := subscribedForPlanChange(t)
	toPro := PlanChangeInput{OrganizationID: "org-1", PlanID: "team", BillingPeriod: "monthly"}
	refused := func(input PlanChangeInput) PlanChangeProblem {
		t.Helper()
		_, previewErr := service.PreviewPlanChange(t.Context(), input)
		_, changeErr := service.ChangePlan(t.Context(), input)
		var fromPreview, fromChange *PlanChangeError
		require.ErrorAs(t, previewErr, &fromPreview)
		require.ErrorAs(t, changeErr, &fromChange)
		require.Equal(t, fromPreview.Problem, fromChange.Problem)
		return fromChange.Problem
	}
	set := func(column string, value any) {
		t.Helper()
		_, err := db.NewUpdate().Model((*models.BillingSubscription)(nil)).Set(column+" = ?", value).
			Where("organization_id = ?", "org-1").Exec(t.Context())
		require.NoError(t, err)
	}

	require.Equal(t, PlanChangeSamePlan, refused(PlanChangeInput{OrganizationID: "org-1", PlanID: "founder", BillingPeriod: "monthly"}))
	require.Equal(t, PlanChangeNoSubscription, refused(PlanChangeInput{OrganizationID: "org-none", PlanID: "team"}))
	set("cancel_at_period_end", true)
	require.Equal(t, PlanChangeCancellationScheduled, refused(toPro))
	set("cancel_at_period_end", false)
	set("status", "past_due")
	require.Equal(t, PlanChangePastDue, refused(toPro))
	set("status", "paused")
	require.Equal(t, PlanChangeNotActive, refused(toPro))
	set("status", "active")
	require.Nil(t, api.previewInput, "a refusal known here never reaches Paddle")
	require.Nil(t, api.updateInput)

	// Paddle could not collect what the change costs: the plan stays.
	api.changeErr = paddle.ErrSubscriptionPaymentDeclined
	api.updated = subscriptionOn("pri_team_month", now.Add(time.Minute))
	require.Equal(t, PlanChangePaymentDeclined, refused(toPro))
	require.NotNil(t, api.updateInput)
	require.Equal(t, "founder", storedSubscription(t, db).PlanID)

	_, err := service.ChangePlan(t.Context(), PlanChangeInput{OrganizationID: "org-1", PlanID: "enterprise"})
	require.Error(t, err)
	var refusal *PlanChangeError
	require.NotErrorAs(t, err, &refusal, "an unknown plan is a bad request, not a refusal")
}
