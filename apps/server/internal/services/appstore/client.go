package appstore

import (
	"context"
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/billing"
)

const (
	productionURL  = "https://api.storekit.apple.com"
	sandboxURL     = "https://api.storekit-sandbox.apple.com"
	audience       = "appstoreconnect-v1"
	trialAudience  = "introductory-offer-eligibility"
	tokenLife      = 5 * time.Minute
	requestTimeout = 20 * time.Second
	maxAnswer      = 1 << 20

	environmentProduction = "Production"
	environmentSandbox    = "Sandbox"
)

// Config is the key for the App Store Server API, from App Store Connect
// (Users and Access, Integrations, In-App Purchase), and the app it is for.
type Config struct {
	PrivateKey string
	KeyID      string
	IssuerID   string
	BundleID   string
}

// Configured reports whether anything of it is set.
func (c Config) Configured() bool {
	return strings.TrimSpace(c.PrivateKey+c.KeyID+c.IssuerID+c.BundleID) != ""
}

// Client is the App Store as billing.Store asks it.
type Client struct {
	config     Config
	key        *ecdsa.PrivateKey
	root       *x509.Certificate
	http       *http.Client
	now        func() time.Time
	production string
	sandbox    string
	offerOf    func(productID string) (billing.Offer, bool)
}

// New reads the key. No error quotes it.
func New(config Config) (*Client, error) {
	if config.KeyID == "" || config.IssuerID == "" || config.BundleID == "" {
		return nil, errors.New("the App Store needs a key ID, an issuer ID and a bundle ID")
	}
	key, err := jwt.ParseECPrivateKeyFromPEM([]byte(strings.ReplaceAll(config.PrivateKey, `\n`, "\n")))
	if err != nil {
		return nil, errors.New("the App Store key must be the .p8 file from App Store Connect")
	}
	root, err := appleRoot()
	if err != nil {
		return nil, err
	}
	return &Client{
		config: config, key: key, root: root, http: &http.Client{Timeout: requestTimeout},
		now:        func() time.Time { return time.Now().UTC() },
		production: productionURL, sandbox: sandboxURL, offerOf: billing.StoreOffer,
	}, nil
}

// transaction is one payment for a subscription, as Apple signs it.
// https://developer.apple.com/documentation/appstoreserverapi/jwstransactiondecodedpayload
type transaction struct {
	TransactionID         string       `json:"transactionId"`
	OriginalTransactionID string       `json:"originalTransactionId"`
	BundleID              string       `json:"bundleId"`
	ProductID             string       `json:"productId"`
	Environment           string       `json:"environment"`
	AppAccountToken       string       `json:"appAccountToken"`
	AppTransactionID      string       `json:"appTransactionId"`
	PurchaseDate          milliseconds `json:"purchaseDate"`
	ExpiresDate           milliseconds `json:"expiresDate"`
	OfferDiscountType     string       `json:"offerDiscountType"`
	// Price is in thousandths of the currency's unit, for one.
	Price          int64        `json:"price"`
	Currency       string       `json:"currency"`
	RevocationDate milliseconds `json:"revocationDate"`
	// RevocationPercentage is in thousandths of a percent. It is absent when
	// all of it went back.
	RevocationPercentage *int64 `json:"revocationPercentage"`
}

// renewal is what happens to a subscription next.
// https://developer.apple.com/documentation/appstoreserverapi/jwsrenewalinfodecodedpayload
type renewal struct {
	AutoRenewStatus    int          `json:"autoRenewStatus"`
	AutoRenewProductID string       `json:"autoRenewProductId"`
	RenewalDate        milliseconds `json:"renewalDate"`
	RenewalPrice       int64        `json:"renewalPrice"`
	Currency           string       `json:"currency"`
}

// The states of a subscription.
// https://developer.apple.com/documentation/appstoreserverapi/status
const (
	stateActive       = 1
	stateExpired      = 2
	stateBillingRetry = 3
	stateGracePeriod  = 4
	stateRevoked      = 5
)

// Redeem reads a signed transaction the app got, and asks Apple for the
// subscription it belongs to.
func (c *Client) Redeem(ctx context.Context, proof string) (billing.StoreSubscription, error) {
	bought, err := c.transaction(strings.TrimSpace(proof))
	if err != nil {
		return billing.StoreSubscription{}, err
	}
	return c.Subscription(ctx, bought.OriginalTransactionID, bought.Environment == environmentSandbox)
}

func (c *Client) transaction(signed string) (transaction, error) {
	var read transaction
	if err := open(c.root, signed, &read); err != nil {
		return read, fmt.Errorf("%w: %w", billing.ErrStoreProof, err)
	}
	if read.BundleID != c.config.BundleID || read.OriginalTransactionID == "" ||
		(read.Environment != environmentProduction && read.Environment != environmentSandbox) {
		return read, fmt.Errorf("%w: it is of another app", billing.ErrStoreProof)
	}
	return read, nil
}

// Subscription asks Apple for a subscription.
// https://developer.apple.com/documentation/appstoreserverapi/get-v1-subscriptions-_transactionid_
func (c *Client) Subscription(ctx context.Context, subscriptionID string, sandbox bool) (billing.StoreSubscription, error) {
	asked := c.now()
	var answer struct {
		Data []struct {
			LastTransactions []struct {
				OriginalTransactionID string `json:"originalTransactionId"`
				Status                int    `json:"status"`
				SignedTransactionInfo string `json:"signedTransactionInfo"`
				SignedRenewalInfo     string `json:"signedRenewalInfo"`
			} `json:"lastTransactions"`
		} `json:"data"`
	}
	if err := c.ask(ctx, sandbox, "/inApps/v1/subscriptions/"+url.PathEscape(subscriptionID), &answer); err != nil {
		return billing.StoreSubscription{}, err
	}
	for _, group := range answer.Data {
		for _, last := range group.LastTransactions {
			if last.OriginalTransactionID != subscriptionID {
				continue
			}
			bought, err := c.transaction(last.SignedTransactionInfo)
			if err != nil {
				return billing.StoreSubscription{}, err
			}
			var next renewal
			if last.SignedRenewalInfo != "" {
				if err := open(c.root, last.SignedRenewalInfo, &next); err != nil {
					return billing.StoreSubscription{}, fmt.Errorf("%w: %w", billing.ErrStoreProof, err)
				}
			}
			return c.subscription(last.Status, bought, next, asked), nil
		}
	}
	return billing.StoreSubscription{}, billing.ErrStoreSubscriptionGone
}

func (c *Client) subscription(status int, bought transaction, next renewal, asked time.Time) billing.StoreSubscription {
	out := billing.StoreSubscription{
		PurchaseID: bought.AppAccountToken, Customer: bought.AppTransactionID, Sandbox: bought.Environment == environmentSandbox,
	}
	out.ID, out.ProductID, out.UpdatedAt = bought.OriginalTransactionID, bought.ProductID, asked
	out.Offer, out.OfferKnown = c.offerOf(bought.ProductID)
	out.PeriodEnd = bought.ExpiresDate.time()
	switch status {
	case stateActive:
		out.Status = billing.StoreActive
		if bought.OfferDiscountType == "FREE_TRIAL" {
			out.Status = billing.StoreTrialing
		}
	case stateGracePeriod, stateBillingRetry:
		// A payment failed and Apple tries again. The period that was paid for
		// ended when it was due.
		out.Status, out.FailedAt = billing.StorePastDue, out.PeriodEnd
	case stateRevoked:
		out.Status, out.EndedAt = billing.StoreEnded, bought.RevocationDate.time()
	default:
		out.Status, out.EndedAt = billing.StoreEnded, bought.ExpiresDate.time()
	}
	renews := next.AutoRenewStatus == 1
	if status == stateActive || out.Status == billing.StorePastDue {
		out.CancelAtPeriodEnd = !renews
	}
	if status == stateActive && renews {
		out.Next = billing.Charge{
			Amount: billing.MinorUnits(next.RenewalPrice, next.Currency), Currency: next.Currency, At: out.PeriodEnd,
		}
	}
	out.Payments = payments(bought, out.Offer)
	return out
}

// payments are the money of one transaction: what was paid, and what went back.
// Apple names neither its commission nor the tax in it.
func payments(bought transaction, offer billing.Offer) []models.BillingPayment {
	amount := billing.MinorUnits(bought.Price, bought.Currency)
	if amount == 0 {
		return nil
	}
	paid := models.BillingPayment{
		ID: "apple_" + bought.TransactionID, Kind: models.BillingPaymentReceived,
		PlanID: offer.PlanID, BillingPeriod: offer.BillingPeriod,
		Currency: bought.Currency, AmountMinor: amount, PaidAt: bought.PurchaseDate.time(),
	}
	if bought.RevocationDate == 0 {
		return []models.BillingPayment{paid}
	}
	refund := paid
	refund.ID, refund.Kind = paid.ID+"_refund", models.BillingPaymentRefunded
	refund.ProviderPaymentID, refund.PaidAt = paid.ID, bought.RevocationDate.time()
	refund.AmountMinor = -amount
	if bought.RevocationPercentage != nil {
		refund.AmountMinor = -amount * *bought.RevocationPercentage / 100_000
	}
	return []models.BillingPayment{paid, refund}
}

// WithoutTrial signs that a customer gets no free trial of a product. The app
// hands it to StoreKit with the purchase. customer is the app transaction's ID
// or a transaction's; without one Apple would refuse the purchase. Apple also
// refuses a signature that has an expiry.
// https://developer.apple.com/documentation/storekit/generating-jws-to-sign-app-store-requests
func (c *Client) WithoutTrial(productID, customer string) (string, error) {
	if customer == "" {
		return "", nil
	}
	return c.signClaims(jwt.MapClaims{
		"iss": c.config.IssuerID, "iat": c.now().Unix(), "aud": trialAudience, "bid": c.config.BundleID,
		"nonce": uuid.NewString(), "productId": productID, "allowIntroductoryOffer": false, "transactionId": customer,
	})
}

// Accept has nothing to do: Apple does not wait for an answer.
func (c *Client) Accept(context.Context, billing.StoreSubscription) error { return nil }

// ReadNews opens an App Store Server Notification, version 2.
// https://developer.apple.com/documentation/appstoreservernotifications/responsebodyv2
func (c *Client) ReadNews(_ context.Context, body []byte, _ string) (billing.StoreNews, error) {
	var envelope struct {
		SignedPayload string `json:"signedPayload"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return billing.StoreNews{}, billing.ErrStoreProof
	}
	var notification struct {
		Data struct {
			BundleID              string `json:"bundleId"`
			SignedTransactionInfo string `json:"signedTransactionInfo"`
		} `json:"data"`
	}
	if err := open(c.root, envelope.SignedPayload, &notification); err != nil {
		return billing.StoreNews{}, fmt.Errorf("%w: %w", billing.ErrStoreProof, err)
	}
	// A test notification, or one that is about no purchase.
	if notification.Data.SignedTransactionInfo == "" {
		return billing.StoreNews{}, nil
	}
	bought, err := c.transaction(notification.Data.SignedTransactionInfo)
	if err != nil {
		return billing.StoreNews{}, err
	}
	offer, _ := c.offerOf(bought.ProductID)
	return billing.StoreNews{
		SubscriptionID: bought.OriginalTransactionID, Sandbox: bought.Environment == environmentSandbox,
		Payments: payments(bought, offer),
	}, nil
}

func (c *Client) signClaims(claims jwt.MapClaims) (string, error) {
	token := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
	token.Header["kid"] = c.config.KeyID
	signed, err := token.SignedString(c.key)
	if err != nil {
		return "", errors.New("signing for the App Store")
	}
	return signed, nil
}

// What Apple answers when it does not know the customer or the subscription.
// Its other answers of this kind ask for another try or are about the app.
// https://developer.apple.com/documentation/appstoreserverapi/error-codes
const (
	unknownAccount             = 4040001
	unknownOriginalTransaction = 4040005
	unknownTransaction         = 4040010
)

func (c *Client) ask(ctx context.Context, sandbox bool, path string, answer any) error {
	now := c.now()
	bearer, err := c.signClaims(jwt.MapClaims{
		"iss": c.config.IssuerID, "iat": now.Unix(), "exp": now.Add(tokenLife).Unix(),
		"aud": audience, "bid": c.config.BundleID,
	})
	if err != nil {
		return err
	}
	base := c.production
	if sandbox {
		base = c.sandbox
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+bearer)
	response, err := c.http.Do(request)
	if err != nil {
		return billing.StoreProviderError("the App Store could not be reached")
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxAnswer))
	if err != nil {
		return billing.StoreProviderError("reading the App Store's answer")
	}
	if response.StatusCode == http.StatusOK {
		if err := json.Unmarshal(body, answer); err != nil {
			return billing.StoreProviderError("the App Store's answer is not readable")
		}
		return nil
	}
	var problem struct {
		ErrorCode int64 `json:"errorCode"`
	}
	_ = json.Unmarshal(body, &problem)
	switch problem.ErrorCode {
	case unknownAccount, unknownOriginalTransaction, unknownTransaction:
		return billing.ErrStoreSubscriptionGone
	}
	return billing.StoreProviderError("the App Store answered %d (%d)", response.StatusCode, problem.ErrorCode)
}
