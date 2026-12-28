package billing

import (
	"encoding/json"
	"testing"
	"time"

	paddle "github.com/PaddleHQ/paddle-go-sdk/v5"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/stretchr/testify/require"
)

// limits are the limits an organization holds now.
func (s *shop) limits() map[entitlements.LimitKey]int64 {
	s.t.Helper()
	var snapshot struct {
		Limits map[entitlements.LimitKey]int64 `json:"limits"`
	}
	require.NoError(s.t, json.Unmarshal([]byte(s.stored().EntitlementSnapshot), &snapshot))
	return snapshot.Limits
}

func TestACheckoutCanceledBeforeItsPaymentArrivesEndsTheSubscription(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	order := s.checkout("founder", "monthly")
	subscription := s.paddle.Pay(order.TransactionID)
	s.beforeSubscriptionApply = func() {
		s.beforeSubscriptionApply = nil
		insert(t, s.db, &models.BillingCheckoutCancellation{
			CheckoutAttemptID: order.ID, OrganizationID: "org-1", Provider: ProviderPaddle, CanceledAt: s.clock,
		})
	}
	require.NoError(t, s.reload(subscription.ID))
	require.Len(t, s.paddle.Canceled, 1)
	require.Equal(t, subscription.ID, s.paddle.Canceled[0].SubscriptionID)
	exists, err := s.db.NewSelect().Model((*models.BillingSubscription)(nil)).Exists(t.Context())
	require.NoError(t, err)
	require.False(t, exists)
}

// After a plan has ended the customer buys another. What Paddle still says
// about the old one must not touch the new.
func TestNewsOfAnEarlierSubscriptionCannotReplaceTheNewOne(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	first := s.subscribe("founder")
	_, err := s.provider.Cancel(t.Context(), first.ID, true)
	require.NoError(t, err)
	require.NoError(t, s.reload(first.ID))
	require.Equal(t, "canceled", s.stored().Status)

	s.clock = s.clock.Add(time.Hour)
	second := s.subscribe("team")
	require.Equal(t, "active", s.stored().Status, "the trial was used by the first")
	require.True(t, s.stored().EndedAt.IsZero())
	for _, status := range []paddle.SubscriptionStatus{paddle.SubscriptionStatusCanceled, paddle.SubscriptionStatusActive} {
		s.clock = s.clock.Add(time.Hour)
		old := *s.paddle.Subscriptions[first.ID]
		old.Status = status
		s.paddle.Touch(&old)
		require.NoError(t, s.reload(first.ID))
		require.Equal(t, second.ID, s.stored().ProviderSubscriptionID)
		require.Equal(t, "active", s.stored().Status)
	}
}

// What an organization can use follows the price that is billed, never the plan
// a checkout asked for.
func TestThePlanInForceIsTheOneThatIsPaidFor(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	order := s.checkout("agency", "monthly")
	s.paddle.Transactions[order.TransactionID].Items[0].Price = *s.paddle.Price("pri_founder:monthly:trial")
	subscription := s.paddle.Pay(order.TransactionID)
	require.NoError(t, s.reload(subscription.ID))
	require.Equal(t, "founder", s.stored().PlanID)
	require.EqualValues(t, 5, s.limits()[entitlements.LimitSocialAccounts])
}

func TestAPriceThatIsNoneOfOursGivesNoPlan(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"", "enterprise:monthly", "founder:weekly", "founder:monthly:free", "founder"} {
		s := newShop(t)
		order := s.checkout("founder", "monthly")
		s.paddle.Transactions[order.TransactionID].Items[0].Price.CustomData = paddle.CustomData{paddlePriceField: key}
		subscription := s.paddle.Pay(order.TransactionID)
		require.Error(t, s.reload(subscription.ID), key)
		exists, err := s.db.NewSelect().Model((*models.BillingSubscription)(nil)).Exists(t.Context())
		require.NoError(t, err)
		require.False(t, exists, key)
	}
}

// A new catalogue reaches the plans that are running, although nothing changed
// at Paddle.
func TestLimitsFollowTheCatalogueWithoutAChangeAtPaddle(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	subscription := s.subscribe("founder")
	_, err := s.db.NewUpdate().Model((*models.BillingSubscription)(nil)).
		Set("entitlement_snapshot = ?", `{"limits":{"social_accounts":1}}`).Where("TRUE").Exec(t.Context())
	require.NoError(t, err)
	require.NoError(t, s.reload(subscription.ID))
	require.Equal(t, canonicalPlanCatalog["founder"].Limits, s.limits())
}

func TestAFailedPaymentAndItsRecovery(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	subscription := s.subscribe("founder")
	failedAt := s.clock.AddDate(0, 0, 14)
	for _, at := range []time.Time{failedAt, failedAt.Add(24 * time.Hour)} {
		s.clock = at
		late := *s.paddle.Subscriptions[subscription.ID]
		late.Status = paddle.SubscriptionStatusPastDue
		s.paddle.Touch(&late)
		require.NoError(t, s.reload(subscription.ID))
		require.Equal(t, "past_due", s.stored().Status)
		require.True(t, failedAt.Equal(s.stored().PastDueSince), "it counts from the first failure")
	}
	paid := *s.paddle.Subscriptions[subscription.ID]
	paid.Status = paddle.SubscriptionStatusActive
	s.paddle.Touch(&paid)
	require.NoError(t, s.reload(subscription.ID))
	require.Equal(t, "active", s.stored().Status)
	require.True(t, s.stored().PastDueSince.IsZero())
}
