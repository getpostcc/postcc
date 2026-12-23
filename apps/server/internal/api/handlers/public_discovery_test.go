package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// Assistants and crawlers read these to find the MCP server, so they describe
// PostCC and point at its own help, never at the upstream project.
func TestPublicDiscoveryDescribesPostCC(t *testing.T) {
	t.Parallel()
	e := echo.New()
	NewPublicDiscoveryHandler("https://app.getpostcc.com", "v1.2.3").RegisterRoutes(e)
	get := func(path string) string {
		t.Helper()
		recorder := httptest.NewRecorder()
		e.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		require.NotContains(t, recorder.Body.String(), "openpo.st")
		require.NotContains(t, recorder.Body.String(), "OpenPost")
		return recorder.Body.String()
	}

	var card struct {
		Name       string `json:"name"`
		Title      string `json:"title"`
		Version    string `json:"version"`
		WebsiteURL string `json:"websiteUrl"`
		Repository any    `json:"repository"`
		Icons      []struct {
			Source string `json:"src"`
		} `json:"icons"`
		Remotes []struct {
			Type string `json:"type"`
			URL  string `json:"url"`
		} `json:"remotes"`
	}
	require.NoError(t, json.Unmarshal([]byte(get("/.well-known/mcp/server-card.json")), &card))
	require.Equal(t, "PostCC", card.Title)
	require.Equal(t, "1.2.3", card.Version)
	require.Equal(t, "https://getpostcc.com", card.WebsiteURL)
	require.Nil(t, card.Repository, "no repository until the source is published")
	require.Len(t, card.Icons, 1)
	require.Equal(t, "https://getpostcc.com/app-icon.svg", card.Icons[0].Source)
	require.Len(t, card.Remotes, 1)
	require.Equal(t, "streamable-http", card.Remotes[0].Type)
	require.Equal(t, "https://app.getpostcc.com/mcp", card.Remotes[0].URL)
	require.JSONEq(t, get("/.well-known/mcp/server-card.json"), get("/mcp/server-card"))

	require.Contains(t, get("/.well-known/api-catalog"), `"https://getpostcc.com/help/ai-assistant/"`)
}
