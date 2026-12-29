package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/providerreadiness"
	"github.com/stretchr/testify/require"
)

// awayLedger is a readiness ledger whose database can be away.
type awayLedger struct {
	oauthReadinessLedger
	away bool
}

func (l *awayLedger) EffectiveRuntimeControl(ctx context.Context, subject providerreadiness.Subject, now time.Time) (providerreadiness.RuntimeControl, error) {
	if l.away {
		return providerreadiness.RuntimeControl{}, errors.New("the database is away")
	}
	return l.oauthReadinessLedger.EffectiveRuntimeControl(ctx, subject, now)
}

// openPlatformsHandler has an app for every named platform; "chosen" may also
// connect the limited ones.
func openPlatformsHandler(t *testing.T, ledger providerreadiness.Ledger, limited []string, names ...string) *OAuthHandler {
	t.Helper()
	apps, adapters := make([]platform.AppConfig, 0, len(names)), map[string]platform.Adapter{}
	for _, name := range names {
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
	handler := NewOAuthHandler(nil, nil, adapters, testAuthenticator{}, false, "https://app.openpost.test")
	handler.SetProviderReadiness(providerreadiness.NewService(ledger, providerreadiness.ServiceOptions{
		Configurations: catalog, DefaultControl: providerreadiness.RuntimeControlStateEnabled,
		LimitedProviders:  limited,
		MayConnectLimited: func(ctx context.Context) bool { return middleware.GetUserID(ctx) == "chosen" },
	}))
	return handler
}

func TestOpenPlatformsAreTheOnesEverybodyCanConnect(t *testing.T) {
	t.Parallel()
	ledger := &oauthReadinessLedger{control: providerreadiness.RuntimeControlStateEnabled}
	handler := openPlatformsHandler(t, ledger, []string{"tiktok"}, "x", "tiktok", "googlebusiness", "youtube")

	chosen := context.WithValue(t.Context(), middleware.UserIDKey, "chosen")
	require.True(t, slices.ContainsFunc(handler.providerAvailability(chosen), func(info ProviderInfo) bool {
		return info.Platform == "tiktok" && info.Configured
	}), "the reviewer can connect it")
	list := handler.OpenPlatforms()(chosen)
	require.NotContains(t, list, "tiktok", "but not everybody, whoever asks first")
	require.NotContains(t, list, "googlebusiness", "the hosted service does not offer it yet")
	require.NotContains(t, list, "instagram", "it has no app")
	require.Less(t, slices.Index(list, "youtube"), slices.Index(list, "x"), "in the order to show them: %v", list)
	require.Contains(t, list, "youtube")
}

func TestOpenPlatformsAreRememberedAndRenewed(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ledger := &awayLedger{oauthReadinessLedger: oauthReadinessLedger{control: providerreadiness.RuntimeControlStateEnabled}}
		handler := openPlatformsHandler(t, ledger, nil, "youtube")
		reads := 0
		open := &openPlatforms{read: func(ctx context.Context) ([]string, bool) {
			reads++
			return handler.readOpenPlatforms(ctx)
		}}
		later := func() []string {
			time.Sleep(openPlatformsKeepFor)
			open.current(t.Context())
			synctest.Wait()
			return open.current(t.Context())
		}

		require.Contains(t, open.current(t.Context()), "youtube")
		require.Contains(t, open.current(t.Context()), "youtube")
		require.Equal(t, 1, reads, "a visitor's first request does not ask the database again")

		ledger.away = true
		require.Contains(t, later(), "youtube", "a database that is briefly away closes nothing")
		require.Equal(t, 2, reads)

		ledger.away = false
		ledger.setControl(providerreadiness.RuntimeControlStateDisabled)
		require.Empty(t, later(), "a platform that was closed leaves within a minute or two")
	})
}

func TestBootstrapNamesTheOpenPlatformsBeforeAnybodySignsIn(t *testing.T) {
	t.Parallel()
	bootstrap := func(set func(*AppBootstrapHandler)) map[string]any {
		t.Helper()
		e := echo.New()
		api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
		handler := NewAppBootstrapHandler(nil, testAuthenticator{}, AccountPolicy{}, nil)
		set(handler)
		handler.RegisterRoutes(api)
		response := getAppBootstrap(t, e, "")
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var body map[string]any
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
		require.Equal(t, false, body["authenticated"])
		return body
	}

	body := bootstrap(func(handler *AppBootstrapHandler) {
		handler.SetOpenPlatforms(func(context.Context) []string { return []string{"youtube", "bluesky"} })
	})
	require.Equal(t, []any{"youtube", "bluesky"}, body["platforms"], "names and nothing else")
	require.NotContains(t, bootstrap(func(*AppBootstrapHandler) {}), "platforms", "a self-hosted server does not tell strangers what it has set up")
}

// The list of the web app says which platforms the hosted service lets customers
// connect. One that is added there alone would never reach the phone app.
func TestTheHostedPlatformsAreThoseOfTheWebApp(t *testing.T) {
	t.Parallel()
	require.ElementsMatch(t, webPlatformSet(t, "hostedPlatforms"), hostedPlatforms)
}

// A platform nobody has sent a real post through yet is not named to anybody,
// and the hosted service lets only its own people connect it.
func TestPlatformsNotTriedYetAreLeftOutAndLimited(t *testing.T) {
	t.Parallel()
	unsupported := webPlatformSet(t, "hostedUnsupported")
	require.ElementsMatch(t, unsupported, slices.Collect(maps.Keys(hostedUnsupported)))

	deployment, err := os.ReadFile("../../../../../deploy/postcc-cloudflare/wrangler.jsonc")
	require.NoError(t, err)
	setting := regexp.MustCompile(`"OPENPOST_LIMITED_PROVIDERS": "([a-z,]+)"`).FindSubmatch(deployment)
	require.NotNil(t, setting)
	limited := strings.Split(string(setting[1]), ",")
	require.Subset(t, limited, unsupported)
	require.NoError(t, providerreadiness.ValidateLimitedProviders(limited))
}

// webPlatformSet reads a set of platform names from the web app's source.
func webPlatformSet(t *testing.T, name string) []string {
	t.Helper()
	source, err := os.ReadFile("../../../../web/src/lib/components/account-presentation.ts")
	require.NoError(t, err)
	set := regexp.MustCompile(`(?s)const ` + name + ` = new Set\(\[(.*?)\]\)`).FindSubmatch(source)
	require.NotNil(t, set)
	quoted := regexp.MustCompile(`'([a-z]+)'`).FindAllSubmatch(set[1], -1)
	names := make([]string, 0, len(quoted))
	for _, name := range quoted {
		names = append(names, string(name[1]))
	}
	return names
}
