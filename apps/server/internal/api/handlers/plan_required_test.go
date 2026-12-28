package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/jobregistry"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/billing"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/workflows"
	"github.com/openpost/backend/internal/services/workspaceaccess"
	"github.com/stretchr/testify/require"
)

const planRequiredSentence = "Choose a plan to publish, schedule or reply. Nothing was sent. Plans: https://app.example/settings?tab=plan"

// hostedPlans makes sending need a plan, as on the hosted service. The rule is
// the process's, so a test that uses it does not run in parallel.
func hostedPlans(t *testing.T, srv *mcpTestServer, onSale bool) {
	t.Helper()
	plans := entitlements.NewSubscriptionService(srv.db, entitlements.NewCloudBootstrapService()).WithoutPlan(billing.NoPlanLimits())
	entitlements.RequirePlanToPublish(&entitlements.Publishing{
		Plans: plans, OnSale: func() bool { return onSale }, AppURL: "https://app.example",
	})
	t.Cleanup(func() { entitlements.RequirePlanToPublish(nil) })
}

type publicationAPI struct {
	t    *testing.T
	echo *echo.Echo
}

func newPublicationAPI(t *testing.T, srv *mcpTestServer) publicationAPI {
	t.Helper()
	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Plans", "1.0.0"))
	newReadyPublicationHandler(t, srv.db, testAuthenticator{}).RegisterRoutes(api)
	return publicationAPI{t: t, echo: e}
}

func (a publicationAPI) send(method, path, key string, body any) *httptest.ResponseRecorder {
	a.t.Helper()
	encoded, err := json.Marshal(body)
	require.NoError(a.t, err)
	request := httptest.NewRequestWithContext(a.t.Context(), method, "/api/v1"+path, bytes.NewReader(encoded))
	request.Header.Set("Authorization", "Bearer web-token")
	request.Header.Set("Content-Type", "application/json")
	if key != "" {
		request.Header.Set("Idempotency-Key", key)
	}
	recorder := httptest.NewRecorder()
	a.echo.ServeHTTP(recorder, request)
	return recorder
}

func (a publicationAPI) draft(text string) PublicationResponse {
	a.t.Helper()
	created := a.send(http.MethodPost, "/publications", "", map[string]any{
		"workspace_id": "ws-1", "title": text, "content_profile": "short_text", "source_text": text, "social_account_ids": []string{"account-1"},
	})
	require.Equal(a.t, http.StatusOK, created.Code, created.Body.String())
	var publication PublicationResponse
	require.NoError(a.t, json.Unmarshal(created.Body.Bytes(), &publication))
	return publication
}

func publishJobs(t *testing.T, srv *mcpTestServer) int {
	t.Helper()
	count, err := srv.db.NewSelect().Model((*models.Job)(nil)).Where("type = ?", jobregistry.TypePublishPublication).Count(t.Context())
	require.NoError(t, err)
	return int(count)
}

// Every way in is refused with the same answer, nothing is queued, and the
// request that was refused goes through unchanged once a plan runs: once,
// however often it is repeated.
func TestSendingNeedsAPlanAndTheRefusedRequestGoesThroughOnceAfterwards(t *testing.T) {
	srv := newMCPPublishTestServer(t)
	hostedPlans(t, srv, true)
	api := newPublicationAPI(t, srv)
	post := api.draft("Shipping from the API")
	now := map[string]any{"expected_revision": post.Revision}
	later := api.draft("Tomorrow")
	at := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)
	planned := api.send(http.MethodPut, "/publications/"+later.ID, "", map[string]any{"expected_revision": later.Revision, "scheduled_at": at})
	require.Equal(t, http.StatusOK, planned.Code, "choosing a time is preparing: %s", planned.Body.String())
	require.NoError(t, json.Unmarshal(planned.Body.Bytes(), &later))

	for name, refused := range map[string]*httptest.ResponseRecorder{
		"publish now": api.send(http.MethodPost, "/publications/"+post.ID+"/publish-now", "key-publish", now),
		"schedule":    api.send(http.MethodPost, "/publications/"+later.ID+"/schedule", "key-schedule", map[string]any{"expected_revision": later.Revision}),
	} {
		require.Equal(t, http.StatusPaymentRequired, refused.Code, name+": "+refused.Body.String())
		var problem ErrorModel
		require.NoError(t, json.Unmarshal(refused.Body.Bytes(), &problem))
		require.Equal(t, "plan_required", problem.Code, name)
		require.Equal(t, planRequiredSentence, problem.Detail, name)
	}
	for tool, args := range map[string]map[string]any{
		"publish_post_now": {"post_id": post.ID, "expected_revision": post.Revision, "confirm": true},
		"schedule_post":    {"post_id": later.ID, "expected_revision": later.Revision},
	} {
		answer, err := json.Marshal(mcpCallToolResult(t, srv, "refused", tool, args))
		require.NoError(t, err)
		require.Contains(t, string(answer), planRequiredSentence, tool)
	}
	require.Zero(t, publishJobs(t, srv))

	require.NoError(t, billing.UpsertAdminSubscription(t.Context(), srv.db, "organization-1", "founder", time.Now()))
	for range 3 {
		sent := api.send(http.MethodPost, "/publications/"+post.ID+"/publish-now", "key-publish", now)
		require.Equal(t, http.StatusOK, sent.Code, sent.Body.String())
		require.Equal(t, 1, publishJobs(t, srv))
	}
	mcpRequireToolSuccess(t, srv, "allowed", "schedule_post", map[string]any{"post_id": later.ID, "expected_revision": later.Revision})
	require.Equal(t, 2, publishJobs(t, srv))
}

// A post whose account came back too late goes out when its author says so. That
// is sending, and without a plan the question stays open.
func TestALatePostNeedsAPlanToo(t *testing.T) {
	post := newWaitingPost(t).asked(t)
	hostedPlans(t, post.mcpTestServer, true)
	waiting := post.jobs(t)[0].ID

	_, err := post.posts.RetryRendition(t.Context(), "user-1", post.id, "account-1", "")
	require.ErrorContains(t, err, planRequiredSentence)
	require.False(t, post.rendition(t, "account-1").ReconnectAskAt.IsZero())
	require.Len(t, post.jobs(t), 1)
	require.Equal(t, waiting, post.jobs(t)[0].ID)

	require.NoError(t, billing.UpsertAdminSubscription(t.Context(), post.db, "organization-1", "founder", time.Now()))
	_, err = post.posts.RetryRendition(t.Context(), "user-1", post.id, "account-1", "")
	require.NoError(t, err)
	require.Len(t, post.jobs(t), 1)
	require.NotEqual(t, waiting, post.jobs(t)[0].ID)
}

// A post that waits for its account to be reconnected waits for a plan as well,
// but it did not miss its time for want of one.
func TestAPostThatWaitsForItsAccountMissedNothingForWantOfAPlan(t *testing.T) {
	t.Parallel()
	post := newWaitingPost(t)
	waiting, err := billing.WaitingInWorkspace(t.Context(), post.db, "ws-1", time.Now())
	require.NoError(t, err)
	require.Equal(t, billing.Waiting{Posts: 1}, waiting)
}

// A workflow writes drafts without a plan; the step that would send one fails
// with the sentence everybody hears, and the draft stays.
func TestAWorkflowStepThatSendsSaysThatAPlanIsMissing(t *testing.T) {
	srv := newMCPPublishTestServer(t)
	hostedPlans(t, srv, true)
	actions := newTestWorkflowActions(srv.handler.publicationHandler())
	step := func(kind string, inputs map[string]any) (workflows.EffectResult, error) {
		return actions.Execute(t.Context(), workflows.EffectRequest{
			Kind: kind, Inputs: inputs, RunID: "run", StepID: kind, ExpiresAt: time.Now().Add(time.Hour),
			Authority: workspaceaccess.StoredAuthority{UserID: "user-1", WorkspaceID: "ws-1", OrganizationID: "organization-1", AssuredAt: time.Now().UTC()},
		})
	}
	draft, err := step(workflows.KindDraft, map[string]any{"text": "From a workflow", "account_ids": []any{"account-1"}})
	require.NoError(t, err)
	_, err = step(workflows.KindSchedule, map[string]any{
		"publication_id": draft.Output["id"], "revision": draft.Output["revision"],
		"scheduled_at": time.Now().UTC().Add(time.Hour).Format(time.RFC3339Nano),
	})
	require.ErrorContains(t, err, planRequiredSentence)
	require.Zero(t, publishJobs(t, srv))
	kept := models.Publication{ID: draft.Output["id"].(string)}
	require.NoError(t, srv.db.NewSelect().Model(&kept).WherePK().Scan(t.Context()))
	require.Equal(t, models.PublicationStatusDraft, kept.Status)
}

func TestBeforePlansAreOnSaleNobodyIsSentToAPlanPage(t *testing.T) {
	srv := newMCPPublishTestServer(t)
	hostedPlans(t, srv, false)
	api := newPublicationAPI(t, srv)
	post := api.draft("Too early")
	refused := api.send(http.MethodPost, "/publications/"+post.ID+"/publish-now", "", map[string]any{"expected_revision": post.Revision})
	require.Equal(t, http.StatusPaymentRequired, refused.Code, refused.Body.String())
	require.Contains(t, refused.Body.String(), "Plans are not on sale yet, so nothing can be sent. Your drafts are kept.")
}

func holdPost(t *testing.T, srv *mcpTestServer, id string, passed time.Time) {
	t.Helper()
	_, err := srv.db.NewUpdate().Model((*models.Publication)(nil)).
		Set("status = ?", models.PublicationStatusScheduled).Set("scheduled_at = ?", passed).Set("actual_run_at = ?", passed).Set("held_at = ?", passed).
		Where("id = ?", id).Exec(t.Context())
	require.NoError(t, err)
	_, err = srv.db.NewUpdate().Model((*models.Rendition)(nil)).Set("status = ?", models.RenditionStatusScheduled).
		Where("publication_id = ?", id).Exec(t.Context())
	require.NoError(t, err)
}

// A post that was held says so, and correcting its text does not send it: its
// time has passed. A new time queues it again.
func TestAHeldPostWaitsForANewTime(t *testing.T) {
	srv := newMCPPublishTestServer(t)
	hostedPlans(t, srv, true)
	require.NoError(t, billing.UpsertAdminSubscription(t.Context(), srv.db, "organization-1", "founder", time.Now()))
	api := newPublicationAPI(t, srv)
	post := api.draft("Held back")
	holdPost(t, srv, post.ID, time.Now().UTC().Add(-time.Hour))

	edited := api.send(http.MethodPut, "/publications/"+post.ID, "", map[string]any{"expected_revision": post.Revision, "title": "Better title"})
	require.Equal(t, http.StatusOK, edited.Code, edited.Body.String())
	require.NoError(t, json.Unmarshal(edited.Body.Bytes(), &post))
	require.Equal(t, "scheduled", post.Status)
	require.NotEmpty(t, post.HeldAt)
	require.Zero(t, publishJobs(t, srv), "nothing goes out by surprise")

	moved := api.send(http.MethodPut, "/publications/"+post.ID, "", map[string]any{
		"expected_revision": post.Revision, "scheduled_at": time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
	})
	require.Equal(t, http.StatusOK, moved.Code, moved.Body.String())
	var body PublicationResponse
	require.NoError(t, json.Unmarshal(moved.Body.Bytes(), &body))
	require.Empty(t, body.HeldAt)
	require.Equal(t, 1, publishJobs(t, srv))
}

// After a plan runs again one request places everything that was held in the
// next free times, in the order it was planned before.
func TestHeldPostsAreGivenTheNextFreeTimesInOrder(t *testing.T) {
	srv := newMCPPublishTestServer(t)
	hostedPlans(t, srv, true)
	api := newPublicationAPI(t, srv)
	now := time.Now().UTC()
	ids := make([]string, 0, 3)
	for index, text := range []string{"First", "Second", "Third"} {
		post := api.draft(text)
		ids = append(ids, post.ID)
		holdPost(t, srv, post.ID, now.Add(time.Duration(index-10)*time.Hour))
	}
	ask := func() *httptest.ResponseRecorder {
		return api.send(http.MethodPost, "/publications/held/reschedule", "", map[string]any{"workspace_id": "ws-1"})
	}
	refused := ask()
	require.Equal(t, http.StatusPaymentRequired, refused.Code, refused.Body.String())
	require.Contains(t, refused.Body.String(), "plan_required")

	require.NoError(t, billing.UpsertAdminSubscription(t.Context(), srv.db, "organization-1", "founder", now))
	placed := ask()
	require.Equal(t, http.StatusOK, placed.Code, placed.Body.String())
	var body struct {
		Posts []RescheduledPost `json:"posts"`
		Left  int               `json:"left"`
	}
	require.NoError(t, json.Unmarshal(placed.Body.Bytes(), &body))
	require.Zero(t, body.Left)
	require.Len(t, body.Posts, 3)
	last := now
	for index, post := range body.Posts {
		require.Equal(t, ids[index], post.PublicationID)
		require.Empty(t, post.Error)
		at, err := time.Parse(time.RFC3339, post.ScheduledAt)
		require.NoError(t, err)
		require.True(t, at.After(last), "each in its own time after the one before")
		last = at
	}
	require.Equal(t, 3, publishJobs(t, srv))
	require.NoError(t, json.Unmarshal(ask().Body.Bytes(), &body))
	require.Empty(t, body.Posts, "asking again moves nothing")
	require.Equal(t, 3, publishJobs(t, srv))
}
