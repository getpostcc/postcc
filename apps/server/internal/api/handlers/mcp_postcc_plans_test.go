package handlers

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/openpost/backend/internal/jobregistry"
	"github.com/openpost/backend/internal/models"
	"github.com/stretchr/testify/require"
)

// nextClock is the first hour:00 in loc strictly after now.
func nextClock(now time.Time, loc *time.Location, hour int) time.Time {
	local := now.In(loc)
	at := time.Date(local.Year(), local.Month(), local.Day(), hour, 0, 0, 0, loc)
	if !at.After(now) {
		at = at.AddDate(0, 0, 1)
	}
	return at.UTC()
}

// An assistant sets up a plan in which one account posts at 09:00 and every
// other account at 20:00, then queues a post into it without naming a time.
func TestMCPAssistantQueuesAPostIntoAPostingPlan(t *testing.T) {
	t.Parallel()
	srv := newMCPPublishTestServer(t)
	ctx := t.Context()
	_, err := srv.db.NewUpdate().Model((*models.Workspace)(nil)).
		Set("timezone = ?", "Asia/Shanghai").Set("random_delay_minutes = 0").
		Where("id = ?", "ws-1").Exec(ctx)
	require.NoError(t, err)
	// The fixture's X account is ready to publish; a second one joins it.
	second := models.SocialAccount{
		ID: "account-x-2", WorkspaceID: "ws-1", Platform: "x", AccountID: "x-2", AccountUsername: "second",
		Slug: "x-second", AccessTokenEnc: []byte("token"), IsActive: true, CreatedAt: time.Date(2026, 6, 30, 15, 0, 0, 0, time.UTC),
	}
	_, err = srv.db.NewInsert().Model(&second).Exec(ctx)
	require.NoError(t, err)
	ensurePermissiveProviderReadinessFixture(t, srv.db)

	saved := mcpRequireToolSuccess(t, srv, "save", "save_posting_plan", map[string]any{
		"workspace_id": "ws-1", "name": "Evening posts",
		"times": []map[string]any{
			{"days": []int{0, 1, 2, 3, 4, 5, 6}, "hour": 20, "minute": 0},
			{"days": []int{0, 1, 2, 3, 4, 5, 6}, "hour": 9, "minute": 0, "account_id": "account-1"},
		},
	})
	encoded, err := json.Marshal(saved["structuredContent"])
	require.NoError(t, err)
	var plan struct {
		Plan struct {
			ID    string `json:"id"`
			Times []any  `json:"times"`
		} `json:"plan"`
	}
	require.NoError(t, json.Unmarshal(encoded, &plan))
	require.NotEmpty(t, plan.Plan.ID)
	require.Len(t, plan.Plan.Times, 14)

	listed := mcpRequireToolSuccess(t, srv, "list", "list_posting_plans", map[string]any{"workspace_id": "ws-1"})
	text := listed["content"].([]any)[0].(map[string]any)["text"].(string)
	require.Contains(t, text, "every day 20:00")
	require.Contains(t, text, "every day 09:00 for account account-1")
	require.Contains(t, text, "Default plan")

	created := mcpRequireToolSuccess(t, srv, "create", "create_post", map[string]any{
		"workspace_id": "ws-1", "content_profile": "short_text", "source_text": "A plan picks the time.",
		"social_account_ids": []string{"account-1", "account-x-2"},
	})
	var post models.Publication
	require.NoError(t, srv.db.NewSelect().Model(&post).Where("workspace_id = ?", "ws-1").Scan(ctx))
	require.NotNil(t, created)

	shanghai, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)
	now := time.Now()
	mcpRequireToolSuccess(t, srv, "queue", "update_post", map[string]any{
		"post_id": post.ID, "expected_revision": post.Revision, "posting_plan_id": plan.Plan.ID,
	})

	require.NoError(t, srv.db.NewSelect().Model(&post).WherePK().Scan(ctx))
	var renditions []models.Rendition
	require.NoError(t, srv.db.NewSelect().Model(&renditions).Where("publication_id = ?", post.ID).Scan(ctx))
	require.Len(t, renditions, 2)
	effective := map[string]time.Time{}
	for _, rendition := range renditions {
		effective[rendition.SocialAccountID] = post.ScheduledAt
		if !rendition.ScheduleOverride.IsZero() {
			effective[rendition.SocialAccountID] = rendition.ScheduleOverride
		}
	}
	morning, evening := nextClock(now, shanghai, 9), nextClock(now, shanghai, 20)
	require.True(t, effective["account-1"].Equal(morning), "the account keeps to its own 09:00: %s", effective["account-1"])
	require.True(t, effective["account-x-2"].Equal(evening), "the other account takes the shared 20:00: %s", effective["account-x-2"])
	earliest := morning
	if evening.Before(earliest) {
		earliest = evening
	}
	require.True(t, post.ScheduledAt.Equal(earliest), "the post's time is its earliest account time")

	// A time and a plan together are refused.
	conflict := mcpCallToolResult(t, srv, "both", "update_post", map[string]any{
		"post_id": post.ID, "expected_revision": post.Revision, "posting_plan_id": plan.Plan.ID,
		"scheduled_at": time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339),
	})
	failed, ok := conflict["result"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, true, failed["isError"])

	// Scheduling sends each account at its own time.
	mcpRequireToolSuccess(t, srv, "schedule", "schedule_post", map[string]any{
		"post_id": post.ID, "expected_revision": post.Revision,
	})
	var jobs []models.Job
	require.NoError(t, srv.db.NewSelect().Model(&jobs).Where("scope_id = ?", post.ID).Where("status = ?", jobregistry.StatusPending).Scan(ctx))
	require.Len(t, jobs, 2)
	runAt := []time.Time{jobs[0].RunAt.UTC(), jobs[1].RunAt.UTC()}
	require.ElementsMatch(t, []time.Time{morning, evening}, runAt)
}

// A post with no accounts is reported as unready everywhere an assistant asks,
// instead of validating, dry-running and then failing as a server problem.
func TestMCPPostWithoutAccountsSaysToAddThem(t *testing.T) {
	t.Parallel()
	srv := newMCPPublishTestServer(t)
	ctx := t.Context()
	ensurePermissiveProviderReadinessFixture(t, srv.db)
	mcpRequireToolSuccess(t, srv, "create", "create_post", map[string]any{
		"workspace_id": "ws-1", "content_profile": "short_text", "source_text": "No accounts yet.",
	})
	var post models.Publication
	require.NoError(t, srv.db.NewSelect().Model(&post).Where("workspace_id = ?", "ws-1").Scan(ctx))
	_, err := srv.db.NewUpdate().Model((*models.Publication)(nil)).
		Set("scheduled_at = ?", time.Now().Add(48*time.Hour).UTC()).Where("id = ?", post.ID).Exec(ctx)
	require.NoError(t, err)

	validated := mcpRequireToolSuccess(t, srv, "validate", "validate_post", map[string]any{"post_id": post.ID})
	require.Equal(t, false, validated["structuredContent"].(map[string]any)["valid"])
	require.Contains(t, mcpResultText(t, validated), "Choose at least one account.")

	for _, call := range []struct {
		name string
		args map[string]any
	}{
		{"dry run", map[string]any{"post_id": post.ID, "expected_revision": post.Revision, "dry_run": true}},
		{"schedule", map[string]any{"post_id": post.ID, "expected_revision": post.Revision}},
	} {
		response := mcpCallToolResult(t, srv, call.name, "schedule_post", call.args)
		result := response["result"].(map[string]any)
		require.Equal(t, true, result["isError"], call.name)
		require.Contains(t, mcpResultText(t, result), "Choose at least one account.", call.name)
	}

	planned := mcpCallToolResult(t, srv, "plan", "update_post", map[string]any{
		"post_id": post.ID, "expected_revision": post.Revision, "posting_plan_id": "default",
	})
	require.Contains(t, mcpResultText(t, planned["result"].(map[string]any)), "the post has no accounts yet")
}

func mcpResultText(t *testing.T, result map[string]any) string {
	t.Helper()
	content, ok := result["content"].([]any)
	require.True(t, ok)
	require.NotEmpty(t, content)
	return content[0].(map[string]any)["text"].(string)
}
