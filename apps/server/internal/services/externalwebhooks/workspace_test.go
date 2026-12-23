package externalwebhooks

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	servicecrypto "github.com/openpost/backend/internal/services/crypto"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

type receivedWebhook struct {
	headers http.Header
	body    string
}

// seedWorkspacePost gives a Workspace one post with one account to publish to.
func seedWorkspacePost(t *testing.T, db *bun.DB, now time.Time) {
	t.Helper()
	for _, model := range []any{
		&models.User{ID: "user-1", Email: "user@example.test", CreatedAt: now},
		&models.Workspace{ID: "ws-1", Name: "One", CreatedAt: now},
		&models.Workspace{ID: "ws-2", Name: "Two", CreatedAt: now},
		&models.SocialAccount{ID: "account-1", WorkspaceID: "ws-1", Slug: "channel", Platform: "youtube", AccountID: "UC1", AccountUsername: "Seaside Studio", AccessTokenEnc: []byte{}, IsActive: true},
		&models.Publication{ID: "post-1", WorkspaceID: "ws-1", CreatedByID: "user-1", Title: "Sunrise", SourceContent: "Sunrise", MetadataJSON: "{}", ReleasePlanJSON: "{}", ScheduledAt: time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)},
		&models.Rendition{ID: "rendition-1", PublicationID: "post-1", SocialAccountID: "account-1", TargetKey: "post", Platform: "youtube", Profile: "video", Status: models.RenditionStatusPublished},
	} {
		_, err := db.NewInsert().Model(model).Exec(t.Context())
		require.NoError(t, err)
	}
}

func workspaceWebhookService(t *testing.T, db *bun.DB, respond func(http.ResponseWriter)) (*Service, *[]receivedWebhook, string) {
	t.Helper()
	received := &[]receivedWebhook{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		*received = append(*received, receivedWebhook{headers: r.Header.Clone(), body: string(body)})
		respond(w)
	}))
	t.Cleanup(server.Close)
	service := NewService(db, servicecrypto.NewTokenEncryptor("test-webhook-key"))
	service.SetHTTPClient(server.Client())
	service.validateURL = func(_ context.Context, value *url.URL) error {
		if value.Scheme != "https" {
			return errors.New("not https")
		}
		return nil
	}
	return service, received, server.URL
}

// runWebhookJobs delivers every queued request once, oldest first.
func runWebhookJobs(t *testing.T, db *bun.DB, service *Service) []error {
	t.Helper()
	var jobs []models.Job
	require.NoError(t, db.NewSelect().Model(&jobs).Order("created_at ASC", "id ASC").Scan(t.Context()))
	results := make([]error, 0, len(jobs))
	for _, job := range jobs {
		results = append(results, service.HandleJob(t.Context(), job.Payload))
	}
	_, err := db.NewDelete().Model((*models.Job)(nil)).Where("TRUE").Exec(t.Context())
	require.NoError(t, err)
	return results
}

func TestWorkspaceWebhookHearsAPublishedPostOncePerAccountSignedAsPostCC(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newWebhookTestDB(t)
	now := time.Date(2027, 1, 2, 9, 0, 5, 0, time.UTC)
	seedWorkspacePost(t, db, now)
	service, received, address := workspaceWebhookService(t, db, func(w http.ResponseWriter) { w.WriteHeader(http.StatusNoContent) })

	created, err := service.CreateForWorkspace(ctx, CreateWorkspaceInput{WorkspaceID: "ws-1", UserID: "user-1", URL: address + "/hook", EventTypes: []string{EventPostFailed, EventPostPublished, EventPostPublished}})
	require.NoError(t, err)
	require.Regexp(t, `^whsec_.{40,}$`, created.Secret)
	require.Equal(t, EventPostFailed+" "+EventPostPublished, created.Subscription.EventTypes)

	event := func(id, kind, rendition, metadata string) models.PublicationLifecycleEvent {
		return models.PublicationLifecycleEvent{ID: id, WorkspaceID: "ws-1", PublicationID: "post-1", RenditionID: rendition, Type: kind, Status: "succeeded", MetadataJSON: metadata, CreatedAt: now}
	}
	// The parts of a thread, a draft edit and an event nobody asked for send nothing.
	require.NoError(t, EnqueueEvent(ctx, db, event("part-1", "published", "rendition-1", `{"platform":"youtube","segment_id":"s1","external_url":"https://youtu.be/part"}`)))
	require.NoError(t, EnqueueEvent(ctx, db, event("edit-1", "draft_updated", "", `{}`)))
	require.NoError(t, EnqueueEvent(ctx, db, event("scheduled-1", "scheduled", "", `{}`)))
	count, err := db.NewSelect().Model((*models.ExternalWebhookDelivery)(nil)).Count(ctx)
	require.NoError(t, err)
	require.Zero(t, count)

	published := event("published-1", "published", "rendition-1", `{"platform":"youtube","external_id":"abc","external_url":"https://youtu.be/abc"}`)
	require.NoError(t, EnqueueEvent(ctx, db, published))
	// The same event recorded again is not sent twice.
	require.NoError(t, EnqueueEvent(ctx, db, published))
	require.Equal(t, []error{nil}, runWebhookJobs(t, db, service))

	require.Len(t, *received, 1)
	request := (*received)[0]
	require.JSONEq(t, `{
		"id": "published-1", "type": "post.published", "created_at": "2027-01-02T09:00:05Z",
		"workspace_id": "ws-1", "publication_id": "post-1", "title": "Sunrise",
		"destination": {"rendition_id": "rendition-1", "platform": "youtube", "account_id": "account-1", "account_name": "Seaside Studio", "url": "https://youtu.be/abc", "external_id": "abc"}
	}`, request.body)
	require.Equal(t, "post.published", request.headers.Get("X-PostCC-Event"))
	require.Equal(t, "PostCC-Webhooks/1.0", request.headers.Get("User-Agent"))
	require.NotEmpty(t, request.headers.Get("X-PostCC-Delivery"))
	require.Equal(t, "v1="+Signature(created.Secret, request.headers.Get("X-PostCC-Timestamp"), request.body), request.headers.Get("X-PostCC-Signature"))
	for name := range request.headers {
		require.NotContains(t, name, "Openpost")
	}

	failed := event("failed-1", "failed", "rendition-1", `{"platform":"youtube","error_kind":"auth","error_code":"token_expired","retryable":false,"http_status":401}`)
	failed.Status = "failed"
	require.NoError(t, EnqueueEvent(ctx, db, failed))
	require.Equal(t, []error{nil}, runWebhookJobs(t, db, service))
	require.Len(t, *received, 2)
	require.JSONEq(t, `{
		"id": "failed-1", "type": "post.failed", "created_at": "2027-01-02T09:00:05Z",
		"workspace_id": "ws-1", "publication_id": "post-1", "title": "Sunrise",
		"destination": {"rendition_id": "rendition-1", "platform": "youtube", "account_id": "account-1", "account_name": "Seaside Studio"},
		"error": {"kind": "auth", "code": "token_expired", "retryable": false}
	}`, (*received)[1].body)

	deliveries, err := service.ListWorkspaceDeliveries(ctx, "ws-1", 10)
	require.NoError(t, err)
	require.Len(t, deliveries, 2)
	for _, delivery := range deliveries {
		require.Equal(t, StatusDelivered, delivery.Status)
		require.Equal(t, http.StatusNoContent, delivery.ResponseStatus)
	}
	other, err := service.ListWorkspaceDeliveries(ctx, "ws-2", 10)
	require.NoError(t, err)
	require.Empty(t, other)
}

func TestWorkspaceWebhookTellsWhenAPostIsScheduledAndCancelled(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newWebhookTestDB(t)
	now := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	seedWorkspacePost(t, db, now)
	service, received, address := workspaceWebhookService(t, db, func(w http.ResponseWriter) { w.WriteHeader(http.StatusOK) })
	_, err := service.CreateForWorkspace(ctx, CreateWorkspaceInput{WorkspaceID: "ws-1", URL: address, EventTypes: []string{EventPostScheduled, EventPostCancelled}})
	require.NoError(t, err)

	// The time sent is the one the author chose, not the moment the job will run.
	require.NoError(t, EnqueueEvent(ctx, db, models.PublicationLifecycleEvent{ID: "scheduled-1", WorkspaceID: "ws-1", PublicationID: "post-1", Type: "scheduled", MetadataJSON: `{"run_at":"2027-01-02T09:03:41Z"}`, CreatedAt: now}))
	require.NoError(t, EnqueueEvent(ctx, db, models.PublicationLifecycleEvent{ID: "cancelled-1", WorkspaceID: "ws-1", PublicationID: "post-1", Type: "cancelled", MetadataJSON: `{}`, CreatedAt: now.Add(time.Minute)}))
	require.NoError(t, EnqueueEvent(ctx, db, models.PublicationLifecycleEvent{ID: "published-1", WorkspaceID: "ws-1", PublicationID: "post-1", RenditionID: "rendition-1", Type: "published", MetadataJSON: `{}`, CreatedAt: now}))
	require.Equal(t, []error{nil, nil}, runWebhookJobs(t, db, service))
	require.Len(t, *received, 2)
	require.JSONEq(t, `{"id":"scheduled-1","type":"post.scheduled","created_at":"2027-01-01T08:00:00Z","workspace_id":"ws-1","publication_id":"post-1","title":"Sunrise","scheduled_at":"2027-01-02T09:00:00Z"}`, (*received)[0].body)
	require.JSONEq(t, `{"id":"cancelled-1","type":"post.cancelled","created_at":"2027-01-01T08:01:00Z","workspace_id":"ws-1","publication_id":"post-1","title":"Sunrise"}`, (*received)[1].body)
}

func TestWorkspaceWebhooksAreValidatedLimitedAndStopWhenDeleted(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newWebhookTestDB(t)
	now := time.Now().UTC()
	seedWorkspacePost(t, db, now)
	service, received, address := workspaceWebhookService(t, db, func(w http.ResponseWriter) { w.WriteHeader(http.StatusOK) })
	input := func(address string, events ...string) CreateWorkspaceInput {
		return CreateWorkspaceInput{WorkspaceID: "ws-1", UserID: "user-1", URL: address, EventTypes: events}
	}

	_, err := service.CreateForWorkspace(ctx, input("http://example.test/hook", EventPostPublished))
	require.ErrorIs(t, err, ErrInvalidURL)
	_, err = service.CreateForWorkspace(ctx, input(address))
	require.ErrorIs(t, err, ErrInvalidEvents)
	// An application may ask for everything; a Workspace webhook names its events.
	for _, event := range []string{"*", "published", EventPing} {
		_, err = service.CreateForWorkspace(ctx, input(address, event))
		require.ErrorIs(t, err, ErrInvalidEvents, event)
	}

	ids := make([]string, 0, WorkspaceSubscriptionLimit)
	for i := range WorkspaceSubscriptionLimit {
		created, err := service.CreateForWorkspace(ctx, input(fmt.Sprintf("%s/hook-%d", address, i), EventPostPublished))
		require.NoError(t, err)
		ids = append(ids, created.Subscription.ID)
	}
	_, err = service.CreateForWorkspace(ctx, input(address+"/one-more", EventPostPublished))
	require.ErrorIs(t, err, ErrSubscriptionLimit)
	// The limit is each Workspace's own.
	_, err = service.CreateForWorkspace(ctx, CreateWorkspaceInput{WorkspaceID: "ws-2", URL: address, EventTypes: []string{EventPostPublished}})
	require.NoError(t, err)

	listed, err := service.ListForWorkspace(ctx, "ws-1")
	require.NoError(t, err)
	require.Len(t, listed, WorkspaceSubscriptionLimit)
	require.Equal(t, ids[0], listed[0].ID)

	// Another Workspace cannot delete it; its own can, once, and a place opens.
	require.ErrorIs(t, service.RevokeForWorkspace(ctx, "ws-2", ids[0]), ErrInvalidSubscription)
	published := models.PublicationLifecycleEvent{ID: "published-1", WorkspaceID: "ws-1", PublicationID: "post-1", RenditionID: "rendition-1", Type: "published", MetadataJSON: `{}`, CreatedAt: now}
	require.NoError(t, EnqueueEvent(ctx, db, published))
	require.NoError(t, service.RevokeForWorkspace(ctx, "ws-1", ids[0]))
	require.ErrorIs(t, service.RevokeForWorkspace(ctx, "ws-1", ids[0]), ErrInvalidSubscription)

	// A request queued before the webhook was deleted is not sent.
	results := runWebhookJobs(t, db, service)
	require.Len(t, results, WorkspaceSubscriptionLimit)
	require.Len(t, *received, WorkspaceSubscriptionLimit-1)
	var cancelled models.ExternalWebhookDelivery
	require.NoError(t, db.NewSelect().Model(&cancelled).Where("subscription_id = ?", ids[0]).Scan(ctx))
	require.Equal(t, StatusCancelled, cancelled.Status)
	// Neither is a later event.
	require.NoError(t, EnqueueEvent(ctx, db, models.PublicationLifecycleEvent{ID: "published-2", WorkspaceID: "ws-1", PublicationID: "post-1", RenditionID: "rendition-1", Type: "published", MetadataJSON: `{}`, CreatedAt: now}))
	later, err := db.NewSelect().Model((*models.ExternalWebhookDelivery)(nil)).Where("subscription_id = ? AND event_id = ?", ids[0], "published-2").Count(ctx)
	require.NoError(t, err)
	require.Zero(t, later)

	_, err = service.CreateForWorkspace(ctx, input(address+"/replacement", EventPostFailed))
	require.NoError(t, err)
}

func TestWorkspaceWebhookTestRequestReportsWhatTheAddressAnswered(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newWebhookTestDB(t)
	now := time.Now().UTC()
	seedWorkspacePost(t, db, now)
	status := http.StatusInternalServerError
	service, received, address := workspaceWebhookService(t, db, func(w http.ResponseWriter) { w.WriteHeader(status) })
	created, err := service.CreateForWorkspace(ctx, CreateWorkspaceInput{WorkspaceID: "ws-1", URL: address, EventTypes: []string{EventPostFailed}})
	require.NoError(t, err)

	_, err = service.SendTest(ctx, "ws-2", created.Subscription.ID)
	require.ErrorIs(t, err, ErrInvalidSubscription)
	delivery, err := service.SendTest(ctx, "ws-1", created.Subscription.ID)
	require.NoError(t, err)
	require.Equal(t, EventPing, delivery.EventType)

	// The address answers with an error: the attempt is recorded and the job fails so it is tried again.
	results := runWebhookJobs(t, db, service)
	require.Len(t, results, 1)
	require.Error(t, results[0])
	require.Len(t, *received, 1)
	require.Equal(t, "ping", (*received)[0].headers.Get("X-PostCC-Event"))
	require.JSONEq(t, fmt.Sprintf(`{"id":%q,"type":"ping","created_at":%q,"workspace_id":"ws-1"}`, delivery.EventID, delivery.CreatedAt.UTC().Format(time.RFC3339Nano)), (*received)[0].body)
	deliveries, err := service.ListWorkspaceDeliveries(ctx, "ws-1", 10)
	require.NoError(t, err)
	require.Len(t, deliveries, 1)
	require.Equal(t, StatusFailed, deliveries[0].Status)
	require.Equal(t, http.StatusInternalServerError, deliveries[0].ResponseStatus)
	require.Equal(t, 1, deliveries[0].AttemptCount)

	// A second test is its own request, and the newest is listed first.
	status = http.StatusOK
	second, err := service.SendTest(ctx, "ws-1", created.Subscription.ID)
	require.NoError(t, err)
	require.NotEqual(t, delivery.ID, second.ID)
	require.Equal(t, []error{nil}, runWebhookJobs(t, db, service))
	deliveries, err = service.ListWorkspaceDeliveries(ctx, "ws-1", 10)
	require.NoError(t, err)
	require.Len(t, deliveries, 2)
	require.Equal(t, StatusDelivered, deliveries[0].Status)
	require.Equal(t, second.ID, deliveries[0].ID)
}

func TestApplicationWebhooksStayApartFromWorkspaceWebhooks(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newWebhookTestDB(t)
	now := time.Now().UTC()
	seedWorkspacePost(t, db, now)
	for _, model := range []any{
		&models.WorkspaceMember{WorkspaceID: "ws-1", UserID: "user-1", Role: models.WorkspaceRoleAdmin, Status: models.WorkspaceMemberStatusActive},
		&models.ExternalApplication{ID: "app-1", ClientID: "client-1", Name: "App", ClientType: "confidential", AllowedScopes: "events:subscribe", CreatedAt: now, UpdatedAt: now},
		&models.ExternalAppInstallation{ID: "installation-1", ApplicationID: "app-1", SponsorUserID: "user-1", Scopes: "events:subscribe", TokenFamilyID: "family-1", CreatedAt: now, UpdatedAt: now},
		&models.ExternalAppWorkspaceGrant{InstallationID: "installation-1", WorkspaceID: "ws-1", CreatedAt: now, UpdatedAt: now},
	} {
		_, err := db.NewInsert().Model(model).Exec(ctx)
		require.NoError(t, err)
	}
	service, received, address := workspaceWebhookService(t, db, func(w http.ResponseWriter) { w.WriteHeader(http.StatusOK) })
	application, err := service.Create(ctx, CreateInput{InstallationID: "installation-1", WorkspaceID: "ws-1", URL: address + "/application", EventTypes: []string{"published"}})
	require.NoError(t, err)
	own, err := service.CreateForWorkspace(ctx, CreateWorkspaceInput{WorkspaceID: "ws-1", URL: address + "/workspace", EventTypes: []string{EventPostPublished}})
	require.NoError(t, err)

	// Each side lists and deletes only its own.
	listed, err := service.ListForWorkspace(ctx, "ws-1")
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Equal(t, own.Subscription.ID, listed[0].ID)
	installed, err := service.List(ctx, "installation-1")
	require.NoError(t, err)
	require.Len(t, installed, 1)
	require.Equal(t, application.Subscription.ID, installed[0].ID)
	require.ErrorIs(t, service.RevokeForWorkspace(ctx, "ws-1", application.Subscription.ID), ErrInvalidSubscription)
	_, err = service.SendTest(ctx, "ws-1", application.Subscription.ID)
	require.ErrorIs(t, err, ErrInvalidSubscription)

	// One published post reaches both, each in its own form.
	require.NoError(t, EnqueueEvent(ctx, db, models.PublicationLifecycleEvent{ID: "published-1", WorkspaceID: "ws-1", PublicationID: "post-1", RenditionID: "rendition-1", Type: "published", Status: "succeeded", MetadataJSON: `{}`, CreatedAt: now}))
	require.Equal(t, []error{nil, nil}, runWebhookJobs(t, db, service))
	require.Len(t, *received, 2)
	events := map[string]string{}
	for _, request := range *received {
		events[request.headers.Get("X-OpenPost-Event")+"|"+request.headers.Get("X-PostCC-Event")] = request.headers.Get("User-Agent")
	}
	require.Equal(t, map[string]string{"published|": "OpenPost-Webhooks/1.0", "|post.published": "PostCC-Webhooks/1.0"}, events)
}
