package billing

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/stretchr/testify/require"
)

// The plans the owner decided on 2026-12-27, written out here independently of
// the catalogue. A limit of zero below means the plan sets none.
func TestThePlansCarryTheirAccountsMembersAndWorkspaces(t *testing.T) {
	t.Parallel()
	for id, want := range map[string]struct{ accounts, members, workspaces int64 }{
		"founder": {5, 1, 1}, "team": {20, 0, 0}, "agency": {100, 0, 0},
	} {
		plan, known := GetPlanConfig(id)
		require.True(t, known, id)
		require.Equal(t, want.accounts, plan.Limits[entitlements.LimitSocialAccounts], id)
		require.Equal(t, want.members, plan.Limits[entitlements.LimitTeamMembers], id)
		require.Equal(t, want.workspaces, plan.Limits[entitlements.LimitWorkspaces], id)
		require.NotContains(t, plan.Limits, entitlements.LimitScheduledPostsMonthly, id)
		require.NotContains(t, plan.Limits, entitlements.LimitPlatformX, id)

		// Callers get their own copy.
		plan.Limits[entitlements.LimitSocialAccounts] = 9999
		again, _ := GetPlanConfig(id)
		require.Equal(t, want.accounts, again.Limits[entitlements.LimitSocialAccounts], id)
	}
	require.Equal(t, 14, PlanCatalogTrialDays)
	require.True(t, PlanCatalogCardRequired)
	require.Zero(t, PlanCatalogDueTodayUSD)
}

func TestHostedPurchaseChoicesMatchPublishedPackages(t *testing.T) {
	t.Parallel()
	service := NewService(nil, "", PaddleConfig{
		PurchaseChoiceSecret: "pricing-test-signing-secret",
	})
	service.SetNowForTest(func() time.Time { return time.Date(2026, 9, 8, 12, 0, 0, 0, time.UTC) })
	for _, tc := range []struct {
		id, name        string
		monthly, annual int
	}{
		{"founder", "Starter", 19, 190},
		{"team", "Pro", 39, 390},
		{"agency", "Team", 99, 990},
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
		})
	}
	_, err := service.CreatePurchaseChoice("unlisted-plan", "monthly")
	require.ErrorIs(t, err, ErrPurchaseChoiceInvalid)
}
