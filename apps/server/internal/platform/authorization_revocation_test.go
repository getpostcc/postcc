package platform

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func respondTo(t *testing.T, respond func(*http.Request) (int, string)) {
	t.Helper()
	originalClient := httpClient
	t.Cleanup(func() { httpClient = originalClient })
	httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		status, body := respond(req)
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})}
}

// https://oauth2.googleapis.com/revoke answers 400 {"error": "invalid_token"}
// for a token it has revoked, expired or never issued (checked 2026-12-17).
func TestGoogleRevocationReportsATokenGoogleNoLongerHonours(t *testing.T) {
	revokers := map[string]AuthorizationRevoker{
		"youtube":         NewYouTubeAdapter("client", "secret", "https://app.example/cb"),
		"google business": NewGoogleBusinessAdapter("client", "secret", "https://app.example/cb"),
	}
	require.Len(t, revokers, 2)
	for name, revoker := range revokers {
		t.Run(name, func(t *testing.T) {
			status, body := http.StatusBadRequest, `{"error": "invalid_token"}`
			var asked []string
			respondTo(t, func(req *http.Request) (int, string) {
				asked = append(asked, req.Method+" "+req.URL.String())
				return status, body
			})

			err := revoker.RevokeAuthorization(t.Context(), "expired-token")
			require.ErrorIs(t, err, ErrAuthorizationAlreadyInvalid)

			// An outage is not the same answer: the authorization may still be alive.
			status, body = http.StatusServiceUnavailable, `{"error": "backend_error"}`
			err = revoker.RevokeAuthorization(t.Context(), "live-token")
			require.Error(t, err)
			require.False(t, errors.Is(err, ErrAuthorizationAlreadyInvalid))
			require.Equal(t, []string{
				"POST https://oauth2.googleapis.com/revoke",
				"POST https://oauth2.googleapis.com/revoke",
			}, asked)
		})
	}
}

// The request TikTok documents for "Revoke: When the user disconnects your app,
// your server revokes the access token."
// https://developers.tiktok.com/doc/oauth-revoke-a-user-access-token
func TestTikTokRevocationSendsTheDocumentedRequest(t *testing.T) {
	var requests int
	respondTo(t, func(req *http.Request) (int, string) {
		requests++
		require.Equal(t, http.MethodPost, req.Method)
		require.Equal(t, "https://open.tiktokapis.com/v2/oauth/revoke/", req.URL.String())
		require.Equal(t, "application/x-www-form-urlencoded", req.Header.Get("Content-Type"))
		body, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		form, err := url.ParseQuery(string(body))
		require.NoError(t, err)
		require.Equal(t, url.Values{
			"client_key":    {"app-key"},
			"client_secret": {"app-secret"},
			"token":         {"creator-access-token"},
		}, form)
		return http.StatusOK, `{}`
	})

	var revoker AuthorizationRevoker = NewTikTokAdapter("app-key", "app-secret", "https://app.example/cb")
	require.NoError(t, revoker.RevokeAuthorization(t.Context(), "creator-access-token"))
	require.Equal(t, 1, requests)
}

// Removing a connection must not wait for TikTok: an expired token has nothing
// left to revoke, and the creator can remove the app in TikTok as well.
func TestTikTokRevocationNeverBlocksRemovingAConnection(t *testing.T) {
	answers := []struct {
		name   string
		status int
		body   string
	}{
		{"rejected", http.StatusBadRequest, `{"error":"invalid_request","error_description":"The request parameters are malformed.","log_id":"202612170000000000000000000000"}`},
		{"rejected inside a success status", http.StatusOK, `{"error":"invalid_grant","error_description":"Token is expired.","log_id":"202612170000000000000000000001"}`},
		{"unavailable", http.StatusServiceUnavailable, ``},
	}
	require.Len(t, answers, 3)
	for _, answer := range answers {
		t.Run(answer.name, func(t *testing.T) {
			var requests int
			respondTo(t, func(*http.Request) (int, string) {
				requests++
				return answer.status, answer.body
			})

			require.NoError(t, NewTikTokAdapter("app-key", "app-secret", "").RevokeAuthorization(t.Context(), "creator-access-token"))
			require.Equal(t, 1, requests)
		})
	}
}
