package handlers

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/auth"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/startertasks"
	"github.com/openpost/backend/internal/services/usage"
	"github.com/stretchr/testify/require"
)

// A person on the free plan has one organization. Deleting it and creating
// another must not pay the starter rewards again or empty the month.
func TestDeletingAnOrganizationDoesNotStartTheFreePlanOver(t *testing.T) {
	t.Parallel()
	srv := newWorkspaceTestServerWithAuthenticator(t, nil, workspaceTestAuthenticator{
		"web-token": {UserID: "user-1", Email: "user@example.com"},
	})
	ctx := t.Context()
	now := time.Now().UTC()
	passwords := auth.NewService("allowance-carry-test")
	hash, err := passwords.HashPassword("current-password-123")
	require.NoError(t, err)
	seedWorkspaceUserAndMember(t, srv.db, "user-1", "user@example.com", models.WorkspaceRoleAdmin)
	_, err = srv.db.NewUpdate().Model((*models.User)(nil)).Set("password_hash = ?", hash).Where("id = ?", "user-1").Exec(ctx)
	require.NoError(t, err)

	// The hosted free plan as production wires it: one organization a person,
	// with the plan's own limits inside it.
	srv.handler.entitlement = entitlements.NewSubscriptionService(srv.db, entitlements.NewCloudBootstrapService()).
		WithFreePlan(entitlements.PlanSnapshot{PlanID: "free", Limits: map[entitlements.LimitKey]int64{
			entitlements.LimitWorkspaces: 1, entitlements.LimitPublicationsMonthly: 10,
			entitlements.LimitSocialAccounts: 1, entitlements.LimitTeamMembers: 1,
		}})
	srv.handler.SetSensitiveActionServices(passwords, nil, organizationDeletionTestEncryptor())
	srv.handler.DeleteOrganization(srv.api)

	// What the first organization earned and used: a permanent reward, a trial
	// that has run out, an administrator's adjustment, and 12 posts this month.
	grants := []models.AllowanceGrant{
		{ID: "reward-draft", LimitKey: string(entitlements.LimitPublicationsMonthly), Amount: 5, Source: models.AllowanceGrantSourceTask, SourceKey: startertasks.FirstDraft},
		{ID: "reward-trial", LimitKey: string(entitlements.LimitSocialAccounts), Amount: 14, Source: models.AllowanceGrantSourceTask, SourceKey: startertasks.ThreeInWeek, ExpiresAt: now.Add(-24 * time.Hour)},
		{ID: "adjustment", LimitKey: string(entitlements.LimitSocialAccounts), Amount: 2, Source: models.AllowanceGrantSourceAdmin, SourceKey: adminAllowanceSourceKey, Note: "early tester"},
	}
	for i := range grants {
		grants[i].OrganizationID, grants[i].CreatedAt = "org-1", now.Add(-48*time.Hour)
	}
	_, err = srv.db.NewInsert().Model(&grants).Exec(ctx)
	require.NoError(t, err)
	_, err = srv.db.NewInsert().Model(&models.UsageCounter{
		WorkspaceID: "ws-1", Metric: string(entitlements.LimitPublicationsMonthly), PeriodStart: usage.MonthStart(now), Value: 12,
	}).Exec(ctx)
	require.NoError(t, err)

	// A second organization beside the first is refused.
	second := srv.createWorkspace(t, "Second")
	require.Equal(t, http.StatusPaymentRequired, second.Code, second.Body.String())

	deleted := jsonRequest(t, srv.echo, http.MethodDelete, "/api/v1/organizations/org-1", map[string]any{"confirm_name": "Launch", "current_password": "current-password-123"}, "web-token")
	require.Equal(t, http.StatusOK, deleted.Code, deleted.Body.String())
	require.Zero(t, countRows[models.AllowanceGrant](t, srv.db, "organization_id = ?", "org-1"))

	again := srv.createWorkspace(t, "Again")
	require.Equal(t, http.StatusOK, again.Code, again.Body.String())
	var created struct {
		WorkspaceID    string `json:"id"`
		OrganizationID string `json:"organization_id"`
	}
	require.NoError(t, json.Unmarshal(again.Body.Bytes(), &created))
	require.NotEqual(t, "org-1", created.OrganizationID)

	response := srv.getJSON(t, "/api/v1/workspaces/"+created.WorkspaceID+"/allowance", "web-token")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var allowance WorkspaceAllowanceResponse
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &allowance))
	items := make(map[string]WorkspaceAllowanceItem, len(allowance.Items))
	for _, item := range allowance.Items {
		items[item.Key] = item
	}
	posts := items[string(entitlements.LimitPublicationsMonthly)]
	require.EqualValues(t, 15, posts.Limit, "the reward for the first draft is kept")
	require.EqualValues(t, 12, posts.Used, "the month does not start over")
	require.EqualValues(t, 3, items[string(entitlements.LimitSocialAccounts)].Limit, "the adjustment is kept and the finished trial stays finished")

	tasks := srv.getJSON(t, "/api/v1/workspaces/"+created.WorkspaceID+"/starter-tasks", "web-token")
	require.Equal(t, http.StatusOK, tasks.Code, tasks.Body.String())
	var progress StarterTasksResponse
	require.NoError(t, json.Unmarshal(tasks.Body.Bytes(), &progress))
	rewarded := map[string]bool{}
	for _, task := range progress.Tasks {
		rewarded[task.Key] = task.Rewarded
	}
	require.True(t, rewarded[startertasks.FirstDraft])
	require.True(t, rewarded[startertasks.ThreeInWeek], "a trial that was used cannot be earned again")
	require.False(t, rewarded[startertasks.FirstAccount])

	// What was carried is used up: a third organization would not get it twice.
	for _, table := range []string{"carried_allowance_grants", "carried_usage"} {
		var rows int
		require.NoError(t, srv.db.NewSelect().TableExpr(table).ColumnExpr("count(*)").Scan(ctx, &rows))
		require.Zero(t, rows, table)
	}
}
