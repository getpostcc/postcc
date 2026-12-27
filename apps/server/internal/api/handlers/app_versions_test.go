package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/config"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/appversions"
	"github.com/stretchr/testify/require"
)

type versionNumbers map[string]string

func (n versionNumbers) LiveValues(context.Context) (map[string]string, error) {
	if n == nil {
		return nil, errors.New("the database is away")
	}
	return n, nil
}

func TestAnOutdatedAppKeepsItsDraftAndPublishesOnceItIsUpdated(t *testing.T) {
	t.Parallel()
	server := newOutboxServer(t)
	server.echo.Use(RefuseOutdatedApps(appversions.NewService(versionNumbers{
		config.AppIOSMinVersion: "1.2.0", config.AppAndroidMinVersion: "3.0.0",
	})))
	publish := func(version string, publication PublicationResponse) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"expected_revision":%d}`, publication.Revision)
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/publications/"+publication.ID+"/publish-now", strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer phone-1")
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Idempotency-Key", "publish-1")
		request.Header.Set("X-PostCC-App", version)
		response := httptest.NewRecorder()
		server.echo.ServeHTTP(response, request)
		return response
	}
	draft := server.create("phone-1", "outbox-1")

	refused := publish("ios/1.1.9", draft)
	require.Equal(t, http.StatusUpgradeRequired, refused.Code, refused.Body.String())
	var problem struct {
		Code string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(refused.Body.Bytes(), &problem))
	require.Equal(t, "app_outdated", problem.Code)
	require.Zero(t, server.publishJobs(draft.ID))
	var kept models.Publication
	require.NoError(t, server.db.NewSelect().Model(&kept).Where("id = ?", draft.ID).Scan(t.Context()))
	require.Equal(t, "Written on a train", kept.SourceText)
	require.Equal(t, draft.Revision, kept.Revision)

	published := publish("ios/1.2.0", draft)
	require.Equal(t, http.StatusOK, published.Code, published.Body.String())
	require.EqualValues(t, 1, server.publishJobs(draft.ID))
}

func TestOnlyChangesFromAnOutdatedAppAreRefused(t *testing.T) {
	t.Parallel()
	e := echo.New()
	e.Use(RefuseOutdatedApps(appversions.NewService(versionNumbers{config.AppIOSMinVersion: "2.0"})))
	e.Any("/*", func(c echo.Context) error { return c.NoContent(http.StatusNoContent) })
	for _, check := range []struct {
		request, app string
		want         int
	}{
		{"POST /api/v1/publications", "ios/1.9.9", http.StatusUpgradeRequired},
		{"PATCH /api/v1/publications/p-1", "ios/1", http.StatusUpgradeRequired},
		{"PUT /api/v1/notifications/preferences", "ios/1.9.9", http.StatusUpgradeRequired},
		{"DELETE /api/v1/accounts/a-1", "IOS/1.9.9", http.StatusUpgradeRequired},
		{"POST /api/v1/media/upload", "ios/1.9.9", http.StatusUpgradeRequired},
		{"POST /api/v1/auth/register", "ios/1.9.9", http.StatusUpgradeRequired},
		{"POST /api/v1/auth/login-as-somebody", "ios/1.9.9", http.StatusUpgradeRequired},
		{"GET /api/v1/accounts/x/auth-url", "ios/1.9.9", http.StatusUpgradeRequired},

		{"GET /api/v1/publications", "ios/1.9.9", http.StatusNoContent},
		{"GET /api/v1/accounts", "ios/1.9.9", http.StatusNoContent},
		{"POST /api/v1/auth/login", "ios/1.9.9", http.StatusNoContent},
		{"POST /api/v1/auth/login/totp", "ios/1.9.9", http.StatusNoContent},
		{"POST /api/v1/auth/session/renew", "ios/1.9.9", http.StatusNoContent},
		{"POST /api/v1/auth/logout", "ios/1.9.9", http.StatusNoContent},
		{"DELETE /api/v1/notifications/devices/d-1", "ios/1.9.9", http.StatusNoContent},

		{"POST /api/v1/publications", "ios/2.0.0", http.StatusNoContent},
		{"POST /api/v1/publications", "ios/2.0", http.StatusNoContent},
		{"POST /api/v1/publications", "ios/10.0", http.StatusNoContent},
		{"POST /api/v1/publications", "android/1.0", http.StatusNoContent},
		{"POST /api/v1/publications", "", http.StatusNoContent},
		{"POST /api/v1/publications", "web/1.0", http.StatusNoContent},
		{"POST /api/v1/publications", "ios", http.StatusNoContent},
		{"POST /api/v1/publications", "ios/latest", http.StatusNoContent},
		{"POST /api/v1/publications", "ios/1.9.9.9.9.9", http.StatusNoContent},
		{"POST /api/v1/publications", "ios/99999999999999999999", http.StatusNoContent},
		{"POST /mcp", "ios/1.9.9", http.StatusNoContent},
	} {
		method, path, _ := strings.Cut(check.request, " ")
		request := httptest.NewRequestWithContext(t.Context(), method, path, nil)
		request.Header.Set("X-PostCC-App", check.app)
		response := httptest.NewRecorder()
		e.ServeHTTP(response, request)
		require.Equal(t, check.want, response.Code, "%s from %q", check.request, check.app)
	}
}

func TestBootstrapTellsTheAppItsVersions(t *testing.T) {
	t.Parallel()
	for name, check := range map[string]struct {
		versions *appversions.Service
		want     string
	}{
		"set": {appversions.NewService(versionNumbers{
			config.AppIOSMinVersion: "1.2.0", config.AppIOSLatestVersion: "1.4.0", config.AppAndroidMinVersion: "1.3", config.AppAndroidLatestVersion: "1.1",
		}), `{"ios":{"minimum":"1.2.0","latest":"1.4.0"},"android":{"minimum":"1.3","latest":"1.3"}}`},
		"not set": {appversions.NewService(versionNumbers{}), `{"ios":{"minimum":"","latest":""},"android":{"minimum":"","latest":""}}`},
		"away":    {appversions.NewService(versionNumbers(nil)), `{"ios":{"minimum":"","latest":""},"android":{"minimum":"","latest":""}}`},
		"none":    {nil, `{"ios":{"minimum":"","latest":""},"android":{"minimum":"","latest":""}}`},
	} {
		e := echo.New()
		api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
		handler := NewAppBootstrapHandler(nil, phoneAuthenticator{}, AccountPolicy{}, nil)
		handler.SetAppVersions(check.versions)
		handler.RegisterRoutes(api)
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/app/bootstrap", nil)
		response := httptest.NewRecorder()
		e.ServeHTTP(response, request)
		require.Equal(t, http.StatusOK, response.Code, name)
		var body struct {
			AppVersions json.RawMessage `json:"app_versions"`
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
		require.JSONEq(t, check.want, string(body.AppVersions), name)
	}
}
