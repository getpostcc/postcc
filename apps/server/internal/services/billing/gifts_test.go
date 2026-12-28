package billing

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/stretchr/testify/require"
)

func TestAGiftedPlanIsGivenListedAndTakenBackByAddress(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	insert(t, s.db, &models.Organization{ID: "org-2", Name: "Another", CreatedByID: "owner", CreatedAt: s.clock, UpdatedAt: s.clock},
		&models.OrganizationMember{OrganizationID: "org-2", UserID: "owner", Role: models.OrganizationRoleOwner, CreatedAt: s.clock},
		&models.Organization{ID: "org-3", Name: "Somebody else's", CreatedByID: "user-1", CreatedAt: s.clock, UpdatedAt: s.clock},
		&models.OrganizationMember{OrganizationID: "org-3", UserID: "owner", Role: models.OrganizationRoleMember, CreatedAt: s.clock},
	)
	given, err := GiveToAccount(t.Context(), s.db, " Owner@Example.com ", GiftedPlanID, s.clock)
	require.NoError(t, err)
	require.Len(t, given, 2, "every organization the account owns, and no other")
	stored := s.stored()
	require.Equal(t, "admin", stored.Provider)
	require.Equal(t, "agency", stored.PlanID)
	require.Empty(t, stored.BillingPeriod)
	require.EqualValues(t, 100, s.limits()[entitlements.LimitSocialAccounts])

	gifts, err := Gifts(t.Context(), s.db)
	require.NoError(t, err)
	require.Len(t, gifts, 2)
	require.Equal(t, "Another", gifts[0].OrganizationName)
	require.Equal(t, "owner@example.com", gifts[0].OwnerEmail)

	taken, err := TakeFromAccount(t.Context(), s.db, "owner@example.com")
	require.NoError(t, err)
	require.Len(t, taken, 2)
	taken, err = TakeFromAccount(t.Context(), s.db, "owner@example.com")
	require.NoError(t, err)
	require.Empty(t, taken)

	_, err = GiveToAccount(t.Context(), s.db, "nobody@example.com", GiftedPlanID, s.clock)
	require.ErrorContains(t, err, "nobody@example.com")
	_, err = GiveToAccount(t.Context(), s.db, "user-1@example.com", GiftedPlanID, s.clock)
	require.ErrorContains(t, err, "owns no organization")
	_, err = GiveToAccount(t.Context(), s.db, "owner@example.com", "enterprise", s.clock)
	require.ErrorContains(t, err, "unknown plan")
}

// A gift must not cover a subscription that Paddle goes on charging for.
func TestAGiftNeverCoversASubscriptionThatIsPaidFor(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	subscription := s.subscribe("founder")
	for _, status := range []string{"trialing", "active", "past_due", "paused"} {
		s.set("status", status)
		_, err := GiveToAccount(t.Context(), s.db, "owner@example.com", GiftedPlanID, s.clock)
		require.ErrorIs(t, err, ErrPaysForPlan, status)
		require.Equal(t, subscription.ID, s.stored().ProviderSubscriptionID, status)
	}
	s.set("status", "canceled")
	s.set("ended_at", s.clock)
	_, err := GiveToAccount(t.Context(), s.db, "owner@example.com", GiftedPlanID, s.clock)
	require.NoError(t, err)
	require.Equal(t, "admin", s.stored().Provider)
	require.True(t, s.stored().EndedAt.IsZero())
	// Taking a gift back never removes what somebody pays for.
	s.set("provider", "paddle")
	taken, err := TakeFromAccount(t.Context(), s.db, "owner@example.com")
	require.NoError(t, err)
	require.Empty(t, taken)
}

func TestOrganizationsFromBeforePlansAreGivenOneOnce(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	insert(t, s.db,
		&models.Organization{ID: "org-2", Name: "Pays", CreatedByID: "owner", CreatedAt: s.clock, UpdatedAt: s.clock},
		&models.BillingSubscription{
			OrganizationID: "org-2", Provider: "paddle", ProviderCustomerID: "ctm_2", ProviderSubscriptionID: "sub_2",
			Status: "past_due", PlanID: "founder", ProviderUpdatedAt: s.clock,
		},
		&models.PlanGiftDue{OrganizationID: "org-1"}, &models.PlanGiftDue{OrganizationID: "org-2"},
	)
	given, err := GiveDuePlans(t.Context(), s.db, s.clock)
	require.NoError(t, err)
	require.Equal(t, 1, given)
	require.Equal(t, "admin", s.stored().Provider)
	_, err = RemoveAdminSubscription(t.Context(), s.db, "org-1")
	require.NoError(t, err)
	given, err = GiveDuePlans(t.Context(), s.db, s.clock.Add(time.Hour))
	require.NoError(t, err)
	require.Zero(t, given, "a plan that was taken back does not return with the next start")
}
