package handlers

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/billing"
	"github.com/openpost/backend/internal/services/crypto"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/providerreadiness"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

// A Workspace that has used every account its plan allows cannot add one,
// but it has to be able to reconnect an account that stopped working.
func TestAWorkspaceAtItsAccountLimitCanStillReconnect(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	ctx := t.Context()
	seedOAuthTestWorkspace(t, db)
	seedHandlerUsers(t, db, "user-1")
	_, err := db.NewInsert().Model(&models.WorkspaceMember{WorkspaceID: "ws-1", UserID: "user-1", Role: models.WorkspaceRoleAdmin}).Exec(ctx)
	require.NoError(t, err)
	_, err = db.NewInsert().Model(&models.SocialAccount{
		ID: "threads-account", WorkspaceID: "ws-1", Platform: "threads", AccountID: "remote-1", Slug: "threads-studio",
		AccessTokenEnc: []byte("sealed"), IsActive: true, CreatedAt: time.Now().UTC(),
	}).Exec(ctx)
	require.NoError(t, err)

	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	handler := NewOAuthHandler(db, crypto.NewTokenEncryptor("0123456789abcdef0123456789abcdef"), map[string]platform.Adapter{
		"threads":   &directOAuthTestAdapter{},
		"instagram": &directOAuthTestAdapter{},
	}, testAuthenticator{}, false, "https://app.openpost.test")
	handler.SetEntitlement(entitlements.NewStaticService(entitlements.PlanSnapshot{
		PlanID: "free", Limits: map[entitlements.LimitKey]int64{entitlements.LimitSocialAccounts: 1},
	}))
	handler.SetProviderReadiness(oauthConnectionReadiness(
		t,
		&oauthReadinessLedger{control: providerreadiness.RuntimeControlStateEnabled, approved: true},
		platform.AppConfig{Provider: "threads", ClientID: "threads-app"},
		platform.AppConfig{Provider: "instagram", ClientID: "instagram-app"},
	))
	handler.GetAuthURL(api)

	start := func(provider string) (int, string) {
		response := oauthSelectionRequest(t, e, http.MethodGet, "/api/v1/accounts/"+provider+"/auth-url?workspace_id=ws-1", nil, true)
		return response.Code, response.Body.String()
	}

	// The platform the Workspace is already on: this may be its account coming back.
	code, body := start("threads")
	require.Equal(t, http.StatusOK, code, body)

	// A platform it is not on can only be one account more.
	code, body = start("instagram")
	require.Equal(t, http.StatusForbidden, code, body)
	require.Contains(t, body, "Your plan includes 1 connected account. Remove one or upgrade to connect another.")

	// An account that was removed does not hold the door open.
	_, err = db.NewUpdate().Model((*models.SocialAccount)(nil)).Set("is_active = FALSE").Where("id = ?", "threads-account").Exec(ctx)
	require.NoError(t, err)
	_, err = db.NewInsert().Model(&models.SocialAccount{
		ID: "bluesky-account", WorkspaceID: "ws-1", Platform: "bluesky", AccountID: "remote-2", Slug: "bluesky-studio",
		AccessTokenEnc: []byte("sealed"), IsActive: true, CreatedAt: time.Now().UTC(),
	}).Exec(ctx)
	require.NoError(t, err)
	code, body = start("threads")
	require.Equal(t, http.StatusForbidden, code, body)
}

// Connecting accounts comes before choosing a plan: there is room for as many
// as the smallest plan has, and the refusal of one more says what gives room.
func TestAccountsConnectWithoutAPlanUpToTheSmallestPlansNumber(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	seedOAuthTestWorkspace(t, db)
	seedHandlerUsers(t, db, "user-1")
	_, err := db.NewInsert().Model(&models.WorkspaceMember{WorkspaceID: "ws-1", UserID: "user-1", Role: models.WorkspaceRoleAdmin}).Exec(t.Context())
	require.NoError(t, err)

	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	handler := NewOAuthHandler(db, crypto.NewTokenEncryptor("0123456789abcdef0123456789abcdef"), map[string]platform.Adapter{
		"threads": &directOAuthTestAdapter{},
	}, testAuthenticator{}, false, "https://app.openpost.test")
	handler.SetEntitlement(entitlements.NewSubscriptionService(db, entitlements.NewCloudBootstrapService()).WithoutPlan(billing.NoPlanLimits()))
	handler.SetProviderReadiness(oauthConnectionReadiness(
		t,
		&oauthReadinessLedger{control: providerreadiness.RuntimeControlStateEnabled, approved: true},
		platform.AppConfig{Provider: "threads", ClientID: "threads-app"},
	))
	handler.GetAuthURL(api)

	for connected := range 5 {
		started := oauthSelectionRequest(t, e, http.MethodGet, "/api/v1/accounts/threads/auth-url?workspace_id=ws-1", nil, true)
		require.Equal(t, http.StatusOK, started.Code, "account %d: %s", connected+1, started.Body.String())
		_, err := db.NewInsert().Model(&models.SocialAccount{
			ID: fmt.Sprintf("account-%d", connected), WorkspaceID: "ws-1", Platform: "bluesky", AccountID: fmt.Sprintf("remote-%d", connected),
			Slug: fmt.Sprintf("studio-%d", connected), AccessTokenEnc: []byte("sealed"), IsActive: true, CreatedAt: time.Now().UTC(),
		}).Exec(t.Context())
		require.NoError(t, err)
	}
	sixth := oauthSelectionRequest(t, e, http.MethodGet, "/api/v1/accounts/threads/auth-url?workspace_id=ws-1", nil, true)
	require.Equal(t, http.StatusForbidden, sixth.Code, sixth.Body.String())
	require.Contains(t, sixth.Body.String(), "Without a plan you can connect 5 accounts. Choose a plan with more accounts to connect another.")
}

// X charges for every post, so a plan can leave it out: connecting an X account
// is refused with the reason, whatever room the plan has, and a plan that
// includes X starts the connection.
func TestAPlanWithoutXRefusesToStartAnXConnection(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	ctx := t.Context()
	seedOAuthTestWorkspace(t, db)
	seedHandlerUsers(t, db, "user-1")
	_, err := db.NewInsert().Model(&models.WorkspaceMember{WorkspaceID: "ws-1", UserID: "user-1", Role: models.WorkspaceRoleAdmin}).Exec(ctx)
	require.NoError(t, err)

	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	handler := NewOAuthHandler(db, crypto.NewTokenEncryptor("0123456789abcdef0123456789abcdef"), map[string]platform.Adapter{
		"x":       &directOAuthTestAdapter{},
		"threads": &directOAuthTestAdapter{},
	}, testAuthenticator{}, false, "https://app.openpost.test")
	handler.SetProviderReadiness(oauthConnectionReadiness(
		t,
		&oauthReadinessLedger{control: providerreadiness.RuntimeControlStateEnabled, approved: true},
		platform.AppConfig{Provider: "x", ClientID: "x-app"},
		platform.AppConfig{Provider: "threads", ClientID: "threads-app"},
	))
	handler.GetAuthURL(api)
	start := func(provider string) (int, string) {
		response := oauthSelectionRequest(t, e, http.MethodGet, "/api/v1/accounts/"+provider+"/auth-url?workspace_id=ws-1", nil, true)
		return response.Code, response.Body.String()
	}

	handler.SetEntitlement(entitlements.NewStaticService(entitlements.PlanSnapshot{
		PlanID: "free", Limits: map[entitlements.LimitKey]int64{entitlements.LimitSocialAccounts: 3, entitlements.LimitPlatformX: 0},
	}))
	code, body := start("x")
	require.Equal(t, http.StatusPaymentRequired, code, body)
	require.Contains(t, body, "X is not part of this plan. Upgrade the plan to connect an X account.")
	code, body = start("threads")
	require.Equal(t, http.StatusOK, code, body)

	handler.SetEntitlement(entitlements.NewStaticService(entitlements.PlanSnapshot{
		PlanID: "founder", Limits: map[entitlements.LimitKey]int64{entitlements.LimitSocialAccounts: 5},
	}))
	// The test adapter is not X's own, so the start stops later for that
	// reason; what matters here is that the plan no longer stops it.
	code, body = start("x")
	require.NotEqual(t, http.StatusPaymentRequired, code, body)
	require.NotContains(t, body, "X is not part of this plan")
}
