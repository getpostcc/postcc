package platform

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// networkTestServer stands in for one network. It swaps the package HTTP
// client, so its tests cannot run in parallel.
func networkTestServer(t *testing.T, routes map[string]http.HandlerFunc) string {
	t.Helper()
	mux := http.NewServeMux()
	for pattern, handler := range routes {
		mux.HandleFunc(pattern, handler)
	}
	server := httptest.NewServer(mux)
	original := httpClient
	httpClient = server.Client()
	t.Cleanup(func() {
		httpClient = original
		server.Close()
	})
	return server.URL
}

func networkAnswer(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func readNetworkJSON(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	body := map[string]any{}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		t.Errorf("request body: %v", err)
	}
	return body
}

// networkWriteTest publishes one post to a network that refuses or loses it.
type networkWriteTest struct {
	// route is the request that creates the post.
	route string
	// others are the requests that come before it.
	others map[string]http.HandlerFunc
	// publish sends one post through an adapter that talks to base.
	publish func(ctx context.Context, base string, req *PublishRequest) (PublishResult, error)
	// expired, limited and tooBig are the network's own answers.
	expired, limited, tooBig string
	tooBigStatus             int
	tooBigCode               string
	// afterTimeout says whether a lost answer may be asked for again.
	afterTimeout PublishRetrySafety
}

func (n networkWriteTest) send(ctx context.Context, t *testing.T, create http.HandlerFunc) (result PublishResult, writes int, err error) {
	t.Helper()
	routes := map[string]http.HandlerFunc{n.route: create}
	for pattern, handler := range n.others {
		routes[pattern] = handler
	}
	req := &PublishRequest{OperationID: "op-1"}
	req.SetWriteFence(func(PublishResult) error { writes++; return nil }, nil)
	result, err = n.publish(ctx, networkTestServer(t, routes), req)
	return result, writes, err
}

// run covers the four ways a post goes wrong after it left us: the token
// expired, too many requests, a file the network finds too big, and an answer
// that never came although the post arrived.
func (n networkWriteTest) run(t *testing.T) {
	t.Helper()
	refused := func(status int, body string, headers map[string]string) *HTTPError {
		_, writes, err := n.send(t.Context(), t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			for key, value := range headers {
				w.Header().Set(key, value)
			}
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		})
		require.Equal(t, 1, writes)
		var providerErr *HTTPError
		require.ErrorAs(t, err, &providerErr)
		require.Equal(t, status, providerErr.StatusCode)
		return providerErr
	}

	refused(http.StatusUnauthorized, n.expired, nil)
	require.Equal(t, 30*time.Second, refused(http.StatusTooManyRequests, n.limited, map[string]string{"Retry-After": "30"}).RetryAfter)
	if n.tooBigStatus != 0 {
		require.Equal(t, n.tooBigCode, refused(n.tooBigStatus, n.tooBig, nil).Code)
	}

	arrived := make(chan struct{}, 2)
	ctx, cancel := context.WithTimeout(t.Context(), 400*time.Millisecond)
	defer cancel()
	result, writes, err := n.send(ctx, t, func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		arrived <- struct{}{}
		<-r.Context().Done()
	})
	var transport *TransportError
	require.ErrorAs(t, err, &transport)
	require.Equal(t, TransportFailureTimeout, transport.Kind)
	require.Equal(t, 1, writes)
	require.Len(t, arrived, 1, "the post arrived once and is not sent again")
	require.Equal(t, n.afterTimeout, result.RetrySafety)
}

//nolint:paralleltest // Swaps the package HTTP client.
func TestOAuthNetworkExchangesAndRefreshesTokens(t *testing.T) {
	var form url.Values
	base := networkTestServer(t, map[string]http.HandlerFunc{
		"POST /token": func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			form = r.PostForm
			// Kick documents expires_in as text and Twitch the scope as a list.
			_, _ = io.WriteString(w, `{"access_token":"a1","refresh_token":"r1","expires_in":"3600","scope":["chat:write","user:read"]}`)
		},
	})
	app := oauthNetworkApp{
		name: "network", clientID: "client", clientSecret: "app-secret", redirectURI: "https://app.example/callback",
		authorizeURL: "https://network.example/authorize", tokenURL: base + "/token", scopes: []string{"user:read", "chat:write"},
	}

	address, _ := app.GenerateAuthURL("state-1")
	signIn, err := url.Parse(address)
	require.NoError(t, err)
	require.Equal(t, url.Values{
		"client_id": {"client"}, "redirect_uri": {"https://app.example/callback"}, "response_type": {"code"},
		"scope": {"user:read chat:write"}, "state": {"state-1"},
	}, signIn.Query())
	// The verifier and challenge of RFC 7636, appendix B.
	require.Equal(t, url.Values{
		"code_challenge": {"E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"}, "code_challenge_method": {"S256"},
	}, pkceChallenge("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"))

	_, err = app.exchangePKCECode(t.Context(), "code", nil)
	require.ErrorContains(t, err, "PKCE")
	token, err := app.exchangePKCECode(t.Context(), "code", map[string]string{"code_verifier": "verifier"})
	require.NoError(t, err)
	require.Equal(t, "verifier", form.Get("code_verifier"))
	require.Equal(t, "https://app.example/callback", form.Get("redirect_uri"))
	require.Equal(t, 3600, token.ExpiresIn)
	require.Equal(t, "chat:write user:read", token.Extra["scope"])

	refreshed, err := app.RefreshToken(t.Context(), RefreshTokenInput{RefreshToken: "r0"})
	require.NoError(t, err)
	require.Equal(t, "refresh_token", form.Get("grant_type"))
	require.Equal(t, "r0", form.Get("refresh_token"))
	require.Equal(t, "r1", refreshed.RefreshToken)
	_, err = app.RefreshToken(t.Context(), RefreshTokenInput{})
	require.ErrorContains(t, err, "refresh token")
}

func TestNetworkTagsReadListsAndText(t *testing.T) {
	t.Parallel()
	require.Equal(t, []string{"launch", "indie dev"}, networkTags(map[string]any{"tags": "#launch, indie dev,, Launch"}))
	require.Equal(t, []string{"sketch"}, networkTags(map[string]any{"tags": []any{" sketch ", 3}}))
	require.Empty(t, networkTags(nil))
}

// A token that ran out must not keep its connection from being removed, and its
// refresh token still has to be revoked, so the answer is not plain success.
//
//nolint:paralleltest // Swaps the package HTTP client.
func TestRevokingADeadTokenSaysThatItIsDead(t *testing.T) {
	answer := networkAnswer(http.StatusOK, "")
	base := networkTestServer(t, map[string]http.HandlerFunc{
		"POST /revoke": func(w http.ResponseWriter, r *http.Request) { answer(w, r) },
	})
	for name, network := range map[string]struct {
		adapter AuthorizationRevoker
		dead    []int
	}{
		"twitch": {twitchTestAdapter(base), []int{http.StatusBadRequest}},
		"kick":   {kickTestAdapter(base), []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusNotFound}},
		"whop":   {whopTestAdapter(base), []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusNotFound}},
	} {
		answer = networkAnswer(http.StatusOK, "")
		require.NoError(t, network.adapter.RevokeAuthorization(t.Context(), "token"), name)
		for _, status := range network.dead {
			answer = networkAnswer(status, `{"message":"Invalid token"}`)
			require.ErrorIs(t, network.adapter.RevokeAuthorization(t.Context(), "token"), ErrAuthorizationAlreadyInvalid, "%s %d", name, status)
			answer = networkAnswer(status, `{"error":"invalid_client"}`)
			err := network.adapter.RevokeAuthorization(t.Context(), "token")
			require.Error(t, err, "%s %d", name, status)
			require.NotErrorIs(t, err, ErrAuthorizationAlreadyInvalid, "%s %d: our own app was refused", name, status)
		}
		answer = networkAnswer(http.StatusServiceUnavailable, "")
		err := network.adapter.RevokeAuthorization(t.Context(), "token")
		require.Error(t, err, name)
		require.NotErrorIs(t, err, ErrAuthorizationAlreadyInvalid, "%s: the token may still be alive", name)
	}
}
