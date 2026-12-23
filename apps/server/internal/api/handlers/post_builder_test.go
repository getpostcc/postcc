package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/ai"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/postgeneration"
	"github.com/openpost/backend/internal/services/scratchpad"
	"github.com/openpost/backend/internal/services/usage"
	"github.com/openpost/backend/internal/services/voiceprofiles"
	"github.com/openpost/backend/internal/services/workspaceaccess"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

type postBuilderFunc func(context.Context, postgeneration.Input) (postgeneration.Result, error)

func (f postBuilderFunc) Build(ctx context.Context, input postgeneration.Input) (postgeneration.Result, error) {
	return f(ctx, input)
}

// recordingPostBuilder captures the inputs the handler sends to the AI service.
type recordingPostBuilder struct {
	built      []postgeneration.Input
	suggested  []postgeneration.SuggestInput
	translated []postgeneration.TranslateInput
}

func (b *recordingPostBuilder) Build(_ context.Context, input postgeneration.Input) (postgeneration.Result, error) {
	b.built = append(b.built, input)
	renditions := make([]postgeneration.Rendition, 0, len(input.Destinations))
	for _, destination := range input.Destinations {
		renditions = append(renditions, postgeneration.Rendition{AccountID: destination.AccountID, Body: "Shipped"})
	}
	return postgeneration.Result{SourceText: "Shipped", Renditions: renditions, Model: "test"}, nil
}

func (*recordingPostBuilder) Shorten(context.Context, postgeneration.ShortenInput) (postgeneration.ShortenResult, error) {
	return postgeneration.ShortenResult{}, nil
}

func (b *recordingPostBuilder) Translate(_ context.Context, input postgeneration.TranslateInput) (postgeneration.TranslateResult, error) {
	b.translated = append(b.translated, input)
	fields := make([]postgeneration.TranslatedField, 0, len(input.Fields))
	for _, field := range input.Fields {
		fields = append(fields, postgeneration.TranslatedField{Key: field.Key, Text: "[" + input.Language + "] " + field.Text})
	}
	return postgeneration.TranslateResult{Fields: fields, Model: "test"}, nil
}

func (b *recordingPostBuilder) Suggest(_ context.Context, input postgeneration.SuggestInput) (postgeneration.SuggestResult, error) {
	b.suggested = append(b.suggested, input)
	return postgeneration.SuggestResult{Text: "Exports take 3 seconds now.", Model: "test"}, nil
}

func TestSuggestScratchpadDraftUsesItemVoiceWithoutPrivateAnswers(t *testing.T) {
	t.Parallel()
	builder := &recordingPostBuilder{}
	server := newPostBuilderTestServer(t, builder)
	voice, err := voiceprofiles.New(server.db).Create(t.Context(), voiceprofiles.CreateInput{
		WorkspaceID: "ws-1", CreatedByID: "user-1", Name: "Founder",
		Definition: voiceprofiles.Definition{
			Examples:         []voiceprofiles.Example{{Text: "We shipped in a day."}, {Text: "Small fix, big relief."}},
			Corrections:      []voiceprofiles.Correction{{Original: "flawless", Preferred: "works"}},
			InterviewAnswers: []voiceprofiles.InterviewAnswer{{Question: "Salary?", Answer: "private-answer"}},
		},
	})
	require.NoError(t, err)
	item, err := scratchpad.New(server.db).Create(t.Context(), workspaceaccess.ActorFacts{UserID: "user-1"}, scratchpad.ScratchpadInput{
		WorkspaceID: "ws-1", Text: "Exports now take 3 seconds.", SourceAuthor: "Avery", SourceExcerpt: "We have 40 customers.", VoiceProfileID: voice.ID,
	})
	require.NoError(t, err)

	stale := server.post(t, "/api/v1/scratchpad/suggest", map[string]any{"workspace_id": "ws-1", "item_id": item.ID, "expected_revision": item.Revision + 1, "text": "", "mode": "write"})
	require.Equal(t, http.StatusConflict, stale.Code, stale.Body.String())
	require.Empty(t, builder.suggested)

	response := server.post(t, "/api/v1/scratchpad/suggest", map[string]any{"workspace_id": "ws-1", "item_id": item.ID, "expected_revision": item.Revision, "text": "Faster exports", "mode": "adapt"})
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var suggestion SuggestScratchpadDraftOutput
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &suggestion.Body))
	require.Equal(t, "Exports take 3 seconds now.", suggestion.Body.Text)
	require.Equal(t, voice.ID, suggestion.Body.VoiceProfileID)
	require.Equal(t, "Founder", suggestion.Body.VoiceName)
	require.Equal(t, 2, suggestion.Body.ExampleCount)
	require.Len(t, builder.suggested, 1)
	sent := builder.suggested[0]
	require.Equal(t, postgeneration.SuggestAdapt, sent.Mode)
	require.Equal(t, "Exports now take 3 seconds.", sent.Notes)
	require.Equal(t, "Faster exports", sent.Draft)
	require.Equal(t, []postgeneration.SuggestSource{{Primary: true, Excerpt: "We have 40 customers."}}, sent.Sources)
	require.Contains(t, sent.Voice.Guidance, `Prefer "works" instead of "flawless"`)
	require.NotContains(t, sent.Voice.Guidance, "private-answer")
}

func TestAdaptLinkedSource(t *testing.T) {
	t.Parallel()
	builder := &recordingPostBuilder{}
	server := newPostBuilderTestServer(t, builder)
	service := scratchpad.New(server.db)
	actor := workspaceaccess.ActorFacts{UserID: "user-1"}
	ref, err := service.Create(t.Context(), actor, scratchpad.ScratchpadInput{WorkspaceID: "ws-1", SourceExcerpt: "We have 40 customers.", SourceAuthor: "Avery"})
	require.NoError(t, err)
	note, err := service.Create(t.Context(), actor, scratchpad.ScratchpadInput{WorkspaceID: "ws-1", Text: "My real story", ReferenceIDs: []string{ref.ID}})
	require.NoError(t, err)
	response := server.post(t, "/api/v1/scratchpad/suggest", map[string]any{"workspace_id": "ws-1", "item_id": note.ID, "expected_revision": note.Revision, "text": "My real story", "mode": "adapt"})
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Equal(t, []postgeneration.SuggestSource{{Primary: true, Excerpt: "We have 40 customers."}}, builder.suggested[0].Sources)
}

func TestGeneratePostUsesAccountAssignedVoice(t *testing.T) {
	t.Parallel()
	builder := &recordingPostBuilder{}
	server := newPostBuilderTestServer(t, builder)
	voices := voiceprofiles.New(server.db)
	_, err := voices.Create(t.Context(), voiceprofiles.CreateInput{WorkspaceID: "ws-1", CreatedByID: "user-1", Name: "Workspace default"})
	require.NoError(t, err)
	voice, err := voices.Create(t.Context(), voiceprofiles.CreateInput{WorkspaceID: "ws-1", CreatedByID: "user-1", Name: "Founder"})
	require.NoError(t, err)
	_, err = voices.AssignAccount(t.Context(), voiceprofiles.AssignmentInput{WorkspaceID: "ws-1", AccountID: "account-x", VoiceProfileID: voice.ID})
	require.NoError(t, err)

	response := server.request(t, []string{"account-x"})
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Len(t, builder.built, 1)
	require.Equal(t, "Founder", builder.built[0].Destinations[0].Voice.Name)
}

func TestGeneratePostRejectsAccountFromAnotherWorkspaceBeforeGeneration(t *testing.T) {
	t.Parallel()
	called := false
	server := newPostBuilderTestServer(t, postBuilderFunc(func(_ context.Context, _ postgeneration.Input) (postgeneration.Result, error) {
		called = true
		return postgeneration.Result{}, nil
	}))

	response := server.request(t, []string{"account-other"})
	require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
	require.False(t, called)
}

type postBuilderTestServer struct {
	echo *echo.Echo
	db   *bun.DB
}

func (f postBuilderFunc) Shorten(context.Context, postgeneration.ShortenInput) (postgeneration.ShortenResult, error) {
	return postgeneration.ShortenResult{}, nil
}

func (f postBuilderFunc) Translate(context.Context, postgeneration.TranslateInput) (postgeneration.TranslateResult, error) {
	return postgeneration.TranslateResult{}, nil
}

func (f postBuilderFunc) Suggest(context.Context, postgeneration.SuggestInput) (postgeneration.SuggestResult, error) {
	return postgeneration.SuggestResult{}, nil
}

func newPostBuilderTestServer(t *testing.T, builder postgeneration.Builder) *postBuilderTestServer {
	t.Helper()
	return newLimitedPostBuilderTestServer(t, builder, nil)
}

// newLimitedPostBuilderTestServer runs the post builder under the given plan service.
func newLimitedPostBuilderTestServer(t *testing.T, builder postgeneration.Builder, plans entitlements.Service) *postBuilderTestServer {
	t.Helper()
	db := testdb.New(t)
	seedFKWorkspace(t, db, "ws-1", "", "user-1")
	seedFKWorkspace(t, db, "ws-2", "", "user-1")
	_, err := db.NewInsert().Model(&models.WorkspaceMember{WorkspaceID: "ws-1", UserID: "user-1", Role: models.WorkspaceRoleAdmin}).Exec(t.Context())
	require.NoError(t, err)
	accounts := []models.SocialAccount{
		{ID: "account-x", WorkspaceID: "ws-1", Slug: "x", Platform: "x", AccountID: "remote-x", AccessTokenEnc: []byte("token"), IsActive: true},
		{ID: "account-linkedin", WorkspaceID: "ws-1", Slug: "linkedin", Platform: "linkedin", AccountID: "remote-linkedin", AccessTokenEnc: []byte("token"), IsActive: true},
		{ID: "account-other", WorkspaceID: "ws-2", Slug: "other", Platform: "x", AccountID: "remote-other", AccessTokenEnc: []byte("token"), IsActive: true},
	}
	_, err = db.NewInsert().Model(&accounts).Exec(t.Context())
	require.NoError(t, err)
	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	NewPostBuilderHandler(db, testAuthenticator{}, builder).WithEntitlement(plans).RegisterRoutes(api)
	return &postBuilderTestServer{echo: e, db: db}
}

func (s *postBuilderTestServer) request(t *testing.T, accountIDs []string) *httptest.ResponseRecorder {
	t.Helper()
	return s.post(t, "/api/v1/post-builder/generate", map[string]any{
		"workspace_id": "ws-1", "idea": "Shipped offline drafts", "social_account_ids": accountIDs,
	})
}

func (s *postBuilderTestServer) post(t *testing.T, path string, payload map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	require.NoError(t, json.NewEncoder(&body).Encode(payload))
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, &body)
	request.Header.Set("Authorization", "Bearer web-token")
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	s.echo.ServeHTTP(recorder, request)
	return recorder
}

func TestTranslatePostTranslatesFieldsTogetherAndCountsTheAction(t *testing.T) {
	t.Parallel()
	builder := &recordingPostBuilder{}
	server := newPostBuilderTestServer(t, builder)

	response := server.post(t, "/api/v1/post-builder/translate", map[string]any{
		"workspace_id": "ws-1", "language": "ja",
		"fields": []map[string]any{
			{"key": "title", "text": "Lisbon in one minute", "max_characters": 100},
			{"key": "text", "text": "Harbour at dawn."},
		},
	})

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var body postgeneration.TranslateResult
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Equal(t, []postgeneration.TranslatedField{
		{Key: "title", Text: "[ja] Lisbon in one minute"},
		{Key: "text", Text: "[ja] Harbour at dawn."},
	}, body.Fields)
	require.Len(t, builder.translated, 1)
	require.Equal(t, 100, builder.translated[0].Fields[0].MaxCharacters)

	counters := usage.NewService(server.db)
	now := time.Now().UTC()
	for _, metric := range []entitlements.LimitKey{entitlements.LimitAIActionsMonthly, usage.MetricPostTranslationsMonthly} {
		count, err := counters.CurrentMonthly(t.Context(), "ws-1", metric, now)
		require.NoError(t, err)
		require.EqualValues(t, 1, count, metric)
	}

	unknown := server.post(t, "/api/v1/post-builder/translate", map[string]any{
		"workspace_id": "ws-1", "language": "tlh", "fields": []map[string]any{{"key": "text", "text": "Hello"}},
	})
	require.Equal(t, http.StatusBadRequest, unknown.Code, unknown.Body.String())
	foreign := server.post(t, "/api/v1/post-builder/translate", map[string]any{
		"workspace_id": "ws-2", "language": "ja", "fields": []map[string]any{{"key": "text", "text": "Hello"}},
	})
	require.Equal(t, http.StatusForbidden, foreign.Code, foreign.Body.String())
	require.Len(t, builder.translated, 1, "refused requests never reach the model")
}

func TestAIActionsStopAtThePlansMonthlyLimit(t *testing.T) {
	t.Parallel()
	builder := &recordingPostBuilder{}
	plans := entitlements.NewStaticService(entitlements.PlanSnapshot{PlanID: "free", Limits: map[entitlements.LimitKey]int64{
		entitlements.LimitAIActionsMonthly: 2,
	}})
	server := newLimitedPostBuilderTestServer(t, builder, plans)
	translate := func() *httptest.ResponseRecorder {
		return server.post(t, "/api/v1/post-builder/translate", map[string]any{
			"workspace_id": "ws-1", "language": "en", "fields": []map[string]any{{"key": "text", "text": "清晨的港口"}},
		})
	}

	require.Equal(t, http.StatusOK, translate().Code)
	// Building a post is an AI action too and uses the same allowance.
	require.Equal(t, http.StatusOK, server.request(t, []string{"account-x"}).Code)

	refused := translate()
	require.Equal(t, http.StatusPaymentRequired, refused.Code, refused.Body.String())
	require.Contains(t, refused.Body.String(), "Monthly AI limit reached: this plan includes 2 AI actions a month.")
	require.Equal(t, http.StatusPaymentRequired, server.request(t, []string{"account-x"}).Code)
	require.Len(t, builder.translated, 1)
	require.Len(t, builder.built, 1)

	// Last month's use does not count against this month.
	_, err := server.db.NewUpdate().Model((*models.UsageCounter)(nil)).
		Set("period_start = ?", usage.MonthStart(time.Now().UTC()).AddDate(0, -1, 0)).
		Where("workspace_id = ?", "ws-1").Exec(t.Context())
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, translate().Code)
}

// When the AI key's spending limit is used up, OpenRouter answers 402. That
// is not the Workspace's plan limit (also 402), so it reads as a pause and
// is not counted as an AI action.
func TestAIPausesWhenTheAIKeysSpendingLimitIsUsedUp(t *testing.T) {
	t.Parallel()
	server := newPostBuilderTestServer(t, postBuilderFunc(func(_ context.Context, _ postgeneration.Input) (postgeneration.Result, error) {
		return postgeneration.Result{}, &ai.ProviderError{Provider: "OpenRouter", StatusCode: http.StatusPaymentRequired}
	}))

	response := server.request(t, []string{"account-x"})
	require.Equal(t, http.StatusServiceUnavailable, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), "AI help is paused for now. Try again later.")
	require.NotContains(t, response.Body.String(), "OpenRouter")
	count, err := usage.NewService(server.db).CurrentMonthly(t.Context(), "ws-1", entitlements.LimitAIActionsMonthly, time.Now().UTC())
	require.NoError(t, err)
	require.Zero(t, count)
}
