package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/publishingrhythm"
	"github.com/openpost/backend/internal/services/usage"
	"github.com/openpost/backend/internal/services/workspaceteam"
	"github.com/stretchr/testify/require"
)

const starterTasksPath = "/api/v1/workspaces/ws-1/starter-tasks"

// newFreePlanTestServer runs the Workspace's organization on a free plan of
// 10 posts a month, 1 account and 1 member.
func newFreePlanTestServer(t *testing.T, role string) *workspaceTestServer {
	t.Helper()
	srv := newWorkspaceTestServer(t, nil)
	seedWorkspaceUserAndMember(t, srv.db, "user-1", "user@example.com", role)
	srv.handler.entitlement = entitlements.NewSubscriptionService(srv.db, entitlements.NewCloudBootstrapService()).
		WithFreePlan(entitlements.PlanSnapshot{PlanID: "free", Limits: map[entitlements.LimitKey]int64{
			entitlements.LimitPublicationsMonthly: 10, entitlements.LimitSocialAccounts: 1, entitlements.LimitTeamMembers: 1,
		}})
	// Seats are checked by the team service, which has to see the same plan.
	srv.handler.team = workspaceteam.NewService(srv.db, srv.handler.entitlement, nil)
	return srv
}

func decodeStarterTasks(t *testing.T, response *httptest.ResponseRecorder) (StarterTasksResponse, map[string]StarterTask) {
	t.Helper()
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var body StarterTasksResponse
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Len(t, body.Tasks, 6)
	tasks := make(map[string]StarterTask, len(body.Tasks))
	for _, task := range body.Tasks {
		tasks[task.Key] = task
	}
	return body, tasks
}

func seedAuthoredDraft(t *testing.T, srv *workspaceTestServer, id string) {
	t.Helper()
	_, err := srv.db.NewInsert().Model(&models.Publication{
		ID: id, WorkspaceID: "ws-1", CreatedByID: "user-1", ContentProfile: models.ContentProfileShortText, Status: models.PublicationStatusDraft,
	}).Exec(t.Context())
	require.NoError(t, err)
	_, err = srv.db.NewInsert().Model(&models.PublicationSegment{ID: "segment-" + id, PublicationID: id, Body: "Launch day"}).Exec(t.Context())
	require.NoError(t, err)
}

func seedActiveAccount(t *testing.T, srv *workspaceTestServer, id, platform string) {
	t.Helper()
	_, err := srv.db.NewInsert().Model(&models.SocialAccount{
		ID: id, WorkspaceID: "ws-1", Platform: platform, AccountID: id, Slug: id,
		AccessTokenEnc: []byte("sealed"), IsActive: true, CreatedAt: time.Now().UTC(),
	}).Exec(t.Context())
	require.NoError(t, err)
}

func allowanceLimits(t *testing.T, srv *workspaceTestServer) map[string]int64 {
	t.Helper()
	_, items := readWorkspaceAllowance(t, srv)
	limits := make(map[string]int64, len(items))
	for key, item := range items {
		limits[key] = item.Limit
	}
	return limits
}

func TestStarterTasksUnlockByDayAndPayEachRewardOnce(t *testing.T) {
	t.Parallel()
	srv := newFreePlanTestServer(t, models.WorkspaceRoleEditor)
	ctx := t.Context()

	body, tasks := decodeStarterTasks(t, srv.getJSON(t, starterTasksPath, "web-token"))
	require.True(t, body.Rewards)
	require.Equal(t, 1, body.Day)
	require.Empty(t, body.DraftID)
	require.Equal(t, "open", tasks["first_draft"].State)
	require.Equal(t, "open", tasks["first_account"].State)
	for _, key := range []string{"first_post", "weekly_goal", "second_platform", "three_in_week"} {
		require.Equal(t, "locked", tasks[key].State, key)
	}
	require.Equal(t, &StarterTaskReward{LimitKey: "publications_monthly", Amount: 5}, tasks["first_draft"].Reward)
	require.Equal(t, &StarterTaskReward{LimitKey: "publications_monthly", Amount: 5}, tasks["first_account"].Reward)
	require.Equal(t, &StarterTaskReward{LimitKey: "publications_monthly", Amount: 5}, tasks["three_in_week"].Reward)
	require.Equal(t, 6, tasks["three_in_week"].UnlockDay)

	seedAuthoredDraft(t, srv, "draft-1")
	seedActiveAccount(t, srv, "account-1", "bluesky")
	// A second platform already: its task waits for its day and pays then.
	seedActiveAccount(t, srv, "account-2", "mastodon")

	// Reading pays nothing.
	body, tasks = decodeStarterTasks(t, srv.getJSON(t, starterTasksPath, "web-token"))
	require.Equal(t, "draft-1", body.DraftID)
	require.Empty(t, body.Paid)
	require.True(t, tasks["first_draft"].RewardPending)
	require.False(t, tasks["first_draft"].Rewarded)
	require.Equal(t, map[string]int64{"publications_monthly": 10, "social_accounts": 1, "team_members": 1, "ai_actions_monthly": 0, "media_bytes_stored": 0}, allowanceLimits(t, srv))

	body, tasks = decodeStarterTasks(t, srv.postJSON(t, starterTasksPath+"/rewards", map[string]any{}, "web-token"))
	require.Equal(t, []string{"first_draft", "first_account"}, body.Paid)
	require.True(t, tasks["first_draft"].Rewarded)
	require.False(t, tasks["first_draft"].RewardPending)
	require.Equal(t, "locked", tasks["second_platform"].State)
	// Every reward adds posts; the accounts stay as the plan has them.
	require.Equal(t, map[string]int64{"publications_monthly": 20, "social_accounts": 1, "team_members": 1, "ai_actions_monthly": 0, "media_bytes_stored": 0}, allowanceLimits(t, srv))

	// Asking again pays nothing more.
	body, _ = decodeStarterTasks(t, srv.postJSON(t, starterTasksPath+"/rewards", map[string]any{}, "web-token"))
	require.Empty(t, body.Paid)
	require.Equal(t, int64(20), allowanceLimits(t, srv)["publications_monthly"])

	// A paid task stays done after the account that finished it is gone.
	_, err := srv.db.NewDelete().Model((*models.SocialAccount)(nil)).Where("workspace_id = ?", "ws-1").Exec(ctx)
	require.NoError(t, err)
	_, tasks = decodeStarterTasks(t, srv.getJSON(t, starterTasksPath, "web-token"))
	require.Equal(t, "done", tasks["first_account"].State)
}

// A new organization does its tasks while its sign-up trial has lifted the
// monthly post limit. The rewards are paid then all the same, and are there
// when the trial ends.
func TestStarterTaskRewardsPaidDuringATrialAreThereWhenItEnds(t *testing.T) {
	t.Parallel()
	srv := newFreePlanTestServer(t, models.WorkspaceRoleAdmin)
	ctx := t.Context()
	now := time.Now().UTC()
	// The organization is in its second week, so every task is unlocked.
	_, err := srv.db.NewUpdate().Model((*models.Organization)(nil)).Set("created_at = ?", now.AddDate(0, 0, -9)).Where("id = ?", "org-1").Exec(ctx)
	require.NoError(t, err)
	_, err = srv.db.NewInsert().Model(&models.AllowanceGrant{
		ID: uuid.NewString(), OrganizationID: "org-1", LimitKey: string(entitlements.LimitPublicationsMonthly), Amount: entitlements.UnlimitedGrant,
		Source: models.AllowanceGrantSourceTrial, SourceKey: "team", ExpiresAt: now.AddDate(0, 0, 5), CreatedAt: now.AddDate(0, 0, -9),
	}).Exec(ctx)
	require.NoError(t, err)
	_, items := readWorkspaceAllowance(t, srv)
	require.True(t, items["publications_monthly"].Unlimited)

	// Two posts in a week are not three.
	seedRhythmPost(t, srv, "sent-1", models.PublicationStatusPublished, models.RenditionStatusPublished, now.AddDate(0, 0, -20))
	seedRhythmPost(t, srv, "sent-2", models.PublicationStatusPublished, models.RenditionStatusPublished, now.AddDate(0, 0, -5))
	seedRhythmPost(t, srv, "sent-3", models.PublicationStatusPublished, models.RenditionStatusPublished, now.AddDate(0, 0, -3))
	seedActiveAccount(t, srv, "account-other", "mastodon")
	require.NoError(t, publishingrhythm.SetGoal(ctx, srv.db, "ws-1", "user-1", 3, now))

	body, tasks := decodeStarterTasks(t, srv.postJSON(t, starterTasksPath+"/rewards", map[string]any{}, "web-token"))
	require.Equal(t, 10, body.Day)
	require.Equal(t, []string{"first_account", "first_post", "weekly_goal", "second_platform"}, body.Paid)
	require.Equal(t, "open", tasks["three_in_week"].State)
	// The posts were seeded without text, so nothing was authored.
	require.Equal(t, "open", tasks["first_draft"].State)

	seedRhythmPost(t, srv, "sent-4", models.PublicationStatusPublished, models.RenditionStatusPublished, now.AddDate(0, 0, -1))
	body, tasks = decodeStarterTasks(t, srv.postJSON(t, starterTasksPath+"/rewards", map[string]any{}, "web-token"))
	require.Equal(t, []string{"three_in_week"}, body.Paid)
	require.True(t, tasks["three_in_week"].Rewarded)
	_, items = readWorkspaceAllowance(t, srv)
	require.True(t, items["publications_monthly"].Unlimited, "the trial still runs")

	// When the trial ends the plan's 10 posts carry the five rewards.
	_, err = srv.db.NewUpdate().Model((*models.AllowanceGrant)(nil)).Set("expires_at = ?", now.Add(-time.Hour)).
		Where("organization_id = ? AND source = ?", "org-1", models.AllowanceGrantSourceTrial).Exec(ctx)
	require.NoError(t, err)
	require.Equal(t, map[string]int64{"publications_monthly": 35, "social_accounts": 1, "team_members": 1, "ai_actions_monthly": 0, "media_bytes_stored": 0}, allowanceLimits(t, srv))
}

func TestStarterTaskSkippedByAnAdminPaysNothingUntilPutBack(t *testing.T) {
	t.Parallel()
	srv := newFreePlanTestServer(t, models.WorkspaceRoleAdmin)
	seedAuthoredDraft(t, srv, "draft-1")
	skip := func(key string, skipped bool) *httptest.ResponseRecorder {
		return putWorkspaceJSON(t, srv, starterTasksPath+"/"+key+"/skip", map[string]any{"skipped": skipped})
	}

	require.Equal(t, http.StatusNotFound, skip("no_such_task", true).Code)
	_, tasks := decodeStarterTasks(t, skip("first_draft", true))
	require.Equal(t, "skipped", tasks["first_draft"].State)
	require.False(t, tasks["first_draft"].RewardPending)
	body, _ := decodeStarterTasks(t, srv.postJSON(t, starterTasksPath+"/rewards", map[string]any{}, "web-token"))
	require.Empty(t, body.Paid)
	require.Equal(t, int64(10), allowanceLimits(t, srv)["publications_monthly"])

	_, tasks = decodeStarterTasks(t, skip("first_draft", false))
	require.Equal(t, "done", tasks["first_draft"].State)
	require.True(t, tasks["first_draft"].RewardPending)
	body, _ = decodeStarterTasks(t, srv.postJSON(t, starterTasksPath+"/rewards", map[string]any{}, "web-token"))
	require.Equal(t, []string{"first_draft"}, body.Paid)
}

func TestStarterTasksAreAPlainGuideWithoutTheFreePlan(t *testing.T) {
	t.Parallel()
	srv := newWorkspaceTestServer(t, nil)
	seedWorkspaceUserAndMember(t, srv.db, "user-1", "user@example.com", models.WorkspaceRoleEditor)
	seedAuthoredDraft(t, srv, "draft-1")

	body, tasks := decodeStarterTasks(t, srv.postJSON(t, starterTasksPath+"/rewards", map[string]any{}, "web-token"))
	require.False(t, body.Rewards)
	require.Empty(t, body.Paid)
	for key, task := range tasks {
		require.NotEqual(t, "locked", task.State, key)
		require.Nil(t, task.Reward, key)
		require.False(t, task.RewardPending, key)
	}
	require.Equal(t, "done", tasks["first_draft"].State)
	count, err := srv.db.NewSelect().Model((*models.AllowanceGrant)(nil)).Count(t.Context())
	require.NoError(t, err)
	require.Zero(t, count)

	// Skipping belongs to the team's admins.
	refused := putWorkspaceJSON(t, srv, starterTasksPath+"/first_account/skip", map[string]any{"skipped": true})
	require.Equal(t, http.StatusForbidden, refused.Code, refused.Body.String())
}

func TestSecondLanguageTaskIsOfferedWhereCopyCanBeTranslatedAndDoneByATranslation(t *testing.T) {
	t.Parallel()
	srv := newFreePlanTestServer(t, models.WorkspaceRoleEditor)
	// Translating is an AI action, and the task pays in those: this plan counts 20 a month.
	srv.handler.entitlement = entitlements.NewSubscriptionService(srv.db, entitlements.NewCloudBootstrapService()).
		WithFreePlan(entitlements.PlanSnapshot{PlanID: "free", Limits: map[entitlements.LimitKey]int64{
			entitlements.LimitPublicationsMonthly: 10, entitlements.LimitSocialAccounts: 1, entitlements.LimitTeamMembers: 1,
			entitlements.LimitAIActionsMonthly: 20,
		}})
	srv.handler.SetTranslationAvailable(true)
	ctx := t.Context()
	now := time.Now().UTC()
	_, err := srv.db.NewUpdate().Model((*models.Organization)(nil)).Set("created_at = ?", now.AddDate(0, 0, -3)).Where("id = ?", "org-1").Exec(ctx)
	require.NoError(t, err)
	read := func() StarterTask {
		t.Helper()
		response := srv.postJSON(t, starterTasksPath+"/rewards", map[string]any{}, "web-token")
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var body StarterTasksResponse
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
		require.Len(t, body.Tasks, 7)
		require.Equal(t, "second_language", body.Tasks[4].Key, "the task sits between the goal and the second platform")
		return body.Tasks[4]
	}

	task := read()
	require.Equal(t, "open", task.State)
	require.Equal(t, 4, task.UnlockDay)
	require.Equal(t, &StarterTaskReward{LimitKey: "ai_actions_monthly", Amount: 10}, task.Reward)

	_, err = usage.NewService(srv.db).IncrementMonthly(ctx, "ws-1", usage.MetricPostTranslationsMonthly, 1, now.AddDate(0, -1, 0))
	require.NoError(t, err)
	task = read()
	require.Equal(t, "done", task.State, "a translation in an earlier month still counts")
	require.True(t, task.Rewarded)
	// The reward is in AI actions, so the posts end at the same number with or without this task.
	limits := allowanceLimits(t, srv)
	require.Equal(t, int64(30), limits["ai_actions_monthly"])
	require.Equal(t, int64(10), limits["publications_monthly"])
}

// A free organization has one member, so a team could never do its invite
// task. Saying it is a team opens the seat, and the task is done by inviting.
func TestStarterProfileGivesATeamItsSeatAndTheInviteTask(t *testing.T) {
	t.Parallel()
	srv := newFreePlanTestServer(t, models.WorkspaceRoleAdmin)
	const profilePath = "/api/v1/workspaces/ws-1/starter-profile"
	decode := func(response *httptest.ResponseRecorder) (StarterTasksResponse, map[string]StarterTask) {
		t.Helper()
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var body StarterTasksResponse
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
		tasks := make(map[string]StarterTask, len(body.Tasks))
		for _, task := range body.Tasks {
			tasks[task.Key] = task
		}
		return body, tasks
	}
	invite := func(email string) int {
		t.Helper()
		return srv.postJSON(t, "/api/v1/workspaces/ws-1/invitations", map[string]string{
			"email": email, "role": models.WorkspaceRoleEditor,
		}, "web-token").Code
	}

	body, tasks := decode(srv.getJSON(t, starterTasksPath, "web-token"))
	require.Equal(t, StarterProfile{}, body.Profile)
	require.NotContains(t, tasks, "invite_colleague")
	require.Equal(t, http.StatusPaymentRequired, invite("first@example.com"), "the only seat is taken")

	body, tasks = decode(putWorkspaceJSON(t, srv, profilePath, map[string]any{"content_kind": "short_video", "team_use": "team"}))
	require.Equal(t, StarterProfile{Answered: true, ContentKind: "short_video", TeamUse: "team"}, body.Profile)
	require.Len(t, body.Tasks, 7)
	require.Equal(t, "invite_colleague", body.Tasks[2].Key)
	require.Equal(t, "open", tasks["invite_colleague"].State)
	require.True(t, tasks["invite_colleague"].Rewarded, "the seat is there before the task is done")
	require.Equal(t, &StarterTaskReward{LimitKey: "team_members", Amount: 1}, tasks["invite_colleague"].Reward)
	require.Equal(t, int64(2), allowanceLimits(t, srv)["team_members"])

	require.Equal(t, http.StatusOK, invite("first@example.com"))
	_, tasks = decode(srv.getJSON(t, starterTasksPath, "web-token"))
	require.Equal(t, "done", tasks["invite_colleague"].State)
	require.False(t, tasks["invite_colleague"].RewardPending)
	require.Equal(t, http.StatusPaymentRequired, invite("second@example.com"), "one seat was given, not more")

	// Answering again gives nothing more, and one person has no invite task. The seat in use stays.
	_, _ = decode(putWorkspaceJSON(t, srv, profilePath, map[string]any{"content_kind": "short_video", "team_use": "team"}))
	body, tasks = decode(putWorkspaceJSON(t, srv, profilePath, map[string]any{"content_kind": "", "team_use": "solo"}))
	require.Equal(t, StarterProfile{Answered: true, TeamUse: "solo"}, body.Profile)
	require.NotContains(t, tasks, "invite_colleague")
	require.Equal(t, int64(2), allowanceLimits(t, srv)["team_members"])

	refused := putWorkspaceJSON(t, srv, profilePath, map[string]any{"content_kind": "podcast", "team_use": ""})
	require.Equal(t, http.StatusUnprocessableEntity, refused.Code, refused.Body.String())
}

func TestStarterProfileBelongsToTheTeamsAdmins(t *testing.T) {
	t.Parallel()
	srv := newFreePlanTestServer(t, models.WorkspaceRoleEditor)

	refused := putWorkspaceJSON(t, srv, "/api/v1/workspaces/ws-1/starter-profile", map[string]any{"content_kind": "", "team_use": "team"})
	require.Equal(t, http.StatusForbidden, refused.Code, refused.Body.String())
	count, err := srv.db.NewSelect().Model((*models.StarterProfile)(nil)).Count(t.Context())
	require.NoError(t, err)
	require.Zero(t, count)
}
