package handlers

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/medialifecycle"
	"github.com/stretchr/testify/require"
)

// A video whose post went out, or that somebody deleted, waits in the Trash for
// a week. Uploading the same file again must give media that can be used.
func TestUploadingATrashedFileAgainTakesItOutOfTheTrash(t *testing.T) {
	t.Parallel()
	content := deferredTestVideo(4096)
	sum := sha256.Sum256(content)
	hash := hex.EncodeToString(sum[:])
	upload := map[string]func(*testing.T, *mediaDirectUploadTestServer, *fakeDirectUploadStorage) string{
		"the client knows the hash": func(t *testing.T, srv *mediaDirectUploadTestServer, _ *fakeDirectUploadStorage) string {
			response := srv.postJSON(t, "/api/v1/media/upload-session", map[string]any{
				"workspace_id": "ws-1", "filename": "again.mp4", "mime_type": "video/mp4", "size": len(content),
				"client_sha256": hash, "retention_class": medialifecycle.RetentionTemporary,
			})
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			var session CreateMediaUploadSessionResponse
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &session))
			require.True(t, session.Deduped)
			return session.MediaID
		},
		"the server finds out": func(t *testing.T, srv *mediaDirectUploadTestServer, storage *fakeDirectUploadStorage) string {
			mediaID := srv.createUploadSession(t, "again.mp4", "video/mp4", int64(len(content)))
			storage.objects[mediaID+".mp4"] = content
			response := srv.postJSON(t, "/api/v1/media/upload-session/"+mediaID+"/complete", map[string]any{"workspace_id": "ws-1"})
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			var result MediaUploadResult
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
			return result.ID
		},
		"through the server": func(t *testing.T, srv *mediaDirectUploadTestServer, _ *fakeDirectUploadStorage) string {
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			require.NoError(t, writer.WriteField("workspace_id", "ws-1"))
			part, err := writer.CreateFormFile("file", "again.mp4")
			require.NoError(t, err)
			_, err = part.Write(content)
			require.NoError(t, err)
			require.NoError(t, writer.Close())
			request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/media/upload", &body)
			request.Header.Set("Authorization", "Bearer web-token")
			request.Header.Set("Content-Type", writer.FormDataContentType())
			response := httptest.NewRecorder()
			srv.echo.ServeHTTP(response, request)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			var result MediaUploadResult
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
			return result.ID
		},
	}
	for name, send := range upload {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			storage := newFakeDirectUploadStorage()
			storage.objects["published.mp4"] = content
			srv := newMediaDirectUploadTestServer(t, storage, entitlements.NewSelfHostedService())
			trashedAt := time.Now().UTC().Add(-time.Hour)
			_, err := srv.db.NewInsert().Model(&models.MediaAttachment{
				ID: "published", WorkspaceID: "ws-1", FilePath: "published.mp4", FileHash: hash, Size: int64(len(content)),
				AssetKind: "library", MimeType: "video/mp4", ProcessingStatus: mediaReadyStatus, RetentionClass: medialifecycle.RetentionTemporary,
				CreatedAt: trashedAt, TrashedAt: trashedAt, PurgeAfter: trashedAt.Add(medialifecycle.TrashRetentionAge),
				TrashReason: medialifecycle.TrashReasonPublished,
			}).Exec(t.Context())
			require.NoError(t, err)

			require.Equal(t, "published", send(t, srv, storage))
			stored := loadUploadRow(t, srv, "published")
			require.True(t, stored.TrashedAt.IsZero())
			require.True(t, stored.PurgeAfter.IsZero())
			want := medialifecycle.RetentionLibrary
			if name == "the client knows the hash" {
				want = medialifecycle.RetentionTemporary
			}
			require.Equal(t, want, stored.RetentionClass, "an upload for the library shows in the library")
		})
	}
}
