package billing

import (
	"encoding/json"
	"testing"
	"time"

	paddle "github.com/PaddleHQ/paddle-go-sdk/v5"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/stretchr/testify/require"
)

func testAddOns() map[string]AddOnConfig {
	return DefaultAddOnCatalog(
		PaddlePriceIDs{Monthly: "pri_account_month", Annual: "pri_account_year"},
		PaddlePriceIDs{Monthly: "pri_member_month", Annual: "pri_member_year"},
	)
}

// withItems is the test subscription billing a plan price and units of an add-on.
func withItems(updatedAt time.Time, planPriceID, addOnPriceID string, quantity int) *paddle.Subscription {
	subscription := subscriptionOn(planPriceID, updatedAt)
	if quantity > 0 {
		subscription.Items = append(subscription.Items, paddle.SubscriptionItem{
			Recurring: true, Quantity: quantity, Price: paddle.Price{ID: addOnPriceID, ProductID: "pro_addon"},
		})
	}
	return subscription
}

func sentItems(t *testing.T, request any) string {
	t.Helper()
	encoded, err := json.Marshal(request)
	require.NoError(t, err)
	var decoded struct {
		Items json.RawMessage `json:"items"`
	}
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	return string(decoded.Items)
}

func TestAddOnUnitsRaiseThePlansLimitsForAsLongAsTheyAreBilled(t *testing.T) {
	t.Parallel()
	service, _, db, now := subscribedForPlanChange(t)
	service.paddle.AddOns = testAddOns()
	limits := func() map[entitlements.LimitKey]int64 {
		t.Helper()
		var snapshot struct {
			Limits map[entitlements.LimitKey]int64 `json:"limits"`
		}
		require.NoError(t, json.Unmarshal([]byte(storedSubscription(t, db).EntitlementSnapshot), &snapshot))
		return snapshot.Limits
	}
	offer := func() AddOnOffer {
		t.Helper()
		stored := storedSubscription(t, db)
		offer, offered := service.AddOnOffer(stored.PlanID, stored.ProviderPriceID, stored.EntitlementSnapshot)
		require.True(t, offered)
		return offer
	}
	starter := testCatalog()["founder"].Limits

	require.Equal(t, AddOnOffer{Key: "account", MaxQuantity: 10, Available: true}, offer())
	// Three extra accounts, listed before the plan's own price.
	billed := withItems(now.Add(time.Minute), "pri_founder_month", "pri_account_month", 3)
	billed.Items[0], billed.Items[1] = billed.Items[1], billed.Items[0]
	require.NoError(t, service.reconcileSubscription(t.Context(), billed, nil))
	require.Equal(t, "founder", storedSubscription(t, db).PlanID)
	require.Equal(t, starter[entitlements.LimitSocialAccounts]+3, limits()[entitlements.LimitSocialAccounts])
	require.Equal(t, starter[entitlements.LimitTeamMembers], limits()[entitlements.LimitTeamMembers])
	require.Equal(t, AddOnOffer{Key: "account", Quantity: 3, MaxQuantity: 10, Available: true}, offer())

	// Units given up at Paddle are gone here as well.
	require.NoError(t, service.reconcileSubscription(t.Context(), withItems(now.Add(2*time.Minute), "pri_founder_month", "", 0), nil))
	require.Equal(t, starter, limits())
	// Another plan's add-on on this subscription adds nothing.
	require.NoError(t, service.reconcileSubscription(t.Context(), withItems(now.Add(3*time.Minute), "pri_founder_month", "pri_member_month", 2), nil))
	require.Equal(t, starter, limits())

	// One extra member on Team is a place and five accounts.
	require.NoError(t, service.reconcileSubscription(t.Context(), withItems(now.Add(4*time.Minute), "pri_agency_month", "pri_member_month", 2), nil))
	team := testCatalog()["agency"].Limits
	require.Equal(t, team[entitlements.LimitTeamMembers]+2, limits()[entitlements.LimitTeamMembers])
	require.Equal(t, team[entitlements.LimitSocialAccounts]+10, limits()[entitlements.LimitSocialAccounts])
	require.Equal(t, AddOnOffer{Key: "member", Quantity: 2, MaxQuantity: AddOnQuantityCeiling, Available: true}, offer())
}

func TestAddOnUnitsAreChangedAndCarriedOnTheSameSubscription(t *testing.T) {
	t.Parallel()
	service, api, db, now := subscribedForPlanChange(t)
	service.paddle.AddOns = testAddOns()
	api.preview = &paddle.SubscriptionPreview{CurrencyCode: paddle.CurrencyCodeUSD}
	units := func(count int) *int { return &count }
	change := func(input PlanChangeInput, answer *paddle.Subscription) (PlanChangeResult, error) {
		t.Helper()
		input.OrganizationID = "org-1"
		api.updated, api.updateInput = answer, nil
		return service.ChangePlan(t.Context(), input)
	}

	// Units alone: the plan in force with a new number.
	result, err := change(PlanChangeInput{PlanID: "founder", BillingPeriod: "monthly", AddOnQuantity: units(3)},
		withItems(now.Add(time.Minute), "pri_founder_month", "pri_account_month", 3))
	require.NoError(t, err)
	require.Equal(t, SubscriptionAddOn{Key: "account", Quantity: 3}, result.AddOn)
	require.JSONEq(t, `[{"price_id":"pri_founder_month","quantity":1},{"price_id":"pri_account_month","quantity":3}]`, sentItems(t, api.updateInput))
	require.Equal(t, SubscriptionAddOn{Key: "account", Quantity: 3}, storedAddOn(storedSubscription(t, db).EntitlementSnapshot))

	_, err = change(PlanChangeInput{PlanID: "founder", BillingPeriod: "monthly", AddOnQuantity: units(3)}, nil)
	var refusal *PlanChangeError
	require.ErrorAs(t, err, &refusal)
	require.Equal(t, PlanChangeSamePlan, refusal.Problem)
	_, err = change(PlanChangeInput{PlanID: "founder", BillingPeriod: "monthly", AddOnQuantity: units(11)}, nil)
	require.ErrorContains(t, err, "at most 10")
	require.NotErrorAs(t, err, &refusal)
	require.Nil(t, api.updateInput, "more units than the plan holds never reach Paddle")

	// A plan with the same add-on keeps the units, billed in the new period.
	quote, err := service.PreviewPlanChange(t.Context(), PlanChangeInput{OrganizationID: "org-1", PlanID: "team", BillingPeriod: "annual"})
	require.NoError(t, err)
	require.Equal(t, SubscriptionAddOn{Key: "account", Quantity: 3}, quote.AddOn)
	require.Equal(t, testCatalog()["team"].Limits[entitlements.LimitSocialAccounts]+3, quote.Limits[entitlements.LimitSocialAccounts])
	require.JSONEq(t, `[{"price_id":"pri_team_year","quantity":1},{"price_id":"pri_account_year","quantity":3}]`, sentItems(t, api.previewInput))

	// A plan without it gives them up, and its own add-on starts at none.
	quote, err = service.PreviewPlanChange(t.Context(), PlanChangeInput{OrganizationID: "org-1", PlanID: "agency", BillingPeriod: "monthly"})
	require.NoError(t, err)
	require.Equal(t, SubscriptionAddOn{}, quote.AddOn)
	require.Equal(t, testCatalog()["agency"].Limits, quote.Limits)
	require.JSONEq(t, `[{"price_id":"pri_agency_month","quantity":1}]`, sentItems(t, api.previewInput))

	// Giving every unit up leaves the plan's price alone.
	_, err = change(PlanChangeInput{PlanID: "founder", BillingPeriod: "monthly", AddOnQuantity: units(0)},
		withItems(now.Add(2*time.Minute), "pri_founder_month", "", 0))
	require.NoError(t, err)
	require.JSONEq(t, `[{"price_id":"pri_founder_month","quantity":1}]`, sentItems(t, api.updateInput))

	// Without a price for the period the add-on cannot be bought.
	service.paddle.AddOns = DefaultAddOnCatalog(PaddlePriceIDs{Annual: "pri_account_year"}, PaddlePriceIDs{})
	_, err = change(PlanChangeInput{PlanID: "founder", BillingPeriod: "monthly", AddOnQuantity: units(1)}, nil)
	require.True(t, IsConfigurationError(err), err)
	stored := storedSubscription(t, db)
	offer, offered := service.AddOnOffer(stored.PlanID, stored.ProviderPriceID, stored.EntitlementSnapshot)
	require.True(t, offered)
	require.False(t, offer.Available)
}
