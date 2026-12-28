package handlers

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	paddle "github.com/PaddleHQ/paddle-go-sdk/v5"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/billing"
	"github.com/stretchr/testify/require"
)

// planChangeTestServer is an organization paying for Team by the month, with
// eight accounts over two Workspaces.
func planChangeTestServer(t *testing.T) *billingTestServer {
	t.Helper()
	srv := newBillingAPITestServerWithPaddleConfig(t, newTestPaddle(), billing.PaddleConfig{
		Environment: "sandbox", ClientToken: "test_client_token", AppURL: "https://app.openpost.test",
	})
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	_, err := srv.db.NewInsert().Model(&models.BillingCheckoutAttempt{
		CheckoutAttemptID: "chkat_team", OrganizationID: "org_ws-1", WorkspaceID: "ws-1", UserID: "user-1",
		Provider: billing.ProviderPaddle, ProviderPriceID: "pri_agency:monthly", ProviderSubscriptionID: "sub_1",
		PlanID: "agency", BillingPeriod: "monthly", Status: "active", CreatedAt: now, UpdatedAt: now,
	}).Exec(ctx)
	require.NoError(t, err)
	_, err = srv.db.NewInsert().Model(&models.BillingSubscription{
		OrganizationID: "org_ws-1", WorkspaceID: "ws-1", Provider: billing.ProviderPaddle,
		ProviderCustomerID: "ctm_1", ProviderSubscriptionID: "sub_1", ProviderPriceID: "pri_agency:monthly",
		Status: "active", PlanID: "agency", BillingPeriod: "monthly", EntitlementSnapshot: `{"limits":{"social_accounts":100}}`,
		CurrentPeriodEnd: now.AddDate(0, 1, 0), ProviderUpdatedAt: now.Add(-time.Hour),
	}).Exec(ctx)
	require.NoError(t, err)
	_, err = srv.db.NewInsert().Model(&models.Workspace{ID: "ws-2", OrganizationID: "org_ws-1", Name: "Second"}).Exec(ctx)
	require.NoError(t, err)
	accounts := make([]models.SocialAccount, 8)
	for index := range accounts {
		id := "account-" + string(rune('a'+index))
		accounts[index] = models.SocialAccount{
			ID: id, WorkspaceID: []string{"ws-1", "ws-2"}[index%2], Platform: "bluesky", AccountID: id, Slug: id,
			AccessTokenEnc: []byte("sealed"), IsActive: true, CreatedAt: now,
		}
	}
	_, err = srv.db.NewInsert().Model(&accounts).Exec(ctx)
	require.NoError(t, err)
	srv.client.Subscriptions["sub_1"] = &paddle.Subscription{
		ID: "sub_1", CustomerID: "ctm_1", Status: paddle.SubscriptionStatusActive, UpdatedAt: now.Add(-time.Hour).Format(time.RFC3339Nano),
		CustomData: paddle.CustomData{"checkout_id": "chkat_team"},
		Items:      []paddle.SubscriptionItem{{Recurring: true, Price: *srv.client.Price("pri_agency:monthly")}},
	}
	return srv
}

func TestPlanChangePreviewShowsTheProvidersAmountsAndWhatExceedsTheNewPlan(t *testing.T) {
	t.Parallel()
	srv := planChangeTestServer(t)
	nextBill := time.Date(2027, 1, 21, 8, 0, 0, 0, time.UTC).Format(time.RFC3339)
	srv.client.Preview = &paddle.SubscriptionPreview{
		CurrencyCode: paddle.CurrencyCodeUSD, NextBilledAt: &nextBill,
		RecurringTransactionDetails: paddle.TransactionDetailsPreview{Totals: paddle.TransactionTotals{Total: "1900"}},
		UpdateSummary: &paddle.SubscriptionPreviewUpdateSummary{
			Result: paddle.UpdateSummaryResult{Action: paddle.UpdateSummaryResultActionCredit, Amount: "5333", CurrencyCode: paddle.CurrencyCodeUSD},
		},
	}
	response := srv.postJSON(t, "/api/v1/billing/plan-change/preview", map[string]any{
		"workspace_id": "ws-1", "plan_id": "founder", "billing_period": "monthly",
	})
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var preview BillingPlanChangePreviewResponse
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &preview))
	require.Equal(t, BillingPlanChangePreviewResponse{
		PlanID: "founder", BillingPeriod: "monthly", CurrentPlanID: "agency", CurrentBillingPeriod: "monthly",
		Action: "credit", Amount: 5333, Currency: "USD", RecurringAmount: 1900, NextBilledAt: nextBill,
		Over: []BillingPlanChangeOverage{
			{Key: "social_accounts", Limit: 5, Used: 8},
			{Key: "workspaces", Limit: 1, Used: 2},
		},
	}, preview)

	// What cannot be changed is answered as a reason, without asking the provider.
	srv.client.Previewed = nil
	same := srv.postJSON(t, "/api/v1/billing/plan-change/preview", map[string]any{
		"workspace_id": "ws-1", "plan_id": "agency", "billing_period": "monthly",
	})
	require.Equal(t, http.StatusOK, same.Code, same.Body.String())
	var blocked BillingPlanChangePreviewResponse
	require.NoError(t, json.Unmarshal(same.Body.Bytes(), &blocked))
	require.Equal(t, "same_plan", blocked.Blocked)
	require.Nil(t, srv.client.Previewed)
}

func TestPlanChangeAppliesAtOnceOrAnswersWhyNot(t *testing.T) {
	t.Parallel()
	srv := planChangeTestServer(t)
	change := map[string]any{"workspace_id": "ws-1", "plan_id": "founder", "billing_period": "annual"}
	status := func() BillingStatusResponse {
		t.Helper()
		response := srv.getJSON(t, "/api/v1/billing/status?workspace_id=ws-1")
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var body BillingStatusResponse
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
		return body
	}
	require.Equal(t, "monthly", status().BillingPeriod)

	srv.client.ChangeErr = paddle.ErrSubscriptionPaymentDeclined
	declined := srv.postJSON(t, "/api/v1/billing/plan-change", change)
	require.Equal(t, http.StatusConflict, declined.Code, declined.Body.String())
	var problem struct {
		Errors []struct {
			Location string `json:"location"`
			Message  string `json:"message"`
		} `json:"errors"`
	}
	require.NoError(t, json.Unmarshal(declined.Body.Bytes(), &problem))
	require.Len(t, problem.Errors, 1)
	require.Equal(t, "plan_change", problem.Errors[0].Location)
	require.Equal(t, "payment_declined", problem.Errors[0].Message)
	require.Equal(t, "agency", status().PlanID)

	srv.client.ChangeErr = nil
	changed := srv.postJSON(t, "/api/v1/billing/plan-change", change)
	require.Equal(t, http.StatusOK, changed.Code, changed.Body.String())
	require.JSONEq(t, `{"plan_id":"founder","billing_period":"annual"}`, stripSchema(t, changed.Body.Bytes()))
	after := status()
	require.Equal(t, "founder", after.PlanID)
	require.Equal(t, "annual", after.BillingPeriod)
	require.Equal(t, int64(5), after.Limits["social_accounts"])

	// Someone who cannot pay for the organization cannot change its plan either.
	_, err := srv.db.NewUpdate().Model((*models.OrganizationMember)(nil)).Set("role = ?", models.OrganizationRoleMember).
		Where("organization_id = ? AND user_id = ?", "org_ws-1", "user-1").Exec(t.Context())
	require.NoError(t, err)
	srv.client.Updated = nil
	forbidden := srv.postJSON(t, "/api/v1/billing/plan-change", map[string]any{"workspace_id": "ws-1", "plan_id": "agency"})
	require.Equal(t, http.StatusForbidden, forbidden.Code, forbidden.Body.String())
	require.Nil(t, srv.client.Updated)
}

func stripSchema(t *testing.T, body []byte) string {
	t.Helper()
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(body, &decoded))
	delete(decoded, "$schema")
	encoded, err := json.Marshal(decoded)
	require.NoError(t, err)
	return string(encoded)
}
