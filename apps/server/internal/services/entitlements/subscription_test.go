package entitlements

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

func newSubscriptionEntitlementTestDB(t *testing.T) *bun.DB {
	t.Helper()

	db := testdb.New(t)
	for _, id := range []string{"user-1", "user-2"} {
		_, err := db.NewInsert().Model(&models.User{ID: id, Email: id + "@example.com"}).Exec(context.Background())
		require.NoError(t, err)
	}
	_, err := db.NewInsert().Model(&models.Organization{ID: "org-1", Name: "Subscribed", CreatedByID: "user-1"}).Exec(context.Background())
	require.NoError(t, err)
	_, err = db.NewInsert().Model(&models.Workspace{ID: "ws-1", OrganizationID: "org-1", Name: "Launch"}).Exec(context.Background())
	require.NoError(t, err)
	return db
}

func seedBillingSubscription(t *testing.T, db *bun.DB, status, snapshot string) {
	t.Helper()

	_, err := db.NewInsert().Model(&models.BillingSubscription{
		OrganizationID:         "org-1",
		WorkspaceID:            "ws-1",
		Provider:               "paddle",
		ProviderCustomerID:     "customer-1",
		ProviderSubscriptionID: uuid.NewString(),
		Status:                 status,
		PlanID:                 "founder",
		EntitlementSnapshot:    snapshot,
	}).Exec(context.Background())
	require.NoError(t, err)
}

func TestSubscriptionServiceDoesNotApplyUsersPlanToAnotherOwnersWorkspace(t *testing.T) {
	t.Parallel()

	db := newSubscriptionEntitlementTestDB(t)
	_, err := db.NewInsert().Model(&models.Organization{ID: "org-other", Name: "Other", CreatedByID: "user-2"}).Exec(t.Context())
	require.NoError(t, err)
	_, err = db.NewUpdate().Model((*models.Workspace)(nil)).
		Set("organization_id = ?", "org-other").
		Where("id = ?", "ws-1").Exec(t.Context())
	require.NoError(t, err)
	_, err = db.NewInsert().Model(&models.OrganizationMember{
		OrganizationID: "org-1", UserID: "user-1", Role: models.OrganizationRoleOwner,
	}).Exec(t.Context())
	require.NoError(t, err)
	seedBillingSubscription(t, db, "active", `{"limits":{"social_accounts":10}}`)
	service := NewSubscriptionService(db, NewCloudBootstrapService())

	decision, err := service.Check(t.Context(), Request{
		UserID:      "user-1",
		WorkspaceID: "ws-1",
		Limit:       LimitSocialAccounts,
		Current:     0,
		Amount:      1,
	})

	require.NoError(t, err)
	require.False(t, decision.Allowed)
}

func TestSubscriptionServiceRejectsExceededActiveSubscriptionLimit(t *testing.T) {
	t.Parallel()

	db := newSubscriptionEntitlementTestDB(t)
	seedBillingSubscription(t, db, "active", `{"limits":{"social_accounts":3}}`)
	service := NewSubscriptionService(db, NewSelfHostedService())

	decision, err := service.Check(context.Background(), Request{
		WorkspaceID: "ws-1",
		Limit:       LimitSocialAccounts,
		Current:     3,
		Amount:      1,
	})

	require.NoError(t, err)
	require.False(t, decision.Allowed)
	require.Contains(t, decision.Reason, "3 connected accounts")
}

// withoutPlanForTest is a service whose organizations may connect one account
// before they have a plan.
func withoutPlanForTest(db *bun.DB) *SubscriptionService {
	return NewSubscriptionService(db, NewCloudBootstrapService()).WithoutPlan(map[LimitKey]int64{LimitSocialAccounts: 1})
}

// Before a plan is chosen an organization connects accounts and prepares
// posts. Sending is what needs the plan, whoever collects the payment for it.
func TestOnlyARunningPlanSendsAnything(t *testing.T) {
	db := newSubscriptionEntitlementTestDB(t)
	service := withoutPlanForTest(db)
	onSale := true
	RequirePlanToPublish(&Publishing{Plans: service, OnSale: func() bool { return onSale }, AppURL: "https://app.example.test/"})
	t.Cleanup(func() { RequirePlanToPublish(nil) })

	refused := func() string {
		t.Helper()
		err := MayPublish(t.Context(), db, "ws-1")
		require.Error(t, err)
		require.True(t, IsPlanRequired(err))
		return err.Error()
	}
	require.Equal(t, "Choose a plan to publish, schedule or reply. Nothing was sent. Plans: https://app.example.test/settings?tab=plan", refused())
	onSale = false
	require.Equal(t, "Plans are not on sale yet, so nothing can be sent. Your drafts are kept.", refused())
	onSale = true

	for _, test := range []struct {
		provider, status string
		sends            bool
		accounts         int64
	}{
		{provider: "paddle", status: "trialing", sends: true, accounts: 10},
		{provider: "paddle", status: "active", sends: true, accounts: 10},
		{provider: "paddle", status: "past_due", accounts: 1},
		{provider: "paddle", status: "paused", accounts: 1},
		{provider: "paddle", status: "canceled", accounts: 1},
		{provider: "admin", status: "active", sends: true, accounts: 10},
		// A store that sells the plan later is asked nothing special.
		{provider: "app_store", status: "active", sends: true, accounts: 10},
	} {
		_, err := db.NewDelete().Model((*models.BillingSubscription)(nil)).Where("organization_id = ?", "org-1").Exec(t.Context())
		require.NoError(t, err)
		seedBillingSubscription(t, db, test.status, `{"limits":{"social_accounts":10}}`)
		_, err = db.NewUpdate().Model((*models.BillingSubscription)(nil)).Set("provider = ?", test.provider).
			Where("organization_id = ?", "org-1").Exec(t.Context())
		require.NoError(t, err)

		if test.sends {
			require.NoError(t, MayPublish(t.Context(), db, "ws-1"), "%+v", test)
		} else {
			require.Contains(t, refused(), "Choose a plan", "%+v", test)
		}
		decision, err := service.Check(t.Context(), Request{WorkspaceID: "ws-1", Limit: LimitSocialAccounts, Current: 1, Amount: 1})
		require.NoError(t, err)
		require.Equal(t, test.accounts, decision.Limit, "%+v", test)
		if test.accounts == 1 {
			require.Equal(t, "Without a plan you can connect 1 account. Choose a plan with more accounts to connect another.", decision.Reason)
		}
	}
}

// A self-hosted instance has no plans, so nothing there asks for one.
func TestWithoutTheRuleEverythingMaySend(t *testing.T) {
	db := newSubscriptionEntitlementTestDB(t)
	require.NoError(t, MayPublish(t.Context(), db, "ws-1"))
	require.False(t, PlansOnSale())
}
