package handlers

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/auth"
	"github.com/openpost/backend/internal/services/crypto"
	"github.com/openpost/backend/internal/services/identity"
	"github.com/openpost/backend/internal/services/identity/identitytest"
	"github.com/openpost/backend/internal/services/milestones/milestonestest"
	"github.com/openpost/backend/internal/services/sessions"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

const nativeCallbackPrefix = "https://app.example.test/app/return?"

type nativeSignInServer struct {
	t        *testing.T
	echo     *echo.Echo
	db       *bun.DB
	provider *identitytest.Issuer
	binding  *http.Cookie

	identities *identity.Service
}

func newNativeSignInServer(t *testing.T, configure ...func(*identity.Config)) *nativeSignInServer {
	t.Helper()
	server := &nativeSignInServer{t: t, echo: echo.New(), db: testdb.New(t), provider: identitytest.NewIssuer(t)}
	config := identity.Config{
		PublicURL: "https://app.example.test",
		FirstParty: []identity.EnvironmentProviderConfig{{
			ID: "google", Source: "first_party", Issuer: server.provider.URL(), ClientID: "client", ClientSecret: "secret",
			Name: "Google", Scopes: []string{"openid", "profile", "email"}, JITEnabled: true,
		}},
	}
	for _, apply := range configure {
		apply(&config)
	}
	identities := identity.NewService(server.db, crypto.NewTokenEncryptor("0123456789abcdef0123456789abcdef"), config)
	identities.SetHTTPClient("google", server.provider.Client())
	require.NoError(t, identities.SyncEnvironmentProvider(t.Context()))
	authService := auth.NewService("test-secret")
	sessionService := sessions.NewService(server.db)
	authenticator := middleware.NewJWTAuthenticatorWithSessions(authService, sessionService)
	authHandler := NewAuthHandler(server.db, authService, authenticator, nil, nil, false)
	authHandler.SetSessionService(sessionService)
	authHandler.SetIdentityService(identities)
	api := humaecho.NewV4WithGroup(server.echo, server.echo.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	NewOIDCHandler(identities, authHandler, authenticator).RegisterRoutes(api)
	authHandler.ListSessions(api)
	authHandler.Login(api)
	lifecycle := NewAccountLifecycleHandler(server.db, authService, authenticator, &accountLifecycleStorage{})
	lifecycle.SetIdentityService(identities)
	lifecycle.RegisterRoutes(api)
	server.identities = identities
	return server
}

// browse opens an address in the phone's browser, which keeps the binding
// cookie, and returns where the browser is sent.
func (s *nativeSignInServer) browse(path string) string {
	s.t.Helper()
	req := httptest.NewRequestWithContext(s.t.Context(), http.MethodGet, "/api/v1/auth/oidc/google/"+path, nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if s.binding != nil {
		req.AddCookie(s.binding)
	}
	rec := httptest.NewRecorder()
	s.echo.ServeHTTP(rec, req)
	require.Equal(s.t, http.StatusSeeOther, rec.Code, rec.Body.String())
	result := rec.Result()
	defer func() { _ = result.Body.Close() }()
	for _, cookie := range result.Cookies() {
		require.NotEqual(s.t, "openpost_session", cookie.Name, "the phone's browser must stay signed out")
		if cookie.Name == oidcBindingCookieName {
			s.binding = cookie
		}
	}
	return result.Header.Get("Location")
}

func (s *nativeSignInServer) start(challenge, extra string) string {
	s.t.Helper()
	return s.browse("start?native=true&code_challenge=" + challenge + extra)
}

// returned reads the query the app is opened with.
func (s *nativeSignInServer) returned(location string) url.Values {
	s.t.Helper()
	query, found := strings.CutPrefix(location, nativeCallbackPrefix)
	require.True(s.t, found, location)
	values, err := url.ParseQuery(query)
	require.NoError(s.t, err)
	require.Equal(s.t, "signin", values.Get("for"))
	require.Len(s.t, values, 2, "the address carries one code and nothing else")
	return values
}

func (s *nativeSignInServer) signInCode(challenge string) string {
	s.t.Helper()
	answer := s.provider.Approve(s.start(challenge, ""))
	code := s.returned(s.browse("callback?" + answer.Encode())).Get("code")
	require.NotEmpty(s.t, code)
	return code
}

func (s *nativeSignInServer) exchange(code, verifier string) *httptest.ResponseRecorder {
	s.t.Helper()
	body, err := json.Marshal(map[string]string{"code": code, "code_verifier": verifier})
	require.NoError(s.t, err)
	req := httptest.NewRequestWithContext(s.t.Context(), http.MethodPost, "/api/v1/auth/oidc/handoff", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-PostCC-App", "ios/1.0.0")
	rec := httptest.NewRecorder()
	s.echo.ServeHTTP(rec, req)
	return rec
}

// requireExpired checks the answer that makes the app start the sign-in again.
func (s *nativeSignInServer) requireExpired(response *httptest.ResponseRecorder, why string) {
	s.t.Helper()
	require.Equal(s.t, http.StatusBadRequest, response.Code, why)
	var problem struct {
		Code string `json:"code"`
	}
	require.NoError(s.t, json.Unmarshal(response.Body.Bytes(), &problem))
	require.Equal(s.t, "expired", problem.Code, why)
}

func (s *nativeSignInServer) sessions() []models.UserSession {
	s.t.Helper()
	var stored []models.UserSession
	require.NoError(s.t, s.db.NewSelect().Model(&stored).Scan(s.t.Context()))
	return stored
}

func newAppVerifier() (verifier, challenge string) {
	verifier = rand.Text() + rand.Text()
	digest := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(digest[:])
}

func TestNativeSignInStartsTheSessionWhenTheAppExchangesItsCode(t *testing.T) {
	t.Parallel()
	server := newNativeSignInServer(t)
	verifier, challenge := newAppVerifier()
	code := server.signInCode(challenge)
	require.Empty(t, server.sessions(), "an unexchanged code leaves no signed-in device")

	response := server.exchange(code, verifier)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var out struct {
		Purpose string `json:"purpose"`
		Token   string `json:"token"`
		User    struct {
			Email string `json:"email"`
		} `json:"user"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &out))
	require.Equal(t, "login", out.Purpose)
	require.Equal(t, "person@example.com", out.User.Email)
	require.Equal(t, http.StatusOK, authSessionRequest(t, server.echo, http.MethodGet, "/api/v1/auth/sessions", out.Token).Code)
	stored := server.sessions()
	require.Len(t, stored, 1)
	require.Equal(t, "ios", stored[0].Client)
	require.WithinDuration(t, time.Now().Add(sessions.AppSessionTTL), stored[0].ExpiresAt, time.Minute)
	require.Equal(t, map[string]string{"signed_up": "ios 1.0.0"}, milestonestest.Of(t, server.db, stored[0].UserID),
		"the account counts for the app, and not for the browser it was opened in")

	server.requireExpired(server.exchange(code, verifier), "a code works once")
}

// A code the server could not look up may still be good, so the app is not told
// to start over.
func TestNativeCodeIsNotCalledExpiredWhenTheServerFails(t *testing.T) {
	t.Parallel()
	server := newNativeSignInServer(t)
	verifier, challenge := newAppVerifier()
	code := server.signInCode(challenge)
	_, err := server.db.NewRaw("ALTER TABLE oidc_native_handoffs RENAME TO away").Exec(t.Context())
	require.NoError(t, err)
	require.Equal(t, http.StatusInternalServerError, server.exchange(code, verifier).Code)
	_, err = server.db.NewRaw("ALTER TABLE away RENAME TO oidc_native_handoffs").Exec(t.Context())
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, server.exchange(code, verifier).Code)
}

func TestNativeCodeAloneSignsNobodyIn(t *testing.T) {
	t.Parallel()
	server := newNativeSignInServer(t)
	verifier, challenge := newAppVerifier()
	other, _ := newAppVerifier()

	// Another app somehow got the code, but it does not
	// know the value the real app kept.
	code := server.signInCode(challenge)
	server.requireExpired(server.exchange(code, other), "a wrong value")
	server.requireExpired(server.exchange(code, verifier), "a wrong value uses the code up")

	code = server.signInCode(challenge)
	server.requireExpired(server.exchange(code, challenge), "the challenge itself is public")
	code = server.signInCode(challenge)
	require.Equal(t, http.StatusUnprocessableEntity, server.exchange(code, "").Code)
	require.Empty(t, server.sessions())
}

func TestNativeSignInRequiresAChallenge(t *testing.T) {
	t.Parallel()
	server := newNativeSignInServer(t)
	for _, challenge := range []string{"", "short", strings.Repeat("a", 44)} {
		location := server.browse("start?native=true&code_challenge=" + challenge)
		require.Equal(t, "expired", server.returned(location).Get("error"))
	}
	count, err := server.db.NewSelect().Model((*models.OIDCAuthRequest)(nil)).Count(t.Context())
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestNativeSignInTellsTheAppWhatWentWrong(t *testing.T) {
	t.Parallel()
	_, challenge := newAppVerifier()

	for providerError, want := range map[string]string{
		"access_denied": "cancelled", "user_cancelled_authorize": "cancelled", "server_error": "failed",
	} {
		server := newNativeSignInServer(t)
		authorization, err := url.Parse(server.start(challenge, ""))
		require.NoError(t, err)
		location := server.browse("callback?error=" + providerError + "&state=" + authorization.Query().Get("state"))
		require.Equal(t, want, server.returned(location).Get("error"))
	}

	t.Run("the email already has an account", func(t *testing.T) {
		t.Parallel()
		server := newNativeSignInServer(t)
		_, err := server.db.NewInsert().Model(&models.User{ID: "user-1", Email: "person@example.com", PasswordHash: "hash"}).Exec(t.Context())
		require.NoError(t, err)
		answer := server.provider.Approve(server.start(challenge, ""))
		require.Equal(t, "email_in_use", server.returned(server.browse("callback?"+answer.Encode())).Get("error"))
		require.Empty(t, server.sessions())
	})
	t.Run("a new account needs the sign-up flow", func(t *testing.T) {
		t.Parallel()
		server := newNativeSignInServer(t, func(config *identity.Config) { config.RequireExplicitSignup = true })
		answer := server.provider.Approve(server.start(challenge, ""))
		require.Equal(t, "signup_required", server.returned(server.browse("callback?"+answer.Encode())).Get("error"))
		answer = server.provider.Approve(server.start(challenge, "&signup=true"))
		require.NotEmpty(t, server.returned(server.browse("callback?"+answer.Encode())).Get("code"))
	})
	t.Run("the answer comes twice", func(t *testing.T) {
		t.Parallel()
		server := newNativeSignInServer(t)
		answer := server.provider.Approve(server.start(challenge, ""))
		require.NotEmpty(t, server.returned(server.browse("callback?"+answer.Encode())).Get("code"))
		require.Equal(t, "expired", server.returned(server.browse("callback?"+answer.Encode())).Get("error"))
	})
	t.Run("the provider's page stayed open too long", func(t *testing.T) {
		t.Parallel()
		server := newNativeSignInServer(t)
		answer := server.provider.Approve(server.start(challenge, ""))
		_, err := server.db.NewUpdate().Model((*models.OIDCAuthRequest)(nil)).Set("expires_at = ?", time.Now().Add(-time.Minute)).Where("native").Exec(t.Context())
		require.NoError(t, err)
		server.start(challenge, "") // Starting another sign-in clears the old request away.
		require.Equal(t, "expired", server.returned(server.browse("callback?"+answer.Encode())).Get("error"))
	})
	t.Run("another browser finishes the sign-in", func(t *testing.T) {
		t.Parallel()
		server := newNativeSignInServer(t)
		answer := server.provider.Approve(server.start(challenge, ""))
		server.binding = nil
		require.Equal(t, "expired", server.returned(server.browse("callback?"+answer.Encode())).Get("error"))
	})
	t.Run("the provider is not set up", func(t *testing.T) {
		t.Parallel()
		server := newNativeSignInServer(t)
		_, err := server.db.NewUpdate().Model((*models.IdentityProvider)(nil)).Set("is_active = false").Where("id = 'google'").Exec(t.Context())
		require.NoError(t, err)
		require.Equal(t, "provider_unavailable", server.returned(server.browse("start?native=true&code_challenge="+challenge)).Get("error"))
	})
}
