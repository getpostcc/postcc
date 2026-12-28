package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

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
	"github.com/uptrace/bun"
)

// tokenIsUserAuthenticator signs in the user a bearer token names.
type tokenIsUserAuthenticator struct{}

func (tokenIsUserAuthenticator) AuthenticateBearer(_ context.Context, token string) (*middleware.Principal, error) {
	if !strings.HasPrefix(token, "user-") {
		return nil, errors.New("invalid token")
	}
	return &middleware.Principal{UserID: token, SessionID: "session-" + token}, nil
}

type appConnectionServer struct {
	t        *testing.T
	echo     *echo.Echo
	db       *bun.DB
	platform string
}

func newAppConnectionServer(t *testing.T, platformName string, adapter platform.Adapter) *appConnectionServer {
	t.Helper()
	server := &appConnectionServer{t: t, echo: echo.New(), db: testdb.New(t), platform: platformName}
	seedOAuthTestWorkspace(t, server.db)
	seedHandlerUsers(t, server.db, "user-1", "user-2")
	for _, userID := range []string{"user-1", "user-2"} {
		_, err := server.db.NewInsert().Model(&models.WorkspaceMember{
			WorkspaceID: "ws-1", UserID: userID, Role: models.WorkspaceRoleAdmin,
		}).Exec(t.Context())
		require.NoError(t, err)
	}
	api := humaecho.NewV4WithGroup(server.echo, server.echo.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	handler := NewOAuthHandler(server.db, crypto.NewTokenEncryptor("0123456789abcdef0123456789abcdef"),
		map[string]platform.Adapter{platformName: adapter}, tokenIsUserAuthenticator{}, false, "https://app.openpost.test")
	handler.SetProviderReadiness(oauthConnectionReadiness(
		t,
		&oauthReadinessLedger{control: providerreadiness.RuntimeControlStateEnabled, approved: true},
		platform.AppConfig{Provider: platformName, ClientID: platformName + "-app"},
	))
	handler.SetPublicURL("https://app.example.test")
	handler.GetAuthURL(api)
	handler.Callback(api)
	handler.CompleteAppConnection(api)
	return server
}

// start asks for the provider's page as user-1 and returns its state.
func (s *appConnectionServer) start(extra string) string {
	s.t.Helper()
	response := jsonRequest(s.t, s.echo, http.MethodGet, "/api/v1/accounts/"+s.platform+"/auth-url?workspace_id=ws-1&client=app"+extra, nil, "user-1")
	require.Equal(s.t, http.StatusOK, response.Code, response.Body.String())
	var out struct {
		URL string `json:"url"`
	}
	require.NoError(s.t, json.Unmarshal(response.Body.Bytes(), &out))
	parsed, err := url.Parse(out.URL)
	require.NoError(s.t, err)
	return parsed.Query().Get("state")
}

// providerReturns plays the provider sending the signed-out phone browser back,
// and reads the address the app is opened with.
func (s *appConnectionServer) providerReturns(query url.Values) url.Values {
	s.t.Helper()
	response := jsonRequest(s.t, s.echo, http.MethodGet, "/api/v1/accounts/"+s.platform+"/callback?"+query.Encode(), nil, "")
	require.Equal(s.t, http.StatusTemporaryRedirect, response.Code, response.Body.String())
	rest, found := strings.CutPrefix(response.Header().Get("Location"), "https://app.example.test/app/return?")
	require.True(s.t, found, response.Header().Get("Location"))
	values, err := url.ParseQuery(rest)
	require.NoError(s.t, err)
	require.Equal(s.t, s.platform, values.Get("platform"))
	require.Equal(s.t, "channel", values.Get("for"))
	values.Del("for")
	return values
}

func (s *appConnectionServer) complete(connectionID, token string) (int, map[string]any) {
	s.t.Helper()
	response := jsonRequest(s.t, s.echo, http.MethodPost, "/api/v1/accounts/app-connections", map[string]string{"connection_id": connectionID}, token)
	var out map[string]any
	require.NoError(s.t, json.Unmarshal(response.Body.Bytes(), &out))
	return response.Code, out
}

func (s *appConnectionServer) accounts() int {
	s.t.Helper()
	count, err := s.db.NewSelect().Model((*models.SocialAccount)(nil)).Count(s.t.Context())
	require.NoError(s.t, err)
	return int(count)
}

func TestAppConnectsAnAccountThroughASignedOutBrowser(t *testing.T) {
	t.Parallel()
	server := newAppConnectionServer(t, "threads", &directOAuthTestAdapter{})
	returned := server.providerReturns(url.Values{"code": {"provider-code"}, "state": {server.start("")}})
	require.Equal(t, "authorized", returned.Get("status"))
	require.NotContains(t, returned.Encode(), "provider-code")
	require.Zero(t, server.accounts(), "the browser connects nothing by itself")

	code, out := server.complete(returned.Get("connection_id"), "user-1")
	require.Equal(t, http.StatusOK, code, out)
	require.Equal(t, "connected", out["status"])
	require.Equal(t, "ws-1", out["workspace_id"])
	require.Len(t, out["account_ids"], 1)
	require.Equal(t, 1, server.accounts())

	code, _ = server.complete(returned.Get("connection_id"), "user-1")
	require.Equal(t, http.StatusBadRequest, code, "a connection is finished once")
}

func TestAppChoosesAnAccountWhenTheNetworkOffersSeveral(t *testing.T) {
	t.Parallel()
	server := newAppConnectionServer(t, "facebook", &selectionTestAdapter{})
	returned := server.providerReturns(url.Values{"code": {"provider-code"}, "state": {server.start("")}})
	code, out := server.complete(returned.Get("connection_id"), "user-1")
	require.Equal(t, http.StatusOK, code, out)
	require.Equal(t, "selection_required", out["status"])
	var pending models.OAuthAccountSelection
	require.NoError(t, server.db.NewSelect().Model(&pending).Where("id = ?", out["connection_id"]).Scan(t.Context()))
	require.Equal(t, "user-1", pending.UserID)
}

// Should another app ever read the whole address, it can do nothing with it. A
// person can also send their own authorization link to somebody else.
func TestTheReturnAddressIsUselessToAnyoneElse(t *testing.T) {
	t.Parallel()
	server := newAppConnectionServer(t, "threads", &directOAuthTestAdapter{})
	state := server.start("")
	returned := server.providerReturns(url.Values{"code": {"provider-code"}, "state": {state}})
	claim := returned.Get("connection_id")

	response := jsonRequest(t, server.echo, http.MethodPost, "/api/v1/accounts/app-connections", map[string]string{"connection_id": claim}, "")
	require.Equal(t, http.StatusUnauthorized, response.Code, "it is no credential")
	code, _ := server.complete(claim, "user-2")
	require.Equal(t, http.StatusBadRequest, code, "another member of the same workspace cannot use it")
	require.NotContains(t, returned.Encode(), state)
	code, _ = server.complete(state+state, "user-1")
	require.Equal(t, http.StatusBadRequest, code, "what the starter already knew is not enough")
	require.Zero(t, server.accounts())
}

func TestAppLearnsHowAConnectionFailed(t *testing.T) {
	t.Parallel()
	server := newAppConnectionServer(t, "youtube", &selectionTestAdapter{listErr: platform.ErrNoYouTubeChannel})

	returned := server.providerReturns(url.Values{"error": {"access_denied"}, "state": {server.start("")}})
	require.Equal(t, url.Values{"platform": {"youtube"}, "status": {"cancelled"}}, returned)

	returned = server.providerReturns(url.Values{"error": {"server_error"}, "error_description": {"private detail"}, "state": {server.start("")}})
	require.Equal(t, url.Values{"platform": {"youtube"}, "status": {"failed"}, "reason": {"authorization_failed"}}, returned)

	returned = server.providerReturns(url.Values{"code": {"provider-code"}, "state": {server.start("")}})
	code, out := server.complete(returned.Get("connection_id"), "user-1")
	require.Equal(t, http.StatusOK, code, out)
	require.Equal(t, "failed", out["status"])
	require.Equal(t, "youtube_no_channel", out["reason"])
}

// A state that ran out, was used or never existed still leads back to the app:
// the signed-out browser has nothing to offer the person.
func TestALateOrRepeatedAnswerStillOpensTheApp(t *testing.T) {
	t.Parallel()
	server := newAppConnectionServer(t, "threads", &directOAuthTestAdapter{})
	expired := url.Values{"platform": {"threads"}, "status": {"failed"}, "reason": {"expired"}}

	state := server.start("")
	answer := url.Values{"code": {"provider-code"}, "state": {state}}
	require.Equal(t, "authorized", server.providerReturns(answer).Get("status"))
	require.Equal(t, expired, server.providerReturns(answer), "the answer came twice")

	late := server.start("")
	_, err := server.db.NewUpdate().Model((*models.AuthChallenge)(nil)).Set("expires_at = ?", time.Now().Add(-time.Minute)).Where("id = ?", late).Exec(t.Context())
	require.NoError(t, err)
	require.Equal(t, expired, server.providerReturns(url.Values{"code": {"provider-code"}, "state": {late}}), "the page stayed open too long")
	require.Equal(t, expired, server.providerReturns(url.Values{"error": {"access_denied"}, "state": {late}}), "the row is gone by now")
	require.Zero(t, server.accounts())
}

func TestAppCannotChooseItsReturnAddress(t *testing.T) {
	t.Parallel()
	server := newAppConnectionServer(t, "threads", &directOAuthTestAdapter{})
	response := jsonRequest(t, server.echo, http.MethodGet, "/api/v1/accounts/threads/auth-url?workspace_id=ws-1&client="+url.QueryEscape("https://attacker.example"), nil, "user-1")
	require.Equal(t, http.StatusUnprocessableEntity, response.Code)
	server.providerReturns(url.Values{
		"code": {"provider-code"}, "state": {server.start("&redirect_uri=" + url.QueryEscape("https://attacker.example"))},
		"redirect_uri": {"https://attacker.example"},
	})
}
