package handlers

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/auth"
	"github.com/openpost/backend/internal/services/sessions"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

const appSessionPassword = "current-password-123"

// appSessionServer signs in through the real routes. Its clock can be set back,
// so a test reaches "twelve days later" without tokens from the future.
type appSessionServer struct {
	t    *testing.T
	echo *echo.Echo
	db   *bun.DB

	mu  sync.Mutex
	now time.Time
}

func newAppSessionServer(t *testing.T) *appSessionServer {
	t.Helper()
	server := &appSessionServer{t: t, echo: echo.New(), db: testdb.New(t), now: time.Now().UTC()}
	authService := auth.NewService("test-secret")
	passwordHash, err := authService.HashPassword(appSessionPassword)
	require.NoError(t, err)
	_, err = server.db.NewInsert().Model(&models.User{
		ID: "user-1", Email: "person@example.com", PasswordHash: passwordHash, CreatedAt: time.Now().UTC(),
	}).Exec(t.Context())
	require.NoError(t, err)
	sessionService := sessions.NewService(server.db)
	sessionService.SetNowForTest(func() time.Time {
		server.mu.Lock()
		defer server.mu.Unlock()
		return server.now
	})
	api := humaecho.NewV4WithGroup(server.echo, server.echo.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	handler := NewAuthHandler(server.db, authService,
		middleware.NewJWTAuthenticatorWithSessions(authService, sessionService), nil, nil, false)
	handler.SetSessionService(sessionService)
	handler.Login(api)
	handler.Logout(api)
	handler.ListSessions(api)
	handler.RevokeSession(api)
	handler.ChangePassword(api)
	handler.RenewAppSession(api)
	return server
}

func (s *appSessionServer) setAge(age time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = time.Now().UTC().Add(-age)
}

func (s *appSessionServer) request(method, path, token, app string, body any) *httptest.ResponseRecorder {
	s.t.Helper()
	encoded, err := json.Marshal(body)
	require.NoError(s.t, err)
	req := httptest.NewRequestWithContext(s.t.Context(), method, "/api/v1"+path, bytes.NewReader(encoded))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if app != "" {
		req.Header.Set("X-PostCC-App", app)
	}
	rec := httptest.NewRecorder()
	s.echo.ServeHTTP(rec, req)
	return rec
}

func (s *appSessionServer) signIn(app string) (string, *httptest.ResponseRecorder) {
	s.t.Helper()
	response := s.request(http.MethodPost, "/auth/login", "", app, map[string]string{
		"email": "person@example.com", "password": appSessionPassword,
	})
	require.Equal(s.t, http.StatusOK, response.Code, response.Body.String())
	var out struct {
		Token string `json:"token"`
	}
	require.NoError(s.t, json.Unmarshal(response.Body.Bytes(), &out))
	require.NotEmpty(s.t, out.Token)
	return out.Token, response
}

// phoneNonce is the random value the phone stored next to a credential.
func phoneNonce(token string) map[string]string {
	hash := sha256.Sum256([]byte("phone:" + token))
	return map[string]string{"nonce": base64.RawURLEncoding.EncodeToString(hash[:])}
}

func (s *appSessionServer) renew(token string) (string, int) {
	s.t.Helper()
	response := s.request(http.MethodPost, "/auth/session/renew", token, "ios/1.1.0", phoneNonce(token))
	if response.Code != http.StatusOK {
		return "", response.Code
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	require.NoError(s.t, json.Unmarshal(response.Body.Bytes(), &out))
	s.mu.Lock()
	defer s.mu.Unlock()
	require.WithinDuration(s.t, s.now.Add(90*24*time.Hour), out.ExpiresAt, 2*time.Second)
	return out.Token, response.Code
}

func (s *appSessionServer) sessionStatus(token string) int {
	s.t.Helper()
	return s.request(http.MethodGet, "/auth/sessions", token, "", nil).Code
}

const day = 24 * time.Hour

func TestAppStaysSignedInWhileItIsOpenedAndTheWebDoesNot(t *testing.T) {
	t.Parallel()
	server := newAppSessionServer(t)

	server.setAge(12 * day)
	phone, response := server.signIn("ios/1.0.0")
	require.Empty(t, response.Header().Get("Set-Cookie"), "the app keeps its own credential")
	web, response := server.signIn("")
	require.Contains(t, response.Header().Get("Set-Cookie"), "openpost_session=")

	server.setAge(6 * day)
	phone, status := server.renew(phone)
	require.Equal(t, http.StatusOK, status)
	_, status = server.renew(web)
	require.Equal(t, http.StatusForbidden, status, "a browser session keeps its seven days")

	server.setAge(0)
	phone, status = server.renew(phone)
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, http.StatusOK, server.sessionStatus(phone))

	var stored []models.UserSession
	require.NoError(t, server.db.NewSelect().Model(&stored).Where("client = 'ios'").Scan(t.Context()))
	require.Len(t, stored, 1, "renewing keeps the session")
}

func TestABrowserCannotAskForAnAppSession(t *testing.T) {
	t.Parallel()
	server := newAppSessionServer(t)
	encoded := `{"email":"person@example.com","password":"` + appSessionPassword + `"}`
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(encoded))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://example.com")
	req.Header.Set("X-PostCC-App", "ios/1.0.0")
	rec := httptest.NewRecorder()
	server.echo.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var stored models.UserSession
	require.NoError(t, server.db.NewSelect().Model(&stored).Scan(t.Context()))
	require.Equal(t, "web", stored.Client)
	require.WithinDuration(t, time.Now().Add(auth.TokenTTL), stored.ExpiresAt, time.Minute)
}

func TestRenewalReplacesTheCredentialAndForgivesALostAnswer(t *testing.T) {
	t.Parallel()
	server := newAppSessionServer(t)
	server.setAge(3 * day)
	old, _ := server.signIn("android/1.0.0")

	renewed, status := server.renew(old)
	require.Equal(t, http.StatusOK, status)
	require.NotEqual(t, old, renewed)
	require.Equal(t, http.StatusUnauthorized, server.sessionStatus(old), "the replaced credential stops working at once")

	// The phone never got the answer and is offline for two days.
	server.setAge(1 * day)
	var again struct {
		Token string `json:"token"`
	}
	response := server.request(http.MethodPost, "/auth/session/renew", old, "android/1.0.0", phoneNonce(old))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &again))
	require.Equal(t, renewed, again.Token, "the same credential is handed out again")
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))

	// Once the new credential has been used, the old one works only for
	// exchanges that were already on their way.
	require.Equal(t, http.StatusOK, server.sessionStatus(renewed))
	server.setAge(1*day - 5*time.Minute)
	response = server.request(http.MethodPost, "/auth/session/renew", old, "android/1.0.0", phoneNonce(old))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Equal(t, http.StatusOK, server.sessionStatus(renewed), "a crossing exchange leaves the phone signed in")

	// A copy that turns up later ends the session for everyone who holds one.
	server.setAge(0)
	response = server.request(http.MethodPost, "/auth/session/renew", old, "android/1.0.0", phoneNonce(old))
	require.Equal(t, http.StatusUnauthorized, response.Code)
	require.Contains(t, response.Header().Get("WWW-Authenticate"), "invalid_token")
	require.Equal(t, http.StatusUnauthorized, server.sessionStatus(renewed))
}

func TestAStolenCredentialDoesNotLeadToTheNewOne(t *testing.T) {
	t.Parallel()
	for name, laterBy := range map[string]time.Duration{"at once": 0, "88 days later": 88 * day} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := newAppSessionServer(t)
			server.setAge(laterBy)
			old, _ := server.signIn("ios/1.0.0")
			renewed, status := server.renew(old)
			require.Equal(t, http.StatusOK, status)

			// The phone has not used its new credential yet. Somebody else has
			// a copy of the old one, but not the value the phone chose.
			server.setAge(0)
			missing := server.request(http.MethodPost, "/auth/session/renew", old, "ios/1.0.0", map[string]string{})
			require.Equal(t, http.StatusUnprocessableEntity, missing.Code, "a renewal names its random value")
			thief := server.request(http.MethodPost, "/auth/session/renew", old, "ios/1.0.0", phoneNonce("another phone"))
			require.Equal(t, http.StatusUnauthorized, thief.Code, thief.Body.String())
			require.NotContains(t, thief.Body.String(), renewed)

			require.Equal(t, http.StatusUnauthorized, server.sessionStatus(renewed), "a copy in use ends the session")
			_, status = server.renew(old)
			require.Equal(t, http.StatusUnauthorized, status)
		})
	}
}

func TestSimultaneousRenewalsIssueOneCredential(t *testing.T) {
	t.Parallel()
	server := newAppSessionServer(t)
	old, _ := server.signIn("ios/1.0.0")

	const attempts = 6
	responses := make([]*httptest.ResponseRecorder, attempts)
	var group sync.WaitGroup
	for index := range attempts {
		group.Go(func() {
			responses[index] = server.request(http.MethodPost, "/auth/session/renew", old, "ios/1.0.0", phoneNonce(old))
		})
	}
	group.Wait()
	tokens := map[string]bool{}
	for _, response := range responses {
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var out struct {
			Token string `json:"token"`
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &out))
		tokens[out.Token] = true
	}
	require.Len(t, tokens, 1)
	var stored models.UserSession
	require.NoError(t, server.db.NewSelect().Model(&stored).Scan(t.Context()))
	require.Equal(t, 2, stored.CredentialVersion)
	require.NotEmpty(t, stored.RenewalNonceHash)
	require.NotEqual(t, phoneNonce(old)["nonce"], stored.RenewalNonceHash, "only its hash is stored")
}

func TestAnUnopenedAppIsSignedOutAfterNinetyDays(t *testing.T) {
	t.Parallel()
	server := newAppSessionServer(t)
	server.setAge(89 * day)
	fresh, _ := server.signIn("ios/1.0.0")
	server.setAge(91 * day)
	stale, _ := server.signIn("ios/1.0.0")

	server.setAge(0)
	_, status := server.renew(fresh)
	require.Equal(t, http.StatusOK, status)
	_, status = server.renew(stale)
	require.Equal(t, http.StatusUnauthorized, status)
}

func TestEndingAnAppSessionTakesEffectAtOnce(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*appSessionServer, string){
		"signed out from the device list": func(server *appSessionServer, web string) {
			var listed []UserSessionSummary
			response := server.request(http.MethodGet, "/auth/sessions", web, "", nil)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &listed))
			require.Len(t, listed, 2)
			for _, session := range listed {
				if session.Current {
					require.Equal(t, "web", session.Client)
					continue
				}
				require.Equal(t, "android", session.Client)
				require.Equal(t, "1.1.0", session.AppVersion, "renewing records the app version in use")
				require.Equal(t, "PostCC on Android", session.DeviceName)
				response = server.request(http.MethodDelete, "/auth/sessions/"+session.ID, web, "", nil)
				require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			}
		},
		"password changed": func(server *appSessionServer, web string) {
			response := server.request(http.MethodPost, "/auth/password", web, "", map[string]string{
				"current_password": appSessionPassword, "new_password": "replacement-password-456",
			})
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := newAppSessionServer(t)
			web, _ := server.signIn("")
			old, _ := server.signIn("android/1.0.0")
			phone, status := server.renew(old)
			require.Equal(t, http.StatusOK, status)
			require.Equal(t, http.StatusOK, server.sessionStatus(phone))

			end(server, web)

			require.Equal(t, http.StatusUnauthorized, server.sessionStatus(phone))
			_, status = server.renew(phone)
			require.Equal(t, http.StatusUnauthorized, status)
			_, status = server.renew(old)
			require.Equal(t, http.StatusUnauthorized, status, "the replaced credential cannot bring it back")
			require.Equal(t, http.StatusOK, server.sessionStatus(web))
		})
	}
}
