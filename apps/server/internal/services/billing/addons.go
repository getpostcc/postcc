package billing

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	paddle "github.com/PaddleHQ/paddle-go-sdk/v5"
	"github.com/openpost/backend/internal/services/entitlements"
)

// An add-on is something a paid plan can hold more of, bought by the unit on
// the same subscription: a second item beside the plan's, whose quantity is the
// number of units. A plan offers at most one add-on. Its units raise the
// plan's limits for as long as they are paid for.

// AddOnConfig is one add-on of the plan catalogue with its Paddle prices.
type AddOnConfig struct {
	PaddlePriceIDs  PaddlePriceIDs
	MonthlyPriceUSD int
	AnnualPriceUSD  int
	// Limits is what one unit adds.
	Limits map[entitlements.LimitKey]int64
	// Plans are the plans that offer the add-on.
	Plans []string
	// MaxQuantity is the most units a plan can hold. A plan left out is bound
	// by AddOnQuantityCeiling alone.
	MaxQuantity map[string]int
}

// AddOnQuantityCeiling is the most units of any add-on on one subscription.
// The Paddle price has to allow that quantity.
const AddOnQuantityCeiling = 100

// SubscriptionAddOn is the add-on units a subscription holds.
type SubscriptionAddOn struct {
	Key      string `json:"key"`
	Quantity int    `json:"quantity"`
}

// DefaultAddOnCatalog is the catalogue's add-ons with their Paddle prices.
func DefaultAddOnCatalog(account, member PaddlePriceIDs) map[string]AddOnConfig {
	priceIDs := map[string]PaddlePriceIDs{"account": account, "member": member}
	catalog := make(map[string]AddOnConfig, len(canonicalAddOns))
	for key, addOn := range canonicalAddOns {
		addOn.PaddlePriceIDs = priceIDs[key]
		addOn.Limits = maps.Clone(addOn.Limits)
		addOn.Plans = slices.Clone(addOn.Plans)
		addOn.MaxQuantity = maps.Clone(addOn.MaxQuantity)
		catalog[key] = addOn
	}
	return catalog
}

func (c AddOnConfig) priceID(period string) string {
	if period == "annual" {
		return strings.TrimSpace(c.PaddlePriceIDs.Annual)
	}
	return strings.TrimSpace(c.PaddlePriceIDs.Monthly)
}

func (c AddOnConfig) maxQuantity(planID string) int {
	if limit, limited := c.MaxQuantity[planID]; limited && limit < AddOnQuantityCeiling {
		return limit
	}
	return AddOnQuantityCeiling
}

// addOnForPlan returns the add-on a plan offers.
func (s *Service) addOnForPlan(planID string) (string, AddOnConfig, bool) {
	for _, key := range slices.Sorted(maps.Keys(s.paddle.AddOns)) {
		if addOn := s.paddle.AddOns[key]; slices.Contains(addOn.Plans, planID) {
			return key, addOn, true
		}
	}
	return "", AddOnConfig{}, false
}

// planItem picks the subscription item that pays for the plan: the recurring
// item whose price is one of the plans', or the first recurring item when none
// is, so an unknown price is still reported as what the subscription bills.
func (s *Service) planItem(subscription *paddle.Subscription) (string, string) {
	for _, item := range subscription.Items {
		if planID, _ := s.planForProviderPrice(item.Price.ID); item.Recurring && planID != "" {
			return item.Price.ID, item.Price.ProductID
		}
	}
	return subscriptionCatalogIDs(subscription)
}

// subscriptionAddOn reads how many units of the plan's add-on a Paddle
// subscription bills. An item that is neither the plan nor its add-on adds
// nothing.
func (s *Service) subscriptionAddOn(subscription *paddle.Subscription, planID string) SubscriptionAddOn {
	key, addOn, offered := s.addOnForPlan(planID)
	if !offered {
		return SubscriptionAddOn{}
	}
	for _, item := range subscription.Items {
		priceID := strings.TrimSpace(item.Price.ID)
		if priceID == "" || !item.Recurring || item.Quantity <= 0 {
			continue
		}
		if priceID == addOn.priceID("monthly") || priceID == addOn.priceID("annual") {
			return SubscriptionAddOn{Key: key, Quantity: min(item.Quantity, addOn.maxQuantity(planID))}
		}
	}
	return SubscriptionAddOn{}
}

// limitsWithAddOn are a plan's limits raised by the units of its add-on.
func limitsWithAddOn(plan PlanConfig, addOn AddOnConfig, quantity int) map[entitlements.LimitKey]int64 {
	limits := maps.Clone(plan.Limits)
	if quantity <= 0 {
		return limits
	}
	for key, each := range addOn.Limits {
		// A unit cannot put a ceiling on something the plan does not limit.
		if base, limited := limits[key]; limited {
			limits[key] = base + each*int64(quantity)
		}
	}
	return limits
}

// storedAddOn reads the add-on units recorded with a subscription's limits.
func storedAddOn(entitlementSnapshot string) SubscriptionAddOn {
	var snapshot struct {
		AddOn SubscriptionAddOn `json:"add_on"`
	}
	if json.Unmarshal([]byte(entitlementSnapshot), &snapshot) != nil || snapshot.AddOn.Quantity <= 0 {
		return SubscriptionAddOn{}
	}
	return snapshot.AddOn
}

// AddOnOffer is the add-on a subscribed plan offers and how much of it the
// subscription holds.
type AddOnOffer struct {
	Key         string
	Quantity    int
	MaxQuantity int
	// Available says units can be bought: the add-on has a Paddle price for
	// the subscription's billing period.
	Available bool
}

// AddOnOffer describes the add-on of a stored subscription's plan. The second
// result is false when the plan offers none.
func (s *Service) AddOnOffer(planID, providerPriceID, entitlementSnapshot string) (AddOnOffer, bool) {
	key, addOn, offered := s.addOnForPlan(planID)
	if !offered {
		return AddOnOffer{}, false
	}
	offer := AddOnOffer{Key: key, MaxQuantity: addOn.maxQuantity(planID)}
	if held := storedAddOn(entitlementSnapshot); held.Key == key {
		offer.Quantity = held.Quantity
	}
	period := s.BillingPeriodForPrice(providerPriceID)
	offer.Available = period != "" && addOn.priceID(period) != ""
	return offer, true
}
