package handlers

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/stretchr/testify/require"
)

func TestInstanceAdminAdjustsTheFreePlanAllowance(t *testing.T) {
	t.Parallel()
	srv := newInstanceAdminTestServer(t, true, browserSessionTestAuthenticator())
	// The seeded organization has a paid subscription; the adjustment is for the free plan.
	_, err := srv.db.NewDelete().Model((*models.BillingSubscription)(nil)).Where("organization_id = ?", "organization-1").Exec(t.Context())
	require.NoError(t, err)
	free := entitlements.NewSubscriptionService(srv.db, nil).WithFreePlan(entitlements.PlanSnapshot{
		PlanID: "free", Limits: map[entitlements.LimitKey]int64{entitlements.LimitPublicationsMonthly: 10},
	})
	monthlyPosts := func() int64 {
		decision, err := free.Check(t.Context(), entitlements.Request{
			WorkspaceID: "workspace-1", Limit: entitlements.LimitPublicationsMonthly, Amount: 1,
		})
		require.NoError(t, err)
		return decision.Limit
	}
	const path = "/api/v1/admin/users/user-2/allowance-grants/publications_monthly"

	set := srv.put(t, path, map[string]any{"amount": 20, "note": "Pilot team"})
	require.Equal(t, http.StatusOK, set.Code, set.Body.String())
	require.Equal(t, int64(30), monthlyPosts())

	// A new amount replaces the adjustment instead of adding a second one.
	replaced := srv.put(t, path, map[string]any{"amount": 5})
	require.Equal(t, http.StatusOK, replaced.Code, replaced.Body.String())
	require.Equal(t, int64(15), monthlyPosts())

	listed := srv.get(t, "/api/v1/admin/users/user-2/allowance-grants", "web-token")
	require.Equal(t, http.StatusOK, listed.Code, listed.Body.String())
	var body struct {
		OrganizationID string                   `json:"organization_id"`
		Grants         []AllowanceGrantResponse `json:"grants"`
	}
	require.NoError(t, json.Unmarshal(listed.Body.Bytes(), &body))
	require.Equal(t, "organization-1", body.OrganizationID)
	require.Len(t, body.Grants, 1)
	require.Equal(t, "publications_monthly", body.Grants[0].LimitKey)
	require.Equal(t, int64(5), body.Grants[0].Amount)
	require.Equal(t, models.AllowanceGrantSourceAdmin, body.Grants[0].Source)
	require.Nil(t, body.Grants[0].ExpiresAt)

	removed := srv.put(t, path, map[string]any{"amount": 0})
	require.Equal(t, http.StatusOK, removed.Code, removed.Body.String())
	require.Equal(t, int64(10), monthlyPosts())
}

func TestInstanceAdminAllowanceAdjustmentIsValidatedAndRestricted(t *testing.T) {
	t.Parallel()
	const path = "/api/v1/admin/users/user-2/allowance-grants/publications_monthly"
	srv := newInstanceAdminTestServer(t, true, browserSessionTestAuthenticator())

	past := srv.put(t, path, map[string]any{"amount": 5, "expires_at": time.Date(2026, time.July, 1, 0, 0, 0, 0, time.UTC)})
	require.Equal(t, http.StatusBadRequest, past.Code, past.Body.String())
	unknownLimit := srv.put(t, "/api/v1/admin/users/user-2/allowance-grants/feature_grow", map[string]any{"amount": 5})
	require.Contains(t, []int{http.StatusBadRequest, http.StatusUnprocessableEntity}, unknownLimit.Code, unknownLimit.Body.String())
	unknownUser := srv.put(t, "/api/v1/admin/users/nobody/allowance-grants/publications_monthly", map[string]any{"amount": 5})
	require.Equal(t, http.StatusNotFound, unknownUser.Code, unknownUser.Body.String())
	count, err := srv.db.NewSelect().Model((*models.AllowanceGrant)(nil)).Count(t.Context())
	require.NoError(t, err)
	require.Zero(t, count)

	nonAdmin := newInstanceAdminTestServer(t, false, browserSessionTestAuthenticator())
	require.Equal(t, http.StatusForbidden, nonAdmin.put(t, path, map[string]any{"amount": 5}).Code)
	require.Equal(t, http.StatusForbidden, nonAdmin.get(t, "/api/v1/admin/users/user-2/allowance-grants", "web-token").Code)
}
