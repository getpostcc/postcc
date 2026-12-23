package handlers

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/billing"
	"github.com/openpost/backend/internal/services/entitlements"
)

// Clients leave out the entries of what a deployment is not set up for, so the
// workspace list says it before anything is opened.
func TestWorkspaceListReportsDeploymentFeatures(t *testing.T) {
	t.Parallel()
	srv := newWorkspaceTestServer(t, entitlements.NewSelfHostedService())
	seedWorkspaceUserAndMember(t, srv.db, "user-1", "user@example.com", models.WorkspaceRoleAdmin)
	read := func(features DeploymentFeatures) WorkspaceResponse {
		workspaces, err := (appReadModel{db: srv.db, features: features}).workspaces(t.Context(), "user-1")
		require.NoError(t, err)
		require.Len(t, workspaces, 1)
		return workspaces[0]
	}

	closed := read(DeploymentFeatures{})
	require.False(t, closed.ShortLinksEnabled)
	require.False(t, closed.PaidPlansEnabled)
	open := read(DeploymentFeatures{ShortLinks: true, PaidPlans: true})
	require.True(t, open.ShortLinksEnabled)
	require.True(t, open.PaidPlansEnabled)

	// A domain that was connected keeps its links reachable, a pending one does not.
	domain := &models.TrackedLinkDomain{
		ID: "domain-1", WorkspaceID: "ws-1", Hostname: "go.example.com",
		Status: models.LinkDomainPending, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	_, err := srv.db.NewInsert().Model(domain).Exec(t.Context())
	require.NoError(t, err)
	require.False(t, read(DeploymentFeatures{}).ShortLinksEnabled)
	_, err = srv.db.NewUpdate().Model(domain).Set("status = ?", models.LinkDomainActive).WherePK().Exec(t.Context())
	require.NoError(t, err)
	require.True(t, read(DeploymentFeatures{}).ShortLinksEnabled)
}

//nolint:paralleltest // Setenv decides whether client reviews are on.
func TestApproverRoleIsOfferedOnlyWithClientReviews(t *testing.T) {
	authenticator := workspaceTestAuthenticator{"admin-token": {UserID: "admin-1", Email: "admin@example.com"}}
	srv := newWorkspaceTestServerWithAuthenticator(t, entitlements.NewSelfHostedService(), authenticator)
	seedWorkspaceUserAndMember(t, srv.db, "admin-1", "admin@example.com", models.WorkspaceRoleAdmin)
	for id, role := range map[string]string{"editor-1": models.WorkspaceRoleEditor, "approver-1": models.WorkspaceRoleApprover} {
		_, err := srv.db.NewInsert().Model(&models.User{ID: id, Email: id + "@example.com"}).Exec(t.Context())
		require.NoError(t, err)
		_, err = srv.db.NewInsert().Model(&models.WorkspaceMember{
			WorkspaceID: "ws-1", UserID: id, Role: role, Status: models.WorkspaceMemberStatusActive,
		}).Exec(t.Context())
		require.NoError(t, err)
	}
	invite := func(email string) int {
		return srv.postJSON(t, "/api/v1/workspaces/ws-1/invitations",
			map[string]string{"email": email, "role": models.WorkspaceRoleApprover}, "admin-token").Code
	}
	change := func(member string) int {
		return srv.patchJSON(t, "/api/v1/workspaces/ws-1/members/"+member,
			map[string]string{"role": models.WorkspaceRoleApprover}, "admin-token").Code
	}

	t.Setenv("OPENPOST_CLIENT_REVIEWS_ENABLED", "false")
	require.Equal(t, http.StatusConflict, invite("one@example.com"))
	require.Equal(t, http.StatusConflict, change("editor-1"))
	require.Equal(t, http.StatusOK, change("approver-1"), "who already is an approver keeps the role")

	t.Setenv("OPENPOST_CLIENT_REVIEWS_ENABLED", "true")
	require.Equal(t, http.StatusOK, invite("one@example.com"))
	require.Equal(t, http.StatusOK, change("editor-1"))
}

func TestCheckoutIsAvailableOnlyWhenThePaymentProviderIsSetUp(t *testing.T) {
	t.Parallel()
	complete := billing.PaddleConfig{
		APIKey: "key", ClientToken: "token", Environment: "sandbox",
		Plans: billing.DefaultPlanCatalog(billing.PaddlePriceIDs{Monthly: "pri_1"}, billing.PaddlePriceIDs{}, billing.PaddlePriceIDs{}),
	}
	available := func(change func(*billing.PaddleConfig)) bool {
		config := complete
		change(&config)
		return billing.NewService(nil, "", config).CheckoutAvailable()
	}
	require.True(t, available(func(*billing.PaddleConfig) {}))
	require.False(t, available(func(c *billing.PaddleConfig) { c.APIKey = "" }))
	require.False(t, available(func(c *billing.PaddleConfig) { c.ClientToken = "" }))
	require.False(t, available(func(c *billing.PaddleConfig) { c.Environment = "" }))
	require.False(t, available(func(c *billing.PaddleConfig) {
		c.Plans = billing.DefaultPlanCatalog(billing.PaddlePriceIDs{}, billing.PaddlePriceIDs{}, billing.PaddlePriceIDs{})
	}))
	require.False(t, (*billing.Service)(nil).CheckoutAvailable())
}
