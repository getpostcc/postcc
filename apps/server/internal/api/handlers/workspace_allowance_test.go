package handlers

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/usage"
	"github.com/openpost/backend/internal/services/workspaceteam"
	"github.com/stretchr/testify/require"
)

func readWorkspaceAllowance(t *testing.T, srv *workspaceTestServer) (WorkspaceAllowanceResponse, map[string]WorkspaceAllowanceItem) {
	t.Helper()
	response := srv.getJSON(t, "/api/v1/workspaces/ws-1/allowance", "web-token")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var body WorkspaceAllowanceResponse
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	items := make(map[string]WorkspaceAllowanceItem, len(body.Items))
	for _, item := range body.Items {
		items[item.Key] = item
	}
	require.Len(t, items, 5)
	return body, items
}

func TestWorkspaceAllowanceReportsTheFreePlanWithGrantsAndUsage(t *testing.T) {
	t.Parallel()
	srv := newWorkspaceTestServer(t, nil)
	seedWorkspaceUserAndMember(t, srv.db, "user-1", "user@example.com", models.WorkspaceRoleEditor)
	srv.handler.entitlement = entitlements.NewSubscriptionService(srv.db, entitlements.NewCloudBootstrapService()).
		WithFreePlan(entitlements.PlanSnapshot{PlanID: "free", Limits: map[entitlements.LimitKey]int64{
			entitlements.LimitPublicationsMonthly: 10, entitlements.LimitSocialAccounts: 1, entitlements.LimitTeamMembers: 1,
			entitlements.LimitWorkspaces: 1, entitlements.LimitAIActionsMonthly: 20, entitlements.LimitPublishedVideoDays: 30,
		}})
	ctx := t.Context()
	now := time.Now().UTC()
	_, err := srv.db.NewInsert().Model(&models.AllowanceGrant{
		ID: uuid.NewString(), OrganizationID: "org-1", LimitKey: string(entitlements.LimitPublicationsMonthly), Amount: 5,
		Source: models.AllowanceGrantSourceTask, SourceKey: "first_draft", CreatedAt: now,
	}).Exec(ctx)
	require.NoError(t, err)
	_, err = usage.NewService(srv.db).IncrementMonthly(ctx, "ws-1", entitlements.LimitPublicationsMonthly, 3, now)
	require.NoError(t, err)
	_, err = usage.NewService(srv.db).IncrementMonthly(ctx, "ws-1", entitlements.LimitAIActionsMonthly, 4, now)
	require.NoError(t, err)
	for _, publication := range []models.Publication{
		{ID: "waiting", Status: models.PublicationStatusScheduled, ActualRunAt: now},
		{ID: "draft", Status: models.PublicationStatusDraft},
	} {
		publication.WorkspaceID, publication.CreatedByID = "ws-1", "user-1"
		publication.ContentProfile = models.ContentProfileShortText
		_, err = srv.db.NewInsert().Model(&publication).Exec(ctx)
		require.NoError(t, err)
	}
	_, err = srv.db.NewInsert().Model(&models.SocialAccount{
		ID: "account-1", WorkspaceID: "ws-1", Platform: "bluesky", AccountID: "did:plc:one", Slug: "one",
		AccessTokenEnc: []byte("sealed"), IsActive: true, CreatedAt: now,
	}).Exec(ctx)
	require.NoError(t, err)

	body, items := readWorkspaceAllowance(t, srv)

	require.Equal(t, "free", body.PlanID)
	require.Equal(t, WorkspaceAllowanceCount{Limit: 1, Used: 1}, body.Workspaces)
	require.False(t, body.SubscriptionRequired)
	require.Equal(t, usage.MonthStart(now), body.PeriodStart.UTC())
	require.Equal(t, usage.MonthStart(now).AddDate(0, 1, 0), body.RenewsAt.UTC())
	require.Equal(t, WorkspaceAllowanceItem{Key: "publications_monthly", Limit: 15, Granted: 5, Used: 3, Queued: 1}, items["publications_monthly"])
	require.Equal(t, WorkspaceAllowanceItem{Key: "social_accounts", Limit: 1, Used: 1}, items["social_accounts"])
	require.Equal(t, WorkspaceAllowanceItem{Key: "team_members", Limit: 1, Used: 1}, items["team_members"])
	require.Equal(t, WorkspaceAllowanceItem{Key: "ai_actions_monthly", Limit: 20, Used: 4}, items["ai_actions_monthly"])
	// The free plan of this test sets no storage limit.
	require.True(t, items["media_bytes_stored"].Unlimited)
	// How long a published video's file is kept is a period, not an item with usage.
	require.EqualValues(t, 30, body.PublishedVideoDays)
	require.Nil(t, body.Trial)

	// A running sign-up trial is reported with its plan and end; an ended one is not.
	ends := now.AddDate(0, 0, 9).Truncate(time.Second)
	_, err = srv.db.NewInsert().Model(&models.AllowanceGrant{
		ID: uuid.NewString(), OrganizationID: "org-1", LimitKey: string(entitlements.LimitSocialAccounts), Amount: 39,
		Source: models.AllowanceGrantSourceTrial, SourceKey: "agency", ExpiresAt: ends, CreatedAt: now,
	}).Exec(ctx)
	require.NoError(t, err)
	body, items = readWorkspaceAllowance(t, srv)
	require.NotNil(t, body.Trial)
	require.Equal(t, "agency", body.Trial.PlanID)
	require.True(t, body.Trial.EndsAt.Equal(ends), body.Trial.EndsAt)
	require.EqualValues(t, 40, items["social_accounts"].Limit)

	_, err = srv.db.NewUpdate().Model((*models.AllowanceGrant)(nil)).
		Set("expires_at = ?", now.Add(-time.Minute)).
		Where("source = ?", models.AllowanceGrantSourceTrial).Exec(ctx)
	require.NoError(t, err)
	body, items = readWorkspaceAllowance(t, srv)
	require.Nil(t, body.Trial)
	require.EqualValues(t, 1, items["social_accounts"].Limit)
}

func TestWorkspaceAllowanceIsUnlimitedWhenSelfHostedAndClosedToOutsiders(t *testing.T) {
	t.Parallel()
	srv := newWorkspaceTestServer(t, entitlements.NewSelfHostedService())
	seedWorkspaceUserAndMember(t, srv.db, "user-1", "user@example.com", models.WorkspaceRoleAdmin)

	body, items := readWorkspaceAllowance(t, srv)

	require.Equal(t, "selfhost", body.PlanID)
	require.Zero(t, body.PublishedVideoDays, "a self-hosted instance keeps every file")
	for key, item := range items {
		require.True(t, item.Unlimited, key)
	}

	_, err := srv.db.NewDelete().Model((*models.WorkspaceMember)(nil)).Where("workspace_id = ?", "ws-1").Exec(t.Context())
	require.NoError(t, err)
	_, err = srv.db.NewDelete().Model((*models.OrganizationMember)(nil)).Where("organization_id = ?", "org-1").Exec(t.Context())
	require.NoError(t, err)
	refused := srv.getJSON(t, "/api/v1/workspaces/ws-1/allowance", "web-token")
	require.Contains(t, []int{http.StatusForbidden, http.StatusNotFound}, refused.Code, refused.Body.String())
}

func TestChoosingAPlanIsASetupStepOnlyWhereASubscriptionIsRequired(t *testing.T) {
	t.Parallel()
	hosted := entitlements.NewSubscriptionService(nil, entitlements.NewCloudBootstrapService())

	require.False(t, subscriptionStepApplies(entitlements.NewSelfHostedService()))
	require.True(t, subscriptionStepApplies(hosted))
	require.False(t, subscriptionStepApplies(hosted.WithFreePlan(entitlements.PlanSnapshot{PlanID: "free"})))
}

// A plan is the organization's: its accounts, its people and its stored media
// are counted across every Workspace, and someone in two of them takes one place.
func TestAPlansAccountsAndPlacesAreCountedAcrossTheOrganization(t *testing.T) {
	t.Parallel()
	srv := newWorkspaceTestServer(t, nil)
	seedWorkspaceUserAndMember(t, srv.db, "user-1", "user@example.com", models.WorkspaceRoleAdmin)
	srv.handler.entitlement = entitlements.NewSubscriptionService(srv.db, entitlements.NewCloudBootstrapService()).
		WithFreePlan(entitlements.PlanSnapshot{PlanID: "free", Limits: map[entitlements.LimitKey]int64{
			entitlements.LimitSocialAccounts: 5, entitlements.LimitTeamMembers: 2, entitlements.LimitMediaBytesStored: 1000,
		}})
	srv.handler.team = workspaceteam.NewService(srv.db, srv.handler.entitlement, nil)
	ctx := t.Context()
	now := time.Now().UTC()
	seedHandlerUsers(t, srv.db, "user-2", "outsider")
	_, err := srv.db.NewInsert().Model(&models.Organization{ID: "org-other", Name: "Elsewhere", CreatedByID: "outsider"}).Exec(ctx)
	require.NoError(t, err)
	workspaces := []models.Workspace{
		{ID: "ws-2", OrganizationID: "org-1", Name: "Second"},
		{ID: "ws-other", OrganizationID: "org-other", Name: "Elsewhere"},
	}
	_, err = srv.db.NewInsert().Model(&workspaces).Exec(ctx)
	require.NoError(t, err)
	members := []models.WorkspaceMember{
		{WorkspaceID: "ws-2", UserID: "user-1", Role: models.WorkspaceRoleAdmin},
		{WorkspaceID: "ws-2", UserID: "user-2", Role: models.WorkspaceRoleEditor},
		{WorkspaceID: "ws-other", UserID: "outsider", Role: models.WorkspaceRoleAdmin},
	}
	_, err = srv.db.NewInsert().Model(&members).Exec(ctx)
	require.NoError(t, err)
	accounts := []models.SocialAccount{
		{ID: "here", WorkspaceID: "ws-1", Platform: "bluesky"},
		{ID: "second-a", WorkspaceID: "ws-2", Platform: "mastodon"},
		{ID: "second-b", WorkspaceID: "ws-2", Platform: "discord"},
		{ID: "elsewhere", WorkspaceID: "ws-other", Platform: "bluesky"},
	}
	for index := range accounts {
		accounts[index].AccountID, accounts[index].Slug = accounts[index].ID, accounts[index].ID
		accounts[index].AccessTokenEnc, accounts[index].IsActive, accounts[index].CreatedAt = []byte("sealed"), true, now
	}
	_, err = srv.db.NewInsert().Model(&accounts).Exec(ctx)
	require.NoError(t, err)
	media := []models.MediaAttachment{
		{ID: "media-here", WorkspaceID: "ws-1", Size: 100},
		{ID: "media-second", WorkspaceID: "ws-2", Size: 250},
		{ID: "media-elsewhere", WorkspaceID: "ws-other", Size: 999},
	}
	for index := range media {
		media[index].FilePath, media[index].MimeType, media[index].ProcessingStatus = media[index].ID+".jpg", "image/jpeg", "ready"
	}
	_, err = srv.db.NewInsert().Model(&media).Exec(ctx)
	require.NoError(t, err)
	var secondEmail string
	require.NoError(t, srv.db.NewSelect().Model((*models.User)(nil)).Column("email").Where("id = ?", "user-2").Scan(ctx, &secondEmail))
	invite := func(email string) int {
		t.Helper()
		return srv.postJSON(t, "/api/v1/workspaces/ws-1/invitations", map[string]string{
			"email": email, "role": models.WorkspaceRoleEditor,
		}, "web-token").Code
	}

	_, items := readWorkspaceAllowance(t, srv)
	require.Equal(t, int64(3), items["social_accounts"].Used, "one here and two in the organization's other workspace")
	require.Equal(t, int64(2), items["team_members"].Used, "two people, one of them in both workspaces")
	require.Equal(t, int64(350), items["media_bytes_stored"].Used, "the files of both of the organization's workspaces")

	require.Equal(t, http.StatusPaymentRequired, invite("new@example.com"), "both places are taken, one of them in the other workspace")
	require.Equal(t, http.StatusOK, invite(secondEmail), "someone who already has a place joins another workspace without a new one")
	_, items = readWorkspaceAllowance(t, srv)
	require.Equal(t, int64(2), items["team_members"].Used)
}
