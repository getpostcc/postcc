package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/publishingrhythm"
	"github.com/openpost/backend/internal/services/usage"
	"github.com/stretchr/testify/require"
)

const starterTasksPath = "/api/v1/workspaces/ws-1/starter-tasks"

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

func TestStarterTasksFollowWhatTheOrganizationDid(t *testing.T) {
	t.Parallel()
	srv := newWorkspaceTestServer(t, nil)
	seedWorkspaceUserAndMember(t, srv.db, "user-1", "user@example.com", models.WorkspaceRoleEditor)
	ctx := t.Context()
	now := time.Now().UTC()

	body, tasks := decodeStarterTasks(t, srv.getJSON(t, starterTasksPath, "web-token"))
	require.Empty(t, body.DraftID)
	for key, task := range tasks {
		require.Equal(t, "open", task.State, key)
	}

	seedAuthoredDraft(t, srv, "draft-1")
	seedActiveAccount(t, srv, "account-1", "bluesky")
	seedActiveAccount(t, srv, "account-2", "mastodon")
	body, tasks = decodeStarterTasks(t, srv.getJSON(t, starterTasksPath, "web-token"))
	require.Equal(t, "draft-1", body.DraftID)
	for _, key := range []string{"first_draft", "first_account", "second_platform"} {
		require.Equal(t, "done", tasks[key].State, key)
	}
	require.Equal(t, "open", tasks["first_post"].State)

	// Two posts in a week are not three.
	seedRhythmPost(t, srv, "sent-1", models.PublicationStatusPublished, models.RenditionStatusPublished, now.AddDate(0, 0, -20))
	seedRhythmPost(t, srv, "sent-2", models.PublicationStatusPublished, models.RenditionStatusPublished, now.AddDate(0, 0, -5))
	seedRhythmPost(t, srv, "sent-3", models.PublicationStatusPublished, models.RenditionStatusPublished, now.AddDate(0, 0, -3))
	require.NoError(t, publishingrhythm.SetGoal(ctx, srv.db, "ws-1", "user-1", 3, now))
	_, tasks = decodeStarterTasks(t, srv.getJSON(t, starterTasksPath, "web-token"))
	require.Equal(t, "done", tasks["first_post"].State)
	require.Equal(t, "done", tasks["weekly_goal"].State)
	require.Equal(t, "open", tasks["three_in_week"].State)
	seedRhythmPost(t, srv, "sent-4", models.PublicationStatusPublished, models.RenditionStatusPublished, now.AddDate(0, 0, -1))
	_, tasks = decodeStarterTasks(t, srv.getJSON(t, starterTasksPath, "web-token"))
	require.Equal(t, "done", tasks["three_in_week"].State)

	// Skipping belongs to the team's admins.
	refused := putWorkspaceJSON(t, srv, starterTasksPath+"/first_account/skip", map[string]any{"skipped": true})
	require.Equal(t, http.StatusForbidden, refused.Code, refused.Body.String())
}

func TestStarterTaskIsSkippedAndPutBackByAnAdmin(t *testing.T) {
	t.Parallel()
	srv := newWorkspaceTestServer(t, nil)
	seedWorkspaceUserAndMember(t, srv.db, "user-1", "user@example.com", models.WorkspaceRoleAdmin)
	skip := func(key string, skipped bool) *httptest.ResponseRecorder {
		return putWorkspaceJSON(t, srv, starterTasksPath+"/"+key+"/skip", map[string]any{"skipped": skipped})
	}
	require.Equal(t, http.StatusNotFound, skip("no_such_task", true).Code)
	_, tasks := decodeStarterTasks(t, skip("first_draft", true))
	require.Equal(t, "skipped", tasks["first_draft"].State)
	_, tasks = decodeStarterTasks(t, skip("first_draft", false))
	require.Equal(t, "open", tasks["first_draft"].State)
}

func readStarterTasks(t *testing.T, response *httptest.ResponseRecorder) (StarterTasksResponse, map[string]StarterTask) {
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

func TestSecondLanguageTaskIsOfferedWhereCopyCanBeTranslatedAndDoneByATranslation(t *testing.T) {
	t.Parallel()
	srv := newWorkspaceTestServer(t, nil)
	seedWorkspaceUserAndMember(t, srv.db, "user-1", "user@example.com", models.WorkspaceRoleEditor)
	_, tasks := readStarterTasks(t, srv.getJSON(t, starterTasksPath, "web-token"))
	require.NotContains(t, tasks, "second_language")

	srv.handler.SetTranslationAvailable(true)
	body, tasks := readStarterTasks(t, srv.getJSON(t, starterTasksPath, "web-token"))
	require.Len(t, body.Tasks, 7)
	require.Equal(t, "second_language", body.Tasks[4].Key, "the task sits between the goal and the second platform")
	require.Equal(t, "open", tasks["second_language"].State)

	_, err := usage.NewService(srv.db).IncrementMonthly(t.Context(), "ws-1", usage.MetricPostTranslationsMonthly, 1, time.Now().UTC().AddDate(0, -1, 0))
	require.NoError(t, err)
	_, tasks = readStarterTasks(t, srv.getJSON(t, starterTasksPath, "web-token"))
	require.Equal(t, "done", tasks["second_language"].State, "a translation in an earlier month still counts")
}

func TestStarterProfileGivesATeamTheInviteTask(t *testing.T) {
	t.Parallel()
	srv := newWorkspaceTestServer(t, nil)
	seedWorkspaceUserAndMember(t, srv.db, "user-1", "user@example.com", models.WorkspaceRoleAdmin)
	const profilePath = "/api/v1/workspaces/ws-1/starter-profile"

	body, tasks := readStarterTasks(t, srv.getJSON(t, starterTasksPath, "web-token"))
	require.Equal(t, StarterProfile{}, body.Profile)
	require.NotContains(t, tasks, "invite_colleague")

	body, tasks = readStarterTasks(t, putWorkspaceJSON(t, srv, profilePath, map[string]any{"content_kind": "short_video", "team_use": "team"}))
	require.Equal(t, StarterProfile{Answered: true, ContentKind: "short_video", TeamUse: "team"}, body.Profile)
	require.Equal(t, "invite_colleague", body.Tasks[3].Key)
	require.Equal(t, "open", tasks["invite_colleague"].State)

	invited := srv.postJSON(t, "/api/v1/workspaces/ws-1/invitations", map[string]string{
		"email": "first@example.com", "role": models.WorkspaceRoleEditor,
	}, "web-token")
	require.Equal(t, http.StatusOK, invited.Code, invited.Body.String())
	_, tasks = readStarterTasks(t, srv.getJSON(t, starterTasksPath, "web-token"))
	require.Equal(t, "done", tasks["invite_colleague"].State)

	body, tasks = readStarterTasks(t, putWorkspaceJSON(t, srv, profilePath, map[string]any{"content_kind": "", "team_use": "solo"}))
	require.Equal(t, StarterProfile{Answered: true, TeamUse: "solo"}, body.Profile)
	require.NotContains(t, tasks, "invite_colleague")

	refused := putWorkspaceJSON(t, srv, profilePath, map[string]any{"content_kind": "podcast", "team_use": ""})
	require.Equal(t, http.StatusUnprocessableEntity, refused.Code, refused.Body.String())
}

func TestStarterProfileBelongsToTheTeamsAdmins(t *testing.T) {
	t.Parallel()
	srv := newWorkspaceTestServer(t, nil)
	seedWorkspaceUserAndMember(t, srv.db, "user-1", "user@example.com", models.WorkspaceRoleEditor)

	refused := putWorkspaceJSON(t, srv, "/api/v1/workspaces/ws-1/starter-profile", map[string]any{"content_kind": "", "team_use": "team"})
	require.Equal(t, http.StatusForbidden, refused.Code, refused.Body.String())
	count, err := srv.db.NewSelect().Model((*models.StarterProfile)(nil)).Count(t.Context())
	require.NoError(t, err)
	require.Zero(t, count)
}
