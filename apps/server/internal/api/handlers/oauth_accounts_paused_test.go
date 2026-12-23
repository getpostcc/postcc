package handlers

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/crypto"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

// With more accounts connected than the plan includes, the account list says
// which ones wait: the ones connected last.
func TestAccountListMarksTheAccountsThePlanDoesNotCover(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := testdb.New(t)
	_, err := db.NewInsert().Model(&models.Organization{ID: "organization-1", Name: "Studio"}).Exec(ctx)
	require.NoError(t, err)
	_, err = db.NewInsert().Model(&models.Workspace{ID: "workspace-1", OrganizationID: "organization-1", Name: "Studio"}).Exec(ctx)
	require.NoError(t, err)
	seedHandlerUsers(t, db, "user-1")
	_, err = db.NewInsert().Model(&models.WorkspaceMember{WorkspaceID: "workspace-1", UserID: "user-1", Role: models.WorkspaceRoleAdmin}).Exec(ctx)
	require.NoError(t, err)
	connected := time.Now().UTC().Add(-72 * time.Hour)
	accounts := []models.SocialAccount{
		{ID: "account-first", WorkspaceID: "workspace-1", Platform: "bluesky", AccountID: "did:first", AccessTokenEnc: []byte{}, IsActive: true, CreatedAt: connected},
		{ID: "account-second", WorkspaceID: "workspace-1", Platform: "mastodon", AccountID: "second", AccessTokenEnc: []byte{}, IsActive: true, CreatedAt: connected.Add(time.Hour)},
		{ID: "account-third", WorkspaceID: "workspace-1", Platform: "discord", AccountID: "third", AccessTokenEnc: []byte{}, IsActive: true, CreatedAt: connected.Add(2 * time.Hour)},
	}
	_, err = db.NewInsert().Model(&accounts).Exec(ctx)
	require.NoError(t, err)

	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	handler := NewOAuthHandler(db, crypto.NewTokenEncryptor("test-key"), nil, testAuthenticator{}, false, "https://app.openpost.test")
	handler.ListAccounts(api)
	paused := func() []string {
		t.Helper()
		list := oauthSelectionRequest(t, e, http.MethodGet, "/api/v1/accounts?workspace_id=workspace-1", nil, true)
		require.Equal(t, http.StatusOK, list.Code, list.Body.String())
		var listed []AccountResponse
		require.NoError(t, json.Unmarshal(list.Body.Bytes(), &listed))
		require.Len(t, listed, 3)
		var ids []string
		for _, account := range listed {
			if account.PausedByPlan {
				ids = append(ids, account.ID)
			}
		}
		return ids
	}

	require.Empty(t, paused(), "an instance without plan limits pauses nothing")

	handler.SetEntitlement(entitlements.NewStaticService(entitlements.PlanSnapshot{
		PlanID: "free", Limits: map[entitlements.LimitKey]int64{entitlements.LimitSocialAccounts: 1},
	}))
	require.ElementsMatch(t, []string{"account-second", "account-third"}, paused())

	handler.SetEntitlement(entitlements.NewStaticService(entitlements.PlanSnapshot{
		PlanID: "starter", Limits: map[entitlements.LimitKey]int64{entitlements.LimitSocialAccounts: 5},
	}))
	require.Empty(t, paused(), "a plan that covers every account pauses none")

	// A plan that leaves X out pauses the X account, however much room it has,
	// and says that the platform is the reason.
	_, err = db.NewUpdate().Model((*models.SocialAccount)(nil)).Set("platform = ?", "x").Where("id = ?", "account-first").Exec(ctx)
	require.NoError(t, err)
	handler.SetEntitlement(entitlements.NewStaticService(entitlements.PlanSnapshot{
		PlanID: "free", Limits: map[entitlements.LimitKey]int64{entitlements.LimitSocialAccounts: 2, entitlements.LimitPlatformX: 0},
	}))
	require.ElementsMatch(t, []string{"account-first", "account-third"}, paused())
	list := oauthSelectionRequest(t, e, http.MethodGet, "/api/v1/accounts?workspace_id=workspace-1", nil, true)
	var listed []AccountResponse
	require.NoError(t, json.Unmarshal(list.Body.Bytes(), &listed))
	reasons := map[string]string{}
	for _, account := range listed {
		reasons[account.ID] = account.PausedReason
	}
	require.Equal(t, map[string]string{"account-first": "platform", "account-second": "", "account-third": "account_limit"}, reasons)
}
