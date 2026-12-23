package signuptrial_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/allowancecarry"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/signuptrial"
	"github.com/openpost/backend/internal/services/workspaceprovisioning"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

var (
	freeLimits = map[entitlements.LimitKey]int64{
		entitlements.LimitWorkspaces: 1, entitlements.LimitSocialAccounts: 1,
		entitlements.LimitPublicationsMonthly: 10, entitlements.LimitTeamMembers: 1,
		entitlements.LimitMediaBytesStored: 5_000_000_000, entitlements.LimitPlatformX: 0,
	}
	// A paid plan with no monthly post limit and X included, as the catalogue's are.
	paidLimits = map[entitlements.LimitKey]int64{
		entitlements.LimitWorkspaces: 10, entitlements.LimitSocialAccounts: 40,
		entitlements.LimitTeamMembers:      10,
		entitlements.LimitMediaBytesStored: 50_000_000_000,
	}
)

func createOrganization(t *testing.T, db *bun.DB, userID string, now time.Time) (organizationID, workspaceID string) {
	t.Helper()
	organizationID, workspaceID = uuid.NewString(), uuid.NewString()
	err := db.RunInTx(t.Context(), nil, func(ctx context.Context, tx bun.Tx) error {
		return workspaceprovisioning.Create(ctx, tx, workspaceprovisioning.Boundary{
			Organization:       &models.Organization{ID: organizationID, Name: "Studio", CreatedByID: userID, CreatedAt: now, UpdatedAt: now},
			OrganizationMember: &models.OrganizationMember{OrganizationID: organizationID, UserID: userID, Role: models.OrganizationRoleOwner, CreatedAt: now},
			Workspace:          &models.Workspace{ID: workspaceID, OrganizationID: organizationID, Name: "Studio", Timezone: "UTC", WeekStart: 1, CreatedAt: now},
			WorkspaceMember:    &models.WorkspaceMember{WorkspaceID: workspaceID, UserID: userID, Role: models.WorkspaceRoleAdmin, Status: models.WorkspaceMemberStatusActive, CreatedAt: now, UpdatedAt: now},
		})
	})
	require.NoError(t, err)
	return organizationID, workspaceID
}

func limitsOf(t *testing.T, db *bun.DB, workspaceID string) map[entitlements.LimitKey]int64 {
	t.Helper()
	service := entitlements.NewSubscriptionService(db, entitlements.NewCloudBootstrapService()).
		WithFreePlan(entitlements.PlanSnapshot{PlanID: "free", Limits: freeLimits})
	plan, err := service.DescribePlan(t.Context(), entitlements.Request{WorkspaceID: workspaceID})
	require.NoError(t, err)
	require.True(t, plan.Free)
	return plan.Limits
}

// The offer is process-wide, so this package's tests share one.
func TestANewOrganizationGetsThePaidLimitsForTheTrialDaysAndAPersonGetsOneTrial(t *testing.T) {
	signuptrial.Enable(signuptrial.NewOffer("agency", 14, paidLimits, freeLimits))
	db := testdb.New(t)
	ctx := t.Context()
	for _, id := range []string{"founder", "other"} {
		_, err := db.NewInsert().Model(&models.User{ID: id, Email: id + "@example.com", Username: id}).Exec(ctx)
		require.NoError(t, err)
	}
	// Recent enough that the trial is running when the plan is read with the clock.
	start := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)

	organizationID, workspaceID := createOrganization(t, db, "founder", start)

	// Accounts and members rise to the paid plan's, and what it does not limit
	// (monthly posts, X) is open; Workspaces and storage stay.
	limits := limitsOf(t, db, workspaceID)
	require.EqualValues(t, 40, limits[entitlements.LimitSocialAccounts])
	require.EqualValues(t, 10, limits[entitlements.LimitTeamMembers])
	require.NotContains(t, limits, entitlements.LimitPublicationsMonthly)
	require.NotContains(t, limits, entitlements.LimitPlatformX)
	require.EqualValues(t, 1, limits[entitlements.LimitWorkspaces])
	require.EqualValues(t, 5_000_000_000, limits[entitlements.LimitMediaBytesStored])

	trial, err := signuptrial.Current(ctx, db, organizationID, start.AddDate(0, 0, 13))
	require.NoError(t, err)
	require.NotNil(t, trial)
	require.Equal(t, "agency", trial.PlanID)
	require.True(t, trial.EndsAt.Equal(start.AddDate(0, 0, 14)), trial.EndsAt)
	ended, err := signuptrial.Current(ctx, db, organizationID, start.AddDate(0, 0, 14))
	require.NoError(t, err)
	require.Nil(t, ended)

	// A second organization of the same person starts on the free plan.
	_, secondWorkspace := createOrganization(t, db, "founder", start.Add(time.Minute))
	second := limitsOf(t, db, secondWorkspace)
	require.EqualValues(t, 1, second[entitlements.LimitSocialAccounts])
	require.EqualValues(t, 10, second[entitlements.LimitPublicationsMonthly])
	require.Contains(t, second, entitlements.LimitPlatformX)
	// Someone else still gets theirs.
	_, otherWorkspace := createOrganization(t, db, "other", start.Add(time.Minute))
	require.EqualValues(t, 40, limitsOf(t, db, otherWorkspace)[entitlements.LimitSocialAccounts])
}

func TestDeletingTheOrganizationDoesNotStartTheTrialAgain(t *testing.T) {
	signuptrial.Enable(signuptrial.NewOffer("agency", 14, paidLimits, freeLimits))
	db := testdb.New(t)
	ctx := t.Context()
	_, err := db.NewInsert().Model(&models.User{ID: "founder", Email: "founder@example.com", Username: "founder"}).Exec(ctx)
	require.NoError(t, err)
	start := time.Now().UTC().AddDate(0, 0, -10).Truncate(time.Second)
	organizationID, _ := createOrganization(t, db, "founder", start)

	// Organization deletion keeps the grants under the person before the rows go.
	err = db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := allowancecarry.Keep(ctx, tx, organizationID, start.AddDate(0, 0, 9)); err != nil {
			return err
		}
		_, err := tx.NewDelete().Model((*models.Organization)(nil)).Where("id = ?", organizationID).Exec(ctx)
		return err
	})
	require.NoError(t, err)

	again, workspaceID := createOrganization(t, db, "founder", start.AddDate(0, 0, 10))

	// The trial that began ten days ago goes on to its own end: four days are left.
	trial, err := signuptrial.Current(ctx, db, again, time.Now().UTC())
	require.NoError(t, err)
	require.NotNil(t, trial)
	require.True(t, trial.EndsAt.Equal(start.AddDate(0, 0, 14)), trial.EndsAt)
	require.EqualValues(t, 40, limitsOf(t, db, workspaceID)[entitlements.LimitSocialAccounts])
	count, err := db.NewSelect().Model((*models.AllowanceGrant)(nil)).
		Where("organization_id = ? AND source = ?", again, models.AllowanceGrantSourceTrial).Count(ctx)
	require.NoError(t, err)
	// One grant each for accounts, members, monthly posts and X.
	require.EqualValues(t, 4, count)
}
