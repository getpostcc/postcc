package handlers

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/auth"
	"github.com/openpost/backend/internal/services/identity"
	"github.com/openpost/backend/internal/services/identity/identitytest"
	"github.com/openpost/backend/internal/services/milestones/milestonestest"
	"github.com/stretchr/testify/require"
)

type appleServer struct {
	*nativeSignInServer
	apple *identitytest.Apple
}

func newAppleServer(t *testing.T, configure ...func(*identity.Config)) *appleServer {
	t.Helper()
	apple := identitytest.NewApple(t)
	provider, err := identity.AppleProvider(identity.AppleConfig{
		TeamID: identitytest.AppleTeamID, KeyID: identitytest.AppleKeyID, PrivateKey: apple.PrivateKey(),
		ServicesID: identitytest.AppleServicesID, AppID: identitytest.AppleAppID,
	})
	require.NoError(t, err)
	provider.Issuer = apple.URL()
	server := newNativeSignInServer(t, append(configure, func(config *identity.Config) {
		config.FirstParty = append(config.FirstParty, provider)
	})...)
	server.identities.SetHTTPClient(identity.AppleProviderID, apple.Client())
	return &appleServer{nativeSignInServer: server, apple: apple}
}

// iPhone is one answer of Apple in the app.
func (s *appleServer) iPhone(extra map[string]any) map[string]any {
	nonce := rand.Text() + rand.Text()
	identityToken, code := s.apple.SignInOnIPhone(nonce)
	body := map[string]any{"identity_token": identityToken, "authorization_code": code, "nonce": nonce}
	for name, value := range extra {
		body[name] = value
	}
	return body
}

func (s *appleServer) send(token string, body map[string]any) (int, map[string]any) {
	s.t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(s.t, err)
	req := httptest.NewRequestWithContext(s.t.Context(), http.MethodPost, "/api/v1/auth/oidc/apple/native", strings.NewReader(string(raw)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-PostCC-App", "ios/1.0.0")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	s.echo.ServeHTTP(rec, req)
	var out map[string]any
	require.NoError(s.t, json.Unmarshal(rec.Body.Bytes(), &out), rec.Body.String())
	return rec.Code, out
}

func (s *appleServer) signInOnIPhone() string {
	s.t.Helper()
	status, out := s.send("", s.iPhone(map[string]any{"signup": true}))
	require.Equal(s.t, http.StatusOK, status, out)
	require.Equal(s.t, "login", out["purpose"])
	return out["token"].(string)
}

// post delivers Apple's form the way a browser does: without the cookie, which
// it only sends along when it follows the redirect.
func (s *appleServer) post(form url.Values) string {
	s.t.Helper()
	req := httptest.NewRequestWithContext(s.t.Context(), http.MethodPost, "/api/v1/auth/oidc/apple/callback", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://appleid.apple.com")
	rec := httptest.NewRecorder()
	s.echo.ServeHTTP(rec, req)
	require.Equal(s.t, http.StatusSeeOther, rec.Code, rec.Body.String())
	next, found := strings.CutPrefix(rec.Header().Get("Location"), "https://app.example.test")
	require.True(s.t, found)
	require.NotContains(s.t, next, "Lovelace", "the name stays out of the address")
	return next
}

// visit opens a page of the server in a browser with the given cookie and
// returns where it goes next and the cookies it got.
func (s *appleServer) visit(path string, cookie *http.Cookie) (string, []*http.Cookie) {
	s.t.Helper()
	req := httptest.NewRequestWithContext(s.t.Context(), http.MethodGet, path, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	s.echo.ServeHTTP(rec, req)
	require.Equal(s.t, http.StatusSeeOther, rec.Code, rec.Body.String())
	result := rec.Result()
	defer func() { _ = result.Body.Close() }()
	return result.Header.Get("Location"), result.Cookies()
}

func (s *appleServer) users() []models.User {
	s.t.Helper()
	var stored []models.User
	require.NoError(s.t, s.db.NewSelect().Model(&stored).Order("email").Scan(s.t.Context()))
	return stored
}

func (s *appleServer) authorizations() []models.AppleAuthorization {
	s.t.Helper()
	var stored []models.AppleAuthorization
	require.NoError(s.t, s.db.NewSelect().Model(&stored).Order("client_id").Scan(s.t.Context()))
	return stored
}

func TestSignInWithAppleIsOneAccountOnTheIPhoneAndOnTheWeb(t *testing.T) {
	t.Parallel()
	server := newAppleServer(t)

	location, cookies := server.visit("/api/v1/auth/oidc/apple/start?return_path=/calendar", nil)
	require.Len(t, cookies, 1)
	callback := server.post(server.apple.ApproveForm(location))
	location, signedIn := server.visit(callback, cookies[0])
	require.Equal(t, "https://app.example.test/calendar", location)
	require.Contains(t, []string{signedIn[0].Name, signedIn[len(signedIn)-1].Name}, "openpost_session")

	token := server.signInOnIPhone()
	require.Equal(t, http.StatusOK, authSessionRequest(t, server.echo, http.MethodGet, "/api/v1/auth/sessions", token).Code)
	users := server.users()
	require.Len(t, users, 1)
	require.Equal(t, "x7k2@privaterelay.appleid.com", users[0].Email, "a forwarding address is an address")
	require.Equal(t, "Ada Lovelace", users[0].DisplayName, "Apple tells the name once, in its form")
	require.Len(t, server.sessions(), 2)
	require.Equal(t, map[string]string{"signed_up": "web"}, milestonestest.Of(t, server.db, users[0].ID), "signing in later is no sign-up")

	stored := server.authorizations()
	require.Len(t, stored, 2, "the app and the web are two clients at Apple")
	for _, row := range stored {
		require.NotContains(t, string(row.RefreshTokenEnc), "apple-refresh")
	}
}

func TestSignInWithAppleOnAndroidComesBackToTheApp(t *testing.T) {
	t.Parallel()
	server := newAppleServer(t)
	verifier, challenge := newAppVerifier()
	start := "/api/v1/auth/oidc/apple/start?native=true&code_challenge=" + challenge

	location, cookies := server.visit(start, nil)
	location, _ = server.visit(server.post(server.apple.ApproveForm(location)), cookies[0])
	response := server.exchange(server.returned(location).Get("code"), verifier)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Len(t, server.users(), 1)

	location, cookies = server.visit(start, nil)
	state := server.apple.ApproveForm(location).Get("state")
	location, _ = server.visit(server.post(url.Values{"error": {"user_cancelled_authorize"}, "state": {state}}), cookies[0])
	require.Equal(t, "cancelled", server.returned(location).Get("error"))

	// Somebody else's browser cannot finish it.
	location, _ = server.visit(start, nil)
	location, _ = server.visit(server.post(server.apple.ApproveForm(location)), nil)
	require.Equal(t, "expired", server.returned(location).Get("error"))
}

func TestAnAnswerThatIsNotApplesForThisAppSignsNobodyIn(t *testing.T) {
	t.Parallel()
	server := newAppleServer(t)
	stranger := identitytest.NewApple(t)
	nonce := rand.Text() + rand.Text()
	claims := func(overrides map[string]any) func(map[string]any) {
		return func(body map[string]any) {
			token, _ := server.apple.SignInOnIPhone(nonce)
			require.NotEmpty(t, token)
			overrides["nonce"] = hashNonceForApple(nonce)
			body["nonce"] = nonce
			body["identity_token"] = server.apple.IDToken(identitytest.AppleAppID, overrides)
		}
	}
	for name, change := range map[string]func(body map[string]any){
		"signed by somebody else": func(body map[string]any) {
			body["identity_token"] = stranger.IDToken(identitytest.AppleAppID, map[string]any{"iss": server.apple.URL(), "nonce": hashNonceForApple(body["nonce"].(string))})
		},
		"meant for another app": func(body map[string]any) {
			body["identity_token"] = server.apple.IDToken("com.example.other", map[string]any{"nonce": hashNonceForApple(body["nonce"].(string))})
		},
		"meant for the web": func(body map[string]any) {
			body["identity_token"] = server.apple.IDToken(identitytest.AppleServicesID, map[string]any{"nonce": hashNonceForApple(body["nonce"].(string))})
		},
		"another issuer":          claims(map[string]any{"iss": "https://issuer.example"}),
		"expired":                 claims(map[string]any{"exp": time.Now().Add(-time.Minute).Unix()}),
		"another random value":    func(body map[string]any) { body["nonce"] = nonce },
		"a code Apple never gave": func(body map[string]any) { body["authorization_code"] = "made-up" },
		"the code of another client": func(body map[string]any) {
			location, _ := server.visit("/api/v1/auth/oidc/apple/start", nil)
			body["authorization_code"] = server.apple.ApproveForm(location).Get("code")
		},
		"the code of another person": func(body map[string]any) {
			claims(map[string]any{"sub": "009999.other"})(body)
		},
	} {
		body := server.iPhone(map[string]any{"signup": true})
		change(body)
		status, out := server.send("", body)
		require.Equal(t, http.StatusBadRequest, status, "%s: %v", name, out)
		require.Equal(t, "expired", out["code"], name)
	}
	require.Empty(t, server.users())

	body := server.iPhone(map[string]any{"signup": true})
	status, _ := server.send("", body)
	require.Equal(t, http.StatusOK, status)
	status, out := server.send("", body)
	require.Equal(t, http.StatusBadRequest, status, "the same answer again: %v", out)
	require.Len(t, server.sessions(), 1)
}

func TestAppleNeverOpensASecondAccountForAnEmail(t *testing.T) {
	t.Parallel()
	server := newAppleServer(t)
	hash, err := auth.NewService("test-secret").HashPassword("current-password-123")
	require.NoError(t, err)
	_, err = server.db.NewInsert().Model(&models.User{
		ID: "user-1", Email: "x7k2@privaterelay.appleid.com", Username: "ada", PasswordHash: hash, EmailVerifiedAt: time.Now(),
	}).Exec(t.Context())
	require.NoError(t, err)

	body := server.iPhone(map[string]any{"signup": true})
	status, out := server.send("", body)
	require.Equal(t, http.StatusConflict, status, out)
	require.Equal(t, "email_in_use", out["code"])
	require.Empty(t, server.sessions())
	require.Empty(t, server.linked())

	// The person shows that the account is theirs, and the same answer links it.
	login := jsonRequest(t, server.echo, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"email": "x7k2@privaterelay.appleid.com", "password": "current-password-123",
	}, "")
	require.Equal(t, http.StatusOK, login.Code, login.Body.String())
	var session struct {
		Token string `json:"token"`
	}
	require.NoError(t, json.Unmarshal(login.Body.Bytes(), &session))
	delete(body, "signup")
	body["purpose"] = "link"
	status, _ = server.send(session.Token, body)
	require.Equal(t, http.StatusUnauthorized, status, "linking needs a confirmation")
	confirmed := jsonRequest(t, server.echo, http.MethodPost, "/api/v1/auth/reauth/password", map[string]string{
		"action": "identity.link", "password": "current-password-123",
	}, session.Token)
	require.Equal(t, http.StatusOK, confirmed.Code, confirmed.Body.String())
	var grant struct {
		Grant string `json:"grant"`
	}
	require.NoError(t, json.Unmarshal(confirmed.Body.Bytes(), &grant))
	body["reauth_grant"] = grant.Grant
	status, out = server.send(session.Token, body)
	require.Equal(t, http.StatusOK, status, out)
	require.Equal(t, "link", out["purpose"])

	server.signInOnIPhone()
	require.Len(t, server.users(), 1)
}

func TestAppleAsksBeforeANewAccount(t *testing.T) {
	t.Parallel()
	server := newAppleServer(t, func(config *identity.Config) { config.RequireExplicitSignup = true })
	body := server.iPhone(map[string]any{"name": "Grace\nHopper"})
	status, out := server.send("", body)
	require.Equal(t, http.StatusConflict, status, out)
	require.Equal(t, "signup_required", out["code"])
	require.Empty(t, server.users())

	body["signup"] = true
	status, out = server.send("", body)
	require.Equal(t, http.StatusOK, status, out)
	require.Equal(t, "Grace Hopper", server.users()[0].DisplayName)
}

func TestLeavingIsReportedToApple(t *testing.T) {
	t.Parallel()
	server := newAppleServer(t)
	token := server.signInOnIPhone()
	location, cookies := server.visit("/api/v1/auth/oidc/apple/start", nil)
	server.visit(server.post(server.apple.ApproveForm(location)), cookies[0])
	require.NoError(t, server.identities.RevokeDepartedAppleSignIns(t.Context()))
	require.Empty(t, server.apple.Revoked(), "nobody left")

	status, out := server.send(token, server.iPhone(map[string]any{"purpose": "reauth", "action": "account.delete"}))
	require.Equal(t, http.StatusOK, status, out)
	deleted := jsonRequest(t, server.echo, http.MethodDelete, "/api/v1/auth/account", map[string]any{
		"current_password": "", "reauth_grant": out["reauth_grant"], "confirm_email": "x7k2@privaterelay.appleid.com",
	}, token)
	require.Equal(t, http.StatusOK, deleted.Code, deleted.Body.String())
	require.Empty(t, server.users())
	require.Len(t, server.authorizations(), 2)

	server.apple.Fail(http.StatusServiceUnavailable)
	err := server.identities.RevokeDepartedAppleSignIns(t.Context())
	require.ErrorContains(t, err, "503")
	require.NotContains(t, err.Error(), "apple-refresh")
	server.apple.Fail(0)
	require.NoError(t, server.identities.RevokeDepartedAppleSignIns(t.Context()))
	require.Len(t, server.apple.Revoked(), 1, "the one that failed waits, the other goes through")
	waiting := server.authorizations()
	require.Len(t, waiting, 1)
	require.Equal(t, 1, waiting[0].RevokeAttempts)
	require.WithinDuration(t, time.Now().Add(time.Minute), waiting[0].RevokeAfter, 10*time.Second)

	_, err = server.db.NewUpdate().Model((*models.AppleAuthorization)(nil)).Set("revoke_after = now()").Where("true").Exec(t.Context())
	require.NoError(t, err)
	require.NoError(t, server.identities.RevokeDepartedAppleSignIns(t.Context()))
	require.Empty(t, server.authorizations())
	require.Subset(t, server.apple.Live(), server.apple.Revoked())
}

func TestUnlinkingAppleIsReportedUnlessThePersonComesBack(t *testing.T) {
	t.Parallel()
	server := newAppleServer(t)
	server.provider.SetClaims(googlePerson())
	token := server.signIn()
	link := func() {
		status, out := server.send(token, server.iPhone(map[string]any{
			"purpose": "link", "reauth_grant": server.confirm(token, "identity.link"),
		}))
		require.Equal(t, http.StatusOK, status, out)
	}
	unlink := func() {
		for _, linked := range server.linked() {
			if linked.ProviderID != identity.AppleProviderID {
				continue
			}
			response := jsonRequest(t, server.echo, http.MethodDelete, "/api/v1/auth/oidc/identities/"+linked.ID, map[string]string{
				"reauth_grant": server.confirm(token, "identity.unlink"),
			}, token)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		}
	}
	link()
	unlink()
	link()
	require.NoError(t, server.identities.RevokeDepartedAppleSignIns(t.Context()))
	require.Empty(t, server.apple.Revoked())

	unlink()
	require.NoError(t, server.identities.RevokeDepartedAppleSignIns(t.Context()))
	require.Len(t, server.apple.Revoked(), 1)
	require.Empty(t, server.authorizations())
}

func TestAppleOutOfReachIsNotTheAppsFault(t *testing.T) {
	t.Parallel()
	server := newAppleServer(t)
	server.signInOnIPhone() // Apple's description and keys are known from here on.
	server.apple.Fail(http.StatusBadGateway)
	status, out := server.send("", server.iPhone(nil))
	require.Equal(t, http.StatusServiceUnavailable, status, out)
	require.Equal(t, "provider_unavailable", out["code"])

	without := newNativeSignInServer(t)
	status, out = (&appleServer{nativeSignInServer: without, apple: server.apple}).send("", server.iPhone(nil))
	require.Equal(t, http.StatusNotFound, status, out)
}

func hashNonceForApple(nonce string) string {
	digest := sha256.Sum256([]byte(nonce))
	return hex.EncodeToString(digest[:])
}

func TestAppleFormNames(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{
		`{"name":{"firstName":"Ada","lastName":"Lovelace"}}`: "Ada Lovelace",
		`{"name":{"firstName":"小明","lastName":"王"}}`:         "王小明",
		`{"name":{"firstName":"Ada"}}`:                       "Ada",
		`{"email":"a@example.com"}`:                          "",
		``:                                                   "",
		`not json`:                                           "",
	} {
		require.Equal(t, want, appleFormName(raw), raw)
	}
}

// Apple may leave the address out for somebody it gave it to before. They are
// known by Apple's identifier, and only they can delete an account without a
// password.
func TestAKnownPersonNeedsNoEmailFromApple(t *testing.T) {
	t.Parallel()
	server := newAppleServer(t)
	server.signInOnIPhone()
	const person = "001234.abcdef.0987"
	for _, claims := range []map[string]any{
		{"sub": person, "auth_time": nil},
		{"sub": person, "auth_time": nil, "email": "", "email_verified": "false"},
		{"sub": person, "auth_time": nil, "email": "someone-else@example.com", "email_verified": "false"},
	} {
		server.apple.SetClaims(claims)
		server.signInOnIPhone()
		location, cookies := server.visit("/api/v1/auth/oidc/apple/start?return_path=/calendar", nil)
		location, _ = server.visit(server.post(server.apple.ApproveForm(location)), cookies[0])
		require.Equal(t, "https://app.example.test/calendar", location)
	}
	require.Len(t, server.users(), 1)
	linked := server.linked()
	require.Len(t, linked, 1)
	require.Equal(t, "x7k2@privaterelay.appleid.com", linked[0].LinkedEmail, "neither silence nor an address nobody checked replaces it")
	require.Equal(t, "Ada Lovelace", linked[0].LinkedName)

	server.apple.SetClaims(map[string]any{"sub": "009999.stranger.0001", "auth_time": nil})
	status, out := server.send("", server.iPhone(map[string]any{"signup": true}))
	require.Equal(t, http.StatusForbidden, status, out)
	require.Equal(t, "email_unverified", out["code"], "a new account needs an address")
	require.Len(t, server.users(), 1)

	server.apple.SetClaims(map[string]any{"sub": person, "auth_time": nil})
	token := server.signInOnIPhone()
	status, out = server.send(token, server.iPhone(map[string]any{"purpose": "reauth", "action": "account.delete"}))
	require.Equal(t, http.StatusOK, status, out)
	deleted := jsonRequest(t, server.echo, http.MethodDelete, "/api/v1/auth/account", map[string]any{
		"current_password": "", "reauth_grant": out["reauth_grant"], "confirm_email": "x7k2@privaterelay.appleid.com",
	}, token)
	require.Equal(t, http.StatusOK, deleted.Code, deleted.Body.String())
	require.Empty(t, server.users())
}

// A mailbox under another spelling is found before Apple's one-time code is
// spent, so the same answer still links the sign-in.
func TestAnotherSpellingOfAnEmailLeavesApplesAnswerUsable(t *testing.T) {
	t.Parallel()
	server := newAppleServer(t, func(config *identity.Config) { config.SignupGuard = true })
	hash, err := auth.NewService("test-secret").HashPassword("current-password-123")
	require.NoError(t, err)
	_, err = server.db.NewInsert().Model(&models.User{
		ID: "user-1", Email: "adalovelace@gmail.com", Username: "ada", PasswordHash: hash, EmailVerifiedAt: time.Now(),
	}).Exec(t.Context())
	require.NoError(t, err)
	server.apple.SetClaims(map[string]any{"sub": "001234.abcdef.0987", "auth_time": nil, "email": "Ada.Lovelace+apple@gmail.com", "email_verified": "true"})

	body := server.iPhone(map[string]any{"signup": true})
	for range 2 {
		status, out := server.send("", body)
		require.Equal(t, http.StatusConflict, status, out)
		require.Equal(t, "email_in_use", out["code"])
	}
	require.Empty(t, server.apple.Live(), "the code is still unused")
}

// Pressing "Sign in" first and "Sign up" next must not cost the name, which
// Apple tells only at the first.
func TestTheNameSurvivesSigningInBeforeSigningUp(t *testing.T) {
	t.Parallel()
	server := newAppleServer(t, func(config *identity.Config) { config.RequireExplicitSignup = true })
	finish := func(start string) string {
		location, cookies := server.visit(start, nil)
		location, _ = server.visit(server.post(server.apple.ApproveForm(location)), cookies[0])
		return location
	}
	require.Contains(t, finish("/api/v1/auth/oidc/apple/start"), "error=")
	require.Empty(t, server.users())
	finish("/api/v1/auth/oidc/apple/start?signup=true")
	users := server.users()
	require.Len(t, users, 1)
	require.Equal(t, "Ada Lovelace", users[0].DisplayName)
}
