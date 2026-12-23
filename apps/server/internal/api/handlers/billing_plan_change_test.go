package handlers

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	paddle "github.com/PaddleHQ/paddle-go-sdk/v5"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/billing"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/stretchr/testify/require"
)

// planChangeTestServer is an organization paying for Team by the month, with
// eight accounts over two Workspaces.
func planChangeTestServer(t *testing.T) *billingTestServer {
	t.Helper()
	srv := newBillingAPITestServerWithPaddleConfig(t, &billingPaddleClient{}, billing.PaddleConfig{
		Environment: "sandbox", ClientToken: "test_client_token", AppURL: "https://app.openpost.test",
		Plans: map[string]billing.PlanConfig{
			"founder": {
				PaddlePriceIDs: billing.PaddlePriceIDs{Monthly: "pri_founder_month", Annual: "pri_founder_year"},
				Limits: map[entitlements.LimitKey]int64{
					entitlements.LimitSocialAccounts: 5, entitlements.LimitTeamMembers: 1, entitlements.LimitWorkspaces: 1,
				},
			},
			"agency": {
				PaddlePriceIDs: billing.PaddlePriceIDs{Monthly: "pri_agency_month", Annual: "pri_agency_year"},
				Limits: map[entitlements.LimitKey]int64{
					entitlements.LimitSocialAccounts: 50, entitlements.LimitTeamMembers: 10, entitlements.LimitWorkspaces: 10,
				},
			},
		},
		AddOns: billing.DefaultAddOnCatalog(
			billing.PaddlePriceIDs{Monthly: "pri_account_month", Annual: "pri_account_year"},
			billing.PaddlePriceIDs{Monthly: "pri_member_month", Annual: "pri_member_year"},
		),
	})
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	_, err := srv.db.NewInsert().Model(&models.BillingCheckoutAttempt{
		CheckoutAttemptID: "chkat_team", OrganizationID: "org_ws-1", WorkspaceID: "ws-1", UserID: "user-1",
		Provider: billing.ProviderPaddle, ProviderPriceID: "pri_agency_month", ProviderSubscriptionID: "sub_1",
		PlanID: "agency", BillingPeriod: "monthly", Status: "active", CreatedAt: now, UpdatedAt: now,
	}).Exec(ctx)
	require.NoError(t, err)
	_, err = srv.db.NewInsert().Model(&models.BillingSubscription{
		OrganizationID: "org_ws-1", WorkspaceID: "ws-1", Provider: billing.ProviderPaddle,
		ProviderCustomerID: "ctm_1", ProviderSubscriptionID: "sub_1", ProviderPriceID: "pri_agency_month",
		Status: "active", PlanID: "agency", EntitlementSnapshot: `{"limits":{"social_accounts":50,"team_members":10,"workspaces":10}}`,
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
	return srv
}

func TestPlanChangePreviewShowsTheProvidersAmountsAndWhatExceedsTheNewPlan(t *testing.T) {
	t.Parallel()
	srv := planChangeTestServer(t)
	nextBill := time.Date(2027, 1, 21, 8, 0, 0, 0, time.UTC).Format(time.RFC3339)
	srv.client.preview = &paddle.SubscriptionPreview{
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
	srv.client.previewInput = nil
	same := srv.postJSON(t, "/api/v1/billing/plan-change/preview", map[string]any{
		"workspace_id": "ws-1", "plan_id": "agency", "billing_period": "monthly",
	})
	require.Equal(t, http.StatusOK, same.Code, same.Body.String())
	var blocked BillingPlanChangePreviewResponse
	require.NoError(t, json.Unmarshal(same.Body.Bytes(), &blocked))
	require.Equal(t, "same_plan", blocked.Blocked)
	require.Nil(t, srv.client.previewInput)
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

	srv.client.changeErr = paddle.ErrSubscriptionPaymentDeclined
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

	srv.client.changeErr = nil
	srv.client.updated = &paddle.Subscription{
		ID: "sub_1", Status: paddle.SubscriptionStatusActive, UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		CustomData: paddle.CustomData{"checkout_id": "chkat_team"},
		Items:      []paddle.SubscriptionItem{{Recurring: true, Price: paddle.Price{ID: "pri_founder_year", ProductID: "pro_founder"}}},
	}
	changed := srv.postJSON(t, "/api/v1/billing/plan-change", change)
	require.Equal(t, http.StatusOK, changed.Code, changed.Body.String())
	require.JSONEq(t, `{"plan_id":"founder","billing_period":"annual","add_on_quantity":0}`, stripSchema(t, changed.Body.Bytes()))
	after := status()
	require.Equal(t, "founder", after.PlanID)
	require.Equal(t, "annual", after.BillingPeriod)
	require.Equal(t, int64(5), after.Limits["social_accounts"])

	// Someone who cannot pay for the organization cannot change its plan either.
	_, err := srv.db.NewUpdate().Model((*models.OrganizationMember)(nil)).Set("role = ?", models.OrganizationRoleMember).
		Where("organization_id = ? AND user_id = ?", "org_ws-1", "user-1").Exec(t.Context())
	require.NoError(t, err)
	srv.client.updateInput = nil
	forbidden := srv.postJSON(t, "/api/v1/billing/plan-change", map[string]any{"workspace_id": "ws-1", "plan_id": "agency"})
	require.Equal(t, http.StatusForbidden, forbidden.Code, forbidden.Body.String())
	require.Nil(t, srv.client.updateInput)
}

func TestAddOnUnitsAreBoughtOnThePlanInForce(t *testing.T) {
	t.Parallel()
	srv := planChangeTestServer(t)
	status := func() BillingStatusResponse {
		t.Helper()
		response := srv.getJSON(t, "/api/v1/billing/status?workspace_id=ws-1")
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var body BillingStatusResponse
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
		return body
	}
	// Team offers extra members, none held yet.
	require.Equal(t, &BillingAddOnStatus{Key: "member", MaxQuantity: 100, Available: true}, status().AddOn)

	units := map[string]any{"workspace_id": "ws-1", "plan_id": "agency", "billing_period": "monthly", "add_on_quantity": 2}
	srv.client.preview = &paddle.SubscriptionPreview{
		CurrencyCode:                paddle.CurrencyCodeUSD,
		RecurringTransactionDetails: paddle.TransactionDetailsPreview{Totals: paddle.TransactionTotals{Total: "11700"}},
		UpdateSummary: &paddle.SubscriptionPreviewUpdateSummary{
			Result: paddle.UpdateSummaryResult{Action: paddle.UpdateSummaryResultActionCharge, Amount: "1200", CurrencyCode: paddle.CurrencyCodeUSD},
		},
	}
	previewed := srv.postJSON(t, "/api/v1/billing/plan-change/preview", units)
	require.Equal(t, http.StatusOK, previewed.Code, previewed.Body.String())
	var preview BillingPlanChangePreviewResponse
	require.NoError(t, json.Unmarshal(previewed.Body.Bytes(), &preview))
	require.Equal(t, BillingPlanChangePreviewResponse{
		PlanID: "agency", BillingPeriod: "monthly", CurrentPlanID: "agency", CurrentBillingPeriod: "monthly",
		Action: "charge", Amount: 1200, Currency: "USD", RecurringAmount: 11700, AddOnQuantity: 2,
		Over: []BillingPlanChangeOverage{},
	}, preview)

	srv.client.updated = &paddle.Subscription{
		ID: "sub_1", Status: paddle.SubscriptionStatusActive, UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		CustomData: paddle.CustomData{"checkout_id": "chkat_team"},
		Items: []paddle.SubscriptionItem{
			{Recurring: true, Quantity: 1, Price: paddle.Price{ID: "pri_agency_month", ProductID: "pro_agency"}},
			{Recurring: true, Quantity: 2, Price: paddle.Price{ID: "pri_member_month", ProductID: "pro_member"}},
		},
	}
	changed := srv.postJSON(t, "/api/v1/billing/plan-change", units)
	require.Equal(t, http.StatusOK, changed.Code, changed.Body.String())
	require.JSONEq(t, `{"plan_id":"agency","billing_period":"monthly","add_on_quantity":2}`, stripSchema(t, changed.Body.Bytes()))
	after := status()
	require.Equal(t, &BillingAddOnStatus{Key: "member", Quantity: 2, MaxQuantity: 100, Available: true}, after.AddOn)
	// Each extra member brings five accounts along.
	require.Equal(t, int64(12), after.Limits["team_members"])
	require.Equal(t, int64(60), after.Limits["social_accounts"])
	require.Equal(t, int64(10), after.Limits["workspaces"])

	// More units than the add-on allows are refused before the provider is asked.
	srv.client.updateInput = nil
	units["add_on_quantity"] = 101
	tooMany := srv.postJSON(t, "/api/v1/billing/plan-change", units)
	require.Equal(t, http.StatusBadRequest, tooMany.Code, tooMany.Body.String())
	require.Nil(t, srv.client.updateInput)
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
