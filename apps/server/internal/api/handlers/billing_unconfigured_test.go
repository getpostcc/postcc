package handlers

import (
	"net/http"
	"testing"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/billing"
	"github.com/stretchr/testify/require"
)

func TestCheckoutWithoutBillingConfigurationNamesNoSetting(t *testing.T) {
	t.Parallel()
	srv := newBillingAPITestServerWithPaddleConfig(t, newTestPaddle(), billing.PaddleConfig{
		Environment: "sandbox",
		AppURL:      "https://app.openpost.test",
		// The client token was never set.
	})

	attempts := func() int64 {
		count, err := srv.db.NewSelect().Model((*models.BillingCheckoutAttempt)(nil)).Count(t.Context())
		require.NoError(t, err)
		return count
	}
	checkout := srv.postJSON(t, "/api/v1/billing/checkout", map[string]any{
		"workspace_id": "ws-1",
		"plan_id":      "founder",
	})

	require.Equal(t, http.StatusNotImplemented, checkout.Code, checkout.Body.String())
	require.Contains(t, checkout.Body.String(), "Billing isn't configured on this server.")
	require.NotContains(t, checkout.Body.String(), "OPENPOST_")
	require.Zero(t, attempts())
}
