// Package identitytest runs an OpenID Connect provider for tests.
package identitytest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	josejwt "github.com/go-jose/go-jose/v4/jwt"
	"github.com/stretchr/testify/require"
)

const keyID = "identitytest-key"

// Issuer signs ID tokens for the person set with SetClaims and checks PKCE and
// the client the way a provider does.
type Issuer struct {
	t      testing.TB
	server *httptest.Server
	key    *rsa.PrivateKey

	mu     sync.Mutex
	claims map[string]any
	codes  map[string]authorization
}

type authorization struct {
	clientID, nonce, challenge string
}

// NewIssuer starts a provider that stops with the test.
func NewIssuer(t testing.TB) *Issuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	issuer := &Issuer{t: t, key: key, codes: map[string]authorization{}}
	issuer.SetClaims(map[string]any{"sub": "subject-1", "email": "person@example.com", "email_verified": true, "name": "Person"})
	issuer.server = httptest.NewServer(http.HandlerFunc(issuer.serveHTTP))
	t.Cleanup(issuer.server.Close)
	return issuer
}

// URL is the issuer identifier.
func (i *Issuer) URL() string { return i.server.URL }

// Client reaches the provider.
func (i *Issuer) Client() *http.Client { return i.server.Client() }

// SetClaims replaces what the provider says about the person who signs in.
func (i *Issuer) SetClaims(claims map[string]any) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.claims = claims
}

// Approve plays the person who agrees on the provider's page and returns the
// query the provider sends the browser back with.
func (i *Issuer) Approve(authorizationURL string) url.Values {
	i.t.Helper()
	parsed, err := url.Parse(authorizationURL)
	require.NoError(i.t, err)
	query := parsed.Query()
	require.Equal(i.t, "S256", query.Get("code_challenge_method"))
	code := rand.Text()
	i.mu.Lock()
	i.codes[code] = authorization{
		clientID: query.Get("client_id"), nonce: query.Get("nonce"), challenge: query.Get("code_challenge"),
	}
	i.mu.Unlock()
	return url.Values{"code": {code}, "state": {query.Get("state")}}
}

func (i *Issuer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		i.writeJSON(w, map[string]any{
			"issuer": i.URL(), "authorization_endpoint": i.URL() + "/authorize",
			"token_endpoint": i.URL() + "/token", "jwks_uri": i.URL() + "/jwks",
			"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	case "/jwks":
		i.writeJSON(w, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{
			Key: i.key.Public(), KeyID: keyID, Algorithm: string(jose.RS256), Use: "sig",
		}}})
	case "/token":
		i.exchange(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (i *Issuer) exchange(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	i.mu.Lock()
	granted, ok := i.codes[r.Form.Get("code")]
	delete(i.codes, r.Form.Get("code"))
	i.mu.Unlock()
	digest := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
	if !ok || base64.RawURLEncoding.EncodeToString(digest[:]) != granted.challenge {
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
		return
	}
	i.writeJSON(w, map[string]any{
		"access_token": "access-token", "token_type": "Bearer", "expires_in": 300,
		"id_token": i.IDToken(granted.clientID, map[string]any{"nonce": granted.nonce}),
	})
}

// IDToken signs a token for audience. Overrides replace claims, and nil removes
// one.
func (i *Issuer) IDToken(audience string, overrides map[string]any) string {
	i.t.Helper()
	now := time.Now()
	claims := map[string]any{
		"iss": i.URL(), "aud": audience, "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(), "auth_time": now.Unix(),
	}
	i.mu.Lock()
	for name, value := range i.claims {
		claims[name] = value
	}
	i.mu.Unlock()
	for name, value := range overrides {
		claims[name] = value
	}
	for name, value := range claims {
		if value == nil {
			delete(claims, name)
		}
	}
	signer, err := jose.NewSigner(
		jose.SigningKey{Algorithm: jose.RS256, Key: i.key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", keyID),
	)
	require.NoError(i.t, err)
	token, err := josejwt.Signed(signer).Claims(claims).Serialize()
	require.NoError(i.t, err)
	return token
}

func (i *Issuer) writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		i.t.Errorf("write provider response: %v", err)
	}
}
