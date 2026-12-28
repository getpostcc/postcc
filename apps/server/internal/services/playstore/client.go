// Package playstore asks Google Play about the subscriptions that PostCC's
// Android app sells, and reads what Google Play tells the server (PostCC).
//
// Nothing here believes a phone: it hands over a purchase token, and Google is
// asked what the token stands for.
//
// Google's documentation, read 2026-12-28:
// https://developers.google.com/android-publisher/api-ref/rest/v3/purchases.subscriptionsv2,
// https://developers.google.com/android-publisher/api-ref/rest/v3/orders and
// https://developer.android.com/google/play/billing/rtdn-reference.
package playstore

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/billing"
	"github.com/openpost/backend/internal/services/googleaccount"
)

const (
	apiURL         = "https://androidpublisher.googleapis.com"
	scope          = "https://www.googleapis.com/auth/androidpublisher"
	googleIssuer   = "https://accounts.google.com"
	googleKeys     = "https://www.googleapis.com/oauth2/v3/certs"
	requestTimeout = 20 * time.Second
	maxAnswer      = 1 << 20
)

// Config is the service account that may look at the app's purchases, and how
// Google signs its notifications.
type Config struct {
	// ServiceAccount is the JSON key of a service account with the right to see
	// orders and to manage subscriptions in the Play Console.
	ServiceAccount string
	// Package is the app's application ID.
	Package string
	// NewsAudience and NewsEmail are the audience and the service account set
	// for the Pub/Sub subscription that pushes the notifications.
	NewsAudience string
	NewsEmail    string
}

// Configured reports whether anything is set for Google Play.
func (c Config) Configured() bool {
	return c.ServiceAccount != "" || c.Package != "" || c.NewsAudience != "" || c.NewsEmail != ""
}

// Client is Google Play as billing.Store asks it.
type Client struct {
	config  Config
	base    string
	http    *http.Client
	now     func() time.Time
	offerOf func(productID string) (billing.Offer, bool)
	// verify checks who sent a notification.
	verify func(ctx context.Context, token string) (email string, verified bool, err error)
}

// New reads the service account's key.
func New(config Config) (*Client, error) {
	if config.Package == "" || config.NewsAudience == "" || config.NewsEmail == "" {
		return nil, errors.New("the app's package name, and the audience and the email of its notifications, are needed for Google Play")
	}
	client, _, err := googleaccount.Client(config.ServiceAccount, scope, requestTimeout)
	if err != nil {
		return nil, err
	}
	keys := oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), &http.Client{Timeout: requestTimeout}), googleKeys)
	verifier := oidc.NewVerifier(googleIssuer, keys, &oidc.Config{ClientID: config.NewsAudience})
	return &Client{
		config: config, base: apiURL, http: client,
		now: func() time.Time { return time.Now().UTC() }, offerOf: billing.StoreOffer,
		verify: func(ctx context.Context, token string) (string, bool, error) {
			signed, err := verifier.Verify(ctx, token)
			if err != nil {
				return "", false, err
			}
			var claims struct {
				Email         string `json:"email"`
				EmailVerified bool   `json:"email_verified"`
			}
			if err := signed.Claims(&claims); err != nil {
				return "", false, err
			}
			return claims.Email, claims.EmailVerified, nil
		},
	}, nil
}

type money struct {
	CurrencyCode string `json:"currencyCode"`
	Units        string `json:"units"`
	Nanos        int64  `json:"nanos"`
}

func (m money) minor() int64 {
	units, _ := strconv.ParseInt(m.Units, 10, 64)
	return billing.MinorUnits(units*1000+m.Nanos/1_000_000, m.CurrencyCode)
}

type purchase struct {
	SubscriptionState    string    `json:"subscriptionState"`
	LatestOrderID        string    `json:"latestOrderId"`
	LinkedPurchaseToken  string    `json:"linkedPurchaseToken"`
	AcknowledgementState string    `json:"acknowledgementState"`
	TestPurchase         *struct{} `json:"testPurchase"`
	Identifiers          struct {
		ObfuscatedAccountID string `json:"obfuscatedExternalAccountId"`
	} `json:"externalAccountIdentifiers"`
	LineItems []lineItem `json:"lineItems"`
}

type lineItem struct {
	ProductID               string    `json:"productId"`
	ExpiryTime              time.Time `json:"expiryTime"`
	LatestSuccessfulOrderID string    `json:"latestSuccessfulOrderId"`
	AutoRenewingPlan        *struct {
		AutoRenewEnabled bool  `json:"autoRenewEnabled"`
		RecurringPrice   money `json:"recurringPrice"`
	} `json:"autoRenewingPlan"`
	OfferPhase struct {
		FreeTrial *struct{} `json:"freeTrial"`
	} `json:"offerPhase"`
}

// Redeem asks Google what a purchase token stands for.
func (c *Client) Redeem(ctx context.Context, proof string) (billing.StoreSubscription, error) {
	subscription, err := c.Subscription(ctx, strings.TrimSpace(proof), false)
	if errors.Is(err, billing.ErrStoreSubscriptionGone) {
		err = billing.ErrStoreProof
	}
	return subscription, err
}

// Subscription asks Google for a subscription. Its ID is the purchase token,
// which names test purchases and real ones alike.
func (c *Client) Subscription(ctx context.Context, token string, _ bool) (billing.StoreSubscription, error) {
	if token == "" {
		return billing.StoreSubscription{}, billing.ErrStoreProof
	}
	asked := c.now()
	var bought purchase
	if err := c.ask(ctx, http.MethodGet, "purchases/subscriptionsv2/tokens/"+url.PathEscape(token), nil, &bought); err != nil {
		return billing.StoreSubscription{}, aboutPurchase(err)
	}
	if len(bought.LineItems) != 1 {
		return billing.StoreSubscription{}, fmt.Errorf("%w: it holds %d products", billing.ErrStoreProduct, len(bought.LineItems))
	}
	out := c.subscription(token, bought, asked)
	if out.Pending || out.Sandbox {
		return out, nil
	}
	if orderID := bought.LineItems[0].LatestSuccessfulOrderID; orderID != "" {
		out.Payments, out.Unpriced = c.payments(ctx, orderID, out.Offer)
	}
	return out, nil
}

// aboutPurchase reads what Google's answer says about the purchase that was
// asked for. The same answer to another question says nothing about it: an
// order that is not found is one the account may not see, or not there yet.
func aboutPurchase(err error) error {
	var status answered
	if !errors.As(err, &status) {
		return err
	}
	switch int(status) {
	case http.StatusNotFound, http.StatusGone:
		return billing.ErrStoreSubscriptionGone
	case http.StatusBadRequest:
		return billing.ErrStoreProof
	}
	return err
}

func (c *Client) subscription(token string, bought purchase, asked time.Time) billing.StoreSubscription {
	item := bought.LineItems[0]
	out := billing.StoreSubscription{
		PurchaseID: bought.Identifiers.ObfuscatedAccountID, Replaces: bought.LinkedPurchaseToken,
		Sandbox: bought.TestPurchase != nil,
	}
	out.ID, out.ProductID, out.UpdatedAt, out.PeriodEnd = token, item.ProductID, asked, item.ExpiryTime.UTC()
	out.Offer, out.OfferKnown = c.offerOf(item.ProductID)
	renews := item.AutoRenewingPlan != nil && item.AutoRenewingPlan.AutoRenewEnabled
	running := billing.StoreActive
	if item.OfferPhase.FreeTrial != nil {
		running = billing.StoreTrialing
	}
	switch bought.SubscriptionState {
	case "SUBSCRIPTION_STATE_ACTIVE":
		out.Status, out.CancelAtPeriodEnd = running, !renews
		if renews {
			price := item.AutoRenewingPlan.RecurringPrice
			out.Next = billing.Charge{Amount: price.minor(), Currency: price.CurrencyCode, At: out.PeriodEnd}
		}
	case "SUBSCRIPTION_STATE_CANCELED":
		// Canceled for the end of what was paid for.
		out.Status, out.CancelAtPeriodEnd = running, true
		if !out.PeriodEnd.After(asked) {
			out.Status, out.CancelAtPeriodEnd, out.EndedAt = billing.StoreEnded, false, out.PeriodEnd
		}
	case "SUBSCRIPTION_STATE_IN_GRACE_PERIOD", "SUBSCRIPTION_STATE_ON_HOLD":
		// A payment failed and Google tries again. It tells so at once but not
		// since when, so the first time we hear of it counts.
		out.Status = billing.StorePastDue
	case "SUBSCRIPTION_STATE_PAUSED":
		out.Status = billing.StorePaused
	case "SUBSCRIPTION_STATE_EXPIRED":
		out.Status, out.EndedAt = billing.StoreEnded, out.PeriodEnd
	default:
		// Not paid for yet, or never.
		out.Pending = true
	}
	out.Unaccepted = !out.Pending && out.Status != billing.StoreEnded && bought.AcknowledgementState == "ACKNOWLEDGEMENT_STATE_PENDING"
	return out
}

type refunded struct {
	Total money `json:"total"`
	Tax   money `json:"tax"`
}

type order struct {
	CreateTime time.Time `json:"createTime"`
	Total      money     `json:"total"`
	Tax        money     `json:"tax"`
	Revenue    money     `json:"developerRevenueInBuyerCurrency"`
	History    struct {
		PartialRefundEvents []struct {
			CreateTime    time.Time `json:"createTime"`
			State         string    `json:"state"`
			RefundDetails refunded  `json:"refundDetails"`
		} `json:"partialRefundEvents"`
		RefundEvent *struct {
			EventTime     time.Time `json:"eventTime"`
			RefundDetails refunded  `json:"refundDetails"`
		} `json:"refundEvent"`
	} `json:"orderHistory"`
}

// payments are the money of one order: what was paid, and what went back.
func (c *Client) payments(ctx context.Context, orderID string, offer billing.Offer) ([]models.BillingPayment, error) {
	var sold order
	if err := c.ask(ctx, http.MethodGet, "orders/"+url.PathEscape(orderID), nil, &sold); err != nil {
		return nil, err
	}
	total, tax := sold.Total.minor(), sold.Tax.minor()
	if total == 0 {
		return nil, nil
	}
	paid := models.BillingPayment{
		ID: "google_" + orderID, Kind: models.BillingPaymentReceived,
		PlanID: offer.PlanID, BillingPeriod: offer.BillingPeriod,
		Currency: sold.Total.CurrencyCode, AmountMinor: total - tax, TaxMinor: tax, PaidAt: sold.CreateTime.UTC(),
	}
	out := []models.BillingPayment{paid}
	refund := func(id string, back refunded, at time.Time) {
		given := paid
		given.ID, given.Kind, given.ProviderPaymentID = paid.ID+"_refund"+id, models.BillingPaymentRefunded, paid.ID
		given.TaxMinor, given.PaidAt = -back.Tax.minor(), at.UTC()
		given.AmountMinor = -back.Total.minor() - given.TaxMinor
		out = append(out, given)
	}
	for _, part := range sold.History.PartialRefundEvents {
		if part.State == "PROCESSED_SUCCESSFULLY" {
			refund("_"+strconv.FormatInt(part.CreateTime.Unix(), 10), part.RefundDetails, part.CreateTime)
		}
	}
	if whole := sold.History.RefundEvent; whole != nil {
		refund("", whole.RefundDetails, whole.EventTime)
	}
	// Refunds are deducted from the revenue, so the commission can only be read
	// off an order nothing went back of.
	if revenue := sold.Revenue.minor(); revenue > 0 && len(out) == 1 {
		out[0].FeeMinor = max(0, total-tax-revenue)
	}
	return out, nil
}

// Accept tells Google that the plan was given. Google pays back a purchase
// nobody accepted within three days.
func (c *Client) Accept(ctx context.Context, subscription billing.StoreSubscription) error {
	path := "purchases/subscriptions/" + url.PathEscape(subscription.ProductID) + "/tokens/" + url.PathEscape(subscription.ID) + ":acknowledge"
	return c.ask(ctx, http.MethodPost, path, map[string]any{}, nil)
}

// WithoutTrial has nothing to sign: at Google the app chooses the offer it
// buys, and buys the base plan without one.
func (c *Client) WithoutTrial(string, string) (string, error) { return "", nil }

// ReadNews opens a real-time developer notification that Pub/Sub pushed.
func (c *Client) ReadNews(ctx context.Context, body []byte, authorization string) (billing.StoreNews, error) {
	token, found := strings.CutPrefix(authorization, "Bearer ")
	if !found || c.config.NewsAudience == "" || c.config.NewsEmail == "" {
		return billing.StoreNews{}, billing.ErrStoreProof
	}
	email, verified, err := c.verify(ctx, token)
	if err != nil || !verified || !strings.EqualFold(email, c.config.NewsEmail) {
		return billing.StoreNews{}, fmt.Errorf("%w: Google did not send it", billing.ErrStoreProof)
	}
	var push struct {
		Message struct {
			Data string `json:"data"`
		} `json:"message"`
	}
	if err := json.Unmarshal(body, &push); err != nil {
		return billing.StoreNews{}, billing.ErrStoreProof
	}
	data, err := base64.StdEncoding.DecodeString(push.Message.Data)
	if err != nil {
		return billing.StoreNews{}, billing.ErrStoreProof
	}
	var news struct {
		PackageName              string `json:"packageName"`
		SubscriptionNotification *struct {
			PurchaseToken string `json:"purchaseToken"`
		} `json:"subscriptionNotification"`
		VoidedPurchaseNotification *struct {
			PurchaseToken string `json:"purchaseToken"`
			OrderID       string `json:"orderId"`
		} `json:"voidedPurchaseNotification"`
	}
	if err := json.Unmarshal(data, &news); err != nil || news.PackageName != c.config.Package {
		return billing.StoreNews{}, fmt.Errorf("%w: it is of another app", billing.ErrStoreProof)
	}
	switch {
	case news.SubscriptionNotification != nil:
		return billing.StoreNews{SubscriptionID: news.SubscriptionNotification.PurchaseToken}, nil
	case news.VoidedPurchaseNotification != nil:
		// The refunded order may be an earlier one than the latest.
		payments, err := c.payments(ctx, news.VoidedPurchaseNotification.OrderID, billing.Offer{})
		return billing.StoreNews{
			SubscriptionID: news.VoidedPurchaseNotification.PurchaseToken, Payments: payments, Unpriced: err,
		}, nil
	}
	return billing.StoreNews{}, nil
}

// answered is the status Google refused a request with.
type answered int

func (a answered) Error() string { return strconv.Itoa(int(a)) }

func (c *Client) ask(ctx context.Context, method, path string, send, answer any) error {
	var body io.Reader
	if send != nil {
		encoded, err := json.Marshal(send)
		if err != nil {
			return err
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method,
		c.base+"/androidpublisher/v3/applications/"+url.PathEscape(c.config.Package)+"/"+path, body)
	if err != nil {
		return errors.New("building a request to Google Play")
	}
	if send != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	// Errors of the HTTP client quote the address, and with it the purchase.
	response, err := c.http.Do(request)
	if err != nil {
		var denied *oauth2.RetrieveError
		if errors.As(err, &denied) {
			return billing.StoreProviderError("Google refused the service account")
		}
		return billing.StoreProviderError("Google Play could not be reached")
	}
	defer response.Body.Close()
	read, err := io.ReadAll(io.LimitReader(response.Body, maxAnswer))
	if err != nil {
		return billing.StoreProviderError("reading Google Play's answer")
	}
	if response.StatusCode >= 300 {
		return billing.StoreProviderError("Google Play answered %w", answered(response.StatusCode))
	}
	if answer == nil {
		return nil
	}
	if err := json.Unmarshal(read, answer); err != nil {
		return billing.StoreProviderError("Google Play's answer is not readable")
	}
	return nil
}
