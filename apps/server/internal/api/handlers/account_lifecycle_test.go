package handlers

import (
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/auth"
	"github.com/openpost/backend/internal/services/mediastore"
	"github.com/openpost/backend/internal/services/sessions"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

type accountLifecycleStorage struct {
	deleted   []string
	deleteErr error
}

func (s *accountLifecycleStorage) Driver() string { return "test" }
func (s *accountLifecycleStorage) Save(context.Context, string, io.Reader) (string, error) {
	return "", nil
}
func (s *accountLifecycleStorage) Delete(_ context.Context, id string) error {
	s.deleted = append(s.deleted, id)
	return s.deleteErr
}

func (s *accountLifecycleStorage) GetURL(string) string { return "" }
func (s *accountLifecycleStorage) Open(context.Context, string) (io.ReadCloser, error) {
	return nil, nil
}

func TestAccountExportOmitsSecretsAndDeletionRemovesPersonalData(t *testing.T) {
	t.Parallel()

	db := testdb.New(t)

	authService := auth.NewService("test-secret")
	passwordHash, err := authService.HashPassword("current-password-123")
	require.NoError(t, err)
	now := time.Now().UTC()
	user := &models.User{
		ID: "user-1", Email: "person@example.com", DisplayName: "Person", AvatarObjectKey: "avatars/user-1.png",
		PasswordHash: passwordHash, CreatedAt: now,
	}
	require.NoError(t, insertAccountLifecycleFixture(t.Context(), db, user, now))

	sessionService := sessions.NewService(db)
	session, err := sessionService.CreateSession(t.Context(), sessions.CreateInput{
		UserID: user.ID, ExpiresAt: now.Add(time.Hour),
	})
	require.NoError(t, err)
	token, err := authService.GenerateTokenWithSession(user.ID, user.Email, session.ID, session.ExpiresAt)
	require.NoError(t, err)
	storage := &accountLifecycleStorage{}

	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	NewAccountLifecycleHandler(
		db,
		authService,
		middleware.NewJWTAuthenticatorWithSessions(authService, sessionService),
		mediastore.BlobStorage(storage),
	).RegisterRoutes(api)

	exported := jsonRequest(t, e, http.MethodPost, "/api/v1/auth/account/export", map[string]string{
		"current_password": "current-password-123",
	}, token)
	require.Equal(t, http.StatusOK, exported.Code, exported.Body.String())
	require.Contains(t, exported.Header().Get("Content-Disposition"), "postcc-account-export")
	require.Contains(t, exported.Body.String(), "person@example.com")
	require.Contains(t, exported.Body.String(), "Draft content")
	require.NotContains(t, exported.Body.String(), "current-password-123")
	require.NotContains(t, exported.Body.String(), "oauth-access-secret")
	require.NotContains(t, exported.Body.String(), "api-token-hash-secret")

	impact := jsonRequest(t, e, http.MethodGet, "/api/v1/auth/account/deletion-impact", nil, token)
	require.Equal(t, http.StatusOK, impact.Code, impact.Body.String())
	require.Contains(t, impact.Body.String(), `"blockers":[]`)

	// An organization the person deleted earlier, and one somebody else deleted.
	for _, event := range []models.OrganizationLifecycleAuditEvent{
		{ID: "event-own", OrganizationID: "org-gone", OrganizationName: "Person's old studio", WorkspaceCount: 1, ActorUserID: "user-1", Action: "organization.deleted", CreatedAt: now},
		{ID: "event-other", OrganizationID: "org-other", OrganizationName: "Another studio", WorkspaceCount: 1, Action: "organization.deleted", CreatedAt: now},
	} {
		_, err = db.NewInsert().Model(&event).Exec(t.Context())
		require.NoError(t, err)
	}

	// The answers kept for the person's repeated requests, also in a workspace
	// that belongs to somebody else.
	for _, principal := range []string{"app:user-1", "session:" + session.ID, "token:token-1"} {
		_, err = db.ExecContext(t.Context(), `INSERT INTO idempotency_records (id, principal_id, workspace_id, operation_id, idempotency_key, request_hash, state, response_json, expires_at, created_at)
			VALUES (?0, ?0, 'workspace-shared', 'create-publication', 'key-1', 'hash', 'completed', '{"source_text":"A post"}', now() + interval '30 days', now())`, principal)
		require.NoError(t, err)
	}

	// A payment page is still open somewhere.
	_, err = db.NewInsert().Model(&models.BillingCheckoutAttempt{
		CheckoutAttemptID: "chkat_open", OrganizationID: "org-1", UserID: "user-1", Provider: "paddle",
		PlanID: "founder", BillingPeriod: "monthly", Status: "created", CreatedAt: now, UpdatedAt: now,
	}).Exec(t.Context())
	require.NoError(t, err)

	deleted := jsonRequest(t, e, http.MethodDelete, "/api/v1/auth/account", map[string]string{
		"current_password": "current-password-123",
		"confirm_email":    "person@example.com",
	}, token)
	require.Equal(t, http.StatusOK, deleted.Code, deleted.Body.String())
	require.Contains(t, deleted.Header().Get("Set-Cookie"), "Max-Age=0")
	// Paying it now is ended and paid back: billing goes by this row.
	var givenUp models.BillingCheckoutCancellation
	require.NoError(t, db.NewSelect().Model(&givenUp).Scan(t.Context()))
	require.Equal(t, "chkat_open", givenUp.CheckoutAttemptID)
	require.Equal(t, "org-1", givenUp.OrganizationID)
	require.ElementsMatch(t, []string{"avatars/user-1.png", "media-file.png", "thumb-sm.png"}, storage.deleted)

	for table := range map[string]struct{}{
		"users": {}, "organizations": {}, "workspaces": {}, "social_accounts": {}, "media_attachments": {},
		"publications": {}, "publication_segments": {}, "publication_segment_media": {},
		"renditions": {}, "rendition_media": {}, "rendition_segments": {}, "rendition_segment_media": {},
		"api_tokens": {}, "jobs": {}, "idempotency_records": {},
	} {
		var count int
		require.NoError(t, db.NewSelect().ColumnExpr("COUNT(*)").TableExpr(table).Scan(t.Context(), &count), table)
		require.Zero(t, count, table)
	}
	requireNoReferences(t, db, []string{
		"user-1", "org-1", "workspace-1", "account-1", "media-1", "publication-1", "segment-1",
		"rendition-1", "rendition-segment-1", "token-1", "job-1", session.ID,
	}, "billing_checkout_cancellations")
	var events []models.OrganizationLifecycleAuditEvent
	require.NoError(t, db.NewSelect().Model(&events).Order("id").Scan(t.Context()))
	require.Len(t, events, 2)
	require.Equal(t, "Another studio", events[0].OrganizationName)
	require.Empty(t, events[1].OrganizationName, "the record of the deletion stays without the name")
	require.Empty(t, events[1].ActorUserID)
	require.Equal(t, "org-gone", events[1].OrganizationID)
}

func TestAccountDeletionPreviewsOwnershipTransferAndBlocksActiveBilling(t *testing.T) {
	t.Parallel()

	db := testdb.New(t)
	authService := auth.NewService("test-secret")
	hash, err := authService.HashPassword("current-password-123")
	require.NoError(t, err)
	now := time.Now().UTC()
	users := []models.User{
		{ID: "user-1", Email: "owner@example.com", PasswordHash: hash, CreatedAt: now},
		{ID: "user-2", Email: "member@example.com", PasswordHash: hash, CreatedAt: now},
	}
	_, err = db.NewInsert().Model(&users).Exec(t.Context())
	require.NoError(t, err)
	_, err = db.NewInsert().Model(&models.Organization{ID: "org-1", Name: "Shared", CreatedByID: "user-1", CreatedAt: now, UpdatedAt: now}).Exec(t.Context())
	require.NoError(t, err)
	members := []models.OrganizationMember{
		{OrganizationID: "org-1", UserID: "user-1", Role: models.OrganizationRoleOwner, CreatedAt: now},
		{OrganizationID: "org-1", UserID: "user-2", Role: models.OrganizationRoleMember, CreatedAt: now},
	}
	_, err = db.NewInsert().Model(&members).Exec(t.Context())
	require.NoError(t, err)
	_, err = db.NewInsert().Model(&models.Workspace{ID: "workspace-1", OrganizationID: "org-1", Name: "Shared", Timezone: "UTC", CreatedAt: now}).Exec(t.Context())
	require.NoError(t, err)
	_, err = db.NewInsert().Model(&models.WorkspaceMember{WorkspaceID: "workspace-1", UserID: "user-1", Role: models.WorkspaceRoleAdmin}).Exec(t.Context())
	require.NoError(t, err)
	_, err = db.NewInsert().Model(&models.BillingSubscription{
		OrganizationID: "org-1", WorkspaceID: "workspace-1", Provider: "paddle", ProviderCustomerID: "customer-1",
		ProviderSubscriptionID: "subscription-1", Status: "active", CreatedAt: now, UpdatedAt: now,
	}).Exec(t.Context())
	require.NoError(t, err)

	principalCtx := context.WithValue(t.Context(), middleware.UserIDKey, "user-1")
	handler := NewAccountLifecycleHandler(db, authService, nil, nil)
	impact, err := handler.loadDeletionImpact(principalCtx, "user-1")
	require.NoError(t, err)
	codes := make([]string, 0, len(impact.Blockers))
	for _, blocker := range impact.Blockers {
		codes = append(codes, blocker.Code)
	}
	require.Contains(t, codes, "active_billing")
	require.Len(t, impact.OwnershipTransfers, 1)
	require.Equal(t, "member@example.com", impact.OwnershipTransfers[0].SuccessorEmail)

	// A member leaves while the organization keeps its plan, unless they are
	// the one who pays for it.
	impact, err = handler.loadDeletionImpact(principalCtx, "user-2")
	require.NoError(t, err)
	require.Empty(t, impact.Blockers)
	_, err = db.NewInsert().Model(&models.BillingCheckoutAttempt{
		CheckoutAttemptID: "checkout-1", OrganizationID: "org-1", WorkspaceID: "workspace-1", UserID: "user-2",
		Provider: "paddle", ProviderSubscriptionID: "subscription-1", Status: "completed", CreatedAt: now, UpdatedAt: now,
	}).Exec(t.Context())
	require.NoError(t, err)
	impact, err = handler.loadDeletionImpact(principalCtx, "user-2")
	require.NoError(t, err)
	require.Len(t, impact.Blockers, 1)
	require.Equal(t, "active_billing", impact.Blockers[0].Code)
}

func TestOperatorDeletesAnAccountOnWrittenRequest(t *testing.T) {
	t.Parallel()

	db := testdb.New(t)
	now := time.Now().UTC()
	user := &models.User{ID: "user-1", Email: "person@example.com", DisplayName: "Person", AvatarObjectKey: "avatars/user-1.png", CreatedAt: now}
	require.NoError(t, insertAccountLifecycleFixture(t.Context(), db, user, now))
	// The operator command has no password, session or media storage.
	handler := NewAccountLifecycleHandler(db, nil, nil, nil)

	_, err := handler.DeleteForOperator(t.Context(), "nobody@example.com", true)
	require.ErrorContains(t, err, "no account found")

	preview, err := handler.DeleteForOperator(t.Context(), " Person@Example.com ", false)
	require.NoError(t, err)
	require.False(t, preview.Deleted)
	require.Equal(t, "user-1", preview.UserID)
	require.Equal(t, 1, preview.Impact.Workspaces)
	require.Equal(t, 1, preview.Impact.Media)
	require.Equal(t, 1, countRows[models.User](t, db, "id = ?", "user-1"), "a preview deletes nothing")
	require.Equal(t, 1, countRows[models.MediaAttachment](t, db, "id = ?", "media-1"))

	deleted, err := handler.DeleteForOperator(t.Context(), "person@example.com", true)
	require.NoError(t, err)
	require.True(t, deleted.Deleted)
	require.Equal(t, 1, deleted.Impact.Workspaces)
	for _, table := range []string{"users", "organizations", "workspaces", "social_accounts", "media_attachments", "publications", "api_tokens"} {
		var count int
		require.NoError(t, db.NewSelect().ColumnExpr("COUNT(*)").TableExpr(table).Scan(t.Context(), &count), table)
		require.Zero(t, count, table)
	}
	// The files wait for the worker: every key has its cleanup job.
	var cleanup []models.Job
	require.NoError(t, db.NewSelect().Model(&cleanup).Where("type = ?", "storage_delete").Scan(t.Context()))
	var payloads string
	for _, job := range cleanup {
		require.Equal(t, "pending", job.Status)
		payloads += job.Payload
	}
	for _, key := range []string{"avatars/user-1.png", "media-file.png", "thumb-sm.png"} {
		require.Contains(t, payloads, key)
	}
}

func TestOperatorDeletionStopsAtTheSameBlockers(t *testing.T) {
	t.Parallel()

	db := testdb.New(t)
	now := time.Now().UTC()
	user := &models.User{ID: "user-1", Email: "person@example.com", CreatedAt: now}
	require.NoError(t, insertAccountLifecycleFixture(t.Context(), db, user, now))
	_, err := db.NewInsert().Model(&models.BillingSubscription{
		OrganizationID: "org-1", WorkspaceID: "workspace-1", Provider: "paddle", ProviderCustomerID: "customer-1",
		ProviderSubscriptionID: "subscription-1", Status: "active", CreatedAt: now, UpdatedAt: now,
	}).Exec(t.Context())
	require.NoError(t, err)

	result, err := NewAccountLifecycleHandler(db, nil, nil, nil).DeleteForOperator(t.Context(), "person@example.com", true)
	require.ErrorIs(t, err, errAccountDeletionBlocked)
	require.False(t, result.Deleted)
	require.NotEmpty(t, result.Impact.Blockers)
	require.Equal(t, "active_billing", result.Impact.Blockers[0].Code)
	require.Equal(t, 1, countRows[models.User](t, db, "id = ?", "user-1"))
	require.Equal(t, 1, countRows[models.Workspace](t, db, "id = ?", "workspace-1"))
}

func insertAccountLifecycleFixture(ctx context.Context, db *bun.DB, user *models.User, now time.Time) error {
	modelsToInsert := []any{
		user,
		&models.Organization{ID: "org-1", Name: "Personal", CreatedByID: user.ID, CreatedAt: now, UpdatedAt: now},
		&models.OrganizationMember{OrganizationID: "org-1", UserID: user.ID, Role: models.OrganizationRoleOwner, CreatedAt: now},
		&models.Workspace{ID: "workspace-1", OrganizationID: "org-1", Name: "Personal", Timezone: "UTC", CreatedAt: now},
		&models.WorkspaceMember{WorkspaceID: "workspace-1", UserID: user.ID, Role: models.WorkspaceRoleAdmin},
		&models.SocialAccount{ID: "account-1", WorkspaceID: "workspace-1", Slug: "x-person", Platform: "x", AccountID: "x-1", AccessTokenEnc: []byte("oauth-access-secret"), IsActive: true, CreatedAt: now},
		&models.MediaAttachment{ID: "media-1", WorkspaceID: "workspace-1", FilePath: "/tmp/media-file.png", MimeType: "image/png", ThumbnailObjectKey: "", ThumbnailsJSON: `{"sm":"thumb-sm.png"}`, CreatedAt: now},
		&models.Publication{ID: "publication-1", WorkspaceID: "workspace-1", CreatedByID: user.ID, Title: "Draft", ContentProfile: models.ContentProfileShortText, SourceText: "Draft content", SourceContent: "Draft content", Status: models.PublicationStatusDraft, CreatedAt: now, UpdatedAt: now},
		&models.PublicationSegment{ID: "segment-1", PublicationID: "publication-1", Body: "Draft content", CreatedAt: now, UpdatedAt: now},
		&models.PublicationSegmentMedia{SegmentID: "segment-1", MediaID: "media-1"},
		&models.Rendition{ID: "rendition-1", PublicationID: "publication-1", SocialAccountID: "account-1", TargetKey: "account-1", Platform: "x", Profile: models.ContentProfileShortText, Body: "Draft content", Status: models.RenditionStatusDraft, CreatedAt: now, UpdatedAt: now},
		&models.RenditionMedia{RenditionID: "rendition-1", MediaID: "media-1"},
		&models.RenditionSegment{ID: "rendition-segment-1", RenditionID: "rendition-1", PublicationSegmentID: "segment-1", Body: "Draft content", Status: models.RenditionStatusDraft, CreatedAt: now, UpdatedAt: now},
		&models.RenditionSegmentMedia{RenditionSegmentID: "rendition-segment-1", MediaID: "media-1"},
		&models.APIToken{ID: "token-1", UserID: user.ID, Name: "Automation", TokenHash: "api-token-hash-secret", TokenPrefix: "op_1234", Scope: "cli:full", CreatedAt: now},
		&models.Job{ID: "job-1", Type: "publish_post", Payload: `{"workspace_id":"workspace-1","post_id":"post-1"}`, Status: "pending", RunAt: now},
	}
	for _, model := range modelsToInsert {
		if _, err := db.NewInsert().Model(model).Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}
