package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/billing"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

const storeProduct = "com.getpostcc.app.pro.monthly"

// oneSale is a phone store that sold one subscription.
type oneSale struct {
	sold billing.StoreSubscription
	err  error
}

func (s *oneSale) Redeem(_ context.Context, proof string) (billing.StoreSubscription, error) {
	if proof != "proof" {
		return billing.StoreSubscription{}, billing.ErrStoreProof
	}
	return s.sold, s.err
}

func (s *oneSale) Subscription(context.Context, string, bool) (billing.StoreSubscription, error) {
	return s.sold, s.err
}

func (s *oneSale) WithoutTrial(productID, customer string) (string, error) {
	return productID + "/" + customer, nil
}

func (s *oneSale) Accept(context.Context, billing.StoreSubscription) error { return nil }

func (s *oneSale) ReadNews(_ context.Context, _ []byte, authorization string) (billing.StoreNews, error) {
	if authorization != "Bearer store" {
		return billing.StoreNews{}, billing.ErrStoreProof
	}
	return billing.StoreNews{SubscriptionID: s.sold.ID}, nil
}

func TestThePhoneAppBuysAPlan(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	for _, row := range []any{
		&models.User{ID: "user-1", Email: "user@example.com", PasswordHash: "hash"},
		&models.Organization{ID: "org-1", Name: "Launch", CreatedByID: "user-1"},
		&models.OrganizationMember{OrganizationID: "org-1", UserID: "user-1", Role: models.OrganizationRoleOwner},
		&models.Workspace{ID: "ws-1", OrganizationID: "org-1", Name: "Launch"},
		&models.WorkspaceMember{WorkspaceID: "ws-1", UserID: "user-1", Role: models.WorkspaceRoleAdmin},
	} {
		_, err := db.NewInsert().Model(row).Exec(t.Context())
		require.NoError(t, err)
	}
	store := &oneSale{}
	service := billing.NewService(db, "", billing.PaddleConfig{})
	service.UseStore(models.BillingProviderAppStore, store)
	e := echo.New()
	handler := NewBillingHandler(service, db, testAuthenticator{})
	handler.RegisterRoutes(e)
	handler.RegisterAPIRoutes(humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0")))
	srv := &billingTestServer{echo: e, db: db}

	intent := map[string]any{"workspace_id": "ws-1", "store": "app_store", "product_id": storeProduct}
	opened := srv.postJSON(t, "/api/v1/billing/store/intent", intent)
	require.Equal(t, http.StatusOK, opened.Code, opened.Body.String())
	var answer struct {
		ID            string `json:"id"`
		TrialDays     int    `json:"trial_days"`
		IntroOfferJWS string `json:"intro_offer_jws"`
	}
	require.NoError(t, json.Unmarshal(opened.Body.Bytes(), &answer))
	require.NoError(t, uuid.Validate(answer.ID))
	require.Equal(t, 14, answer.TrialDays)
	require.NotContains(t, opened.Body.String(), "intro_offer_jws")

	now := time.Now().UTC()
	store.sold.ID, store.sold.ProductID, store.sold.Status = "1000", storeProduct, billing.StoreTrialing
	store.sold.PurchaseID, store.sold.UpdatedAt, store.sold.PeriodEnd = answer.ID, now, now.AddDate(0, 0, 14)
	store.sold.Offer, store.sold.OfferKnown = billing.StoreOffer(storeProduct)
	hand := func(proof string) (int, string) {
		response := srv.postJSON(t, "/api/v1/billing/store/purchases", map[string]any{
			"workspace_id": "ws-1", "store": "app_store", "product_id": storeProduct, "proof": proof,
		})
		return response.Code, response.Body.String()
	}
	for range 3 {
		code, body := hand("proof")
		require.Equal(t, http.StatusOK, code, body)
		require.Contains(t, body, `"status":"done"`)
	}
	status := srv.getJSON(t, "/api/v1/billing/status?workspace_id=ws-1")
	require.Equal(t, http.StatusOK, status.Code, status.Body.String())
	for _, part := range []string{`"provider":"app_store"`, `"plan_id":"team"`, `"billing_period":"monthly"`, `"status":"trialing"`} {
		require.Contains(t, status.Body.String(), part)
	}

	// The trial runs, so there is none to give any more.
	intent["app_transaction_id"] = "app-transaction"
	opened = srv.postJSON(t, "/api/v1/billing/store/intent", intent)
	require.Equal(t, http.StatusOK, opened.Code, opened.Body.String())
	require.NoError(t, json.Unmarshal(opened.Body.Bytes(), &answer))
	require.Zero(t, answer.TrialDays)
	require.Equal(t, storeProduct+"/app-transaction", answer.IntroOfferJWS)
	delete(intent, "app_transaction_id")

	// Somebody else on the team would pay for a second plan.
	_, err := db.NewUpdate().Model((*models.StorePurchase)(nil)).Set("user_id = 'colleague'").Where("TRUE").Exec(t.Context())
	require.NoError(t, err)
	opened = srv.postJSON(t, "/api/v1/billing/store/intent", intent)
	require.Equal(t, http.StatusConflict, opened.Code)
	require.Contains(t, opened.Body.String(), "bought_by_another_member")
	require.Contains(t, opened.Body.String(), "Somebody else on your team bought this plan")

	code, body := hand("somebody else's")
	require.Equal(t, http.StatusBadRequest, code)
	require.Contains(t, body, "does not know this purchase")
	intent["store"] = "google_play"
	require.Equal(t, http.StatusNotImplemented, srv.postJSON(t, "/api/v1/billing/store/intent", intent).Code, "a store that is not set up")
	store.err = billing.StoreProviderError("the App Store answered 500")
	code, body = hand("proof")
	require.Equal(t, http.StatusBadGateway, code)
	require.NotContains(t, body, "500", "the store's own words stay in the log")

	// What the store tells on its own: it sends again what is not answered with a 200.
	news := func(path, authorization string) int {
		response := jsonRequest(t, e, http.MethodPost, "/api/v1/billing/"+path+"/notifications", map[string]any{}, authorization)
		return response.Code
	}
	require.Equal(t, http.StatusServiceUnavailable, news("app-store", "store"))
	store.err = billing.ErrStoreSubscriptionGone
	require.Equal(t, http.StatusOK, news("app-store", "store"))
	store.err = nil
	store.sold.Unpriced = billing.StoreProviderError("the order could not be read")
	require.Equal(t, http.StatusServiceUnavailable, news("app-store", "store"), "the amount is still missing")
	code, body = hand("proof")
	require.Equal(t, http.StatusOK, code, body)
	store.sold.Unpriced = nil
	require.Equal(t, http.StatusOK, news("app-store", "store"))
	require.Equal(t, http.StatusUnauthorized, news("app-store", "stranger"))
	require.Equal(t, http.StatusNotFound, news("google-play", "store"))
	store.err = errors.New("the disk is full")
	require.Equal(t, http.StatusServiceUnavailable, news("app-store", "store"))
}

// setPlan makes the organization's plan one of a provider.
func setPlan(t *testing.T, db *bun.DB, provider, status string, canceled bool) {
	t.Helper()
	_, err := db.NewInsert().Model(&models.BillingSubscription{
		OrganizationID: "org-1", Provider: provider, ProviderSubscriptionID: "subscription", Status: status, CancelAtPeriodEnd: canceled,
	}).On("CONFLICT (organization_id) DO UPDATE").Set("provider = EXCLUDED.provider, status = EXCLUDED.status, cancel_at_period_end = EXCLUDED.cancel_at_period_end").Exec(t.Context())
	require.NoError(t, err)
}

func TestAPlanOfAPhoneStoreIsCanceledThereBeforeDeleting(t *testing.T) {
	t.Parallel()
	server := newDeleteOrganizationTestServer(t)
	insertOrganizationDeletionFixture(t, server.db)
	organization := func() string {
		t.Helper()
		preview := jsonRequest(t, server.echo, http.MethodGet, "/api/v1/organizations/org-1/deletion-preview", nil, "web-token")
		require.Equal(t, http.StatusOK, preview.Code, preview.Body.String())
		return preview.Body.String()
	}
	account := func() []string {
		t.Helper()
		impact, err := NewAccountLifecycleHandler(server.db, nil, nil, nil).
			loadDeletionImpact(context.WithValue(t.Context(), middleware.UserIDKey, "user-1"), "user-1")
		require.NoError(t, err)
		codes := make([]string, 0, len(impact.Blockers))
		for _, blocker := range impact.Blockers {
			codes = append(codes, blocker.Code)
		}
		return codes
	}
	// A paused one charges again by itself.
	for _, status := range []string{"active", "paused"} {
		setPlan(t, server.db, models.BillingProviderGooglePlay, status, false)
		require.Contains(t, organization(), `"code":"active_store_billing"`)
		require.NotContains(t, organization(), `"code":"active_billing"`)
		require.Contains(t, account(), "active_store_billing", status)
	}

	setPlan(t, server.db, models.BillingProviderPaddle, "paused", false)
	require.Empty(t, account(), "at Paddle nothing changes")

	// Canceled there: nothing more is charged, so nothing stands in the way.
	setPlan(t, server.db, models.BillingProviderGooglePlay, "active", true)
	require.NotContains(t, organization(), "store_billing")
	require.NotContains(t, account(), "active_store_billing")
}
