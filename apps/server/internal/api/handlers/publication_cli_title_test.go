package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// Command lines up to 9.9 send the first line of a new text as the title when
// the person gave none. The title a video goes out with has to survive that.
func TestAnOldCommandLineLeavesTheTitle(t *testing.T) {
	t.Parallel()
	const (
		old     = "openpost-cli/v9.9.0"
		current = old + " " + cliTitlesAreMeant
	)
	accounts := []map[string]any{{"social_account_id": "account-1"}}
	for name, test := range map[string]struct {
		client string
		change map[string]any
		title  string
	}{
		"a new text":                       {client: old, change: map[string]any{"source_text": "\n At dawn \nwith boats", "title": "At dawn"}, title: "My great video"},
		"a new text for a list":            {client: old, change: map[string]any{"source_text": "At dawn", "title": "At dawn", "renditions": accounts}, title: "My great video"},
		"an empty text":                    {client: old, change: map[string]any{"source_text": " ", "title": "Untitled post"}, title: "My great video"},
		"a title of its own":               {client: old, change: map[string]any{"source_text": "At dawn", "title": "Harbour"}, title: "Harbour"},
		"a title without a text":           {client: old, change: map[string]any{"title": "At dusk"}, title: "At dusk"},
		"a command line that says so":      {client: current, change: map[string]any{"source_text": "At dawn", "title": "At dawn"}, title: "At dawn"},
		"a program that uses the same API": {client: "n8n", change: map[string]any{"source_text": "At dawn", "title": "At dawn"}, title: "At dawn"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			post := newVideoPost(t)
			test.change["expected_revision"] = post.load(t).Revision
			response := post.put(t, test.client, test.change)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			require.Equal(t, test.title, post.load(t).Title)
			require.Equal(t, []string{test.title, test.title}, []string{post.rendition(t, "account-1").Title, post.rows(t, "account-1")[0].Title})
		})
	}
}

// put sends an update the way a program does, with the name it goes by.
func (p *waitingPost) put(t *testing.T, client string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	handler := p.handler.publicationHandler()
	handler.auth = phoneAuthenticator{}
	server := echo.New()
	handler.RegisterRoutes(humaecho.NewV4WithGroup(server, server.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0")))
	encoded, err := json.Marshal(body)
	require.NoError(t, err)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/api/v1/publications/"+p.id, bytes.NewReader(encoded))
	request.Header.Set("Authorization", "Bearer web-token")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", client)
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	return response
}
