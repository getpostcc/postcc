package identitytest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

// The names an Apple developer team has in tests.
const (
	AppleTeamID     = "TEAM123456"
	AppleKeyID      = "KEY1234567"
	AppleServicesID = "com.example.web"
	AppleAppID      = "com.example.app"
)

// Apple plays Sign in with Apple the way Apple documents it: signed client
// secrets, codes that work once, a form instead of a query, the person's name
// only the first time, and a revocation endpoint.
type Apple struct {
	*Issuer
	secretKey *ecdsa.PrivateKey

	// The mutex of Issuer guards what follows.
	granted   map[string]appleGrant
	introduce bool
	live      []string
	revoked   []string
	failure   int
}

type appleGrant struct{ clientID, redirectURI, nonce string }

// NewApple starts an Apple that stops with the test.
func NewApple(t testing.TB) *Apple {
	t.Helper()
	signing, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	secret, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	apple := &Apple{
		Issuer: &Issuer{t: t, key: signing}, secretKey: secret, granted: map[string]appleGrant{}, introduce: true,
	}
	// Apple does not say when the person last typed a password, and sends some
	// booleans as text.
	apple.SetClaims(map[string]any{
		"sub": "001234.abcdef.0987", "email": "x7k2@privaterelay.appleid.com", "email_verified": "true",
		"is_private_email": "true", "auth_time": nil,
	})
	apple.server = httptest.NewServer(http.HandlerFunc(apple.serveHTTP))
	t.Cleanup(apple.server.Close)
	return apple
}

// PrivateKey is the .p8 file the team downloaded.
func (a *Apple) PrivateKey() string {
	a.t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(a.secretKey)
	require.NoError(a.t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// Fail makes the token and revocation endpoints answer with status, until 0.
func (a *Apple) Fail(status int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.failure = status
}

// Revoked lists the refresh tokens Apple was told to forget.
func (a *Apple) Revoked() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.revoked)
}

// Live lists the refresh tokens in use.
func (a *Apple) Live() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.live)
}

func (a *Apple) grant(granted appleGrant) string {
	code := rand.Text()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.granted[code] = granted
	return code
}

// SignInOnIPhone returns what the system hands the app for the app's value.
func (a *Apple) SignInOnIPhone(nonce string) (identityToken, code string) {
	a.t.Helper()
	digest := sha256.Sum256([]byte(nonce))
	hashed := hex.EncodeToString(digest[:])
	return a.IDToken(AppleAppID, map[string]any{"nonce": hashed}), a.grant(appleGrant{clientID: AppleAppID, nonce: hashed})
}

// ApproveForm plays the person who agrees on Apple's page and returns the form
// the browser posts back.
func (a *Apple) ApproveForm(authorizationURL string) url.Values {
	a.t.Helper()
	parsed, err := url.Parse(authorizationURL)
	require.NoError(a.t, err)
	query := parsed.Query()
	require.Equal(a.t, "form_post", query.Get("response_mode"))
	require.Equal(a.t, AppleServicesID, query.Get("client_id"))
	for name := range query {
		require.Contains(a.t, []string{"client_id", "nonce", "redirect_uri", "response_mode", "response_type", "scope", "state"}, name)
	}
	form := url.Values{"state": {query.Get("state")}, "code": {a.grant(appleGrant{
		clientID: AppleServicesID, redirectURI: query.Get("redirect_uri"), nonce: query.Get("nonce"),
	})}}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.introduce {
		form.Set("user", `{"name":{"firstName":"Ada","lastName":"Lovelace"},"email":"x7k2@privaterelay.appleid.com"}`)
	}
	a.introduce = false
	return form
}

func (a *Apple) serveHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		a.writeJSON(w, map[string]any{
			"issuer": a.URL(), "authorization_endpoint": a.URL() + "/auth/authorize",
			"token_endpoint": a.URL() + "/auth/token", "revocation_endpoint": a.URL() + "/auth/revoke",
			"jwks_uri": a.URL() + "/jwks", "response_types_supported": []string{"code"},
			"subject_types_supported": []string{"pairwise"}, "id_token_signing_alg_values_supported": []string{"RS256"},
			"token_endpoint_auth_methods_supported": []string{"client_secret_post"},
		})
	case "/auth/token":
		a.token(w, r)
	case "/auth/revoke":
		a.revoke(w, r)
	default:
		a.Issuer.serveHTTP(w, r)
	}
}

// client checks who is asking and answers for Apple when that fails.
func (a *Apple) client(w http.ResponseWriter, r *http.Request) (string, bool) {
	a.mu.Lock()
	failure := a.failure
	a.mu.Unlock()
	if failure != 0 {
		http.Error(w, "", failure)
		return "", false
	}
	clientID := r.PostFormValue("client_id")
	claims := jwt.MapClaims{}
	token, err := jwt.ParseWithClaims(r.PostFormValue("client_secret"), claims, func(*jwt.Token) (any, error) {
		return a.secretKey.Public(), nil
	}, jwt.WithValidMethods([]string{"ES256"}), jwt.WithIssuer(AppleTeamID), jwt.WithSubject(clientID),
		jwt.WithAudience("https://appleid.apple.com"), jwt.WithExpirationRequired(), jwt.WithIssuedAt())
	known := clientID == AppleServicesID || clientID == AppleAppID
	if err != nil || !known || token.Header["kid"] != AppleKeyID {
		a.refuse(w, "invalid_client")
		return "", false
	}
	if expires, err := claims.GetExpirationTime(); err != nil || time.Until(expires.Time) > 15777000*time.Second {
		a.refuse(w, "invalid_client")
		return "", false
	}
	return clientID, true
}

func (a *Apple) refuse(w http.ResponseWriter, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_, _ = w.Write([]byte(`{"error":"` + code + `"}`))
}

func (a *Apple) token(w http.ResponseWriter, r *http.Request) {
	clientID, ok := a.client(w, r)
	if !ok {
		return
	}
	a.mu.Lock()
	granted, known := a.granted[r.PostFormValue("code")]
	delete(a.granted, r.PostFormValue("code"))
	refreshToken := "apple-refresh-" + rand.Text()
	if known {
		a.live = append(a.live, refreshToken)
	}
	a.mu.Unlock()
	if !known || granted.clientID != clientID || granted.redirectURI != r.PostFormValue("redirect_uri") ||
		r.PostFormValue("grant_type") != "authorization_code" || r.PostForm.Has("code_verifier") {
		a.refuse(w, "invalid_grant")
		return
	}
	a.writeJSON(w, map[string]any{
		"access_token": "access-token", "token_type": "Bearer", "expires_in": 3600, "refresh_token": refreshToken,
		"id_token": a.IDToken(clientID, map[string]any{"nonce": granted.nonce}),
	})
}

func (a *Apple) revoke(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.client(w, r); !ok {
		return
	}
	if r.PostFormValue("token_type_hint") != "refresh_token" {
		a.refuse(w, "invalid_request")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.revoked = append(a.revoked, r.PostFormValue("token"))
}
