package appstore

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/billing"
	"github.com/stretchr/testify/require"
)

const (
	bundle  = "com.getpostcc.app"
	product = "com.getpostcc.app.pro.monthly"
)

var today = time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC)

// signer signs like Apple, with a chain of three certificates of its own.
type signer struct {
	t     *testing.T
	root  *x509.Certificate
	key   *ecdsa.PrivateKey
	chain []string
}

// newSigner makes the chain. oids are what the signing certificate and the one
// above it carry.
func newSigner(t *testing.T, leafOID, issuerOID asn1.ObjectIdentifier) *signer {
	t.Helper()
	made := &signer{t: t}
	var parent *x509.Certificate
	var parentKey *ecdsa.PrivateKey
	for depth, oid := range []asn1.ObjectIdentifier{{1, 2, 3}, issuerOID, leafOID} {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)
		template := &x509.Certificate{
			SerialNumber: big.NewInt(int64(depth) + 1), Subject: pkix.Name{CommonName: "test"},
			NotBefore: today.AddDate(-1, 0, 0), NotAfter: today.AddDate(1, 0, 0),
			IsCA: depth < 2, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
			ExtraExtensions: []pkix.Extension{{Id: oid, Value: []byte{5, 0}}},
		}
		if parent == nil {
			parent, parentKey = template, key
		}
		encoded, err := x509.CreateCertificate(rand.Reader, template, parent, &key.PublicKey, parentKey)
		require.NoError(t, err)
		certificate, err := x509.ParseCertificate(encoded)
		require.NoError(t, err)
		if depth == 0 {
			made.root = certificate
		}
		parent, parentKey, made.key = certificate, key, key
		made.chain = append([]string{base64.StdEncoding.EncodeToString(encoded)}, made.chain...)
	}
	return made
}

func (s *signer) sign(payload map[string]any) string {
	s.t.Helper()
	claims := jwt.MapClaims{"signedDate": today.UnixMilli()}
	for name, value := range payload {
		claims[name] = value
	}
	token := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
	token.Header["x5c"] = s.chain
	signed, err := token.SignedString(s.key)
	require.NoError(s.t, err)
	return signed
}

func (s *signer) transaction(change map[string]any) string {
	payload := map[string]any{
		"transactionId": "2000", "originalTransactionId": "1000", "bundleId": bundle, "productId": product,
		"environment": "Production", "appAccountToken": "7e3fb204-2de4-4ff5-9b54-fc4ba1ab9e6a",
		"appTransactionId": "apple-id-1",
		"purchaseDate":     today.UnixMilli(), "expiresDate": today.AddDate(0, 1, 0).UnixMilli(),
		"price": 39_000, "currency": "USD",
	}
	for name, value := range change {
		payload[name] = value
	}
	return s.sign(payload)
}

// apple is a client that asks a made-up App Store.
type apple struct {
	*Client
	*signer
	// answer is what the App Store has for the subscription; asked is where it
	// was asked.
	status      int
	transaction map[string]any
	renewal     map[string]any
	asked       []string
}

func newApple(t *testing.T) *apple {
	t.Helper()
	a := &apple{signer: newSigner(t, signsForAppStore, issuesForApple), status: stateActive, renewal: map[string]any{
		"autoRenewStatus": 1, "autoRenewProductId": product, "renewalPrice": 39_000, "currency": "USD",
	}}
	server := func(name string) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			a.asked = append(a.asked, name+r.URL.Path)
			signedIn := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			claims := jwt.MapClaims{}
			_, err := jwt.ParseWithClaims(signedIn, claims, func(*jwt.Token) (any, error) { return &a.Client.key.PublicKey, nil }, jwt.WithTimeFunc(func() time.Time { return today }))
			if err != nil || claims["bid"] != bundle || claims["iss"] != "issuer" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if !strings.HasSuffix(r.URL.Path, "/1000") {
				w.WriteHeader(http.StatusNotFound)
				code, _ := strconv.Atoi(r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:])
				_ = json.NewEncoder(w).Encode(map[string]any{"errorCode": code, "errorMessage": "not found"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"lastTransactions": []any{map[string]any{
				"originalTransactionId": "1000", "status": a.status,
				"signedTransactionInfo": a.signer.transaction(a.transaction), "signedRenewalInfo": a.sign(a.renewal),
			}}}}})
		}))
		t.Cleanup(s.Close)
		return s.URL
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	encoded, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	a.Client, err = New(Config{
		// One line, as an environment file holds it.
		PrivateKey: strings.ReplaceAll(string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encoded})), "\n", `\n`),
		KeyID:      "KEY", IssuerID: "issuer", BundleID: bundle,
	})
	require.NoError(t, err)
	a.Client.root, a.now = a.signer.root, func() time.Time { return today }
	a.production, a.sandbox = server("production"), server("sandbox")
	return a
}

func TestAPurchaseIsReadFromApple(t *testing.T) {
	a := newApple(t)
	bought, err := a.Redeem(t.Context(), a.signer.transaction(nil))
	require.NoError(t, err)
	require.Equal(t, []string{"production/inApps/v1/subscriptions/1000"}, a.asked)
	require.Equal(t, "1000", bought.ID)
	require.Equal(t, "7e3fb204-2de4-4ff5-9b54-fc4ba1ab9e6a", bought.PurchaseID)
	require.Equal(t, "apple-id-1", bought.Customer)
	require.Equal(t, billing.StoreActive, bought.Status)
	require.True(t, bought.OfferKnown)
	require.Equal(t, billing.Offer{PlanID: "team", BillingPeriod: "monthly"}, bought.Offer)
	require.Equal(t, today.AddDate(0, 1, 0), bought.PeriodEnd)
	require.False(t, bought.CancelAtPeriodEnd)
	require.Equal(t, billing.Charge{Amount: 3900, Currency: "USD", At: today.AddDate(0, 1, 0)}, bought.Next)
	require.Len(t, bought.Payments, 1)
	require.Equal(t, "apple_2000", bought.Payments[0].ID)
	require.Equal(t, int64(3900), bought.Payments[0].AmountMinor)
}

func TestTheStatesOfASubscriptionAtApple(t *testing.T) {
	for name, test := range map[string]struct {
		status      int
		transaction map[string]any
		renewal     map[string]any
		check       func(*testing.T, billing.StoreSubscription)
	}{
		"free trial": {stateActive, map[string]any{"offerDiscountType": "FREE_TRIAL", "price": 0}, nil, func(t *testing.T, s billing.StoreSubscription) {
			require.Equal(t, billing.StoreTrialing, s.Status)
			require.Empty(t, s.Payments)
			require.Equal(t, int64(3900), s.Next.Amount)
		}},
		"canceled": {stateActive, nil, map[string]any{"autoRenewStatus": 0}, func(t *testing.T, s billing.StoreSubscription) {
			require.Equal(t, billing.StoreActive, s.Status)
			require.True(t, s.CancelAtPeriodEnd)
			require.Zero(t, s.Next)
		}},
		"grace period": {stateGracePeriod, nil, map[string]any{"gracePeriodExpiresDate": today.AddDate(0, 1, 16).UnixMilli()}, func(t *testing.T, s billing.StoreSubscription) {
			require.Equal(t, billing.StorePastDue, s.Status, "how long the plan goes on is not Apple's to say")
			require.Equal(t, today.AddDate(0, 1, 0), s.FailedAt)
			require.False(t, s.CancelAtPeriodEnd)
			require.Zero(t, s.Next)
		}},
		"failed payment": {stateBillingRetry, nil, nil, func(t *testing.T, s billing.StoreSubscription) {
			require.Equal(t, billing.StorePastDue, s.Status)
			require.Equal(t, today.AddDate(0, 1, 0), s.FailedAt, "the same moment as in the grace period")
		}},
		"canceled after a failed payment": {stateGracePeriod, nil, map[string]any{"autoRenewStatus": 0}, func(t *testing.T, s billing.StoreSubscription) {
			require.Equal(t, billing.StorePastDue, s.Status)
			require.True(t, s.CancelAtPeriodEnd)
		}},
		"over": {stateExpired, nil, nil, func(t *testing.T, s billing.StoreSubscription) {
			require.Equal(t, billing.StoreEnded, s.Status)
			require.Equal(t, today.AddDate(0, 1, 0), s.EndedAt)
		}},
		"all paid back": {stateRevoked, map[string]any{"revocationDate": today.UnixMilli()}, nil, func(t *testing.T, s billing.StoreSubscription) {
			require.Equal(t, billing.StoreEnded, s.Status)
			require.Equal(t, today, s.EndedAt)
			require.Len(t, s.Payments, 2)
			require.Equal(t, models.BillingPaymentRefunded, s.Payments[1].Kind)
			require.Equal(t, "apple_2000", s.Payments[1].ProviderPaymentID)
			require.Equal(t, int64(-3900), s.Payments[1].AmountMinor)
		}},
		"half paid back": {stateActive, map[string]any{"revocationDate": today.UnixMilli(), "revocationPercentage": 50_000}, nil, func(t *testing.T, s billing.StoreSubscription) {
			require.Equal(t, int64(-1950), s.Payments[1].AmountMinor)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			a := newApple(t)
			a.status, a.transaction = test.status, test.transaction
			for key, value := range test.renewal {
				a.renewal[key] = value
			}
			subscription, err := a.Subscription(t.Context(), "1000", false)
			require.NoError(t, err)
			test.check(t, subscription)
		})
	}
}

func TestApplesReviewerPaysInTheSandbox(t *testing.T) {
	a := newApple(t)
	a.transaction = map[string]any{"environment": "Sandbox"}
	bought, err := a.Redeem(t.Context(), a.signer.transaction(a.transaction))
	require.NoError(t, err)
	require.True(t, bought.Sandbox)
	require.Equal(t, []string{"sandbox/inApps/v1/subscriptions/1000"}, a.asked)
}

func TestOnlyWhatAppleSignedForThisAppCounts(t *testing.T) {
	a := newApple(t)
	stranger := newSigner(t, signsForAppStore, issuesForApple)
	wrongUse := newSigner(t, asn1.ObjectIdentifier{1, 2, 4}, issuesForApple)
	signed := a.signer.transaction(nil)
	parts := strings.Split(signed, ".")
	changed, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)
	parts[1] = base64.RawURLEncoding.EncodeToString([]byte(strings.Replace(string(changed), "pro.monthly", "team.yearly", 1)))

	for name, proof := range map[string]string{
		"nothing":                    "",
		"no signed data":             "abc",
		"another root":               stranger.transaction(nil),
		"changed after signing":      strings.Join(parts, "."),
		"another app":                a.signer.transaction(map[string]any{"bundleId": "com.somebody.else"}),
		"a purchase made in Xcode":   a.signer.transaction(map[string]any{"environment": "Xcode"}),
		"signed before the chain":    a.signer.transaction(map[string]any{"signedDate": today.AddDate(-2, 0, 0).UnixMilli()}),
		"no word of when it was so":  a.signer.transaction(map[string]any{"signedDate": 0}),
		"a payload without contents": a.sign(nil),
	} {
		_, err := a.Redeem(t.Context(), proof)
		require.ErrorIs(t, err, billing.ErrStoreProof, name)
	}
	// Apple's certificates for other things are not enough.
	a.Client.root = wrongUse.root
	_, err = a.Redeem(t.Context(), wrongUse.transaction(nil))
	require.ErrorIs(t, err, billing.ErrStoreProof)
	require.Empty(t, a.asked)
}

func TestNewsOfApple(t *testing.T) {
	a := newApple(t)
	news := func(data map[string]any) []byte {
		body, err := json.Marshal(map[string]any{"signedPayload": a.sign(map[string]any{"notificationType": "DID_RENEW", "data": data})})
		require.NoError(t, err)
		return body
	}
	read, err := a.ReadNews(t.Context(), news(map[string]any{"bundleId": bundle, "signedTransactionInfo": a.signer.transaction(nil)}), "")
	require.NoError(t, err)
	require.Equal(t, "1000", read.SubscriptionID)
	require.False(t, read.Sandbox)
	require.Len(t, read.Payments, 1)

	test, err := a.ReadNews(t.Context(), news(map[string]any{"bundleId": bundle}), "")
	require.NoError(t, err)
	require.Empty(t, test.SubscriptionID, "a test notification asks for nothing")

	stranger := newSigner(t, signsForAppStore, issuesForApple)
	forged, err := json.Marshal(map[string]any{"signedPayload": stranger.sign(map[string]any{"data": map[string]any{}})})
	require.NoError(t, err)
	for _, body := range [][]byte{nil, []byte("{}"), forged} {
		_, err = a.ReadNews(t.Context(), body, "")
		require.ErrorIs(t, err, billing.ErrStoreProof)
	}
}

func TestApplesAnswers(t *testing.T) {
	a := newApple(t)
	_, err := a.Subscription(t.Context(), "4040005", false)
	require.ErrorIs(t, err, billing.ErrStoreSubscriptionGone)
	a.config.IssuerID = "somebody"
	_, err = a.Subscription(t.Context(), "1000", false)
	require.True(t, billing.IsProviderError(err), "worth another try")
}

func TestApplesRootCertificateIsTheRealOne(t *testing.T) {
	root, err := appleRoot()
	require.NoError(t, err)
	require.Equal(t, "Apple Root CA - G3", root.Subject.CommonName)
	require.NoError(t, root.CheckSignatureFrom(root))
}

func TestAKeyThatIsNoneIsNamedWithoutBeingQuoted(t *testing.T) {
	_, err := New(Config{PrivateKey: "very secret", KeyID: "k", IssuerID: "i", BundleID: "b"})
	require.ErrorContains(t, err, ".p8")
	require.NotContains(t, err.Error(), "secret")
	require.False(t, Config{}.Configured())
	require.True(t, Config{BundleID: "b"}.Configured(), "a part of it stops the server")
}

// Not every 404 says that there is no such subscription.
func TestWhatAppleDoesNotFind(t *testing.T) {
	a := newApple(t)
	for _, unknown := range []string{"4040001", "4040005", "4040010"} {
		_, err := a.Subscription(t.Context(), unknown, false)
		require.ErrorIs(t, err, billing.ErrStoreSubscriptionGone, unknown)
	}
	// Try again, or: no app of this name.
	for _, other := range []string{"4040002", "4040003", "4040004", "4040006", "0"} {
		_, err := a.Subscription(t.Context(), other, false)
		require.True(t, billing.IsProviderError(err), other)
	}
}

func TestAPurchaseWithoutTheTrialIsSignedForApple(t *testing.T) {
	a := newApple(t)
	signed, err := a.WithoutTrial(product, "app-transaction")
	require.NoError(t, err)
	claims := jwt.MapClaims{}
	token, err := jwt.ParseWithClaims(signed, claims, func(*jwt.Token) (any, error) { return &a.Client.key.PublicKey, nil },
		jwt.WithTimeFunc(func() time.Time { return today }), jwt.WithValidMethods([]string{"ES256"}))
	require.NoError(t, err)
	require.Equal(t, "KEY", token.Header["kid"])
	nonce, _ := claims["nonce"].(string)
	require.NoError(t, uuid.Validate(nonce))
	delete(claims, "nonce")
	require.Equal(t, jwt.MapClaims{
		"iss": "issuer", "bid": bundle, "aud": "introductory-offer-eligibility", "iat": float64(today.Unix()),
		"productId": product, "allowIntroductoryOffer": false, "transactionId": "app-transaction",
	}, claims, "Apple refuses one with an exp")

	signed, err = a.WithoutTrial(product, "")
	require.NoError(t, err)
	require.Empty(t, signed, "Apple wants to know whose it is")
}
