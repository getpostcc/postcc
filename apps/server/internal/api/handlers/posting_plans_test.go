package handlers

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/postingplans"
	"github.com/stretchr/testify/require"
)

// Named plans live beside the Workspace's own posting schedule: the older
// /posting-schedules endpoints keep seeing and replacing only that schedule.
func TestPostingPlansSitBesideTheWorkspaceScheduleAndFillABatch(t *testing.T) {
	t.Parallel()
	srv := newMCPTestServer(t)
	server := echo.New()
	api := humaecho.NewV4WithGroup(server, server.Group("/api/v1"), huma.DefaultConfig("Test", "1"))
	schedules := NewPostingScheduleHandler(srv.db, testAuthenticator{})
	schedules.ListSchedules(api)
	schedules.SuggestSchedule(api)
	schedules.RegisterPlans(api)
	publications := srv.handler.publicationHandler()
	publications.auth = testAuthenticator{}
	publications.RegisterRoutes(api)
	ctx := t.Context()
	call := func(method, path string, body any, want int) []byte {
		t.Helper()
		response := publicationApplicationRequest(ctx, t, server, method, path, body)
		require.Equal(t, want, response.Code, response.Body.String())
		return response.Body.Bytes()
	}
	listPlans := func() (string, []postingplans.Plan) {
		var out struct {
			Timezone    string                  `json:"timezone"`
			Plans       []postingplans.Plan     `json:"plans"`
			Suggestions []PostingPlanSuggestion `json:"suggestions"`
		}
		require.NoError(t, json.Unmarshal(call(http.MethodGet, "/api/v1/posting-plans?workspace_id=ws-1", nil, http.StatusOK), &out))
		require.Len(t, out.Suggestions, 10, "one suggestion for each of 1 to 10 posts a day")
		require.Equal(t, 2, out.Suggestions[1].PostsPerDay)
		require.Equal(t, []PostingPlanClock{{Hour: 8}, {Hour: 18}}, out.Suggestions[1].Times, "the times posts_per_day 2 saves")
		return out.Timezone, out.Plans
	}

	timezone, plans := listPlans()
	require.Len(t, plans, 1)
	require.True(t, plans[0].Default)
	require.Empty(t, plans[0].Times)
	loc, err := time.LoadLocation(timezone)
	require.NoError(t, err)

	var shorts postingplans.Plan
	require.NoError(t, json.Unmarshal(call(http.MethodPost, "/api/v1/posting-plans", map[string]any{
		"workspace_id": "ws-1", "name": "Shorts", "posts_per_day": 2, "days": []int{1, 3},
	}, http.StatusOK), &shorts))
	require.Len(t, shorts.Times, 4, "two suggested times on Monday and Wednesday")
	call(http.MethodPost, "/api/v1/posting-plans", map[string]any{"workspace_id": "ws-1", "name": "shorts"}, http.StatusBadRequest)

	call(http.MethodPatch, "/api/v1/posting-plans/default", map[string]any{
		"workspace_id": "ws-1",
		"times": []map[string]any{
			{"days": []int{0, 1, 2, 3, 4, 5, 6}, "hour": 9, "minute": 0},
			{"days": []int{0, 1, 2, 3, 4, 5, 6}, "hour": 21, "minute": 0, "account_id": "account-1"},
		},
	}, http.StatusOK)

	var legacy []PostingScheduleResponse
	require.NoError(t, json.Unmarshal(call(http.MethodGet, "/api/v1/posting-schedules?workspace_id=ws-1", nil, http.StatusOK), &legacy))
	require.Len(t, legacy, 7, "only the shared times of the default plan")
	for _, slot := range legacy {
		require.Equal(t, 9, slot.LocalHour)
	}
	call(http.MethodPost, "/api/v1/posting-schedules/suggest", map[string]any{"workspace_id": "ws-1", "posts_per_day": 1, "replace": true}, http.StatusOK)
	_, plans = listPlans()
	require.Len(t, plans, 2)
	perAccount := 0
	for _, slot := range plans[0].Times {
		if slot.AccountID != "" {
			perAccount++
		}
	}
	require.Equal(t, 7, perAccount, "replacing the schedule keeps the per-account times")
	require.Len(t, plans[1].Times, 4, "and leaves the named plan alone")

	var placed struct {
		Placements []postingplans.Placement `json:"placements"`
	}
	require.NoError(t, json.Unmarshal(call(http.MethodPost, "/api/v1/posting-plans/"+shorts.ID+"/placement", map[string]any{
		"workspace_id": "ws-1", "account_ids": []string{"account-1"}, "count": 2,
	}, http.StatusOK), &placed))
	require.Len(t, placed.Placements, 2)
	for _, placement := range placed.Placements {
		local := placement.At.In(loc)
		require.Contains(t, []time.Weekday{time.Monday, time.Wednesday}, local.Weekday())
		require.Contains(t, []int{8, 18}, local.Hour())
	}
	require.True(t, placed.Placements[0].At.Before(placed.Placements[1].At))

	draft, err := publications.publicationApplication().Create(ctx, "user-1", CreatePublicationBody{WorkspaceID: "ws-1", SourceText: "Batch me", SocialAccountIDs: []string{"account-1"}})
	require.NoError(t, err)
	start := time.Now().In(loc)
	var preview struct {
		Items []BatchScheduleItem `json:"items"`
	}
	require.NoError(t, json.Unmarshal(call(http.MethodPost, "/api/v1/publications/batch-schedule/preview", map[string]any{
		"workspace_id": "ws-1", "publication_ids": []string{draft.ID}, "plan_id": shorts.ID,
		"start_date": start.Format(time.DateOnly), "end_date": start.AddDate(0, 0, 14).Format(time.DateOnly),
		"hour": 0, "minute": 0, "interval_days": 1, "use_slots": false,
	}, http.StatusOK), &preview))
	require.Len(t, preview.Items, 1)
	batched, err := time.Parse(time.RFC3339, preview.Items[0].ScheduledAt)
	require.NoError(t, err)
	require.True(t, batched.Equal(placed.Placements[0].At), "a batch takes the plan's first free time: %s", preview.Items[0].ScheduledAt)

	// A per-account time must name one of the post's own accounts.
	later := time.Now().Add(72 * time.Hour).UTC().Truncate(time.Minute)
	foreign := []PublicationDestinationSchedule{{SocialAccountID: "account-other-workspace", ScheduledAt: later.Add(time.Hour)}}
	err = publications.publicationApplication().Update(ctx, "user-1", draft.ID, PublicationUpdateBody{ExpectedRevision: draft.Revision, ScheduledAt: &later, DestinationSchedules: &foreign})
	require.ErrorContains(t, err, "must be a destination of this post")

	call(http.MethodDelete, "/api/v1/posting-plans/default?workspace_id=ws-1", nil, http.StatusBadRequest)
	call(http.MethodDelete, "/api/v1/posting-plans/"+shorts.ID+"?workspace_id=ws-1", nil, http.StatusNoContent)
	_, plans = listPlans()
	require.Len(t, plans, 1)
	remaining, err := srv.db.NewSelect().Model((*models.PostingSchedule)(nil)).Where("plan_id IS NOT NULL").Count(ctx)
	require.NoError(t, err)
	require.Zero(t, remaining)
}
