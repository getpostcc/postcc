package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/stretchr/testify/require"
)

// The dialog opens on the smallest plan that holds what is in use: accounts,
// people and Workspaces, and approvals, which need a second person.
func TestTheOfferSuggestsTheSmallestPlanWithRoom(t *testing.T) {
	t.Parallel()
	insert := func(srv *billingTestServer, rows ...any) {
		for _, row := range rows {
			_, err := srv.db.NewInsert().Model(row).Exec(t.Context())
			require.NoError(t, err)
		}
	}
	accounts := func(count int) func(*billingTestServer) {
		return func(srv *billingTestServer) {
			for index := range count {
				id := fmt.Sprintf("account-%d", index)
				insert(srv, &models.SocialAccount{ID: id, WorkspaceID: "ws-1", Slug: id, Platform: "bluesky", AccountID: id, AccessTokenEnc: []byte("x"), IsActive: true})
			}
		}
	}
	for name, test := range map[string]struct {
		use  func(*billingTestServer)
		plan string
	}{
		"nothing yet":   {use: func(*billingTestServer) {}, plan: "founder"},
		"five accounts": {use: accounts(5), plan: "founder"},
		"six accounts":  {use: accounts(6), plan: "team"},
		"many accounts": {use: accounts(21), plan: "agency"},
		"two workspaces": {use: func(srv *billingTestServer) {
			insert(srv, &models.Workspace{ID: "ws-2", OrganizationID: "org_ws-1", Name: "Second"})
		}, plan: "team"},
		"a colleague": {use: func(srv *billingTestServer) {
			insert(srv, &models.User{ID: "user-2", Email: "colleague@example.com", PasswordHash: "hash"},
				&models.OrganizationMember{OrganizationID: "org_ws-1", UserID: "user-2", Role: models.OrganizationRoleMember},
				&models.WorkspaceMember{WorkspaceID: "ws-1", UserID: "user-2", Role: models.WorkspaceRoleEditor, Status: models.WorkspaceMemberStatusActive})
		}, plan: "team"},
		"approvals": {use: func(srv *billingTestServer) {
			_, err := srv.db.NewUpdate().Model((*models.Workspace)(nil)).Set("require_client_review = TRUE").Where("id = ?", "ws-1").Exec(t.Context())
			require.NoError(t, err)
		}, plan: "team"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := newBillingAPITestServer(t)
			test.use(srv)
			answer := srv.getJSON(t, "/api/v1/billing/offer?workspace_id=ws-1")
			require.Equal(t, http.StatusOK, answer.Code, answer.Body.String())
			var offer PlanOfferResponse
			require.NoError(t, json.Unmarshal(answer.Body.Bytes(), &offer))
			require.Equal(t, test.plan, offer.SuggestedPlanID)
			require.True(t, offer.CanManageBilling)
			require.Equal(t, 14, offer.TrialDays)
			first, err := time.Parse(time.RFC3339, offer.FirstChargeAt)
			require.NoError(t, err)
			require.WithinDuration(t, time.Now().AddDate(0, 0, 14), first, time.Hour)
		})
	}
}
