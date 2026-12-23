package handlers

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/stretchr/testify/require"
)

func TestAccountLastChoicesAreReadByMembersOnly(t *testing.T) {
	t.Parallel()
	srv := newWorkspaceTestServer(t, nil)
	seedWorkspaceUserAndMember(t, srv.db, "user-1", "user@example.com", models.WorkspaceRoleViewer)
	ctx := t.Context()
	now := time.Now().UTC()
	_, err := srv.db.NewInsert().Model(&models.SocialAccount{
		ID: "account-1", WorkspaceID: "ws-1", Platform: "youtube", AccountID: "channel-1", Slug: "one",
		AccessTokenEnc: []byte("encrypted"), IsActive: true, CreatedAt: now,
	}).Exec(ctx)
	require.NoError(t, err)
	_, err = srv.db.NewInsert().Model(&models.Publication{
		ID: "sent", WorkspaceID: "ws-1", CreatedByID: "user-1", ContentProfile: models.ContentProfileShortText,
		Status: models.PublicationStatusPublished, CreatedAt: now, UpdatedAt: now,
	}).Exec(ctx)
	require.NoError(t, err)
	_, err = srv.db.NewInsert().Model(&models.Rendition{
		ID: "sent-1", PublicationID: "sent", SocialAccountID: "account-1", TargetKey: "account-1", Platform: "youtube",
		Profile:      models.ContentProfileShortText,
		SettingsJSON: `{"privacy":"unlisted","embeddable":false,"title":"Level 12"}`,
		Status:       models.RenditionStatusPublished, CreatedAt: now, UpdatedAt: now,
	}).Exec(ctx)
	require.NoError(t, err)

	response := srv.getJSON(t, "/api/v1/workspaces/ws-1/account-last-choices", "web-token")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var body struct {
		Accounts []AccountLastChoices `json:"accounts"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Equal(t, []AccountLastChoices{{
		SocialAccountID: "account-1", Settings: map[string]any{"privacy": "unlisted", "embeddable": false},
	}}, body.Accounts)

	_, err = srv.db.NewDelete().Model((*models.WorkspaceMember)(nil)).Where("workspace_id = ?", "ws-1").Exec(ctx)
	require.NoError(t, err)
	_, err = srv.db.NewDelete().Model((*models.OrganizationMember)(nil)).Where("organization_id = ?", "org-1").Exec(ctx)
	require.NoError(t, err)
	refused := srv.getJSON(t, "/api/v1/workspaces/ws-1/account-last-choices", "web-token")
	require.Contains(t, []int{http.StatusForbidden, http.StatusNotFound}, refused.Code, refused.Body.String())
}
