package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/openpost/backend/internal/platform"
	"github.com/stretchr/testify/require"
)

// Google shows its permission page in the language the app is used in. Its
// reviewers need to see that page in English.
func TestAuthURLAsksGoogleForTheLanguageOfTheApp(t *testing.T) {
	e, _ := newNormServer(t, map[string]platform.Adapter{
		"youtube": platform.NewYouTubeAdapter("client", "secret", "https://app.openpost.test/cb"),
	})
	for chosen, asked := range map[string]string{"en": "en", "zh": "zh-CN"} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/accounts/youtube/auth-url?workspace_id=ws-1", nil)
		req.Header.Set("Authorization", "Bearer web-token")
		req.Header.Set("Cookie", "PARAGLIDE_LOCALE="+chosen)
		req.Header.Set("Accept-Language", "fr")
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var body struct {
			URL string `json:"url"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		shown, err := url.Parse(body.URL)
		require.NoError(t, err)
		require.Equal(t, asked, shown.Query().Get("hl"))
	}
}
