package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/models"
	servicecrypto "github.com/openpost/backend/internal/services/crypto"
	"github.com/openpost/backend/internal/services/externalwebhooks"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

func TestWorkspaceWebhooksBelongToAdminsAndShowTheSecretOnce(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	seedFKWorkspace(t, db, "ws", "", "user-1")
	seedFKWorkspace(t, db, "other", "", "user-2")
	_, err := db.NewInsert().Model(&models.WorkspaceMember{WorkspaceID: "ws", UserID: "user-1", Role: models.WorkspaceRoleAdmin}).Exec(t.Context())
	require.NoError(t, err)
	setRole := func(role string) {
		_, err := db.NewUpdate().Model((*models.WorkspaceMember)(nil)).Set("role = ?", role).Where("workspace_id = ?", "ws").Exec(t.Context())
		require.NoError(t, err)
	}
	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1"))
	// The real service refuses addresses that are not public https ones.
	NewWorkspaceWebhookHandler(externalwebhooks.NewService(db, servicecrypto.NewTokenEncryptor("test-webhook-key")), db, testAuthenticator{}).RegisterRoutes(api)
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		var payload bytes.Buffer
		if body != nil {
			require.NoError(t, json.NewEncoder(&payload).Encode(body))
		}
		req := httptest.NewRequestWithContext(context.Background(), method, "/api/v1/workspaces/"+path, &payload)
		req.Header.Set("Authorization", "Bearer web-token")
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		e.ServeHTTP(out, req)
		return out
	}
	type listBody struct {
		Webhooks   []WorkspaceWebhookResponse `json:"webhooks"`
		EventTypes []string                   `json:"event_types"`
		Limit      int                        `json:"limit"`
	}
	list := func() listBody {
		out := call(http.MethodGet, "ws/webhooks", nil)
		require.Equal(t, http.StatusOK, out.Code, out.Body.String())
		var body listBody
		require.NoError(t, json.Unmarshal(out.Body.Bytes(), &body))
		return body
	}

	empty := list()
	require.Empty(t, empty.Webhooks)
	require.Equal(t, []string{"post.published", "post.failed", "post.scheduled", "post.cancelled"}, empty.EventTypes)
	require.Equal(t, 5, empty.Limit)

	// An address inside the server's own network, a plain http one and an unknown event are refused.
	for _, input := range []map[string]any{
		{"url": "https://127.0.0.1/hook", "event_types": []string{"post.published"}},
		{"url": "http://8.8.8.8/hook", "event_types": []string{"post.published"}},
		{"url": "https://8.8.8.8/hook", "event_types": []string{"*"}},
	} {
		out := call(http.MethodPost, "ws/webhooks", input)
		require.Equal(t, http.StatusBadRequest, out.Code, out.Body.String())
	}
	require.Empty(t, list().Webhooks)

	created := call(http.MethodPost, "ws/webhooks", map[string]any{"url": "https://8.8.8.8/hook", "event_types": []string{"post.failed", "post.published"}})
	require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
	var createdBody struct {
		Webhook       WorkspaceWebhookResponse `json:"webhook"`
		SigningSecret string                   `json:"signing_secret"`
	}
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &createdBody))
	require.True(t, strings.HasPrefix(createdBody.SigningSecret, "whsec_"))
	require.Equal(t, "https://8.8.8.8/hook", createdBody.Webhook.URL)
	require.Equal(t, []string{"post.failed", "post.published"}, createdBody.Webhook.EventTypes)

	// The secret is shown when the webhook is made and never again.
	listed := call(http.MethodGet, "ws/webhooks", nil)
	require.Equal(t, http.StatusOK, listed.Code)
	require.Contains(t, listed.Body.String(), createdBody.Webhook.ID)
	require.NotContains(t, listed.Body.String(), "whsec_")
	require.NotContains(t, listed.Body.String(), "secret")

	// A test request is queued and listed as waiting.
	tested := call(http.MethodPost, "ws/webhooks/"+createdBody.Webhook.ID+"/test", nil)
	require.Equal(t, http.StatusAccepted, tested.Code, tested.Body.String())
	deliveries := call(http.MethodGet, "ws/webhooks/deliveries", nil)
	require.Equal(t, http.StatusOK, deliveries.Code, deliveries.Body.String())
	var deliveryRows []WorkspaceWebhookDeliveryResponse
	require.NoError(t, json.Unmarshal(deliveries.Body.Bytes(), &deliveryRows))
	require.Len(t, deliveryRows, 1)
	require.Equal(t, "ping", deliveryRows[0].EventType)
	require.Equal(t, "pending", deliveryRows[0].Status)
	require.Equal(t, createdBody.Webhook.ID, deliveryRows[0].WebhookID)
	require.NotContains(t, deliveries.Body.String(), "payload")

	// Someone who writes posts but does not run the Workspace reaches none of it.
	for _, role := range []string{models.WorkspaceRoleEditor, models.WorkspaceRoleViewer} {
		setRole(role)
		require.Equal(t, http.StatusForbidden, call(http.MethodGet, "ws/webhooks", nil).Code, role)
		require.Equal(t, http.StatusForbidden, call(http.MethodGet, "ws/webhooks/deliveries", nil).Code, role)
		require.Equal(t, http.StatusForbidden, call(http.MethodPost, "ws/webhooks", map[string]any{"url": "https://8.8.8.8/second", "event_types": []string{"post.failed"}}).Code, role)
		require.Equal(t, http.StatusForbidden, call(http.MethodPost, "ws/webhooks/"+createdBody.Webhook.ID+"/test", nil).Code, role)
		require.Equal(t, http.StatusForbidden, call(http.MethodDelete, "ws/webhooks/"+createdBody.Webhook.ID, nil).Code, role)
	}
	setRole(models.WorkspaceRoleAdmin)
	require.Len(t, list().Webhooks, 1)
	// Nor does anyone in another Workspace.
	require.Equal(t, http.StatusForbidden, call(http.MethodGet, "other/webhooks", nil).Code)
	require.Equal(t, http.StatusForbidden, call(http.MethodDelete, "other/webhooks/"+createdBody.Webhook.ID, nil).Code)

	for range 4 {
		require.Equal(t, http.StatusCreated, call(http.MethodPost, "ws/webhooks", map[string]any{"url": "https://8.8.8.8/more", "event_types": []string{"post.failed"}}).Code)
	}
	full := call(http.MethodPost, "ws/webhooks", map[string]any{"url": "https://8.8.8.8/sixth", "event_types": []string{"post.failed"}})
	require.Equal(t, http.StatusConflict, full.Code, full.Body.String())
	require.Contains(t, full.Body.String(), "already has 5 webhooks")

	require.Equal(t, http.StatusNoContent, call(http.MethodDelete, "ws/webhooks/"+createdBody.Webhook.ID, nil).Code)
	require.Equal(t, http.StatusNotFound, call(http.MethodDelete, "ws/webhooks/"+createdBody.Webhook.ID, nil).Code)
	require.Equal(t, http.StatusNotFound, call(http.MethodPost, "ws/webhooks/"+createdBody.Webhook.ID+"/test", nil).Code)
	require.Len(t, list().Webhooks, 4)
}
