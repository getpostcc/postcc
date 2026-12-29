package platform

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// Meta forces newer apps onto Facebook Login for Business: the dialog takes a
// configuration instead of a permission list.
func TestFacebookConfiguredLoginSendsTheConfigurationInsteadOfPermissions(t *testing.T) {
	t.Parallel()

	adapters, _, err := BuildAdapterRegistry([]AppConfig{{Provider: "facebook", ClientID: "meta", ClientSecret: "s",
		RedirectURI: "https://app.test/api/v1/accounts/facebook/callback", ConfigID: " config-1 "}}, RegistryOptions{})
	require.NoError(t, err)

	authURL, _ := adapters["facebook"].(*FacebookAdapter).GenerateAuthURL("state-1")
	query := mustParseQuery(t, authURL)
	require.Equal(t, "config-1", query.Get("config_id"))
	require.Equal(t, "code", query.Get("response_type"))
	require.Equal(t, "https://app.test/api/v1/accounts/facebook/callback", query.Get("redirect_uri"))
	require.Equal(t, "state-1", query.Get("state"))
	require.False(t, query.Has("scope"))
	require.False(t, query.Has("auth_type"))
}

func TestFacebookConfiguredLoginNeedsAUserToken(t *testing.T) {
	t.Setenv("META_GRAPH_API_VERSION", "v25.0")
	cases := []struct {
		name       string
		inspection string
		wantErr    string
	}{
		{name: "user token", inspection: `{"app_id":"client-id","is_valid":true,"type":"USER"}`},
		{name: "system-user token", inspection: `{"app_id":"client-id","is_valid":true,"type":"SYSTEM_USER"}`, wantErr: "must issue user access tokens"},
		{name: "another app's token", inspection: `{"app_id":"other","is_valid":true,"type":"USER"}`, wantErr: "invalid for this app"},
		{name: "invalid token", inspection: `{"app_id":"client-id","is_valid":false,"type":"USER"}`, wantErr: "invalid for this app"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			originalClient := httpClient
			defer func() { httpClient = originalClient }()
			longLived := 0
			httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/v25.0/oauth/access_token":
					require.NoError(t, req.ParseForm())
					if req.PostForm.Get(grantType) == "fb_exchange_token" {
						longLived++
						return jsonResponse(req, `{"access_token":"long-token","token_type":"bearer","expires_in":5184000}`), nil
					}
					return jsonResponse(req, `{"access_token":"short-token","token_type":"bearer","expires_in":3600}`), nil
				case "/v25.0/debug_token":
					require.Equal(t, "short-token", req.URL.Query().Get("input_token"))
					return jsonResponse(req, `{"data":`+tc.inspection+`}`), nil
				case "/v25.0/me/permissions":
					return jsonResponse(req, `{"data":[{"permission":"pages_manage_posts","status":"granted"}]}`), nil
				default:
					t.Fatalf("unexpected request %s %s", req.Method, req.URL.Path)
					return nil, nil
				}
			})}
			adapter := NewFacebookAdapter("client-id", "client-secret", "https://app.example/callback")
			adapter.configID = "config-1"

			token, err := adapter.ExchangeCode(t.Context(), "auth-code", nil)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				require.Zero(t, longLived)
				return
			}
			require.NoError(t, err)
			require.Equal(t, "long-token", token.AccessToken)
			require.Equal(t, 1, longLived)
		})
	}
}
