package handlers

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/billing"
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
	require.Len(t, items, 4)
	return body, items
}

// hostedWithoutPlan runs the Workspace's organization on the hosted service
// before it has a plan.
func hostedWithoutPlan(srv *workspaceTestServer, limits map[entitlements.LimitKey]int64) {
	srv.handler.entitlement = entitlements.NewSubscriptionService(srv.db, entitlements.NewCloudBootstrapService()).WithoutPlan(limits)
	// Seats are checked by the team service, which has to see the same plan.
	srv.handler.team = workspaceteam.NewService(srv.db, srv.handler.entitlement, nil)
}

func TestWorkspaceAllowanceTellsWhereThePlanStands(t *testing.T) {
	t.Parallel()
	srv := newWorkspaceTestServer(t, nil)
	seedWorkspaceUserAndMember(t, srv.db, "user-1", "user@example.com", models.WorkspaceRoleEditor)
	hostedWithoutPlan(srv, billing.NoPlanLimits())
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	_, err := usage.NewService(srv.db).IncrementMonthly(ctx, "ws-1", entitlements.LimitAIActionsMonthly, 4, now)
	require.NoError(t, err)
	for _, publication := range []models.Publication{
		{ID: "ahead", Status: models.PublicationStatusScheduled, ActualRunAt: now.Add(time.Hour)},
		{ID: "held", Status: models.PublicationStatusScheduled, ActualRunAt: now.Add(-time.Hour), HeldAt: now},
		{ID: "draft", Status: models.PublicationStatusDraft},
	} {
		publication.WorkspaceID, publication.CreatedByID = "ws-1", "user-1"
		publication.ContentProfile = models.ContentProfileShortText
		_, err = srv.db.NewInsert().Model(&publication).Exec(ctx)
		require.NoError(t, err)
	}
	seedActiveAccount(t, srv, "account-1", "bluesky")

	body, items := readWorkspaceAllowance(t, srv)
	require.Equal(t, "none", body.PlanID)
	require.False(t, body.SubscriptionRequired)
	require.Equal(t, WorkspacePlanStanding{State: "none", WaitingPosts: 2, MissedPosts: 1}, body.Standing)
	require.Equal(t, WorkspaceAllowanceCount{Limit: 1, Used: 1}, body.Workspaces)
	require.Equal(t, usage.MonthStart(now), body.PeriodStart.UTC())
	require.Equal(t, usage.MonthStart(now).AddDate(0, 1, 0), body.RenewsAt.UTC())
	require.Equal(t, WorkspaceAllowanceItem{Key: "social_accounts", Limit: 5, Used: 1}, items["social_accounts"])
	require.Equal(t, WorkspaceAllowanceItem{Key: "team_members", Limit: 1, Used: 1}, items["team_members"])
	require.Equal(t, WorkspaceAllowanceItem{Key: "ai_actions_monthly", Limit: 20, Used: 4}, items["ai_actions_monthly"])
	require.EqualValues(t, 5_000_000_000, items["media_bytes_stored"].Limit)

	// The same organization through the life of a plan.
	plan, _ := billing.GetPlanConfig("team")
	limits, err := json.Marshal(map[string]any{"limits": plan.Limits})
	require.NoError(t, err)
	ends := now.AddDate(0, 0, 9)
	_, err = srv.db.NewInsert().Model(&models.BillingSubscription{
		OrganizationID: "org-1", Provider: "paddle", ProviderCustomerID: "ctm_1", ProviderSubscriptionID: "sub_1",
		Status: "trialing", PlanID: "team", BillingPeriod: "annual", EntitlementSnapshot: string(limits), CurrentPeriodEnd: ends,
	}).Exec(ctx)
	require.NoError(t, err)
	set := func(assignment string, value any) {
		t.Helper()
		_, err := srv.db.NewUpdate().Model((*models.BillingSubscription)(nil)).Set(assignment, value).Where("TRUE").Exec(ctx)
		require.NoError(t, err)
	}
	standing := func() WorkspacePlanStanding {
		t.Helper()
		body, items = readWorkspaceAllowance(t, srv)
		return body.Standing
	}
	require.Equal(t, WorkspacePlanStanding{State: "trialing", PlanID: "team", CanPublish: true, Provider: "paddle", BillingPeriod: "annual", EndsAt: &ends, MissedPosts: 1}, standing())
	require.Equal(t, "team", body.PlanID)
	require.Equal(t, WorkspaceAllowanceItem{Key: "social_accounts", Limit: 20, Used: 1}, items["social_accounts"])
	require.True(t, items["team_members"].Unlimited)
	set("status = ?", "active")
	set("cancel_at_period_end = ?", true)
	require.Equal(t, WorkspacePlanStanding{State: "active", PlanID: "team", CanPublish: true, Provider: "paddle", BillingPeriod: "annual", EndsAt: &ends, CancelAtPeriodEnd: true, MissedPosts: 1}, standing())
	set("cancel_at_period_end = ?", false)

	set("status = ?", "past_due")
	set("past_due_since = ?", now)
	require.Equal(t, WorkspacePlanStanding{
		State: "past_due", PlanID: "team", Provider: "paddle", BillingPeriod: "annual", EndsAt: &ends, PastDueSince: &now, WaitingPosts: 2, MissedPosts: 1,
	}, standing())
	set("past_due_since = ?", nil)
	set("status = ?", "canceled")
	set("ended_at = ?", now)
	require.Equal(t, WorkspacePlanStanding{
		State: "ended", PlanID: "team", Provider: "paddle", BillingPeriod: "annual", EndsAt: &ends, EndedAt: &now, WaitingPosts: 2, MissedPosts: 1,
	}, standing())
	require.EqualValues(t, 5, items["social_accounts"].Limit, "after a plan the limits are those from before one")

	// A gifted plan has no day on which anything would be charged.
	require.NoError(t, billing.UpsertAdminSubscription(ctx, srv.db, "org-1", "agency", now))
	require.Equal(t, WorkspacePlanStanding{State: "gift", PlanID: "agency", CanPublish: true, MissedPosts: 1}, standing())
}

func TestWorkspaceAllowanceIsUnlimitedWhenSelfHostedAndClosedToOutsiders(t *testing.T) {
	t.Parallel()
	srv := newWorkspaceTestServer(t, entitlements.NewSelfHostedService())
	seedWorkspaceUserAndMember(t, srv.db, "user-1", "user@example.com", models.WorkspaceRoleAdmin)

	body, items := readWorkspaceAllowance(t, srv)

	require.Equal(t, "selfhost", body.PlanID)
	require.Equal(t, WorkspacePlanStanding{State: "self_hosted", CanPublish: true}, body.Standing)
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
	require.False(t, subscriptionStepApplies(hosted.WithoutPlan(billing.NoPlanLimits())))
}

// A plan is the organization's: its accounts, its people and its stored media
// are counted across every Workspace, and someone in two of them takes one place.
func TestAPlansAccountsAndPlacesAreCountedAcrossTheOrganization(t *testing.T) {
	t.Parallel()
	srv := newWorkspaceTestServer(t, nil)
	seedWorkspaceUserAndMember(t, srv.db, "user-1", "user@example.com", models.WorkspaceRoleAdmin)
	hostedWithoutPlan(srv, map[entitlements.LimitKey]int64{
		entitlements.LimitSocialAccounts: 5, entitlements.LimitTeamMembers: 2, entitlements.LimitMediaBytesStored: 1000,
	})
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
