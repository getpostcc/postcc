package billing

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/config"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/stretchr/testify/require"
)

// The free plan of 2026-12-21, written out here independently of the
// catalogue.
func TestTheFreePlanHasThreeAccountsThirtyPostsAndNoX(t *testing.T) {
	t.Parallel()
	free := FreePlan()
	require.Equal(t, "free", free.PlanID)
	require.EqualValues(t, 3, free.Limits[entitlements.LimitSocialAccounts])
	require.EqualValues(t, 30, free.Limits[entitlements.LimitPublicationsMonthly])
	require.EqualValues(t, 1, free.Limits[entitlements.LimitTeamMembers])
	require.EqualValues(t, 1, free.Limits[entitlements.LimitWorkspaces])
	// X charges for every post, so the free plan leaves it out.
	require.Contains(t, free.Limits, entitlements.LimitPlatformX)
	require.Zero(t, free.Limits[entitlements.LimitPlatformX])

	// Callers get their own copy.
	free.Limits[entitlements.LimitSocialAccounts] = 99
	require.EqualValues(t, 3, FreePlan().Limits[entitlements.LimitSocialAccounts])
}

// The paid plans of 2026-12-21, written out here independently of the
// catalogue: accounts, members, and no monthly post limit on any paid plan.
func TestPaidPlansCarryTheirAccountsAndMembersAndNoPostLimit(t *testing.T) {
	t.Parallel()
	for id, want := range map[string]struct{ accounts, members int64 }{
		"founder": {5, 1}, "team": {20, 3}, "agency": {50, 10},
	} {
		plan, known := GetPlanConfig(id)
		require.True(t, known, id)
		require.Equal(t, want.accounts, plan.Limits[entitlements.LimitSocialAccounts], id)
		require.Equal(t, want.members, plan.Limits[entitlements.LimitTeamMembers], id)
		require.NotContains(t, plan.Limits, entitlements.LimitScheduledPostsMonthly, id)
		require.NotContains(t, plan.Limits, entitlements.LimitPlatformX, id)
	}
}

// The trial every sign-up gets is the catalogue's; the server's defaults have
// to name the same plan and days.
func TestTheServersDefaultTrialIsTheCataloguesTrial(t *testing.T) {
	t.Setenv("OPENPOST_DATABASE_URL", "postgres://openpost@localhost/openpost")
	t.Setenv("OPENPOST_EDITION", "cloud")
	t.Setenv("OPENPOST_HOSTED_TRIAL_DAYS", "")
	t.Setenv("OPENPOST_HOSTED_TRIAL_PLAN", "")
	cfg := config.Load()
	require.Equal(t, 14, PlanCatalogTrialDays)
	require.Equal(t, "team", PlanCatalogTrialPlan)
	require.False(t, PlanCatalogCardRequired)
	require.Equal(t, PlanCatalogTrialDays, cfg.HostedTrialDays)
	require.Equal(t, PlanCatalogTrialPlan, cfg.HostedTrialPlan)
}

func TestHostedPurchaseChoicesMatchPublishedPackages(t *testing.T) {
	t.Parallel()
	service := NewService(nil, "", PaddleConfig{
		Plans:                testCatalog(),
		PurchaseChoiceSecret: "pricing-test-signing-secret",
	})
	service.SetNowForTest(func() time.Time { return time.Date(2026, 9, 8, 12, 0, 0, 0, time.UTC) })
	for _, tc := range []struct {
		id, name               string
		monthly, annual, seats int
	}{
		{"founder", "Starter", 19, 180, 1},
		{"team", "Pro", 59, 564, 3},
		{"agency", "Team", 99, 948, 10},
	} {
		t.Run(tc.id, func(t *testing.T) {
			for period, price := range map[string]int{"monthly": tc.monthly, "annual": tc.annual} {
				choice, err := service.CreatePurchaseChoice(tc.id, period)
				require.NoError(t, err)
				require.Equal(t, tc.name, choice.PlanName)
				require.Equal(t, price, choice.ListPriceUSD)
				resolved, err := service.ResolvePurchaseChoice(choice.Token, tc.id, period)
				require.NoError(t, err)
				require.Equal(t, choice, resolved)
			}
			plan, ok := GetPlanConfig(tc.id)
			require.True(t, ok)
			access := entitlements.NewStaticService(entitlements.PlanSnapshot{PlanID: tc.id, Limits: plan.Limits})
			allowed, err := access.Check(t.Context(), entitlements.Request{Limit: entitlements.LimitTeamMembers, Current: int64(tc.seats - 1), Amount: 1})
			require.NoError(t, err)
			require.True(t, allowed.Allowed)
			denied, err := access.Check(t.Context(), entitlements.Request{Limit: entitlements.LimitTeamMembers, Current: int64(tc.seats), Amount: 1})
			require.NoError(t, err)
			require.False(t, denied.Allowed)
		})
	}
	_, err := service.CreatePurchaseChoice("unlisted-plan", "monthly")
	require.ErrorIs(t, err, ErrPurchaseChoiceInvalid)
}
