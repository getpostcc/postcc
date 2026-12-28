package entitlements

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/stretchr/testify/require"
)

// A renewal that fails leaves the plan running for three days, counted from the
// first failure. The door, the limits and the accounts the plan covers all say
// the same in every case.
func TestAFailedRenewalKeepsThePlanForThreeDays(t *testing.T) {
	db := newSubscriptionEntitlementTestDB(t)
	service := withoutPlanForTest(db)
	RequirePlanToPublish(&Publishing{Plans: service, OnSale: func() bool { return true }})
	t.Cleanup(func() { RequirePlanToPublish(nil) })
	require.Equal(t, 3, RenewalGraceDays, "the terms and the help pages say three days")
	const grace = RenewalGraceDays * 24 * time.Hour

	for name, test := range map[string]struct {
		status   string
		failed   time.Duration
		paid     string
		canceled bool
		runs     bool
	}{
		"just failed":                        {status: "past_due", failed: time.Minute, paid: "sub-1", runs: true},
		"a minute before the three days":     {status: "past_due", failed: grace - time.Minute, paid: "sub-1", runs: true},
		"a minute after the three days":      {status: "past_due", failed: grace + time.Minute, paid: "sub-1"},
		"the first payment after a trial":    {status: "past_due", failed: time.Minute},
		"paid for an earlier plan only":      {status: "past_due", failed: time.Minute, paid: "sub-0"},
		"the customer canceled":              {status: "past_due", failed: time.Minute, paid: "sub-1", canceled: true},
		"refunded, so the plan ended":        {status: "canceled", failed: time.Minute, paid: "sub-1"},
		"paused":                             {status: "paused", failed: time.Minute, paid: "sub-1"},
		"canceled for the end of the period": {status: "active", paid: "sub-1", canceled: true, runs: true},
	} {
		for _, model := range []any{(*models.BillingSubscription)(nil), (*models.BillingPayment)(nil)} {
			_, err := db.NewDelete().Model(model).Where("TRUE").Exec(t.Context())
			require.NoError(t, err)
		}
		now := time.Now().UTC()
		subscription := models.BillingSubscription{
			OrganizationID: "org-1", Provider: "paddle", ProviderCustomerID: "customer-1", ProviderSubscriptionID: "sub-1",
			Status: test.status, PlanID: "founder", EntitlementSnapshot: `{"limits":{"social_accounts":10}}`, CancelAtPeriodEnd: test.canceled,
		}
		if test.failed > 0 {
			subscription.PastDueSince = now.Add(-test.failed)
		}
		_, err := db.NewInsert().Model(&subscription).Exec(t.Context())
		require.NoError(t, err)
		if test.paid != "" {
			_, err := db.NewInsert().Model(&models.BillingPayment{
				ID: "txn-1", Provider: "paddle", Kind: models.BillingPaymentReceived, OrganizationID: "org-1",
				ProviderSubscriptionID: test.paid, Currency: "USD", AmountMinor: 1900, PaidAt: now.AddDate(0, -1, 0),
			}).Exec(t.Context())
			require.NoError(t, err)
		}

		sends := MayPublish(t.Context(), db, "ws-1")
		if test.runs {
			require.NoError(t, sends, name)
		} else {
			require.True(t, IsPlanRequired(sends), "%s: %v", name, sends)
		}
		plan, err := LoadPlan(t.Context(), db, "org-1", now)
		require.NoError(t, err)
		require.Equal(t, test.runs, plan.Runs, name)
		if test.runs && test.status == "past_due" {
			require.WithinDuration(t, subscription.PastDueSince.Add(grace), plan.GraceEndsAt(), time.Millisecond, name)
		} else {
			require.True(t, plan.GraceEndsAt().IsZero(), name)
		}
		decision, err := service.Check(t.Context(), Request{WorkspaceID: "ws-1", Limit: LimitSocialAccounts, Current: 1, Amount: 1})
		require.NoError(t, err)
		want := int64(1)
		if test.runs {
			want = 10
		}
		require.Equal(t, want, decision.Limit, name)
		described, err := service.DescribePlan(t.Context(), Request{WorkspaceID: "ws-1"})
		require.NoError(t, err)
		require.Equal(t, !test.runs, described.None, name)
	}
}
