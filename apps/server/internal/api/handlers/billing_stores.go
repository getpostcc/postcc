package handlers

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/billing"
	"github.com/openpost/backend/internal/services/milestones"
)

// The phone apps sell the plans through the App Store and Google Play. The
// steps are explained in services/billing/stores.go.

// A signed transaction of Apple is a few kilobytes, with its certificates.
const maxStoreNewsBytes = 1 << 18

// registerStoreNews takes what the two stores tell on their own.
func (h *BillingHandler) registerStoreNews(e *echo.Echo) {
	e.POST("/api/v1/billing/app-store/notifications", h.storeNews(models.BillingProviderAppStore))
	e.POST("/api/v1/billing/google-play/notifications", h.storeNews(models.BillingProviderGooglePlay))
}

func (h *BillingHandler) registerStoreRoutes(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "open-store-purchase",
		Method:      http.MethodPost,
		Path:        "/billing/store/intent",
		Summary:     "Open a purchase in a phone store",
		Description: "Called by the phone app right before it buys a plan in the App Store or on Google Play. The app hands the ID to the store with the payment (appAccountToken at Apple, obfuscatedExternalAccountId at Google), so the payment is known to belong to this organization. A 409 says in errors[0].message why nothing can be bought here: already_subscribed and past_due (the plan is paid for on the website), bought_in_app (in the other store, or it is paused in this one), bought_by_another_member (somebody else on the team bought it in this store, and only they can change it there), pays_for_another_organization (this customer of the store pays for another organization's plan, and the store would change that one), gift (it costs nothing).",
		Tags:        []string{"Billing"},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.auth)},
		Errors:      []int{400, 403, 409, 501, 502},
	}, h.openStorePurchase)

	huma.Register(api, huma.Operation{
		OperationID: "redeem-store-purchase",
		Method:      http.MethodPost,
		Path:        "/billing/store/purchases",
		Summary:     "Hand in a purchase of a phone store",
		Description: "Called by the phone app after a payment, and to restore one. The server asks the store itself what was bought and gives the organization the plan. Handing in the same purchase again changes nothing and answers the same.",
		Tags:        []string{"Billing"},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.auth)},
		Errors:      []int{400, 403, 409, 501, 502},
	}, h.redeemStorePurchase)
}

type OpenStorePurchaseInput struct {
	Body struct {
		WorkspaceID string `json:"workspace_id" minLength:"1" doc:"Workspace ID"`
		Store       string `json:"store" enum:"app_store,google_play" doc:"The store that sells the plan"`
		ProductID   string `json:"product_id" minLength:"1" maxLength:"200" doc:"The product the customer chose"`

		AppTransactionID string `json:"app_transaction_id,omitempty" maxLength:"64" doc:"App Store only: the customer's appTransactionID (AppTransaction, from iOS 16). Without it there is no intro_offer_jws."`
	}
}

type OpenStorePurchaseOutput struct {
	Body struct {
		ID        string `json:"id" format:"uuid" doc:"Hand this to the store with the payment"`
		TrialDays int    `json:"trial_days" doc:"Days of free trial the plan starts with. There is one trial for a person and one for an organization, on the website and in both stores together. Zero when it was used before: the app then says nothing of a free trial and buys the product without the store's. On Google Play that is the base plan without an offer, in the App Store see intro_offer_jws."`

		IntroOfferJWS string `json:"intro_offer_jws,omitempty" doc:"App Store only, and only when trial_days is 0: hand it to StoreKit with the purchase as introductoryOfferEligibility(compactJWS:), and Apple charges at once. It is for this one purchase."`
	}
}

type RedeemStorePurchaseInput struct {
	Body struct {
		WorkspaceID string `json:"workspace_id" minLength:"1" doc:"Workspace ID"`
		Store       string `json:"store" enum:"app_store,google_play" doc:"The store that sold the plan"`
		ProductID   string `json:"product_id,omitempty" maxLength:"200" doc:"The product the customer chose. What counts is what the store says."`
		Proof       string `json:"proof" minLength:"1" maxLength:"65536" doc:"What the store gave the app: the signed transaction at Apple, the purchase token at Google"`
	}
}

type RedeemStorePurchaseOutput struct {
	Body struct {
		Status string `json:"status" enum:"done,pending" doc:"done: the plan is what the store says. pending: the customer still has to pay, in cash for example; the plan starts by itself once the store reports the payment."`
	}
}

func (h *BillingHandler) openStorePurchase(ctx context.Context, input *OpenStorePurchaseInput) (*OpenStorePurchaseOutput, error) {
	organizationID, _, err := h.managedBillingScope(ctx, "", input.Body.WorkspaceID)
	if err != nil {
		return nil, err
	}
	userID := middleware.GetUserID(ctx)
	opened, err := h.billing.OpenStorePurchase(ctx, input.Body.Store, input.Body.ProductID,
		billing.StoreCustomer{OrganizationID: organizationID, UserID: userID, AppTransactionID: input.Body.AppTransactionID})
	if err != nil {
		return nil, storeAPIError(err)
	}
	milestones.Expect(ctx, h.db, userID, milestones.StartedTrial)
	output := &OpenStorePurchaseOutput{}
	output.Body.ID, output.Body.TrialDays, output.Body.IntroOfferJWS = opened.ID, opened.TrialDays, opened.WithoutTrial
	return output, nil
}

func (h *BillingHandler) redeemStorePurchase(ctx context.Context, input *RedeemStorePurchaseInput) (*RedeemStorePurchaseOutput, error) {
	organizationID, _, err := h.managedBillingScope(ctx, "", input.Body.WorkspaceID)
	if err != nil {
		return nil, err
	}
	pending, err := h.billing.RedeemStorePurchase(ctx, input.Body.Store, input.Body.Proof,
		billing.StoreCustomer{OrganizationID: organizationID, UserID: middleware.GetUserID(ctx)})
	if err != nil {
		return nil, storeAPIError(err)
	}
	output := &RedeemStorePurchaseOutput{}
	output.Body.Status = "done"
	if pending {
		output.Body.Status = "pending"
	}
	return output, nil
}

func storeAPIError(err error) error {
	switch {
	case errors.Is(err, billing.ErrStoreProof), errors.Is(err, billing.ErrStoreSubscriptionGone):
		log.Printf("billing: refused a purchase of a phone store: %v", err)
		return huma.Error400BadRequest("The store does not know this purchase.")
	case errors.Is(err, billing.ErrStoreProduct):
		log.Printf("billing: refused a purchase of a phone store: %v", err)
		return huma.Error400BadRequest("This product is none of the plans.")
	}
	return billingAPIError(err)
}

// storeNews answers a store's notification. The stores send it again after any
// answer but a 200, so only what another try can settle is refused with a 5xx,
// and what is not theirs with a 401.
func (h *BillingHandler) storeNews(store string) echo.HandlerFunc {
	return func(c echo.Context) error {
		if h.billing == nil {
			return c.NoContent(http.StatusServiceUnavailable)
		}
		body, err := io.ReadAll(http.MaxBytesReader(c.Response(), c.Request().Body, maxStoreNewsBytes))
		if err != nil {
			return c.NoContent(http.StatusBadRequest)
		}
		err = h.billing.AcceptStoreNews(c.Request().Context(), store, body, c.Request().Header.Get(echo.HeaderAuthorization))
		var refused *billing.CheckoutError
		switch {
		case err == nil:
			return c.NoContent(http.StatusOK)
		case errors.Is(err, billing.ErrStoreProof):
			return c.NoContent(http.StatusUnauthorized)
		case errors.As(err, &refused), errors.Is(err, billing.ErrStoreProduct), errors.Is(err, billing.ErrStoreSubscriptionGone):
			// It is the same at the next try. The service has logged a refusal.
			log.Printf("billing: news of %s changed nothing: %v", store, err)
			return c.NoContent(http.StatusOK)
		case billing.IsConfigurationError(err):
			return c.NoContent(http.StatusNotFound)
		}
		log.Printf("ERROR billing: news of %s could not be stored: %v", store, err)
		return c.NoContent(http.StatusServiceUnavailable)
	}
}
