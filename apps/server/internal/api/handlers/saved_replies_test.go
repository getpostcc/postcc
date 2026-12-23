package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

func savedReplyAPI(t *testing.T) (func(method, path string, body any) *httptest.ResponseRecorder, func(role string)) {
	t.Helper()
	db := testdb.New(t)
	seedFKWorkspace(t, db, "ws", "", "user-1")
	seedFKWorkspace(t, db, "other", "", "user-2")
	_, err := db.NewInsert().Model(&models.WorkspaceMember{WorkspaceID: "ws", UserID: "user-1", Role: models.WorkspaceRoleEditor}).Exec(t.Context())
	require.NoError(t, err)
	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1"))
	RegisterSavedReplyRoutes(api, db, testAuthenticator{})
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		var payload bytes.Buffer
		if body != nil {
			require.NoError(t, json.NewEncoder(&payload).Encode(body))
		}
		req := httptest.NewRequestWithContext(t.Context(), method, "/api/v1/workspaces/"+path, &payload)
		req.Header.Set("Authorization", "Bearer web-token")
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		e.ServeHTTP(out, req)
		return out
	}
	setRole := func(role string) {
		_, err := db.NewUpdate().Model((*models.WorkspaceMember)(nil)).Set("role = ?", role).Where("workspace_id = ?", "ws").Exec(t.Context())
		require.NoError(t, err)
	}
	return call, setRole
}

func listSavedReplies(t *testing.T, call func(method, path string, body any) *httptest.ResponseRecorder) []SavedReplyResponse {
	t.Helper()
	out := call(http.MethodGet, "ws/saved-replies", nil)
	require.Equal(t, http.StatusOK, out.Code, out.Body.String())
	var replies []SavedReplyResponse
	require.NoError(t, json.Unmarshal(out.Body.Bytes(), &replies))
	return replies
}

func TestQuickRepliesAreKeptPerWorkspaceAndChangedOnlyByEditors(t *testing.T) {
	t.Parallel()
	call, setRole := savedReplyAPI(t)

	created := call(http.MethodPost, "ws/saved-replies", map[string]any{"title": "  Thanks  ", "body": "  Thank you for watching!\nMore soon.  "})
	require.Equal(t, http.StatusOK, created.Code, created.Body.String())
	var saved SavedReplyResponse
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &saved))
	require.NotEmpty(t, saved.ID)
	// Spaces around the name and the text are dropped; line breaks inside stay.
	require.Equal(t, SavedReplyResponse{ID: saved.ID, Title: "Thanks", Body: "Thank you for watching!\nMore soon."}, saved)

	require.Equal(t, http.StatusOK, call(http.MethodPost, "ws/saved-replies", map[string]any{"title": "Business", "body": "Please write to us by email."}).Code)
	replies := listSavedReplies(t, call)
	require.Len(t, replies, 2)
	require.Equal(t, []string{"Business", "Thanks"}, []string{replies[0].Title, replies[1].Title})

	// A name is used once, whatever its letter case.
	duplicate := call(http.MethodPost, "ws/saved-replies", map[string]any{"title": "thanks", "body": "Again"})
	require.Equal(t, http.StatusConflict, duplicate.Code, duplicate.Body.String())
	renamed := call(http.MethodPost, "ws/saved-replies", map[string]any{"id": replies[0].ID, "title": "THANKS", "body": "Again"})
	require.Equal(t, http.StatusConflict, renamed.Code, renamed.Body.String())

	changed := call(http.MethodPost, "ws/saved-replies", map[string]any{"id": saved.ID, "title": "Thank you", "body": "Thanks a lot!"})
	require.Equal(t, http.StatusOK, changed.Code, changed.Body.String())
	replies = listSavedReplies(t, call)
	require.Len(t, replies, 2)
	require.Equal(t, SavedReplyResponse{ID: saved.ID, Title: "Thank you", Body: "Thanks a lot!"}, replies[1])

	// Another Workspace's library is closed, and its ids change nothing here.
	require.Equal(t, http.StatusForbidden, call(http.MethodGet, "other/saved-replies", nil).Code)
	require.Equal(t, http.StatusForbidden, call(http.MethodDelete, "other/saved-replies/"+saved.ID, nil).Code)
	require.Equal(t, http.StatusNotFound, call(http.MethodPost, "ws/saved-replies", map[string]any{"id": "missing", "title": "Other", "body": "Text"}).Code)

	// Someone who can only look reads the list and changes nothing.
	setRole(models.WorkspaceRoleViewer)
	require.Len(t, listSavedReplies(t, call), 2)
	require.Equal(t, http.StatusForbidden, call(http.MethodPost, "ws/saved-replies", map[string]any{"title": "New", "body": "Text"}).Code)
	require.Equal(t, http.StatusForbidden, call(http.MethodDelete, "ws/saved-replies/"+saved.ID, nil).Code)
	require.Len(t, listSavedReplies(t, call), 2)

	setRole(models.WorkspaceRoleEditor)
	require.Equal(t, http.StatusNoContent, call(http.MethodDelete, "ws/saved-replies/"+saved.ID, nil).Code)
	require.Equal(t, http.StatusNotFound, call(http.MethodDelete, "ws/saved-replies/"+saved.ID, nil).Code)
	replies = listSavedReplies(t, call)
	require.Len(t, replies, 1)
	require.Equal(t, "Business", replies[0].Title)
}

func TestQuickRepliesRefuseEmptyOverlongAndTooMany(t *testing.T) {
	t.Parallel()
	call, _ := savedReplyAPI(t)

	// Limits count characters, so sixty Chinese characters make a full name.
	fullTitle := strings.Repeat("谢", 60)
	fullBody := strings.Repeat("谢", 2000)
	require.Equal(t, http.StatusOK, call(http.MethodPost, "ws/saved-replies", map[string]any{"title": fullTitle, "body": fullBody}).Code)
	for name, input := range map[string]map[string]any{
		"blank title":    {"title": "   ", "body": "Text"},
		"blank body":     {"title": "Name", "body": " \n "},
		"overlong title": {"title": fullTitle + "谢", "body": "Text"},
		"overlong body":  {"title": "Name", "body": fullBody + "谢"},
	} {
		out := call(http.MethodPost, "ws/saved-replies", input)
		require.Truef(t, out.Code == http.StatusBadRequest || out.Code == http.StatusUnprocessableEntity, "%s: %d %s", name, out.Code, out.Body.String())
	}
	require.Len(t, listSavedReplies(t, call), 1)

	for i := 1; i < savedReplyLimit; i++ {
		out := call(http.MethodPost, "ws/saved-replies", map[string]any{"title": fmt.Sprintf("Reply %d", i), "body": "Text"})
		require.Equal(t, http.StatusOK, out.Code, out.Body.String())
	}
	full := call(http.MethodPost, "ws/saved-replies", map[string]any{"title": "One more", "body": "Text"})
	require.Equal(t, http.StatusConflict, full.Code, full.Body.String())
	require.Contains(t, full.Body.String(), "50 quick replies")
	replies := listSavedReplies(t, call)
	require.Len(t, replies, savedReplyLimit)
	// A full library still lets an existing reply be changed.
	require.Equal(t, http.StatusOK, call(http.MethodPost, "ws/saved-replies", map[string]any{"id": replies[0].ID, "title": "Changed", "body": "Text"}).Code)
}
