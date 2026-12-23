package handlers

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/usage"
	"github.com/stretchr/testify/require"
)

// An assistant planning several posts learns how many the plan has left, with
// scheduled posts already counted, from the numbers the plan page shows.
func TestMCPGetAllowanceSaysHowManyPostsAreLeft(t *testing.T) {
	t.Parallel()
	srv := newMCPPublishTestServer(t)
	free := entitlements.NewSubscriptionService(srv.db, entitlements.NewCloudBootstrapService()).
		WithFreePlan(entitlements.PlanSnapshot{PlanID: "free", Limits: map[entitlements.LimitKey]int64{
			entitlements.LimitPublicationsMonthly: 10, entitlements.LimitSocialAccounts: 3,
		}})
	srv.handler.SetWorkspaceAllowance(NewWorkspaceHandler(srv.db, testAuthenticator{}, free))

	ctx := t.Context()
	now := time.Now().UTC()
	_, err := usage.NewService(srv.db).IncrementMonthly(ctx, "ws-1", entitlements.LimitPublicationsMonthly, 7, now)
	require.NoError(t, err)
	_, err = srv.db.NewInsert().Model(&models.Publication{
		ID: "scheduled", WorkspaceID: "ws-1", CreatedByID: "user-1", Status: models.PublicationStatusScheduled,
		ActualRunAt: now, ContentProfile: models.ContentProfileShortText,
	}).Exec(ctx)
	require.NoError(t, err)

	result := mcpRequireToolSuccess(t, srv, "allowance", "get_allowance", map[string]any{"workspace_id": "ws-1"})
	var structured struct {
		PlanID   string `json:"plan_id"`
		RenewsAt string `json:"renews_at"`
		Items    []struct {
			Key       string `json:"key"`
			Unlimited bool   `json:"unlimited"`
			Limit     int64  `json:"limit"`
			Used      int64  `json:"used"`
			Queued    int64  `json:"queued"`
			Left      *int64 `json:"left"`
		} `json:"items"`
	}
	encoded, err := json.Marshal(result["structuredContent"])
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(encoded, &structured))
	require.Equal(t, "free", structured.PlanID)
	require.Equal(t, usage.MonthStart(now).AddDate(0, 1, 0).Format(time.RFC3339), structured.RenewsAt)
	require.Len(t, structured.Items, 5)
	posts := structured.Items[0]
	require.Equal(t, "publications_monthly", posts.Key)
	require.Equal(t, int64(10), posts.Limit)
	require.Equal(t, int64(7), posts.Used)
	require.Equal(t, int64(1), posts.Queued)
	require.NotNil(t, posts.Left)
	require.Equal(t, int64(2), *posts.Left)
	// A limit the plan does not set has nothing left to count down.
	require.Equal(t, "media_bytes_stored", structured.Items[4].Key)
	require.True(t, structured.Items[4].Unlimited)
	require.Nil(t, structured.Items[4].Left)

	content, ok := result["content"].([]any)
	require.True(t, ok)
	require.NotEmpty(t, content)
	text, _ := content[0].(map[string]any)["text"].(string)
	require.True(t, strings.HasPrefix(text, "2 of 10 posts left this month (1 scheduled already counted)."), text)
}
