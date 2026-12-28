package playstore

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/billing"
	"github.com/stretchr/testify/require"
)

const (
	app     = "com.getpostcc.app"
	product = "com.getpostcc.app.pro.monthly"
	token   = "purchase-token"
	robot   = "news@project.iam.gserviceaccount.com"
)

var today = time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC)

type object = map[string]any

// google is a client that asks a made-up Google Play.
type google struct {
	*Client
	purchase object
	order    object
	asked    []string
	// refuses is what Google answers about an order and about accepting,
	// instead of doing it.
	refuses int
}

func newGoogle(t *testing.T) *google {
	t.Helper()
	g := &google{
		purchase: object{
			"subscriptionState": "SUBSCRIPTION_STATE_ACTIVE", "acknowledgementState": "ACKNOWLEDGEMENT_STATE_PENDING",
			"externalAccountIdentifiers": object{"obfuscatedExternalAccountId": "7e3fb204-2de4-4ff5-9b54-fc4ba1ab9e6a"},
		},
		order: object{
			"createTime":                      today.Format(time.RFC3339),
			"total":                           object{"currencyCode": "EUR", "units": "46", "nanos": 410_000_000},
			"tax":                             object{"currencyCode": "EUR", "units": "7", "nanos": 410_000_000},
			"developerRevenueInBuyerCurrency": object{"currencyCode": "EUR", "units": "33", "nanos": 150_000_000},
		},
	}
	g.item(nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/androidpublisher/v3/applications/"+app+"/")
		g.asked = append(g.asked, r.Method+" "+path)
		if g.refuses != 0 && !strings.HasPrefix(path, "purchases/subscriptionsv2/") {
			w.WriteHeader(g.refuses)
			return
		}
		switch path {
		case "purchases/subscriptionsv2/tokens/" + token:
			_ = json.NewEncoder(w).Encode(g.purchase)
		case "orders/GPA.1":
			_ = json.NewEncoder(w).Encode(g.order)
		case "purchases/subscriptions/" + product + "/tokens/" + token + ":acknowledge":
			w.WriteHeader(http.StatusNoContent)
		case "purchases/subscriptionsv2/tokens/busy":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "purchases/subscriptionsv2/tokens/expired-long-ago":
			w.WriteHeader(http.StatusGone)
		case "purchases/subscriptionsv2/tokens/malformed":
			w.WriteHeader(http.StatusBadRequest)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	g.Client = &Client{
		config: Config{Package: app, NewsAudience: "https://app.example/news", NewsEmail: robot},
		base:   server.URL, http: server.Client(), now: func() time.Time { return today }, offerOf: billing.StoreOffer,
		verify: func(_ context.Context, bearer string) (string, bool, error) {
			if bearer != "signed" {
				return "", false, errors.New("wrong signature")
			}
			return robot, true, nil
		},
	}
	return g
}

// item sets the bought product, with changes.
func (g *google) item(change object) {
	item := object{
		"productId": product, "expiryTime": today.AddDate(0, 1, 0).Format(time.RFC3339), "latestSuccessfulOrderId": "GPA.1",
		"autoRenewingPlan": object{"autoRenewEnabled": true, "recurringPrice": object{"currencyCode": "EUR", "units": "46", "nanos": 410_000_000}},
	}
	for name, value := range change {
		item[name] = value
	}
	g.purchase["lineItems"] = []any{item}
}

func TestAPurchaseIsReadFromGoogle(t *testing.T) {
	g := newGoogle(t)
	bought, err := g.Redeem(t.Context(), " "+token+"\n")
	require.NoError(t, err)
	require.Equal(t, token, bought.ID)
	require.Equal(t, "7e3fb204-2de4-4ff5-9b54-fc4ba1ab9e6a", bought.PurchaseID)
	require.Equal(t, billing.StoreActive, bought.Status)
	require.Equal(t, billing.Offer{PlanID: "team", BillingPeriod: "monthly"}, bought.Offer)
	require.Equal(t, billing.Charge{Amount: 4641, Currency: "EUR", At: today.AddDate(0, 1, 0)}, bought.Next)
	require.True(t, bought.Unaccepted)
	require.Len(t, bought.Payments, 1)
	paid := bought.Payments[0]
	require.Equal(t, "google_GPA.1", paid.ID)
	require.Equal(t, int64(3900), paid.AmountMinor, "without the tax, which is the state's")
	require.Equal(t, int64(741), paid.TaxMinor)
	require.Equal(t, int64(585), paid.FeeMinor)

	require.NoError(t, g.Accept(t.Context(), bought))
	require.Contains(t, g.asked, "POST purchases/subscriptions/"+product+"/tokens/"+token+":acknowledge")
}

func TestTheStatesOfASubscriptionAtGoogle(t *testing.T) {
	over := today.AddDate(0, 0, -1).Format(time.RFC3339)
	for name, test := range map[string]struct {
		state string
		item  object
		check func(*testing.T, billing.StoreSubscription)
	}{
		"free trial": {"SUBSCRIPTION_STATE_ACTIVE", object{"offerPhase": object{"freeTrial": object{}}, "latestSuccessfulOrderId": ""}, func(t *testing.T, s billing.StoreSubscription) {
			require.Equal(t, billing.StoreTrialing, s.Status)
			require.Empty(t, s.Payments)
		}},
		"canceled with days left": {"SUBSCRIPTION_STATE_CANCELED", nil, func(t *testing.T, s billing.StoreSubscription) {
			require.Equal(t, billing.StoreActive, s.Status)
			require.True(t, s.CancelAtPeriodEnd)
		}},
		"canceled and over": {"SUBSCRIPTION_STATE_CANCELED", object{"expiryTime": over}, func(t *testing.T, s billing.StoreSubscription) {
			require.Equal(t, billing.StoreEnded, s.Status)
			require.Equal(t, today.AddDate(0, 0, -1), s.EndedAt)
		}},
		"grace period": {"SUBSCRIPTION_STATE_IN_GRACE_PERIOD", nil, func(t *testing.T, s billing.StoreSubscription) {
			require.Equal(t, billing.StorePastDue, s.Status, "how long the plan goes on is not Google's to say")
		}},
		"failed payment": {"SUBSCRIPTION_STATE_ON_HOLD", nil, func(t *testing.T, s billing.StoreSubscription) {
			require.Equal(t, billing.StorePastDue, s.Status)
		}},
		"paused": {"SUBSCRIPTION_STATE_PAUSED", nil, func(t *testing.T, s billing.StoreSubscription) {
			require.Equal(t, billing.StorePaused, s.Status)
		}},
		"over": {"SUBSCRIPTION_STATE_EXPIRED", object{"expiryTime": over}, func(t *testing.T, s billing.StoreSubscription) {
			require.Equal(t, billing.StoreEnded, s.Status)
			require.False(t, s.Unaccepted)
		}},
		"to be paid in a shop": {"SUBSCRIPTION_STATE_PENDING", nil, func(t *testing.T, s billing.StoreSubscription) {
			require.True(t, s.Pending)
			require.False(t, s.Unaccepted)
			require.Empty(t, s.Payments)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGoogle(t)
			g.purchase["subscriptionState"] = test.state
			g.item(test.item)
			subscription, err := g.Subscription(t.Context(), token, false)
			require.NoError(t, err)
			test.check(t, subscription)
		})
	}
}

func TestMoneyThatWentBackAtGoogle(t *testing.T) {
	g := newGoogle(t)
	back := func(units string, nanos int64, tax string, taxNanos int64) object {
		return object{
			"total": object{"currencyCode": "EUR", "units": units, "nanos": nanos},
			"tax":   object{"currencyCode": "EUR", "units": tax, "nanos": taxNanos},
		}
	}
	g.order["orderHistory"] = object{
		"partialRefundEvents": []any{
			object{"createTime": today.Format(time.RFC3339), "state": "PROCESSED_SUCCESSFULLY", "refundDetails": back("11", 900_000_000, "1", 900_000_000)},
			object{"createTime": today.Add(time.Hour).Format(time.RFC3339), "state": "PENDING", "refundDetails": back("5", 0, "0", 0)},
		},
		"refundEvent": object{"eventTime": today.Add(2 * time.Hour).Format(time.RFC3339), "refundDetails": back("34", 510_000_000, "5", 510_000_000)},
	}
	subscription, err := g.Subscription(t.Context(), token, false)
	require.NoError(t, err)
	require.Len(t, subscription.Payments, 3)
	var left, tax int64
	for _, payment := range subscription.Payments {
		left, tax = left+payment.AmountMinor, tax+payment.TaxMinor
	}
	require.Zero(t, left)
	require.Zero(t, tax)
	for _, refund := range subscription.Payments[1:] {
		require.Equal(t, models.BillingPaymentRefunded, refund.Kind)
		require.Equal(t, "google_GPA.1", refund.ProviderPaymentID)
	}
	require.NotEqual(t, subscription.Payments[1].ID, subscription.Payments[2].ID)
}

func TestATestPurchaseAtGoogleHasNoOrder(t *testing.T) {
	g := newGoogle(t)
	g.purchase["testPurchase"] = object{}
	subscription, err := g.Subscription(t.Context(), token, false)
	require.NoError(t, err)
	require.True(t, subscription.Sandbox)
	require.Empty(t, subscription.Payments)
	require.Len(t, g.asked, 1)
}

// The account may look at subscriptions but not at orders, or Google does not
// have the order yet. The purchase is a purchase all the same.
func TestAnOrderGoogleDoesNotShow(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 410, 429, 500, 503} {
		g := newGoogle(t)
		g.refuses = status
		bought, err := g.Redeem(t.Context(), token)
		require.NoError(t, err, status)
		require.Equal(t, billing.StoreActive, bought.Status)
		require.Equal(t, "7e3fb204-2de4-4ff5-9b54-fc4ba1ab9e6a", bought.PurchaseID)
		require.Empty(t, bought.Payments)
		require.True(t, billing.IsProviderError(bought.Unpriced), "%d is worth another try", status)
		require.True(t, bought.Unaccepted)
		require.True(t, billing.IsProviderError(g.Accept(t.Context(), bought)), "%d says nothing about the purchase", status)

		voided, err := g.ReadNews(t.Context(), googleNews(t, object{"packageName": app, "voidedPurchaseNotification": object{"purchaseToken": token, "orderId": "GPA.1"}}), "Bearer signed")
		require.NoError(t, err, status)
		require.Equal(t, token, voided.SubscriptionID, "the plan ends although the amount is not known")
		require.True(t, billing.IsProviderError(voided.Unpriced))
	}
}

func googleNews(t *testing.T, data object) []byte {
	t.Helper()
	inner, err := json.Marshal(data)
	require.NoError(t, err)
	body, err := json.Marshal(object{"message": object{"data": base64.StdEncoding.EncodeToString(inner)}})
	require.NoError(t, err)
	return body
}

func TestNewsOfGoogle(t *testing.T) {
	g := newGoogle(t)
	news := func(data object) []byte { return googleNews(t, data) }
	renewed := news(object{"packageName": app, "subscriptionNotification": object{"notificationType": 2, "purchaseToken": token}})
	read, err := g.ReadNews(t.Context(), renewed, "Bearer signed")
	require.NoError(t, err)
	require.Equal(t, token, read.SubscriptionID)

	voided, err := g.ReadNews(t.Context(), news(object{"packageName": app, "voidedPurchaseNotification": object{"purchaseToken": token, "orderId": "GPA.1"}}), "Bearer signed")
	require.NoError(t, err)
	require.Len(t, voided.Payments, 1)

	test, err := g.ReadNews(t.Context(), news(object{"packageName": app, "testNotification": object{}}), "Bearer signed")
	require.NoError(t, err)
	require.Empty(t, test.SubscriptionID)

	for name, try := range map[string]struct {
		body []byte
		sent string
	}{
		"nobody signed in": {renewed, ""}, "a wrong signature": {renewed, "Bearer made-up"},
		"another app": {news(object{"packageName": "com.somebody.else"}), "Bearer signed"}, "no message": {[]byte("?"), "Bearer signed"},
	} {
		_, err := g.ReadNews(t.Context(), try.body, try.sent)
		require.ErrorIs(t, err, billing.ErrStoreProof, name)
	}
	g.config.NewsEmail = "somebody@else.example"
	_, err = g.ReadNews(t.Context(), renewed, "Bearer signed")
	require.ErrorIs(t, err, billing.ErrStoreProof)
}

func TestGooglesAnswers(t *testing.T) {
	g := newGoogle(t)
	_, err := g.Redeem(t.Context(), "made up")
	require.ErrorIs(t, err, billing.ErrStoreProof)
	_, err = g.Redeem(t.Context(), " ")
	require.ErrorIs(t, err, billing.ErrStoreProof)
	for _, gone := range []string{"gone", "expired-long-ago"} {
		_, err = g.Subscription(t.Context(), gone, false)
		require.ErrorIs(t, err, billing.ErrStoreSubscriptionGone, gone)
	}
	_, err = g.Subscription(t.Context(), "malformed", false)
	require.ErrorIs(t, err, billing.ErrStoreProof, "that is no token, and says nothing about one that was")
	_, err = g.Subscription(t.Context(), "busy", false)
	require.True(t, billing.IsProviderError(err), "worth another try")
	require.NotContains(t, err.Error(), "busy", "a purchase is nobody's business")
}

func TestGooglePlayIsSetUpAsAWhole(t *testing.T) {
	require.False(t, Config{}.Configured())
	_, err := New(Config{Package: app, ServiceAccount: "very secret"})
	require.ErrorContains(t, err, "notifications")
	_, err = New(Config{Package: app, ServiceAccount: "very secret", NewsAudience: "a", NewsEmail: "e"})
	require.Error(t, err)
	require.NotContains(t, err.Error(), "secret")
}
