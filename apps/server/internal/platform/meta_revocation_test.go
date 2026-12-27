package platform

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// Meta accepts a revocation from a user or the app only, and PostCC keeps the
// Page's token: the app looks up who granted it and withdraws that login.
// https://developers.facebook.com/docs/facebook-login/guides/permissions/request-revoke
func TestMetaRevocationWithdrawsTheLoginBehindAPageToken(t *testing.T) {
	const (
		inspect  = "GET /v25.0/debug_token?input_token=page-token"
		withdraw = "DELETE /v25.0/1207059/permissions"
		person   = `{"data":{"app_id":"meta-app","type":"PAGE","is_valid":true,"user_id":"1207059","profile_id":"42"}}`
	)
	type answer struct {
		status int
		body   string
	}
	cases := []struct {
		name      string
		inspected answer
		withdrawn answer
		wantAsked []string
		wantErr   error // nil and !retryable: withdrawn
		retryable bool
	}{
		{name: "withdrawn", inspected: answer{200, person}, withdrawn: answer{200, `{"success":true}`}, wantAsked: []string{inspect, withdraw}},
		{name: "withdrawn, answered with a bare true", inspected: answer{200, person}, withdrawn: answer{200, `true`}, wantAsked: []string{inspect, withdraw}},
		{
			name:      "the person is numbered without quotes and the token has expired",
			inspected: answer{200, `{"data":{"app_id":"meta-app","type":"PAGE","is_valid":false,"user_id":1207059}}`},
			withdrawn: answer{200, `{"success":true}`}, wantAsked: []string{inspect, withdraw},
		},
		{
			name:      "the person removed the app at Meta",
			inspected: answer{200, `{"data":{"app_id":"meta-app","is_valid":false,"error":{"code":190,"subcode":458},"scopes":[]}}`},
			wantAsked: []string{inspect}, wantErr: ErrAuthorizationAlreadyInvalid,
		},
		{
			name:      "the token belongs to a business's system user",
			inspected: answer{200, `{"data":{"app_id":"meta-app","type":"SYSTEM_USER","is_valid":true,"user_id":"1207059"}}`},
			wantAsked: []string{inspect}, wantErr: ErrRevocationRefused,
		},
		{
			name:      "Meta refuses for good",
			inspected: answer{200, person}, withdrawn: answer{403, `{"error":{"code":200,"type":"OAuthException"}}`},
			wantAsked: []string{inspect, withdraw}, wantErr: ErrRevocationRefused,
		},
		{
			name:      "Meta did not carry it out",
			inspected: answer{200, person}, withdrawn: answer{200, `{"success":false}`},
			wantAsked: []string{inspect, withdraw}, wantErr: ErrRevocationRefused,
		},
		{
			name:      "the app's own credentials are wrong",
			inspected: answer{400, `{"error":{"code":190,"type":"OAuthException"}}`},
			wantAsked: []string{inspect}, wantErr: ErrRevocationRefused,
		},
		{name: "Meta is down", inspected: answer{503, `Sorry, something went wrong`}, wantAsked: []string{inspect}, retryable: true},
		{
			name:      "Meta limits the app's requests",
			inspected: answer{200, person}, withdrawn: answer{400, `{"error":{"code":4,"type":"OAuthException"}}`},
			wantAsked: []string{inspect, withdraw}, retryable: true,
		},
	}
	require.Len(t, cases, 10)
	for name, revoker := range map[string]AuthorizationRevoker{
		"facebook":  NewFacebookAdapter("meta-app", "meta-secret", "https://app.example/cb"),
		"instagram": NewInstagramAdapter("meta-app", "meta-secret", "https://app.example/cb"),
	} {
		for _, tc := range cases {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				var asked []string
				respondTo(t, func(req *http.Request) (int, string) {
					require.Equal(t, "graph.facebook.com", req.URL.Host)
					require.Equal(t, "Bearer meta-app|meta-secret", req.Header.Get("Authorization"))
					asked = append(asked, req.Method+" "+req.URL.RequestURI())
					if req.Method == http.MethodGet {
						return tc.inspected.status, tc.inspected.body
					}
					return tc.withdrawn.status, tc.withdrawn.body
				})

				err := revoker.RevokeAuthorization(t.Context(), "page-token")
				require.Equal(t, tc.wantAsked, asked)
				if tc.retryable {
					require.Error(t, err)
					require.NotErrorIs(t, err, ErrRevocationRefused)
					require.NotErrorIs(t, err, ErrAuthorizationAlreadyInvalid)
					return
				}
				require.ErrorIs(t, err, tc.wantErr)
				if err != nil {
					require.NotContains(t, err.Error(), "secret")
					require.NotContains(t, err.Error(), "page-token")
				}
			})
		}
	}
}

func TestInstagramLoginIsRemovedWithoutAskingMeta(t *testing.T) {
	respondTo(t, func(req *http.Request) (int, string) {
		t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
		return http.StatusOK, `{}`
	})
	adapter := NewInstagramLoginAdapter("ig-app", "ig-secret", "https://app.example/cb")
	require.ErrorIs(t, adapter.RevokeAuthorization(t.Context(), "ig-token"), ErrRevocationRefused)
}
