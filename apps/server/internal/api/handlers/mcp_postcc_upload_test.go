package handlers

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/stretchr/testify/require"
)

// With an object store the file goes there directly, past the proxy that
// refuses large requests, and a second request adds it to the library.
func TestMCPCreateMediaUploadGoesStraightToTheObjectStore(t *testing.T) {
	t.Parallel()
	srv := newMCPPublishTestServer(t)
	storage := newFakeDirectUploadStorage()
	media := NewMediaHandler(srv.db, storage, nil, testAuthenticator{}, nil)
	media.SetEntitlement(entitlements.NewSelfHostedService())
	srv.handler.SetMediaStorage(storage)
	srv.handler.SetMediaHandler(media)
	srv.handler.SetUploadURL("https://upload.postcc.test/")
	_, err := srv.db.NewInsert().Model(&models.UserSession{ID: "session-1", UserID: "user-1", ExpiresAt: time.Now().Add(time.Hour), CreatedAt: time.Now()}).Exec(t.Context())
	require.NoError(t, err)
	srv.handler.auth = mcpScopeAuthenticator{
		"writer": {UserID: "user-1", Scope: "mcp:full", WorkspaceID: "ws-1", SessionID: "session-1", ClientID: "client-1"},
		"reader": {UserID: "user-1", Scope: "mcp:read", WorkspaceID: "ws-1", SessionID: "session-1", ClientID: "client-1"},
	}
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
	require.NoError(t, err)

	type prepared struct {
		Command string `json:"command"`
		Upload  struct {
			URL string `json:"url"`
		} `json:"upload"`
		Complete struct {
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"complete"`
	}
	prepare := func(token, filename string, size int64) (prepared, string) {
		t.Helper()
		resp := srv.request(t, token, map[string]any{
			"jsonrpc": "2.0", "id": "prepare", "method": "tools/call",
			"params": map[string]any{"name": "create_media_upload", "arguments": map[string]any{
				"workspace_id": "ws-1", "filename": filename, "mime_type": "image/png", "size": size,
			}},
		})
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		var out struct {
			Result struct {
				Structured prepared `json:"structuredContent"`
			} `json:"result"`
		}
		require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &out))
		return out.Result.Structured, resp.Body.String()
	}
	complete := func(authorization string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp/media-upload/complete", nil)
		req.Header.Set("Authorization", authorization)
		rec := httptest.NewRecorder()
		srv.echo.ServeHTTP(rec, req)
		return rec
	}

	upload, body := prepare("writer", "cover.png", int64(len(png)))
	require.True(t, strings.HasPrefix(upload.Upload.URL, "https://uploads.openpost.test/"), body)
	require.Equal(t, "https://upload.postcc.test/mcp/media-upload/complete", upload.Complete.URL)
	authorization := upload.Complete.Headers["Authorization"]
	require.Contains(t, upload.Command, upload.Upload.URL)
	require.Contains(t, upload.Command, `-H "Content-Type: image/png"`)
	require.Contains(t, upload.Command, authorization)

	// Nothing has arrived yet: refused, and the token still works afterwards.
	require.NotEqual(t, http.StatusCreated, complete(authorization).Code)

	storage.objects[storage.lastInput.Key] = png
	done := complete(authorization)
	require.Equal(t, http.StatusCreated, done.Code, done.Body.String())
	require.Contains(t, done.Body.String(), `"original_filename":"cover.png"`)
	require.Equal(t, http.StatusUnauthorized, complete(authorization).Code, "the token works once")

	// A token names its media; one that was changed to name another is refused.
	other, _ := prepare("writer", "other.png", int64(len(png)))
	secret, _, _ := strings.Cut(other.Complete.Headers["Authorization"], ".")
	_, firstMedia, _ := strings.Cut(authorization, ".")
	require.Equal(t, http.StatusUnauthorized, complete(secret+"."+firstMedia).Code)

	_, body = prepare("reader", "cover.png", int64(len(png)))
	require.NotContains(t, body, "Upload ", "a read-only connection gets no upload command")
}
