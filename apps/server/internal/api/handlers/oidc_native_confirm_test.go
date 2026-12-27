package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/identity"
	"github.com/openpost/backend/internal/services/identity/identitytest"
	"github.com/stretchr/testify/require"
)

// googlePerson is what Google says about a person: it takes no request to ask
// for the password again and does not say when that last happened.
func googlePerson() map[string]any {
	return map[string]any{"sub": "subject-1", "email": "person@example.com", "email_verified": true, "name": "Person", "auth_time": nil}
}

func (s *nativeSignInServer) signIn() string {
	s.t.Helper()
	verifier, challenge := newAppVerifier()
	response := s.exchange(s.signInCode(challenge), verifier)
	require.Equal(s.t, http.StatusOK, response.Code, response.Body.String())
	var out struct {
		Token string `json:"token"`
	}
	require.NoError(s.t, json.Unmarshal(response.Body.Bytes(), &out))
	return out.Token
}

// ask starts a confirmation or a link with the app's credential and returns the
// provider's address. The app opens it in the phone's browser, so the cookie of
// this answer never gets there.
func (s *nativeSignInServer) ask(path, token string, body map[string]any) string {
	s.t.Helper()
	response := jsonRequest(s.t, s.echo, http.MethodPost, "/api/v1/auth/oidc/"+path, body, token)
	require.Equal(s.t, http.StatusOK, response.Code, response.Body.String())
	var out struct {
		AuthorizationURL string `json:"authorization_url"`
	}
	require.NoError(s.t, json.Unmarshal(response.Body.Bytes(), &out))
	return out.AuthorizationURL
}

func (s *nativeSignInServer) answer(providerID string, answer url.Values) url.Values {
	s.t.Helper()
	req := httptest.NewRequestWithContext(s.t.Context(), http.MethodGet, "/api/v1/auth/oidc/"+providerID+"/callback?"+answer.Encode(), nil)
	rec := httptest.NewRecorder()
	s.echo.ServeHTTP(rec, req)
	require.Equal(s.t, http.StatusSeeOther, rec.Code, rec.Body.String())
	return s.returned(rec.Header().Get("Location"))
}

func (s *nativeSignInServer) finish(token, code, verifier string) (int, map[string]any) {
	s.t.Helper()
	response := jsonRequest(s.t, s.echo, http.MethodPost, "/api/v1/auth/oidc/handoff", map[string]string{"code": code, "code_verifier": verifier}, token)
	var out map[string]any
	require.NoError(s.t, json.Unmarshal(response.Body.Bytes(), &out))
	return response.Code, out
}

// confirm walks a person through the provider's page and back into the app.
func (s *nativeSignInServer) confirm(token, action string) string {
	s.t.Helper()
	verifier, challenge := newAppVerifier()
	address := s.ask("google/reauth", token, map[string]any{"action": action, "native": true, "code_challenge": challenge})
	code := s.answer("google", s.provider.Approve(address)).Get("code")
	status, out := s.finish(token, code, verifier)
	require.Equal(s.t, http.StatusOK, status, out)
	require.Equal(s.t, "reauth", out["purpose"])
	require.Equal(s.t, action, out["action"])
	return out["reauth_grant"].(string)
}

func (s *nativeSignInServer) linked() []models.UserIdentity {
	s.t.Helper()
	var stored []models.UserIdentity
	require.NoError(s.t, s.db.NewSelect().Model(&stored).Order("provider_id").Scan(s.t.Context()))
	return stored
}

func (s *nativeSignInServer) grants() int64 {
	s.t.Helper()
	count, err := s.db.NewSelect().Model((*models.ReauthGrant)(nil)).Count(s.t.Context())
	require.NoError(s.t, err)
	return count
}

func withSecondProvider(second *identitytest.Issuer) func(*identity.Config) {
	return func(config *identity.Config) {
		config.FirstParty = append(config.FirstParty, identity.EnvironmentProviderConfig{
			ID: "second", Source: "first_party", Issuer: second.URL(), ClientID: "client", ClientSecret: "secret",
			Name: "Second", Scopes: []string{"openid", "email"}, JITEnabled: true,
		})
	}
}

func TestAPersonWhoOnlyUsesGoogleDeletesTheirAccountInTheApp(t *testing.T) {
	t.Parallel()
	server := newNativeSignInServer(t)
	server.provider.SetClaims(googlePerson())
	token := server.signIn()

	refused := jsonRequest(t, server.echo, http.MethodDelete, "/api/v1/auth/account", map[string]string{
		"current_password": "", "confirm_email": "person@example.com",
	}, token)
	require.Equal(t, http.StatusUnauthorized, refused.Code, refused.Body.String())

	grant := server.confirm(token, "account.delete")
	deleted := jsonRequest(t, server.echo, http.MethodDelete, "/api/v1/auth/account", map[string]string{
		"current_password": "", "reauth_grant": grant, "confirm_email": "person@example.com",
	}, token)
	require.Equal(t, http.StatusOK, deleted.Code, deleted.Body.String())
	count, err := server.db.NewSelect().Model((*models.User)(nil)).Count(t.Context())
	require.NoError(t, err)
	require.Zero(t, count)
	require.Empty(t, server.linked())
}

func TestAConfirmationIsWorthNothingOutsideTheSessionThatAskedForIt(t *testing.T) {
	t.Parallel()
	server := newNativeSignInServer(t)
	server.provider.SetClaims(googlePerson())
	token, otherPhone := server.signIn(), server.signIn()
	ask := func() (code, verifier string) {
		verifier, challenge := newAppVerifier()
		address := server.ask("google/reauth", token, map[string]any{"action": "account.delete", "native": true, "code_challenge": challenge})
		code = server.answer("google", server.provider.Approve(address)).Get("code")
		require.NotEmpty(t, code)
		return code, verifier
	}
	for name, credential := range map[string]string{"nobody signed in": "", "another phone of the same person": otherPhone} {
		code, verifier := ask()
		status, out := server.finish(credential, code, verifier)
		require.Equal(t, http.StatusBadRequest, status, name)
		require.NotContains(t, out, "reauth_grant", name)
		status, _ = server.finish(token, code, verifier)
		require.Equal(t, http.StatusBadRequest, status, "a wrong session uses the code up")
	}
	code, _ := ask()
	other, _ := newAppVerifier()
	status, _ := server.finish(token, code, other)
	require.Equal(t, http.StatusBadRequest, status, "the code without its value is worth nothing")
	require.Zero(t, server.grants(), "nothing is granted before the app comes back for it")
}

func TestAnotherAccountOfTheProviderConfirmsNothing(t *testing.T) {
	t.Parallel()
	server := newNativeSignInServer(t)
	server.provider.SetClaims(googlePerson())
	token := server.signIn()
	someoneElse := googlePerson()
	someoneElse["sub"], someoneElse["email"] = "subject-2", "other@example.com"
	server.provider.SetClaims(someoneElse)

	verifier, challenge := newAppVerifier()
	address := server.ask("google/reauth", token, map[string]any{"action": "account.delete", "native": true, "code_challenge": challenge})
	status, out := server.finish(token, server.answer("google", server.provider.Approve(address)).Get("code"), verifier)
	require.Equal(t, http.StatusConflict, status, out)
	require.Equal(t, "identity_mismatch", out["code"])
	require.Zero(t, server.grants())
	require.Len(t, server.linked(), 1)
}

func TestTheAppLinksAnotherSignInOnceItComesBack(t *testing.T) {
	t.Parallel()
	second := identitytest.NewIssuer(t)
	second.SetClaims(map[string]any{"sub": "second-1", "email": "relay@example.com", "email_verified": true, "auth_time": nil})
	server := newNativeSignInServer(t, withSecondProvider(second))
	server.identities.SetHTTPClient("second", second.Client())
	server.provider.SetClaims(googlePerson())
	token := server.signIn()

	link := func() (code, verifier string) {
		verifier, challenge := newAppVerifier()
		address := server.ask("second/link", token, map[string]any{
			"reauth_grant": server.confirm(token, "identity.link"), "native": true, "code_challenge": challenge,
		})
		return server.answer("second", second.Approve(address)).Get("code"), verifier
	}

	// Somebody was sent the address and agreed: their sign-in is not linked,
	// because the app that asked never gets the code.
	link()
	require.Len(t, server.linked(), 1)

	code, verifier := link()
	status, out := server.finish(token, code, verifier)
	require.Equal(t, http.StatusOK, status, out)
	require.Equal(t, "link", out["purpose"])
	linked := server.linked()
	require.Len(t, linked, 2)
	require.Equal(t, linked[0].UserID, linked[1].UserID)

	// The same sign-in cannot belong to a second account.
	stranger := googlePerson()
	stranger["sub"], stranger["email"] = "subject-3", "stranger@example.com"
	server.provider.SetClaims(stranger)
	token = server.signIn()
	code, verifier = link()
	status, out = server.finish(token, code, verifier)
	require.Equal(t, http.StatusConflict, status, out)
	require.Equal(t, "identity_in_use", out["code"])
}

// browserConfirmation starts a confirmation in a browser and returns the
// provider's address and the cookie that binds it to this browser.
func (s *nativeSignInServer) browserConfirmation(token string) (address string, binding *http.Cookie) {
	s.t.Helper()
	started := jsonRequest(s.t, s.echo, http.MethodPost, "/api/v1/auth/oidc/google/reauth", map[string]any{
		"action": "account.delete", "return_path": "/settings",
	}, token)
	require.Equal(s.t, http.StatusOK, started.Code, started.Body.String())
	var out struct {
		AuthorizationURL string `json:"authorization_url"`
	}
	require.NoError(s.t, json.Unmarshal(started.Body.Bytes(), &out))
	result := started.Result()
	defer func() { _ = result.Body.Close() }()
	cookies := result.Cookies()
	require.Len(s.t, cookies, 1)
	return out.AuthorizationURL, cookies[0]
}

func (s *nativeSignInServer) browserReturn(address string, binding *http.Cookie) string {
	s.t.Helper()
	req := httptest.NewRequestWithContext(s.t.Context(), http.MethodGet, "/api/v1/auth/oidc/google/callback?"+s.provider.Approve(address).Encode(), nil)
	if binding != nil {
		req.AddCookie(binding)
	}
	rec := httptest.NewRecorder()
	s.echo.ServeHTTP(rec, req)
	return rec.Header().Get("Location")
}

func TestABrowserConfirmsWithGoogleAndOnlyWhatItStarted(t *testing.T) {
	t.Parallel()
	server := newNativeSignInServer(t)
	server.provider.SetClaims(googlePerson())
	address, binding := server.browserConfirmation(server.signIn())
	require.Contains(t, address, "prompt=select_account")
	require.NotContains(t, address, "max_age")
	require.Contains(t, server.browserReturn(address, nil), "/login?oidc_error=")
	require.Zero(t, server.grants())
	require.Contains(t, server.browserReturn(address, binding), "/settings#reauth_grant=")
}

func TestACompanyProviderHasToTellWhenThePersonSignedIn(t *testing.T) {
	t.Parallel()
	server := newNativeSignInServer(t)
	token := server.signIn()
	_, err := server.db.NewUpdate().Model((*models.IdentityProvider)(nil)).Set("source = 'organization'").Where("id = 'google'").Exec(t.Context())
	require.NoError(t, err)

	address, binding := server.browserConfirmation(token)
	require.Contains(t, address, "prompt=login")
	require.Contains(t, address, "max_age=0")
	require.Contains(t, server.browserReturn(address, binding), "/settings#reauth_grant=")

	server.provider.SetClaims(googlePerson())
	address, binding = server.browserConfirmation(token)
	require.Contains(t, server.browserReturn(address, binding), "/login?oidc_error=")
}
