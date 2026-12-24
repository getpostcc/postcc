package entitlements

import (
	"context"
	"testing"
	"time"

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

func freePlanForTest() PlanSnapshot {
	return PlanSnapshot{PlanID: "free", Limits: map[LimitKey]int64{LimitSocialAccounts: 1, LimitPublicationsMonthly: 10}}
}

func seedAllowanceGrant(t *testing.T, db *bun.DB, grant models.AllowanceGrant) error {
	t.Helper()
	grant.ID = uuid.NewString()
	grant.OrganizationID = "org-1"
	if grant.Source == "" {
		grant.Source = models.AllowanceGrantSourceTask
	}
	grant.CreatedAt = time.Now().UTC()
	_, err := db.NewInsert().Model(&grant).Exec(t.Context())
	return err
}

func TestOrganizationWithoutSubscriptionRunsOnTheFreePlanPlusItsGrants(t *testing.T) {
	t.Parallel()

	db := newSubscriptionEntitlementTestDB(t)
	paidOnly := NewSubscriptionService(db, NewCloudBootstrapService())
	service := paidOnly.WithFreePlan(freePlanForTest())
	accounts := func(current int64) Decision {
		decision, err := service.Check(t.Context(), Request{WorkspaceID: "ws-1", Limit: LimitSocialAccounts, Current: current, Amount: 1})
		require.NoError(t, err)
		return decision
	}

	refused, err := paidOnly.Check(t.Context(), Request{WorkspaceID: "ws-1", Limit: LimitSocialAccounts, Amount: 1})
	require.NoError(t, err)
	require.False(t, refused.Allowed, "without a free plan the organization still needs a subscription")
	require.True(t, accounts(0).Allowed)
	require.False(t, accounts(1).Allowed)

	require.NoError(t, seedAllowanceGrant(t, db, models.AllowanceGrant{LimitKey: string(LimitSocialAccounts), Amount: 1, SourceKey: "connect_account"}))
	require.NoError(t, seedAllowanceGrant(t, db, models.AllowanceGrant{
		LimitKey: string(LimitSocialAccounts), Amount: 5, SourceKey: "ended_boost", ExpiresAt: time.Now().Add(-time.Minute),
	}))
	require.NoError(t, seedAllowanceGrant(t, db, models.AllowanceGrant{
		LimitKey: string(LimitSocialAccounts), Amount: 3, SourceKey: "running_boost", Source: models.AllowanceGrantSourceAdmin, ExpiresAt: time.Now().Add(time.Hour),
	}))
	// A limit the plan leaves out stays unlimited whatever is granted on it.
	require.NoError(t, seedAllowanceGrant(t, db, models.AllowanceGrant{LimitKey: string(LimitScheduledPostsMonthly), Amount: 3, SourceKey: "connect_account"}))

	decision := accounts(4)
	require.True(t, decision.Allowed)
	require.Equal(t, int64(5), decision.Limit, "1 from the plan, 1 from the task, 3 from the running boost")
	require.False(t, accounts(5).Allowed)
	scheduled, err := service.Check(t.Context(), Request{WorkspaceID: "ws-1", Limit: LimitScheduledPostsMonthly, Current: 900, Amount: 1})
	require.NoError(t, err)
	require.True(t, scheduled.Unlimited)

	// The same source cannot grant the same limit twice.
	require.Error(t, seedAllowanceGrant(t, db, models.AllowanceGrant{LimitKey: string(LimitSocialAccounts), Amount: 1, SourceKey: "connect_account"}))
}

func TestSubscriptionDecidesWhetherTheFreePlanApplies(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		status string
		limit  int64
	}{
		{status: "active", limit: 10},
		{status: "trialing", limit: 10},
		{status: "past_due", limit: 1},
		{status: "canceled", limit: 1},
	} {
		t.Run(test.status, func(t *testing.T) {
			t.Parallel()
			db := newSubscriptionEntitlementTestDB(t)
			seedBillingSubscription(t, db, test.status, `{"limits":{"social_accounts":10}}`)
			// Grants belong to the free plan; a paid plan's limits come from its subscription.
			require.NoError(t, seedAllowanceGrant(t, db, models.AllowanceGrant{LimitKey: string(LimitSocialAccounts), Amount: 7, SourceKey: "connect_account"}))
			service := NewSubscriptionService(db, NewCloudBootstrapService()).WithFreePlan(PlanSnapshot{
				PlanID: "free", Limits: map[LimitKey]int64{LimitSocialAccounts: 1},
			})

			decision, err := service.Check(t.Context(), Request{WorkspaceID: "ws-1", Limit: LimitSocialAccounts, Amount: 1})

			require.NoError(t, err)
			want := test.limit
			if want == 1 {
				want += 7
			}
			require.Equal(t, want, decision.Limit)
		})
	}
}
