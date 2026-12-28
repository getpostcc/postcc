package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/appclient"
	"github.com/stretchr/testify/require"
)

type fixedPrincipal Principal

func (p fixedPrincipal) AuthenticateBearer(context.Context, string) (*Principal, error) {
	principal := Principal(p)
	return &principal, nil
}

func TestTheCredentialSaysWhichClientSentARequest(t *testing.T) {
	t.Parallel()
	ios := appclient.Client{Platform: appclient.IOS, Version: "1.0.0"}
	for name, test := range map[string]struct {
		principal *Principal
		header    string
		want      appclient.Client
	}{
		"nobody signed in, web":  {want: appclient.Client{Platform: appclient.Web}},
		"nobody signed in, app":  {header: "android/1.1.0", want: appclient.Client{Platform: appclient.Android, Version: "1.1.0"}},
		"browser session":        {principal: &Principal{UserID: "u", SessionID: "s"}, want: appclient.Client{Platform: appclient.Web}},
		"browser session, claim": {principal: &Principal{UserID: "u", SessionID: "s"}, header: "ios/9.0.0", want: appclient.Client{Platform: appclient.Web}},
		"app session":            {principal: &Principal{UserID: "u", SessionID: "s", App: ios}, want: ios},
		"app session, updated":   {principal: &Principal{UserID: "u", SessionID: "s", App: ios}, header: "ios/1.3.0", want: appclient.Client{Platform: appclient.IOS, Version: "1.3.0"}},
		"app session, other":     {principal: &Principal{UserID: "u", SessionID: "s", App: ios}, header: "android/2.0.0", want: ios},
		"API token":              {principal: &Principal{UserID: "u", TokenID: "t", Scope: "cli:full"}, header: "ios/1.0.0", want: appclient.Client{Platform: appclient.Other}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := echo.New()
			api := humaecho.NewV4WithGroup(e, e.Group(""), huma.DefaultConfig("Test", "1.0.0"))
			middlewares := huma.Middlewares{RequestMetadataMiddleware()}
			if test.principal != nil {
				middlewares = append(middlewares, AuthMiddleware(api, fixedPrincipal(*test.principal)))
			}
			var got appclient.Client
			huma.Register(api, huma.Operation{OperationID: "probe", Method: http.MethodGet, Path: "/probe", Middlewares: middlewares},
				func(ctx context.Context, _ *struct{}) (*struct{}, error) {
					got = appclient.FromContext(ctx)
					return nil, nil
				})
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/probe", nil)
			request.Header.Set("Authorization", "Bearer token")
			request.Header.Set(appclient.Header, test.header)
			response := httptest.NewRecorder()
			e.ServeHTTP(response, request)
			require.Equal(t, http.StatusNoContent, response.Code)
			require.Equal(t, test.want, got)
		})
	}
	require.Equal(t, appclient.Client{Platform: appclient.Other}, appclient.FromContext(t.Context()), "the server's own work")
}
