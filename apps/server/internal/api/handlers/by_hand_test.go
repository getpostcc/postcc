package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/models"
	analyticsservice "github.com/openpost/backend/internal/services/analytics"
	"github.com/openpost/backend/internal/services/byhand"
	"github.com/openpost/backend/internal/services/engagement"
	"github.com/openpost/backend/internal/services/workflows"
	"github.com/openpost/backend/internal/services/workspaceaccess"
	"github.com/stretchr/testify/require"
)

// keepForPeople leaves platforms to people, as a server does at start-up. The
// rule is the process's, so a test that uses it does not run in parallel.
func keepForPeople(t *testing.T, platforms ...string) {
	t.Helper()
	byhand.SetPlatforms(platforms)
	t.Cleanup(func() { byhand.SetPlatforms(nil) })
}

// newByHandServer has a post on YouTube and X, one on YouTube alone and one on
// X alone, each with results, history, a comment and a weekly posting time.
func newByHandServer(t *testing.T) *mcpTestServer {
	t.Helper()
	srv := newMCPPublishTestServer(t)
	srv.handler.SetToolMode("")
	srv.handler.SetAnalytics(analyticsservice.NewService(srv.db, nil))
	srv.handler.SetEngagementService(engagement.NewService(srv.db, nil, nil))
	ensurePermissiveProviderReadinessFixture(t, srv.db)
	ctx, now := t.Context(), time.Now().UTC().Add(-time.Hour)
	insert := func(model any) {
		t.Helper()
		_, err := srv.db.NewInsert().Model(model).Exec(ctx)
		require.NoError(t, err)
	}
	accounts := map[string]string{"youtube": "account-youtube", "x": "account-1"}
	for post, platforms := range map[string][]string{"post-both": {"youtube", "x"}, "post-video": {"youtube"}, "post-x": {"x"}} {
		insert(&models.Publication{ID: post, WorkspaceID: "ws-1", CreatedByID: "user-1", Title: post, Intent: "post", ContentProfile: "short_text", SourceText: "Harbour film", SourceContent: "Harbour film", Status: models.PublicationStatusPublished, MetadataJSON: "{}", ReleasePlanJSON: "{}", CreatedAt: now, UpdatedAt: now})
		for _, name := range platforms {
			mark := name + "-" + post
			insert(&models.Rendition{ID: "variant-" + mark, PublicationID: post, SocialAccountID: accounts[name], TargetKey: accounts[name], Platform: name, Profile: "short_text", Status: models.RenditionStatusPublished, Body: "text of " + mark, ExternalID: "remote-" + mark, SettingsJSON: "{}", CreatedAt: now, UpdatedAt: now})
			insert(&models.AnalyticsRenditionSnapshot{ID: "snapshot-" + mark, WorkspaceID: "ws-1", PublicationID: post, RenditionID: "variant-" + mark, SocialAccountID: accounts[name], Platform: name, MetricsJSON: `{"views":100,"likes":7}`, MetricMetadataJSON: "{}", CapturedAt: now})
			insert(&models.PublicationLifecycleEvent{ID: "event-" + mark, WorkspaceID: "ws-1", PublicationID: post, RenditionID: "variant-" + mark, Type: "provider_published", Message: "sent " + mark, MetadataJSON: "{}", IdempotencyKey: mark, CreatedAt: now})
			insert(&models.EngagementItem{ID: "comment-" + mark, WorkspaceID: "ws-1", RenditionID: "variant-" + mark, SocialAccountID: accounts[name], Platform: name, RemoteID: "note-" + mark, Body: "comment on " + mark, SubjectJSON: "{}", AttachmentsJSON: "[]", CanReply: true, LastSeenAt: now})
		}
	}
	for name, account := range accounts {
		insert(&models.PostingSchedule{ID: "time-" + name, WorkspaceID: "ws-1", SocialAccountID: account, UTCHour: 9, DayOfWeek: 1, IsActive: true})
	}
	return srv
}

// youTubeMarks are what an answer would carry if it said anything about the
// channel or what is on it.
var youTubeMarks = []string{`youtube`, `UC-1`, `Seaside`}

func requireNoYouTube(t *testing.T, what, answer string) {
	t.Helper()
	for _, mark := range youTubeMarks {
		require.NotContains(t, answer, mark, what)
	}
}

func requirePersonOnly(t *testing.T, what string, out map[string]any) {
	t.Helper()
	code, message := mcpToolFailure(t, out)
	require.Equal(t, problemPersonOnlyPlatform, code, what)
	require.Contains(t, message, "Open PostCC and do this step for YouTube there yourself", what)
}

// Every tool an assistant can call, also one added later, answers without
// YouTube and refuses whatever names it.
func TestAssistantsNeitherSeeNorTouchAPlatformLeftToPeople(t *testing.T) {
	srv := newByHandServer(t)
	keepForPeople(t, "youtube")
	comment, err := encodeCommentReference(commentReference{RenditionID: "variant-youtube-post-both", ProviderCommentID: "note"})
	require.NoError(t, err)

	plain := map[string]any{
		"workspace_id": "ws-1", "post_id": "post-x", "account_id": "account-1", "account_ids": []string{"account-1"},
		"social_account_id": "account-1", "social_account_ids": []string{"account-1"}, "variant_id": "variant-x-post-x",
		"item_id": "comment-x-post-x", "ids": []string{"comment-x-post-x"}, "platform": "x", "limit": 50, "kind": "post", "id": "post-x",
		"expected_revision": 1, "content_profile": "short_text", "source_text": "Harbour film", "confirm": true, "action": "reply",
		"message": "Thanks", "client_operation_id": "op-1", "source": "x_communities", "start_date": "2026-12-28", "name": "Plan",
		"idempotency_key": "key", "query": "publish", "text": "Harbour film",
	}
	youTube := map[string]any{
		"account_id": "account-youtube", "account_ids": []string{"account-1", "account-youtube"},
		"social_account_id": "account-youtube", "social_account_ids": []string{"account-youtube"},
		"variant_id": "variant-youtube-post-both", "item_id": "comment-youtube-post-both", "ids": []string{"comment-x-post-x", "comment-youtube-post-both"},
		"platform": "YouTube", "comment_id": comment,
		"times":    []any{map[string]any{"days": []int{1}, "hour": 9, "minute": 0, "account_id": "account-youtube"}},
		"variants": []any{map[string]any{"social_account_id": "account-youtube", "body": "Harbour film"}},
	}
	refused := 0
	for _, operation := range mcpOperationCatalog() {
		name := operation.Descriptor["name"].(string)
		schema := operation.Descriptor["inputSchema"].(map[string]any)
		properties, _ := schema["properties"].(map[string]any)
		args := map[string]any{}
		for key := range properties {
			if value, ok := plain[key]; ok {
				args[key] = value
			}
		}
		// With as little as a call may say, a tool answers for every account.
		least := map[string]any{}
		required, _ := schema["required"].([]string)
		for _, key := range required {
			least[key] = args[key]
		}
		if name != mcpToolSearchDocs {
			for _, asked := range []map[string]any{least, args} {
				answer, err := json.Marshal(mcpCallToolResult(t, srv, name, name, asked))
				require.NoError(t, err)
				requireNoYouTube(t, name, string(answer))
			}
		}
		for key := range properties {
			value, ok := youTube[key]
			if !ok {
				continue
			}
			named := map[string]any{key: value}
			for other, set := range args {
				if other != key {
					named[other] = set
				}
			}
			_, rpcErr := srv.handler.callMCPOperation(byhand.WithoutPerson(t.Context()), "user-1", name, named)
			require.NotNil(t, rpcErr, "%s with %s", name, key)
			require.Equal(t, problemPersonOnlyPlatform, rpcErr.Kind, "%s with %s", name, key)
			refused++
		}
	}
	require.Greater(t, refused, 25, "the tools that take an account, a variant, a comment or an inbox item")
}

// Reading a post that also went to YouTube shows the rest of it, and nothing
// that changes the post goes through.
func TestAssistantsReadTheOtherPlatformsOfAMixedPost(t *testing.T) {
	srv := newByHandServer(t)
	keepForPeople(t, "youtube")
	for name, args := range map[string]map[string]any{
		"get_post":           {"post_id": "post-both"},
		"get_post_metrics":   {"post_id": "post-both"},
		"list_post_events":   {"post_id": "post-both"},
		"list_posts":         {"workspace_id": "ws-1"},
		"list_inbox":         {"workspace_id": "ws-1"},
		"list_accounts":      {"workspace_id": "ws-1"},
		"list_posting_plans": {"workspace_id": "ws-1"},
	} {
		answer, err := json.Marshal(mcpRequireToolSuccess(t, srv, name, name, args))
		require.NoError(t, err)
		requireNoYouTube(t, name, string(answer))
		require.Contains(t, string(answer), "x", name)
	}
	metrics := mcpStructuredContent(t, mcpCallToolResult(t, srv, "metrics", "get_post_metrics", map[string]any{"post_id": "post-both"}))
	require.Len(t, metrics["variants"], 1)
	events := mcpStructuredContent(t, mcpCallToolResult(t, srv, "events", "list_post_events", map[string]any{"post_id": "post-both"}))
	require.Len(t, events["events"], 2, "its creation and what happened on X")

	for name, args := range map[string]map[string]any{
		"update_post":           {"expected_revision": 1, "title": "Changed"},
		"validate_post":         {},
		"schedule_post":         {"expected_revision": 1},
		"publish_post_now":      {"expected_revision": 1, "confirm": true},
		"cancel_post":           {"expected_revision": 1},
		"delete_post":           {"expected_revision": 1, "confirm": true},
		"retry_failed_variants": {"expected_revision": 1},
	} {
		args["post_id"] = "post-both"
		requirePersonOnly(t, name, mcpCallToolResult(t, srv, name, name, args))
	}
	require.Zero(t, publishJobs(t, srv))
	var post models.Publication
	require.NoError(t, srv.db.NewSelect().Model(&post).Where("id = ?", "post-both").Scan(t.Context()))
	require.Equal(t, "post-both", post.Title)
}

// Somebody outside the workspace learns nothing about it from the refusal.
func TestARefusalDoesNotTellAStrangerWhatAWorkspaceHas(t *testing.T) {
	srv := newByHandServer(t)
	keepForPeople(t, "youtube")
	_, err := srv.db.NewInsert().Model(&models.User{ID: "stranger", Email: "stranger@example.com", CreatedAt: time.Now().UTC()}).Exec(t.Context())
	require.NoError(t, err)
	_, rpcErr := srv.handler.callMCPOperation(byhand.WithoutPerson(t.Context()), "stranger", mcpToolComments, map[string]any{"variant_id": "variant-youtube-post-both"})
	require.NotNil(t, rpcErr)
	require.NotEqual(t, problemPersonOnlyPlatform, rpcErr.Kind)
}

// Replacing a plan's times keeps the ones the assistant was not shown.
func TestSavingAPlanKeepsTheTimesOutOfReach(t *testing.T) {
	srv := newByHandServer(t)
	keepForPeople(t, "youtube")
	saved := mcpRequireToolSuccess(t, srv, "save", "save_posting_plan", map[string]any{
		"workspace_id": "ws-1", "plan_id": "default",
		"times": []map[string]any{{"days": []int{2}, "hour": 20, "minute": 0}},
	})
	answer, err := json.Marshal(saved)
	require.NoError(t, err)
	requireNoYouTube(t, "save_posting_plan", string(answer))
	var times []models.PostingSchedule
	require.NoError(t, srv.db.NewSelect().Model(&times).Where("workspace_id = ?", "ws-1").Order("day_of_week").Scan(t.Context()))
	require.Len(t, times, 2)
	require.Equal(t, "account-youtube", times[0].SocialAccountID)
	require.Equal(t, 9, times[0].UTCHour)
	require.Equal(t, 20, times[1].UTCHour)
}

// An access key meets the same limit over the API. The person signed in to
// the app does not, and neither does a key where nothing is left to people.
func TestAccessKeysAreHeldToTheSameLimitAndPeopleAreNot(t *testing.T) {
	srv := newByHandServer(t)
	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("By hand", "1.0.0"))
	auth := mcpScopeAuthenticator{
		"person": {UserID: "user-1"},
		"key":    {UserID: "user-1", TokenID: "key-1"},
	}
	newReadyPublicationHandler(t, srv.db, auth).RegisterRoutes(api)
	NewEngagementMessagingHandler(auth, nil, engagement.NewService(srv.db, nil, nil)).RegisterRoutes(api)
	NewCapabilityResolverHandler(srv.db, auth, nil, nil).RegisterRoutes(api)
	NewDestinationOptionsHandler(srv.db, auth, nil, nil).RegisterRoutes(api)
	send := func(token, method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		encoded, err := json.Marshal(body)
		require.NoError(t, err)
		request := httptest.NewRequestWithContext(t.Context(), method, "/api/v1"+path, bytes.NewReader(encoded))
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		e.ServeHTTP(recorder, request)
		return recorder
	}
	draft := map[string]any{"workspace_id": "ws-1", "title": "Film", "content_profile": "short_text", "source_text": "Film", "social_account_ids": []string{"account-youtube"}}
	inbox := "/engagement?workspace_id=ws-1"

	require.Contains(t, send("key", http.MethodGet, inbox, nil).Body.String(), "account-youtube", "nothing is left to people yet")
	keepForPeople(t, "youtube")
	for path, method := range map[string]string{
		"/publications/post-both/publish-now": http.MethodPost, "/publications/post-both/schedule": http.MethodPost,
		"/publications/post-video?confirm=true&expected_revision=1": http.MethodDelete,
	} {
		refused := send("key", method, path, map[string]any{"expected_revision": 1})
		require.Equal(t, http.StatusForbidden, refused.Code, path+": "+refused.Body.String())
		require.Contains(t, refused.Body.String(), problemPersonOnlyPlatform, path)
	}
	for _, asked := range []*httptest.ResponseRecorder{
		send("key", http.MethodPost, "/capabilities/resolve", map[string]any{"account_ids": []string{"account-1", "account-youtube"}, "segments": []any{map[string]any{"id": "one", "content": "Film"}}}),
		send("key", http.MethodGet, "/accounts/account-youtube/destination-options", nil),
		send("key", http.MethodGet, "/accounts/account-youtube/publishing-options/youtube_categories", nil),
	} {
		require.Equal(t, http.StatusForbidden, asked.Code, asked.Body.String())
		require.Contains(t, asked.Body.String(), problemPersonOnlyPlatform)
	}
	refused := send("key", http.MethodPost, "/publications", draft)
	require.Equal(t, http.StatusForbidden, refused.Code, refused.Body.String())
	require.Contains(t, refused.Body.String(), problemPersonOnlyPlatform)
	listed := send("key", http.MethodGet, inbox, nil)
	require.Equal(t, http.StatusOK, listed.Code, listed.Body.String())
	requireNoYouTube(t, "inbox over the API", listed.Body.String())
	require.Contains(t, listed.Body.String(), "comment-x-post-x")

	person := send("person", http.MethodGet, inbox, nil)
	require.Contains(t, person.Body.String(), "comment-youtube-post-both")
	created := send("person", http.MethodPost, "/publications", draft)
	require.Equal(t, http.StatusOK, created.Code, created.Body.String())
}

// A workflow that names a YouTube account stops there.
func TestWorkflowsDoNotReachAPlatformLeftToPeople(t *testing.T) {
	db := workflowHandlerDB(t)
	now := time.Now().UTC()
	_, err := db.NewInsert().Model(&models.SocialAccount{ID: "channel", WorkspaceID: "ws", Slug: "channel", Platform: "youtube", AccountID: "UC-1", AccessTokenEnc: []byte("secret"), IsActive: true, CreatedAt: now}).Exec(t.Context())
	require.NoError(t, err)
	actions := newTestWorkflowActions(NewPublicationHandler(db, workflowSession{}, nil))
	draft := func(run string) error {
		_, err := actions.Execute(t.Context(), workflows.EffectRequest{Kind: workflows.KindDraft, Inputs: map[string]any{"text": "On its own", "account_ids": []any{"channel"}}, Authority: workspaceaccess.StoredAuthority{UserID: "user", WorkspaceID: "ws", OrganizationID: "org", AssuredAt: now}, RunID: run, StepID: "draft", ExpiresAt: now.Add(time.Hour)})
		return err
	}
	keepForPeople(t, "youtube")
	require.ErrorContains(t, draft("run-1"), "YouTube is not available to AI assistants, access keys or workflows")
	byhand.SetPlatforms(nil)
	require.NoError(t, draft("run-2"))
}

// An assistant is told about the limit before its first call, and only where
// there is one.
func TestAssistantsAreToldWhatIsLeftToThePerson(t *testing.T) {
	require.NotContains(t, mcpPublishInstructions(""), "YouTube")
	keepForPeople(t, "youtube")
	require.Contains(t, mcpPublishInstructions(""), "YouTube is not available here")
	for _, operation := range mcpOperationCatalog() {
		described, err := json.Marshal(operation.Descriptor)
		require.NoError(t, err)
		require.NotContains(t, strings.ToLower(string(described)), "youtube", operation.Descriptor["name"])
	}
}
