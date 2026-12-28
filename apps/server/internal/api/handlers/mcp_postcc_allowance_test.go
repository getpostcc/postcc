package handlers

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/billing"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/usage"
	"github.com/stretchr/testify/require"
)

// An assistant learns whether anything can go out before it writes a week of
// posts, from the numbers the plan page shows.
func TestMCPGetAllowanceSaysWhetherPostsCanGoOut(t *testing.T) {
	t.Parallel()
	srv := newMCPPublishTestServer(t)
	plans := entitlements.NewSubscriptionService(srv.db, entitlements.NewCloudBootstrapService()).WithoutPlan(billing.NoPlanLimits())
	srv.handler.SetWorkspaceAllowance(NewWorkspaceHandler(srv.db, testAuthenticator{}, plans))
	ctx := t.Context()
	now := time.Now().UTC()
	_, err := srv.db.NewInsert().Model(&models.Publication{
		ID: "scheduled", WorkspaceID: "ws-1", CreatedByID: "user-1", Status: models.PublicationStatusScheduled,
		ActualRunAt: now.Add(time.Hour), ContentProfile: models.ContentProfileShortText,
	}).Exec(ctx)
	require.NoError(t, err)
	type allowance struct {
		PlanID       string `json:"plan_id"`
		PlanState    string `json:"plan_state"`
		CanPublish   bool   `json:"can_publish"`
		WaitingPosts int    `json:"waiting_posts"`
		RenewsAt     string `json:"renews_at"`
		Items        []struct {
			Key       string `json:"key"`
			Unlimited bool   `json:"unlimited"`
			Limit     int64  `json:"limit"`
			Used      int64  `json:"used"`
			Left      *int64 `json:"left"`
		} `json:"items"`
	}
	read := func() (allowance, string) {
		t.Helper()
		result := mcpRequireToolSuccess(t, srv, "allowance", "get_allowance", map[string]any{"workspace_id": "ws-1"})
		var structured allowance
		encoded, err := json.Marshal(result["structuredContent"])
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(encoded, &structured))
		content, ok := result["content"].([]any)
		require.True(t, ok)
		require.NotEmpty(t, content)
		text, _ := content[0].(map[string]any)["text"].(string)
		return structured, text
	}

	before, text := read()
	require.Equal(t, "none", before.PlanState)
	require.False(t, before.CanPublish)
	require.Equal(t, 1, before.WaitingPosts)
	require.Equal(t, usage.MonthStart(now).AddDate(0, 1, 0).Format(time.RFC3339), before.RenewsAt)
	require.Len(t, before.Items, 4)
	require.Equal(t, "social_accounts", before.Items[0].Key)
	require.EqualValues(t, 5, before.Items[0].Limit)
	require.EqualValues(t, 5-before.Items[0].Used, *before.Items[0].Left)
	require.Equal(t, "No plan is running, so nothing can go out yet. Accounts can be connected and drafts written; publishing, scheduling and replying need a plan. 1 scheduled posts wait for one.", text)

	var organizationID string
	require.NoError(t, srv.db.NewSelect().Model((*models.Workspace)(nil)).Column("organization_id").Where("id = ?", "ws-1").Scan(ctx, &organizationID))
	require.NoError(t, billing.UpsertAdminSubscription(ctx, srv.db, organizationID, "agency", now))
	gifted, text := read()
	require.True(t, gifted.CanPublish)
	require.True(t, gifted.Items[1].Unlimited, "a limit the plan does not set has nothing left to count down")
	require.Nil(t, gifted.Items[1].Left)
	require.Equal(t, "Posts can go out. There is no limit on how many.", text, "a reviewer reads nothing about paying")
}
