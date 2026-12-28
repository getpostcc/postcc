package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/openpost/backend/internal/appclient"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/account_saver"
	"github.com/openpost/backend/internal/services/auth"
	"github.com/openpost/backend/internal/services/crypto"
	"github.com/openpost/backend/internal/services/milestones"
	"github.com/openpost/backend/internal/services/milestones/milestonestest"
	"github.com/openpost/backend/internal/services/sessions"
	"github.com/openpost/backend/internal/services/workspaceaccess"
	"github.com/stretchr/testify/require"
)

// A new account goes from signing up to its first published post on a phone and
// adds one to every step, however often a step is repeated.
func TestANewPersonIsCountedOnceAtEveryStep(t *testing.T) {
	t.Parallel()
	server := newOutboxServer(t)
	authService := auth.NewService("test-secret")
	handler := NewAuthHandler(server.db, authService, phoneAuthenticator{}, nil, nil, false)
	handler.SetSessionService(sessions.NewService(server.db))
	api := humaecho.NewV4WithGroup(server.echo, server.echo.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	handler.Register(api)
	body, err := json.Marshal(map[string]any{"email": "new@example.com", "password": "password-1234"})
	require.NoError(t, err)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/auth/register", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-PostCC-App", "ios/1.2.0")
	response := httptest.NewRecorder()
	server.echo.ServeHTTP(response, request)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var person models.User
	require.NoError(t, server.db.NewSelect().Model(&person).Where("email = ?", "new@example.com").Scan(t.Context()))
	require.Equal(t, map[string]string{"signed_up": "ios 1.2.0"}, milestonestest.Of(t, server.db, person.ID))

	// The rest happens in the workspace of the shared fixture, whose person
	// takes over the new account's sign-up.
	_, err = server.db.ExecContext(t.Context(), "UPDATE user_milestones SET user_id = 'user-1' WHERE user_id = ?", person.ID)
	require.NoError(t, err)
	saver := account_saver.NewAccountSaver(server.db, crypto.NewTokenEncryptor("test-secret-key-for-testing-only"))
	phone := appclient.NewContext(t.Context(), appclient.Client{Platform: appclient.IOS, Version: "1.2.0"})
	for _, id := range []string{"channel-1", "channel-2"} {
		_, err = saver.SaveAccountFromInput(phone, account_saver.SaveAccountInput{
			Actor:  workspaceaccess.ActorFacts{UserID: "user-1"},
			UserID: "user-1", WorkspaceID: "ws-1", PlatformName: "mastodon", AccountID: id, AccountUsername: id,
			InstanceURL: "https://social.example", Token: &platform.TokenResult{AccessToken: "token"},
		})
		require.NoError(t, err)
	}
	post := server.create("phone-1", "outbox-1")
	server.create("browser", "outbox-2")
	for _, key := range []string{"publish-1", "publish-1"} {
		published := server.send("phone-1", key, "/"+post.ID+"/publish-now", map[string]any{"expected_revision": post.Revision})
		require.Equal(t, http.StatusOK, published.Code, published.Body.String())
	}
	require.Equal(t, map[string]string{
		"signed_up": "ios 1.2.0", "connected_account": "ios 1.2.0", "wrote_post": "ios 1.0.0", "published": "ios 1.0.0 ...",
	}, milestonestest.Of(t, server.db, "user-1"))
	for range 2 {
		milestones.Reach(t.Context(), server.db, "user-1", milestones.Published)
		milestones.Reach(t.Context(), server.db, "user-1", milestones.StartedTrial)
	}

	admin := NewInstanceAdminHandler(server.db, browserSessionTestAuthenticator(), authService, sessions.NewService(server.db), "https://app.example.test")
	admin.RegisterRoutes(humaecho.NewV4WithGroup(server.echo, server.echo.Group("/admin-api"), huma.DefaultConfig("Test", "1.0.0")))
	_, err = server.db.NewUpdate().Model((*models.User)(nil)).Set("is_admin = TRUE").Where("id = ?", "user-1").Exec(t.Context())
	require.NoError(t, err)
	summary := jsonRequest(t, server.echo, http.MethodGet, "/admin-api/admin/milestones?weeks=1", nil, "web-token")
	require.Equal(t, http.StatusOK, summary.Code, summary.Body.String())
	var out InstanceMilestonesResponse
	require.NoError(t, json.Unmarshal(summary.Body.Bytes(), &out))
	require.Len(t, out.Cohorts, 1)
	week, err := time.Parse(time.DateOnly, out.Cohorts[0].WeekStart)
	require.NoError(t, err)
	require.Equal(t, time.Monday, week.Weekday())
	out.Cohorts[0].WeekStart = ""
	require.Equal(t, InstanceMilestoneCohort{
		Client: "ios", SignedUp: 1, ConnectedAccount: 1, WrotePost: 1, StartedTrial: 1, Published: 1,
	}, out.Cohorts[0])
}

func TestOnlyAnAdministratorSeesTheSteps(t *testing.T) {
	t.Parallel()
	person := newInstanceAdminTestServer(t, false, browserSessionTestAuthenticator())
	require.Equal(t, http.StatusForbidden, person.get(t, "/api/v1/admin/milestones", "web-token").Code)
	token := newInstanceAdminTestServer(t, true, unboundCLIFullTestAuthenticator())
	require.Equal(t, http.StatusForbidden, token.get(t, "/api/v1/admin/milestones", "web-token").Code)
	admin := newInstanceAdminTestServer(t, true, browserSessionTestAuthenticator())
	response := admin.get(t, "/api/v1/admin/milestones", "web-token")
	require.Equal(t, http.StatusOK, response.Code)
	require.JSONEq(t, `{"cohorts":[]}`, dropSchema(t, response.Body.Bytes()))
	require.Equal(t, http.StatusUnprocessableEntity, admin.get(t, "/api/v1/admin/milestones?weeks=53", "web-token").Code)
}

func dropSchema(t *testing.T, body []byte) string {
	t.Helper()
	var fields map[string]any
	require.NoError(t, json.Unmarshal(body, &fields))
	delete(fields, "$schema")
	rest, err := json.Marshal(fields)
	require.NoError(t, err)
	return string(rest)
}
