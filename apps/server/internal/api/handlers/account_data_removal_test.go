package handlers

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/crypto"
	"github.com/openpost/backend/internal/services/dataretention"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// seedFetchedAccountData gives an account one of everything that is read from
// a platform, and one post the Workspace wrote and published to it.
func seedFetchedAccountData(t *testing.T, db *bun.DB, workspaceID, accountID string) {
	t.Helper()
	ctx := t.Context()
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	insert := func(model any) {
		t.Helper()
		_, err := db.NewInsert().Model(model).Exec(ctx)
		require.NoError(t, err)
	}
	raw := func(query string, args ...any) {
		t.Helper()
		_, err := db.NewRaw(query, args...).Exec(ctx)
		require.NoError(t, err)
	}
	_, err := db.NewUpdate().Model((*models.SocialAccount)(nil)).
		Set("account_username = ?", "Seaside "+accountID).
		Set("account_avatar_url = ?", "/avatars/avatar_account_"+accountID+".png").
		Where("id = ?", accountID).Exec(ctx)
	require.NoError(t, err)

	insert(&models.Publication{
		ID: accountID + "-post", WorkspaceID: workspaceID, CreatedByID: "user-1", Title: "Written here",
		SourceText: "Written here", SourceContent: "Written here", ContentProfile: models.ContentProfileShortText,
		Status: models.PublicationStatusPublished, Revision: 1, MetadataJSON: "{}", ReleasePlanJSON: "{}",
	})
	insert(&models.Rendition{
		ID: accountID + "-rendition", PublicationID: accountID + "-post", SocialAccountID: accountID,
		Platform: "linkedin", Profile: models.ContentProfileShortText, Body: "Written here", SettingsJSON: "{}",
		Status: models.PublicationStatusPublished, ExternalID: "urn:li:share:1", ExternalURL: "https://linkedin.example/post/" + accountID,
	})
	insert(&models.AnalyticsAccountSnapshot{ID: accountID + "-stats", WorkspaceID: workspaceID, SocialAccountID: accountID, Platform: "linkedin", MetricsJSON: `{"followers":42}`, CapturedAt: now})
	insert(&models.AnalyticsRenditionSnapshot{ID: accountID + "-post-stats", WorkspaceID: workspaceID, PublicationID: accountID + "-post", RenditionID: accountID + "-rendition", SocialAccountID: accountID, Platform: "linkedin", MetricsJSON: `{"views":7}`, CapturedAt: now})
	insert(&models.ImportedPost{ID: accountID + "-imported", WorkspaceID: workspaceID, SocialAccountID: accountID, Platform: "linkedin", ProviderPostID: "old-1", Text: "Posted before", PublishedAt: now, FirstSeenAt: now, LastSeenAt: now})
	insert(&models.GrowthRecommendation{ID: accountID + "-suggestion", WorkspaceID: workspaceID, SocialAccountID: accountID, Platform: "linkedin", RemoteAccountID: "someone", DisplayName: "Someone", GenerationID: "generation-1"})

	// One comment nobody answered, and one a member answered: its receipt is
	// the member's own action and outlives the comment's text.
	insert(&models.EngagementItem{ID: accountID + "-comment", WorkspaceID: workspaceID, SocialAccountID: accountID, Platform: "linkedin", RemoteID: "comment-1", AuthorName: "Reader", Body: "Nice post", LastSeenAt: now})
	insert(&models.EngagementItem{ID: accountID + "-answered", WorkspaceID: workspaceID, SocialAccountID: accountID, Platform: "linkedin", RemoteID: "comment-2", AuthorName: "Reader", Body: "A question", LastSeenAt: now})
	raw(`INSERT INTO engagement_operations(workspace_id,user_id,item_id,operation_id,body_hash,job_id) VALUES(?,?,?,?,?,?)`, workspaceID, "user-1", accountID+"-answered", "operation-"+accountID, "hash", "")

	insert(&models.Conversation{ID: accountID + "-conversation", WorkspaceID: workspaceID, SocialAccountID: accountID, Platform: "linkedin", RemoteConversationID: "thread-1", CounterpartName: "Customer", LastMessagePreview: "Is it open today?"})
	insert(&models.DirectMessage{ID: accountID + "-message", WorkspaceID: workspaceID, ConversationID: accountID + "-conversation", RemoteMessageID: "message-1", Direction: "inbound", Body: "Is it open today?"})
	insert(&models.DirectMessage{ID: accountID + "-reply", WorkspaceID: workspaceID, ConversationID: accountID + "-conversation", RemoteMessageID: "message-2", Direction: "outbound", Body: "Yes, until six."})
	raw(`INSERT INTO message_operations(workspace_id,user_id,conversation_id,operation_id,body_hash,message_id) VALUES(?,?,?,?,?,?)`, workspaceID, "user-1", accountID+"-conversation", "send-"+accountID, "hash", accountID+"-reply")
	insert(&models.UserNotification{ID: accountID + "-notice", UserID: "user-1", WorkspaceID: workspaceID, Type: "new_message", Title: "New message", Body: "Customer: Is it open today?", Href: "/inbox/messages?conversation=" + accountID + "-conversation", PayloadJSON: `{"sender":"Customer"}`})
}

// fetchedRowCounts counts what is left of an account's platform data, by table.
func fetchedRowCounts(t *testing.T, db *bun.DB, accountID string) map[string]int {
	t.Helper()
	counts := map[string]int{}
	for _, table := range []string{
		"analytics_account_snapshots", "analytics_rendition_snapshots", "imported_posts",
		"growth_recommendations", "engagement_items", "conversations",
	} {
		var count int
		require.NoError(t, db.NewRaw("SELECT count(*) FROM "+table+" WHERE social_account_id = ?", accountID).Scan(t.Context(), &count))
		counts[table] = count
	}
	var messages int
	require.NoError(t, db.NewRaw("SELECT count(*) FROM direct_messages WHERE id LIKE ?", accountID+"-%").Scan(t.Context(), &messages))
	counts["direct_messages"] = messages
	return counts
}

var untouchedAccountData = map[string]int{
	"analytics_account_snapshots": 1, "analytics_rendition_snapshots": 1, "imported_posts": 1,
	"growth_recommendations": 1, "engagement_items": 2, "conversations": 1, "direct_messages": 2,
}

// A purged account keeps only the comment a member answered, without its text.
var purgedAccountData = map[string]int{
	"analytics_account_snapshots": 0, "analytics_rendition_snapshots": 0, "imported_posts": 0,
	"growth_recommendations": 0, "engagement_items": 1, "conversations": 0, "direct_messages": 0,
}

func seedAccountRemovalWorkspace(t *testing.T, db *bun.DB) {
	t.Helper()
	ctx := t.Context()
	_, err := db.NewInsert().Model(&models.Organization{ID: "organization-1", Name: "Seaside"}).Exec(ctx)
	require.NoError(t, err)
	workspaces := []models.Workspace{
		{ID: "workspace-1", OrganizationID: "organization-1", Name: "Seaside"},
		{ID: "workspace-2", OrganizationID: "organization-1", Name: "Harbour"},
	}
	_, err = db.NewInsert().Model(&workspaces).Exec(ctx)
	require.NoError(t, err)
	seedHandlerUsers(t, db, "user-1")
	_, err = db.NewInsert().Model(&models.WorkspaceMember{WorkspaceID: "workspace-1", UserID: "user-1", Role: models.WorkspaceRoleAdmin}).Exec(ctx)
	require.NoError(t, err)
}

func TestRemovingAnAccountDeletesWhatWasReadFromItAndKeepsThePosts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := testdb.New(t)
	seedAccountRemovalWorkspace(t, db)
	now := time.Now().UTC()
	grant := &models.OAuthGrant{
		ID: "grant-1", WorkspaceID: "workspace-1", Provider: "linkedin", ProviderProjectID: "project-1", ProviderSubject: "member-1",
		AccessTokenEnc: []byte("encrypted-access"), RefreshTokenEnc: []byte("encrypted-refresh"),
		AccessTokenExpiresAt: now.Add(time.Hour), RefreshTokenExpiresAt: now.Add(24 * time.Hour),
		ExecutionMode: "oauth2", AuthorizationEvidence: `{"source":"test"}`, ValidationStatus: "valid", CreatedAt: now, UpdatedAt: now,
	}
	_, err := db.NewInsert().Model(grant).Exec(ctx)
	require.NoError(t, err)
	accounts := []models.SocialAccount{
		{ID: "account-page", WorkspaceID: "workspace-1", Slug: "account-page", Platform: "linkedin", AccountID: "urn:li:organization:42", OAuthGrantID: grant.ID, AccessTokenEnc: []byte("old-copy"), IsActive: true},
		{ID: "account-person", WorkspaceID: "workspace-1", Slug: "account-person", Platform: "linkedin", AccountID: "urn:li:person:member-1", OAuthGrantID: grant.ID, AccessTokenEnc: []byte{}, IsActive: true},
		{ID: "account-elsewhere", WorkspaceID: "workspace-2", Slug: "account-elsewhere", Platform: "linkedin", AccountID: "urn:li:organization:42", AccessTokenEnc: []byte("ciphertext"), IsActive: true},
	}
	_, err = db.NewInsert().Model(&accounts).Exec(ctx)
	require.NoError(t, err)
	seedFetchedAccountData(t, db, "workspace-1", "account-page")
	seedFetchedAccountData(t, db, "workspace-1", "account-person")
	seedFetchedAccountData(t, db, "workspace-2", "account-elsewhere")

	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	handler := NewOAuthHandler(db, crypto.NewTokenEncryptor("test-key"), nil, testAuthenticator{}, false, "https://app.openpost.test")
	handler.DisconnectAccount(api)
	handler.RevokeAccountGrant(api)

	// Removing one account of two that share an authorization.
	response := oauthSelectionRequest(t, e, http.MethodDelete, "/api/v1/accounts/account-page", nil, true)
	require.Equal(t, http.StatusNoContent, response.Code, response.Body.String())

	require.Equal(t, purgedAccountData, fetchedRowCounts(t, db, "account-page"))
	require.Equal(t, untouchedAccountData, fetchedRowCounts(t, db, "account-person"), "the other account of the same authorization is still connected")
	require.Equal(t, untouchedAccountData, fetchedRowCounts(t, db, "account-elsewhere"), "another Workspace's connection to the same page is its own")

	var answered models.EngagementItem
	require.NoError(t, db.NewSelect().Model(&answered).Where("id = ?", "account-page-answered").Scan(ctx))
	require.Empty(t, answered.Body)
	require.Empty(t, answered.AuthorName)
	require.True(t, strings.HasPrefix(answered.RemoteID, "retired:"), "the provider's comment id is gone: %q", answered.RemoteID)
	var receipts int
	require.NoError(t, db.NewRaw("SELECT count(*) FROM engagement_operations WHERE item_id = ?", "account-page-answered").Scan(ctx, &receipts))
	require.Equal(t, 1, receipts, "the member's own reply keeps its receipt")
	require.NoError(t, db.NewRaw("SELECT count(*) FROM message_operations WHERE conversation_id = ?", "account-page-conversation").Scan(ctx, &receipts))
	require.Zero(t, receipts)

	var notice models.UserNotification
	require.NoError(t, db.NewSelect().Model(&notice).Where("id = ?", "account-page-notice").Scan(ctx))
	require.Empty(t, notice.Body, "the notification no longer quotes the message")
	require.JSONEq(t, `{}`, notice.PayloadJSON)

	// The Workspace's own post, where it went and under which name all stay.
	var removed models.SocialAccount
	require.NoError(t, db.NewSelect().Model(&removed).Where("id = ?", "account-page").Scan(ctx))
	require.False(t, removed.IsActive)
	require.Equal(t, "Seaside account-page", removed.AccountUsername)
	require.Empty(t, removed.AccountAvatarURL)
	require.Empty(t, removed.AccessTokenEnc)
	var rendition models.Rendition
	require.NoError(t, db.NewSelect().Model(&rendition).Where("id = ?", "account-page-rendition").Scan(ctx))
	require.Equal(t, "https://linkedin.example/post/account-page", rendition.ExternalURL)
	photoDeletes, err := db.NewSelect().Model((*models.Job)(nil)).Where("type = ?", "storage_delete").Count(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, photoDeletes, "the cached account photo is deleted from storage")

	// Removing the authorization removes what was read from every account it connected.
	response = oauthSelectionRequest(t, e, http.MethodDelete, "/api/v1/accounts/account-person/grant", nil, true)
	require.Equal(t, http.StatusNoContent, response.Code, response.Body.String())
	require.Equal(t, purgedAccountData, fetchedRowCounts(t, db, "account-person"))
	require.Equal(t, untouchedAccountData, fetchedRowCounts(t, db, "account-elsewhere"))

	var removals []models.AccountDataRemoval
	require.NoError(t, db.NewSelect().Model(&removals).Order("social_account_id").Scan(ctx))
	require.Len(t, removals, 2)
	for _, removal := range removals {
		require.False(t, removal.PurgedAt.IsZero(), "%s was purged with the request", removal.SocialAccountID)
	}
}

func TestTheRetentionSweepFinishesARemovalAndLeavesAReconnectedAccountAlone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := testdb.New(t)
	seedAccountRemovalWorkspace(t, db)
	removedAt := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	accounts := []models.SocialAccount{
		// Removed by a path that records no request, as a publishing connection does.
		{ID: "account-gone", WorkspaceID: "workspace-1", Slug: "account-gone", Platform: "linkedin", AccountID: "page-1", AccessTokenEnc: []byte{}, IsActive: true},
		// Removed, then connected again before the sweep came round.
		{ID: "account-back", WorkspaceID: "workspace-1", Slug: "account-back", Platform: "linkedin", AccountID: "page-2", AccessTokenEnc: []byte{}, IsActive: true},
		// YouTube keeps its own retention path.
		{ID: "account-channel", WorkspaceID: "workspace-1", Slug: "account-channel", Platform: "youtube", AccountID: "channel-1", AccessTokenEnc: []byte{}, IsActive: true},
	}
	_, err := db.NewInsert().Model(&accounts).Exec(ctx)
	require.NoError(t, err)
	// The column defaults to connected, so a removed account is stored in two steps.
	_, err = db.NewUpdate().Model((*models.SocialAccount)(nil)).Set("is_active = ?", false).
		Where("id IN (?)", bun.List([]string{"account-gone", "account-channel"})).Exec(ctx)
	require.NoError(t, err)
	seedFetchedAccountData(t, db, "workspace-1", "account-gone")
	seedFetchedAccountData(t, db, "workspace-1", "account-back")
	_, err = db.NewInsert().Model(&models.AccountDataRemoval{SocialAccountID: "account-back", WorkspaceID: "workspace-1", RequestedAt: removedAt}).Exec(ctx)
	require.NoError(t, err)

	require.NoError(t, dataretention.PurgeRemovedAccounts(ctx, db, removedAt, ""))
	require.Equal(t, purgedAccountData, fetchedRowCounts(t, db, "account-gone"))
	require.Equal(t, untouchedAccountData, fetchedRowCounts(t, db, "account-back"), "a connected account keeps what it reads")
	var removals []models.AccountDataRemoval
	require.NoError(t, db.NewSelect().Model(&removals).Scan(ctx))
	require.Len(t, removals, 1, "the reconnected account owes nothing, and YouTube is not this sweep's")
	require.Equal(t, "account-gone", removals[0].SocialAccountID)

	// A read that began before the removal writes its page afterwards.
	late := &models.ImportedPost{ID: "late", WorkspaceID: "workspace-1", SocialAccountID: "account-gone", Platform: "linkedin", ProviderPostID: "late-1", PublishedAt: removedAt, FirstSeenAt: removedAt, LastSeenAt: removedAt}
	_, err = db.NewInsert().Model(late).Exec(ctx)
	require.NoError(t, err)
	require.NoError(t, dataretention.PurgeRemovedAccounts(ctx, db, removedAt.Add(30*time.Minute), ""))
	require.Zero(t, fetchedRowCounts(t, db, "account-gone")["imported_posts"], "the next sweep removes it")

	// The sweep stops returning to an account once it purged it an hour after the removal.
	require.NoError(t, dataretention.PurgeRemovedAccounts(ctx, db, removedAt.Add(90*time.Minute), ""))
	require.NoError(t, dataretention.PurgeRemovedAccounts(ctx, db, removedAt.Add(150*time.Minute), ""))
	var finished models.AccountDataRemoval
	require.NoError(t, db.NewSelect().Model(&finished).Where("social_account_id = ?", "account-gone").Scan(ctx))
	require.WithinDuration(t, removedAt.Add(90*time.Minute), finished.PurgedAt, time.Second)
}

func TestRemovingAnAccountLeavesTheProviderAuthorizationAnotherWorkspaceStillUses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := testdb.New(t)
	seedAccountRemovalWorkspace(t, db)
	_, err := db.NewInsert().Model(&models.WorkspaceMember{WorkspaceID: "workspace-2", UserID: "user-1", Role: models.WorkspaceRoleAdmin}).Exec(ctx)
	require.NoError(t, err)
	encryptor := crypto.NewTokenEncryptor("test-key")
	now := time.Now().UTC()
	// One person connected the same Pinterest account in two Workspaces, and
	// a different person connected another account in the first.
	for _, connection := range []struct{ id, workspaceID, subject string }{
		{"seaside", "workspace-1", "person-1"},
		{"harbour", "workspace-2", "person-1"},
		{"other", "workspace-1", "person-2"},
	} {
		token, err := encryptor.Encrypt("token-" + connection.id)
		require.NoError(t, err)
		_, err = db.NewInsert().Model(&models.OAuthGrant{
			ID: "grant-" + connection.id, WorkspaceID: connection.workspaceID, Provider: "pinterest", ProviderProjectID: "pin-app",
			ProviderSubject: connection.subject, AccessTokenEnc: token, TokenVersion: 1, ExecutionMode: "oauth2",
			AuthorizationEvidence: `{"source":"test"}`, ValidationStatus: "valid", ValidatedAt: now, CreatedAt: now, UpdatedAt: now,
		}).Exec(ctx)
		require.NoError(t, err)
		_, err = db.NewInsert().Model(&models.SocialAccount{
			ID: "account-" + connection.id, WorkspaceID: connection.workspaceID, Slug: "account-" + connection.id, Platform: "pinterest",
			AccountID: connection.subject, OAuthGrantID: "grant-" + connection.id, AccessTokenEnc: []byte{}, RefreshTokenEnc: []byte{}, IsActive: true,
		}).Exec(ctx)
		require.NoError(t, err)
	}
	adapter := &authorizationRevokingAdapter{}
	handler := NewOAuthHandler(db, encryptor, map[string]platform.Adapter{"pinterest": adapter}, testAuthenticator{}, false, "https://app.openpost.test")
	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	handler.RevokeAccountGrant(api)
	storedToken := func(grantID string) []byte {
		t.Helper()
		var grant models.OAuthGrant
		require.NoError(t, db.NewSelect().Model(&grant).Where("id = ?", grantID).Scan(ctx))
		return grant.AccessTokenEnc
	}

	// The first Workspace removes it: its own copy goes, Pinterest is not asked.
	response := oauthSelectionRequest(t, e, http.MethodDelete, "/api/v1/accounts/account-seaside/grant", nil, true)
	require.Equal(t, http.StatusNoContent, response.Code, response.Body.String())
	require.Empty(t, adapter.token, "Pinterest would have disconnected the other Workspace too")
	require.Empty(t, storedToken("grant-seaside"))
	require.NotEmpty(t, storedToken("grant-harbour"))

	// Another person's account is theirs alone, so its authorization is withdrawn.
	response = oauthSelectionRequest(t, e, http.MethodDelete, "/api/v1/accounts/account-other/grant", nil, true)
	require.Equal(t, http.StatusNoContent, response.Code, response.Body.String())
	require.Equal(t, "token-other", adapter.token)

	// The last Workspace that used the first person's authorization withdraws it.
	response = oauthSelectionRequest(t, e, http.MethodDelete, "/api/v1/accounts/account-harbour/grant", nil, true)
	require.Equal(t, http.StatusNoContent, response.Code, response.Body.String())
	require.Equal(t, "token-harbour", adapter.token)
}

// Meta withdraws everything a person granted one app, and Facebook Pages and
// the Instagram accounts linked to them are connected through the same app.
func TestRemovingAMetaAccountLeavesTheSamePersonsOtherMetaAccountsConnected(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := testdb.New(t)
	seedAccountRemovalWorkspace(t, db)
	encryptor := crypto.NewTokenEncryptor("test-key")
	now := time.Now().UTC()
	for _, connection := range []struct{ id, platform, app, subject string }{
		{"page", "facebook", "meta-app", "person-1"},
		{"profile", "instagram", "meta-app", "person-1"},
		{"stranger", "facebook", "meta-app", "person-2"},
		{"threads", "threads", "meta-app", "person-1"},
		{"elsewhere", "instagram", "another-app", "person-1"},
	} {
		token, err := encryptor.Encrypt("token-" + connection.id)
		require.NoError(t, err)
		_, err = db.NewInsert().Model(&models.OAuthGrant{
			ID: "grant-" + connection.id, WorkspaceID: "workspace-1", Provider: connection.platform, ProviderProjectID: connection.app,
			ProviderSubject: connection.subject, AccessTokenEnc: token, TokenVersion: 1, ExecutionMode: "oauth2",
			AuthorizationEvidence: `{"source":"test"}`, ValidationStatus: "valid", ValidatedAt: now, CreatedAt: now, UpdatedAt: now,
		}).Exec(ctx)
		require.NoError(t, err)
		_, err = db.NewInsert().Model(&models.SocialAccount{
			ID: "account-" + connection.id, WorkspaceID: "workspace-1", Slug: "account-" + connection.id, Platform: connection.platform,
			AccountID: "id-" + connection.id, OAuthGrantID: "grant-" + connection.id, AccessTokenEnc: []byte{}, RefreshTokenEnc: []byte{}, IsActive: true,
		}).Exec(ctx)
		require.NoError(t, err)
	}
	// Connected before the person was recorded with an authorization.
	legacy, err := encryptor.Encrypt("token-legacy")
	require.NoError(t, err)
	_, err = db.NewInsert().Model(&models.SocialAccount{
		ID: "account-legacy", WorkspaceID: "workspace-1", Slug: "account-legacy", Platform: "facebook",
		AccountID: "id-legacy", AccessTokenEnc: legacy, RefreshTokenEnc: []byte{}, IsActive: true,
	}).Exec(ctx)
	require.NoError(t, err)

	adapter := &authorizationRevokingAdapter{}
	handler := NewOAuthHandler(db, encryptor, map[string]platform.Adapter{"facebook": adapter, "instagram": adapter}, testAuthenticator{}, false, "https://app.openpost.test")
	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	handler.RevokeAccountGrant(api)
	for _, step := range []struct{ remove, wantAsked, why string }{
		{"legacy", "", "nothing says whose login it is"},
		{"page", "", "the same person's Instagram account would be disconnected too"},
		{"profile", "token-profile", "it is the person's last account of this app"},
		{"stranger", "token-stranger", "nobody else's account depends on it"},
	} {
		adapter.token = ""
		response := oauthSelectionRequest(t, e, http.MethodDelete, "/api/v1/accounts/account-"+step.remove+"/grant", nil, true)
		require.Equal(t, http.StatusNoContent, response.Code, response.Body.String())
		require.Equal(t, step.wantAsked, adapter.token, step.why)
		var account models.SocialAccount
		require.NoError(t, db.NewSelect().Model(&account).Where("id = ?", "account-"+step.remove).Scan(ctx))
		require.False(t, account.IsActive)
	}
}
