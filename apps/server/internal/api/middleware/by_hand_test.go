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
	"github.com/openpost/backend/internal/services/byhand"
	"github.com/stretchr/testify/require"
)

// Somebody signed in reaches every platform, in a browser or in the app. What
// comes in with a token does not reach the ones left to people.
func TestOnlyASignedInPersonReachesAPlatformLeftToPeople(t *testing.T) {
	byhand.SetPlatforms([]string{"youtube"})
	t.Cleanup(func() { byhand.SetPlatforms(nil) })
	for name, test := range map[string]struct {
		principal Principal
		withheld  bool
	}{
		"browser session":      {principal: Principal{UserID: "u", SessionID: "s"}},
		"app session":          {principal: Principal{UserID: "u", SessionID: "s", App: appclient.Client{Platform: appclient.Android}}},
		"access key":           {principal: Principal{UserID: "u", TokenID: "t"}, withheld: true},
		"command line":         {principal: Principal{UserID: "u", TokenID: "t", Scope: "cli:full"}, withheld: true},
		"assistant":            {principal: Principal{UserID: "u", Scope: "mcp:full"}, withheld: true},
		"external application": {principal: Principal{UserID: "u", TokenID: "t", InstallationID: "i"}, withheld: true},
	} {
		t.Run(name, func(t *testing.T) {
			e := echo.New()
			api := humaecho.NewV4WithGroup(e, e.Group(""), huma.DefaultConfig("Test", "1.0.0"))
			got := map[string]bool{}
			huma.Register(api, huma.Operation{OperationID: "probe", Method: http.MethodGet, Path: "/probe", Middlewares: huma.Middlewares{AuthMiddleware(api, fixedPrincipal(test.principal))}},
				func(ctx context.Context, _ *struct{}) (*struct{}, error) {
					got["api"] = byhand.Withholds(ctx, "youtube")
					return nil, nil
				})
			e.GET("/plain", func(c echo.Context) error {
				AttachPrincipal(c, &test.principal)
				got["plain"] = byhand.Withholds(c.Request().Context(), "youtube")
				return c.NoContent(http.StatusNoContent)
			})
			for _, path := range []string{"/probe", "/plain"} {
				request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
				request.Header.Set("Authorization", "Bearer token")
				e.ServeHTTP(httptest.NewRecorder(), request)
			}
			require.Equal(t, test.withheld, got["plain"])
			if reached, ok := got["api"]; ok {
				require.Equal(t, test.withheld, reached)
			} else {
				require.Equal(t, "assistant", name, "only an assistant's token is turned away from the API as such")
			}
		})
	}
}
