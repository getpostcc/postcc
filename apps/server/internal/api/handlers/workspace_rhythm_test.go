package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/publishingrhythm"
	"github.com/stretchr/testify/require"
)

func putWorkspaceJSON(t *testing.T, srv *workspaceTestServer, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var payload bytes.Buffer
	require.NoError(t, json.NewEncoder(&payload).Encode(body))
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, path, &payload)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer web-token")
	rec := httptest.NewRecorder()
	srv.echo.ServeHTTP(rec, req)
	return rec
}

func decodeRhythm(t *testing.T, response *httptest.ResponseRecorder) WorkspaceRhythmResponse {
	t.Helper()
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var body WorkspaceRhythmResponse
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	return body
}

// seedRhythmPost stores a post with one destination in the given state.
func seedRhythmPost(t *testing.T, srv *workspaceTestServer, id, status, renditionStatus string, at time.Time) {
	t.Helper()
	ctx := t.Context()
	publication := models.Publication{
		ID: id, WorkspaceID: "ws-1", CreatedByID: "user-1", ContentProfile: models.ContentProfileShortText,
		Status: status, ScheduledAt: at, ActualRunAt: at,
	}
	_, err := srv.db.NewInsert().Model(&publication).Exec(ctx)
	require.NoError(t, err)
	_, err = srv.db.NewInsert().Model(&models.SocialAccount{
		ID: "account-" + id, WorkspaceID: "ws-1", Platform: "bluesky", AccountID: "did:plc:" + id, Slug: id,
		AccessTokenEnc: []byte("sealed"), IsActive: true, CreatedAt: at,
	}).Exec(ctx)
	require.NoError(t, err)
	_, err = srv.db.NewInsert().Model(&models.Rendition{
		ID: "rendition-" + id, PublicationID: id, SocialAccountID: "account-" + id, TargetKey: "default",
		Platform: "bluesky", Profile: "post", Status: renditionStatus,
	}).Exec(ctx)
	require.NoError(t, err)
}

func TestWorkspaceRhythmCountsThisWeekAndTheStreakInTheWorkspaceWeek(t *testing.T) {
	t.Parallel()
	srv := newWorkspaceTestServer(t, nil)
	seedWorkspaceUserAndMember(t, srv.db, "user-1", "user@example.com", models.WorkspaceRoleEditor)
	now := time.Now().UTC()
	thisWeek := publishingrhythm.WeekOf(publishingrhythm.Day(now, time.UTC), 1)
	// Noon keeps every seeded post inside its intended day.
	noon := func(weeksAgo int) time.Time { return thisWeek.AddDate(0, 0, -7*weeksAgo).Add(12 * time.Hour) }

	seedRhythmPost(t, srv, "sent-now", models.PublicationStatusPublished, models.RenditionStatusPublished, noon(0))
	seedRhythmPost(t, srv, "sent-last-week", models.PublicationStatusPublished, models.RenditionStatusPublished, noon(1))
	seedRhythmPost(t, srv, "sent-before", models.PublicationStatusPublished, models.RenditionStatusPublished, noon(2))
	// A gap four weeks back ends the run: the post five weeks back is outside it.
	seedRhythmPost(t, srv, "sent-long-ago", models.PublicationStatusPublished, models.RenditionStatusPublished, noon(5))
	// Posts that only failed, or are only drafts, never count.
	seedRhythmPost(t, srv, "failed", models.PublicationStatusFailed, models.RenditionStatusFailed, noon(3))
	seedRhythmPost(t, srv, "waiting", models.PublicationStatusScheduled, models.RenditionStatusScheduled, noon(0))
	seedRhythmPost(t, srv, "waiting-next-week", models.PublicationStatusScheduled, models.RenditionStatusScheduled, noon(-1))

	body := decodeRhythm(t, srv.getJSON(t, "/api/v1/workspaces/ws-1/rhythm", "web-token"))

	require.Equal(t, WorkspaceRhythmResponse{
		WeekStart: thisWeek.Format(time.DateOnly), WeekEnd: thisWeek.AddDate(0, 0, 6).Format(time.DateOnly),
		Published: 1, Scheduled: 1, StreakWeeks: 3, State: "published",
	}, body)
}

func TestWeeklyGoalIsSetByAnAdminAndPlansPostingTimesOnlyWhenThereAreNone(t *testing.T) {
	t.Parallel()
	srv := newWorkspaceTestServer(t, nil)
	seedWorkspaceUserAndMember(t, srv.db, "user-1", "user@example.com", models.WorkspaceRoleAdmin)
	ctx := t.Context()

	body := decodeRhythm(t, putWorkspaceJSON(t, srv, "/api/v1/workspaces/ws-1/weekly-goal", map[string]any{"posts": 3, "plan_times": true}))
	require.Equal(t, 3, body.Goal)
	require.Equal(t, "none", body.State)

	var planned []models.PostingSchedule
	require.NoError(t, srv.db.NewSelect().Model(&planned).Where("workspace_id = ?", "ws-1").Order("day_of_week").Scan(ctx))
	require.Len(t, planned, 3)
	days := []int{planned[0].DayOfWeek, planned[1].DayOfWeek, planned[2].DayOfWeek}
	require.Equal(t, []int{1, 3, 5}, days, "three posts a week land on Monday, Wednesday and Friday")
	for _, slot := range planned {
		require.True(t, slot.IsActive)
		require.Equal(t, 10, slot.UTCHour)
	}

	// Raising the goal leaves the times the Workspace now has alone.
	body = decodeRhythm(t, putWorkspaceJSON(t, srv, "/api/v1/workspaces/ws-1/weekly-goal", map[string]any{"posts": 5, "plan_times": true}))
	require.Equal(t, 5, body.Goal)
	count, err := srv.db.NewSelect().Model((*models.PostingSchedule)(nil)).Where("workspace_id = ?", "ws-1").Count(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 3, count)

	body = decodeRhythm(t, putWorkspaceJSON(t, srv, "/api/v1/workspaces/ws-1/weekly-goal", map[string]any{"posts": 0}))
	require.Zero(t, body.Goal)

	tooMany := putWorkspaceJSON(t, srv, "/api/v1/workspaces/ws-1/weekly-goal", map[string]any{"posts": 51})
	require.Equal(t, http.StatusUnprocessableEntity, tooMany.Code, tooMany.Body.String())
}

func TestWeeklyGoalAndStreakPauseAreRefusedToEditors(t *testing.T) {
	t.Parallel()
	srv := newWorkspaceTestServer(t, nil)
	seedWorkspaceUserAndMember(t, srv.db, "user-1", "user@example.com", models.WorkspaceRoleEditor)

	goal := putWorkspaceJSON(t, srv, "/api/v1/workspaces/ws-1/weekly-goal", map[string]any{"posts": 3})
	require.Equal(t, http.StatusForbidden, goal.Code, goal.Body.String())
	pause := putWorkspaceJSON(t, srv, "/api/v1/workspaces/ws-1/streak-pause", map[string]any{"weeks": 1})
	require.Equal(t, http.StatusForbidden, pause.Code, pause.Body.String())

	exists, err := srv.db.NewSelect().Model((*models.WorkspaceWeeklyGoal)(nil)).Where("workspace_id = ?", "ws-1").Exists(t.Context())
	require.NoError(t, err)
	require.False(t, exists)
}

func TestStreakPauseKeepsTheRunAndStopsAtFourWeeksInARow(t *testing.T) {
	t.Parallel()
	srv := newWorkspaceTestServer(t, nil)
	seedWorkspaceUserAndMember(t, srv.db, "user-1", "user@example.com", models.WorkspaceRoleAdmin)
	ctx := t.Context()
	now := time.Now().UTC()
	thisWeek := publishingrhythm.WeekOf(publishingrhythm.Day(now, time.UTC), 1)

	// Two weeks with a post, then two paused weeks without one, then now.
	seedRhythmPost(t, srv, "three-back", models.PublicationStatusPublished, models.RenditionStatusPublished, thisWeek.AddDate(0, 0, -21).Add(12*time.Hour))
	seedRhythmPost(t, srv, "four-back", models.PublicationStatusPublished, models.RenditionStatusPublished, thisWeek.AddDate(0, 0, -28).Add(12*time.Hour))
	for _, weeksAgo := range []int{1, 2} {
		_, err := srv.db.NewInsert().Model(&models.WorkspaceStreakPause{
			WorkspaceID: "ws-1", WeekStart: thisWeek.AddDate(0, 0, -7*weeksAgo), CreatedAt: now,
		}).Exec(ctx)
		require.NoError(t, err)
	}

	body := decodeRhythm(t, srv.getJSON(t, "/api/v1/workspaces/ws-1/rhythm", "web-token"))
	require.Equal(t, 2, body.StreakWeeks, "the paused weeks are passed over")
	require.Equal(t, "none", body.State)

	// Two weeks are already used up, so three more do not fit.
	tooLong := putWorkspaceJSON(t, srv, "/api/v1/workspaces/ws-1/streak-pause", map[string]any{"weeks": 3})
	require.Equal(t, http.StatusConflict, tooLong.Code, tooLong.Body.String())
	body = decodeRhythm(t, srv.getJSON(t, "/api/v1/workspaces/ws-1/rhythm", "web-token"))
	require.Equal(t, "none", body.State, "a refused pause changes nothing")

	body = decodeRhythm(t, putWorkspaceJSON(t, srv, "/api/v1/workspaces/ws-1/streak-pause", map[string]any{"weeks": 2}))
	require.Equal(t, "paused", body.State)
	require.Equal(t, thisWeek.AddDate(0, 0, 13).Format(time.DateOnly), body.PausedUntil)
	require.Equal(t, 2, body.StreakWeeks)

	// Resuming drops the weeks still ahead and keeps the ones behind.
	body = decodeRhythm(t, putWorkspaceJSON(t, srv, "/api/v1/workspaces/ws-1/streak-pause", map[string]any{"weeks": 0}))
	require.Equal(t, "none", body.State)
	require.Empty(t, body.PausedUntil)
	require.Equal(t, 2, body.StreakWeeks)
	count, err := srv.db.NewSelect().Model((*models.WorkspaceStreakPause)(nil)).Where("workspace_id = ?", "ws-1").Count(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 2, count)

	// A week that already has a post needs no pause, so the pause begins with the next one.
	seedRhythmPost(t, srv, "this-week", models.PublicationStatusPublished, models.RenditionStatusPublished, thisWeek.Add(time.Minute))
	body = decodeRhythm(t, putWorkspaceJSON(t, srv, "/api/v1/workspaces/ws-1/streak-pause", map[string]any{"weeks": 1}))
	require.Equal(t, "published", body.State)
	require.Equal(t, 3, body.StreakWeeks)
	require.Equal(t, thisWeek.AddDate(0, 0, 13).Format(time.DateOnly), body.PausedUntil)
	// The post ended the earlier stretch, so all four weeks are available again.
	body = decodeRhythm(t, putWorkspaceJSON(t, srv, "/api/v1/workspaces/ws-1/streak-pause", map[string]any{"weeks": 4}))
	require.Equal(t, thisWeek.AddDate(0, 0, 34).Format(time.DateOnly), body.PausedUntil)
}
