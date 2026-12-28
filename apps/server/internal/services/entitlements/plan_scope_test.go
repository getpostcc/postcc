package entitlements

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/stretchr/testify/require"
)

// The plan's accounts are the organization's. Of more than it includes, the
// ones connected first stay in use, whichever Workspace holds them.
func TestAccountsBeyondThePlanArePausedInConnectionOrderAcrossWorkspaces(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newSubscriptionEntitlementTestDB(t)
	_, err := db.NewInsert().Model(&models.Organization{ID: "org-2", Name: "Elsewhere", CreatedByID: "user-2"}).Exec(ctx)
	require.NoError(t, err)
	workspaces := []models.Workspace{
		{ID: "ws-2", OrganizationID: "org-1", Name: "Second"},
		{ID: "ws-3", OrganizationID: "org-2", Name: "Elsewhere"},
	}
	_, err = db.NewInsert().Model(&workspaces).Exec(ctx)
	require.NoError(t, err)
	connected := time.Now().UTC().Add(-72 * time.Hour)
	accounts := []models.SocialAccount{
		{ID: "first", WorkspaceID: "ws-1"},
		{ID: "second", WorkspaceID: "ws-2"},
		{ID: "third", WorkspaceID: "ws-1"},
		{ID: "fourth", WorkspaceID: "ws-2"},
		{ID: "gone", WorkspaceID: "ws-2"},
		{ID: "elsewhere", WorkspaceID: "ws-3"},
	}
	for index := range accounts {
		accounts[index].Platform, accounts[index].AccountID, accounts[index].Slug = "bluesky", accounts[index].ID, accounts[index].ID
		accounts[index].AccessTokenEnc, accounts[index].IsActive = []byte{}, true
		accounts[index].CreatedAt = connected.Add(time.Duration(index) * time.Hour)
	}
	_, err = db.NewInsert().Model(&accounts).Exec(ctx)
	require.NoError(t, err)
	// A disconnected account takes no place.
	_, err = db.NewUpdate().Model((*models.SocialAccount)(nil)).Set("is_active = ?", false).Where("id = ?", "gone").Exec(ctx)
	require.NoError(t, err)
	service := NewStaticService(PlanSnapshot{PlanID: "founder", Limits: map[LimitKey]int64{LimitSocialAccounts: 2}})

	for workspaceID, want := range map[string]int64{"ws-1": 4, "ws-2": 4, "ws-3": 1} {
		used, err := AccountsInUse(ctx, db, workspaceID)
		require.NoError(t, err)
		require.Equal(t, want, used, workspaceID)
	}
	for workspaceID, want := range map[string]map[string]PauseReason{
		"ws-1": {"third": PausedOverLimit},
		"ws-2": {"fourth": PausedOverLimit},
		"ws-3": {},
	} {
		paused, limit, err := PausedAccounts(ctx, service, db, workspaceID)
		require.NoError(t, err)
		require.Equal(t, int64(2), limit)
		require.Equal(t, want, paused, workspaceID)
	}

	// Without a running plan nothing goes out anywhere, so no account is
	// singled out as paused.
	paused, _, err := PausedAccounts(ctx, withoutPlanForTest(db), db, "ws-1")
	require.NoError(t, err)
	require.Empty(t, paused)
}
