package handlers

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/crypto"
	"github.com/openpost/backend/internal/services/providerreadiness"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

func TestLimitedProviderIsOfferedToAndConnectedByChosenMembersOnly(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	insertOAuthReadinessWorkspaceMember(t, db)
	chosen := true
	app := platform.AppConfig{
		Provider: "facebook", ClientID: "facebook-app",
		RedirectURI: "https://app.openpost.test/api/v1/accounts/facebook/callback",
	}
	catalog, err := providerreadiness.NewConfigurationCatalog(providerreadiness.RuntimeApps(
		[]platform.AppConfig{app}, providerreadiness.ConfigurationSourceEnvironment, providerreadiness.ProviderEnvironmentDevelopment,
	))
	require.NoError(t, err)
	handler := NewOAuthHandler(db, crypto.NewTokenEncryptor("0123456789abcdef0123456789abcdef"), map[string]platform.Adapter{
		"facebook": &selectionTestAdapter{},
	}, testAuthenticator{}, false, "https://app.openpost.test")
	handler.SetProviderReadiness(providerreadiness.NewService(
		&oauthReadinessLedger{control: providerreadiness.RuntimeControlStateEnabled},
		providerreadiness.ServiceOptions{
			Configurations: catalog, DefaultControl: providerreadiness.RuntimeControlStateEnabled,
			LimitedProviders:  []string{"facebook"},
			MayConnectLimited: func(ctx context.Context) bool { return chosen && middleware.GetUserID(ctx) == "user-1" },
		},
	))
	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	handler.ListProviders(api)
	handler.GetAuthURL(api)
	handler.Callback(api)

	listed := func() ProviderInfo {
		t.Helper()
		response := oauthSelectionRequest(t, e, http.MethodGet, "/api/v1/accounts/providers", nil, true)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var infos []ProviderInfo
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &infos))
		for _, info := range infos {
			if info.Platform == "facebook" {
				return info
			}
		}
		require.Fail(t, "facebook is not listed")
		return ProviderInfo{}
	}
	start := func() (int, string) {
		t.Helper()
		response := oauthSelectionRequest(t, e, http.MethodGet, "/api/v1/accounts/facebook/auth-url?workspace_id=ws-1", nil, true)
		var body struct {
			URL string `json:"url"`
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
		target, err := url.Parse(body.URL)
		require.NoError(t, err)
		return response.Code, target.Query().Get("state")
	}
	comeBack := func(state string) url.Values {
		t.Helper()
		response := oauthSelectionRequest(t, e, http.MethodGet, "/api/v1/accounts/facebook/callback?code=provider-code&state="+url.QueryEscape(state), nil, true)
		target, err := url.Parse(response.Header().Get("Location"))
		require.NoError(t, err)
		return target.Query()
	}

	require.Equal(t, providerStatusAvailable, listed().Status)
	code, state := start()
	require.Equal(t, http.StatusOK, code)
	require.NotEmpty(t, comeBack(state).Get("connection_id"))

	_, begunBefore := start()
	chosen = false
	other := listed()
	require.Equal(t, providerStatusNeedsConfiguration, other.Status)
	require.False(t, other.Configured)
	code, _ = start()
	require.Equal(t, http.StatusConflict, code)
	require.Empty(t, comeBack(begunBefore).Get("connection_id"), "a connection begun earlier cannot be finished either")
}

func TestTheHostedMCPCatalogNamesAnUnsupportedPlatformOnlyToWhomItIsOpen(t *testing.T) {
	t.Parallel()
	srv := newMCPTestServer(t)
	limited := []string{"tiktok", "facebook"}
	apps := make([]platform.AppConfig, 0, len(limited))
	for _, name := range limited {
		apps = append(apps, platform.AppConfig{
			Provider: name, ClientID: name + "-app",
			RedirectURI: "https://app.openpost.test/api/v1/accounts/" + name + "/callback",
		})
	}
	catalog, err := providerreadiness.NewConfigurationCatalog(providerreadiness.RuntimeApps(
		apps, providerreadiness.ConfigurationSourceEnvironment, providerreadiness.ProviderEnvironmentDevelopment,
	))
	require.NoError(t, err)
	chosen := ""
	srv.handler.SetProviderCatalog(map[string]platform.Adapter{
		"tiktok": &selectionTestAdapter{}, "facebook": &selectionTestAdapter{},
	}, false)
	srv.handler.SetProviderReadiness(providerreadiness.NewService(
		&oauthReadinessLedger{control: providerreadiness.RuntimeControlStateEnabled},
		providerreadiness.ServiceOptions{
			Configurations: catalog, DefaultControl: providerreadiness.RuntimeControlStateEnabled,
			LimitedProviders:  limited,
			MayConnectLimited: func(ctx context.Context) bool { return chosen != "" && middleware.GetUserID(ctx) == chosen },
		},
	))
	// The words for the assistant, and the platforms in the data beside them.
	read := func() (string, []string) {
		t.Helper()
		result, ok := srv.handler.listProviderCatalog(t.Context(), "user-1").(map[string]any)
		require.True(t, ok)
		providers := result["structuredContent"].(map[string]any)["providers"].([]ProviderInfo)
		names := make([]string, 0, len(providers))
		for _, provider := range providers {
			names = append(names, provider.Platform)
		}
		return result["content"].([]mcpContent)[0].Text, names
	}

	text, names := read()
	require.Contains(t, text, "TikTok", "a self-hosted server can set it up")
	require.Contains(t, names, "tiktok")

	srv.handler.SetHosted(true)
	text, names = read()
	require.NotContains(t, text, "TikTok")
	require.NotContains(t, names, "tiktok")
	require.Contains(t, text, "Facebook", "the others are still named")

	chosen = "user-1"
	text, names = read()
	require.Contains(t, text, "TikTok", "the platform's reviewer still finds it")
	require.Contains(t, names, "tiktok")
}

// The two lists of the API and the readiness tool of the assistant follow the
// same rule as the catalog above, and they know which accounts a workspace has.
func TestTheHostedServiceNamesAnUnsupportedPlatformOnlyToWhomItIsOpenOrConnected(t *testing.T) {
	t.Parallel()
	srv := newMCPTestServer(t)
	unsupported := slices.Sorted(maps.Keys(hostedUnsupported))
	limited := append([]string{"facebook"}, unsupported...)
	apps := make([]platform.AppConfig, 0, len(limited))
	adapters := map[string]platform.Adapter{}
	for _, name := range limited {
		apps = append(apps, platform.AppConfig{
			Provider: name, ClientID: name + "-app",
			RedirectURI: "https://app.openpost.test/api/v1/accounts/" + name + "/callback",
		})
		adapters[name] = &selectionTestAdapter{}
	}
	catalog, err := providerreadiness.NewConfigurationCatalog(providerreadiness.RuntimeApps(
		apps, providerreadiness.ConfigurationSourceEnvironment, providerreadiness.ProviderEnvironmentDevelopment,
	))
	require.NoError(t, err)
	chosen := false
	readiness := providerreadiness.NewService(
		&oauthReadinessLedger{control: providerreadiness.RuntimeControlStateEnabled},
		providerreadiness.ServiceOptions{
			Configurations: catalog, DefaultControl: providerreadiness.RuntimeControlStateEnabled,
			LimitedProviders:  limited,
			MayConnectLimited: func(ctx context.Context) bool { return chosen && middleware.GetUserID(ctx) == "user-1" },
		},
	)
	srv.handler.SetProviderCatalog(adapters, false)
	srv.handler.SetProviderReadiness(readiness)
	accounts := NewOAuthHandler(srv.db, crypto.NewTokenEncryptor("0123456789abcdef0123456789abcdef"), adapters, testAuthenticator{}, false, "https://app.openpost.test")
	accounts.SetProviderReadiness(readiness)
	status := NewProviderReadinessHandler(srv.db, testAuthenticator{}, readiness, adapters)
	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	accounts.ListProviders(api)
	status.RegisterRoutes(api)

	get := func(path string, out any) {
		t.Helper()
		response := oauthSelectionRequest(t, e, http.MethodGet, "/api/v1"+path, nil, true)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), out))
	}
	providerNames := func(path string) []string {
		t.Helper()
		var infos []ProviderInfo
		get(path, &infos)
		names := make([]string, 0, len(infos))
		for _, info := range infos {
			names = append(names, info.Platform)
		}
		return names
	}
	readinessNames := func(items []ProviderReadinessItem) []string {
		names := make([]string, 0, len(items))
		for _, item := range items {
			names = append(names, item.Provider)
		}
		return names
	}
	// want holds for each place that knows the workspace; elsewhere for the one that does not.
	check := func(want, elsewhere []string, why string) {
		t.Helper()
		var body struct {
			Providers []ProviderReadinessItem `json:"providers"`
		}
		get("/provider-readiness?workspace_id=ws-1", &body)
		result, rpcErr := srv.handler.providerReadiness(t.Context(), "user-1", map[string]any{"workspace_id": "ws-1"})
		require.Nil(t, rpcErr)
		tool := result.(map[string]any)["structuredContent"].(map[string]any)["providers"].([]ProviderReadinessItem)
		for place, seen := range map[string]struct{ names, want []string }{
			"GET /accounts/providers of a workspace": {providerNames("/accounts/providers?workspace_id=ws-1"), want},
			"GET /accounts/providers":                {providerNames("/accounts/providers"), elsewhere},
			"GET /provider-readiness":                {readinessNames(body.Providers), want},
			"get_provider_readiness":                 {readinessNames(tool), want},
		} {
			require.Contains(t, seen.names, "facebook", "%s: %s", why, place)
			named := slices.DeleteFunc(seen.names, func(name string) bool { return !hostedUnsupported[name] })
			require.ElementsMatch(t, seen.want, named, "%s: %s", why, place)
		}
	}

	check(unsupported, unsupported, "a self-hosted server can set them up")

	srv.handler.SetHosted(true)
	accounts.SetHosted(true)
	status.SetHosted(true)
	check(nil, nil, "somebody it is not open to")

	chosen = true
	check(unsupported, unsupported, "somebody it is open to")

	chosen = false
	account := &models.SocialAccount{
		ID: "tumblr-1", WorkspaceID: "ws-1", Slug: "tumblr-1", Platform: "tumblr",
		AccountID: "ana", AccessTokenEnc: []byte("token"), IsActive: true,
	}
	_, err = srv.db.NewInsert().Model(account).Exec(t.Context())
	require.NoError(t, err)
	check([]string{"tumblr"}, nil, "a workspace with an account there")

	_, err = srv.db.NewUpdate().Model(account).Set("workspace_id = ?", "ws-2").WherePK().Exec(t.Context())
	require.NoError(t, err)
	check(nil, nil, "the account of another workspace")
}
