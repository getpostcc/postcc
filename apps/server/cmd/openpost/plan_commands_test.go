package main

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

func TestParsePlanCommands(t *testing.T) {
	t.Parallel()
	given, err := parseProcessCommand([]string{"gift-plan", "--email", " reviewer@example.test "})
	require.NoError(t, err)
	require.Equal(t, processRoleMaintenance, given.role)
	require.True(t, given.attachesToRunningServer())
	require.Equal(t, giftPlanCommand{email: "reviewer@example.test", planID: "agency"}, *given.giftPlan)
	taken, err := parseProcessCommand([]string{"gift-plan", "--email", "reviewer@example.test", "--remove"})
	require.NoError(t, err)
	require.True(t, taken.giftPlan.remove)
	_, err = parseProcessCommand([]string{"gift-plan", "--list"})
	require.NoError(t, err)
	refund, err := parseProcessCommand([]string{"refund-payment", "--payment", "txn_1", "--yes"})
	require.NoError(t, err)
	require.Equal(t, refundPaymentCommand{paymentID: "txn_1", confirmed: true}, *refund.refundPayment)

	for _, args := range [][]string{
		{"gift-plan"}, {"gift-plan", "--remove"}, {"gift-plan", "a@example.test"}, {"gift-plan", "--list", "--remove"},
		{"gift-plan", "--email", "a@example.test", "--plan", "enterprise"}, {"refund-payment"}, {"refund-payment", "txn_1"},
	} {
		_, err := parseProcessCommand(args)
		require.ErrorContains(t, err, "usage: openpost", args)
	}
}

func TestGiftPlanGivesListsAndTakesBack(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	now := time.Now().UTC()
	for _, row := range []any{
		&models.User{ID: "reviewer", Email: "reviewer@example.test", PasswordHash: "hash"},
		&models.Organization{ID: "org-1", Name: "PostCC review", CreatedByID: "reviewer", CreatedAt: now, UpdatedAt: now},
		&models.OrganizationMember{OrganizationID: "org-1", UserID: "reviewer", Role: models.OrganizationRoleOwner, CreatedAt: now},
	} {
		_, err := db.NewInsert().Model(row).Exec(t.Context())
		require.NoError(t, err)
	}
	organization := []giftedOrganization{{ID: "org-1", Name: "PostCC review"}}
	given, err := giftPlan(t.Context(), db, &giftPlanCommand{email: "reviewer@example.test", planID: "agency"}, now)
	require.NoError(t, err)
	require.Equal(t, giftPlanResult{Status: "given", Email: "reviewer@example.test", PlanID: "agency", Organizations: organization}, given)
	listed, err := giftPlan(t.Context(), db, &giftPlanCommand{list: true}, now)
	require.NoError(t, err)
	require.Len(t, listed.Gifts, 1)
	require.Equal(t, "reviewer@example.test", listed.Gifts[0].OwnerEmail)
	removed, err := giftPlan(t.Context(), db, &giftPlanCommand{email: "reviewer@example.test", planID: "agency", remove: true}, now)
	require.NoError(t, err)
	require.Equal(t, giftPlanResult{Status: "removed", Email: "reviewer@example.test", Organizations: organization}, removed)
	listed, err = giftPlan(t.Context(), db, &giftPlanCommand{list: true}, now)
	require.NoError(t, err)
	require.Empty(t, listed.Gifts)
}
