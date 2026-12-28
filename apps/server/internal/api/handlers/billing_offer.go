package handlers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/billing"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/workspaceteam"
	"github.com/uptrace/bun"
)

// registerPlanRoutes adds what an organization without a plan is offered, and
// how a plan is ended and kept.
func (h *BillingHandler) registerPlanRoutes(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "get-plan-offer",
		Method:      http.MethodGet,
		Path:        "/billing/offer",
		Summary:     "Get what a Workspace without a plan is offered",
		Description: "Says whether plans can be bought now, whether the first one starts with a free trial and when it would first be charged, which plan is large enough for what the organization already uses, and who can choose it.",
		Tags:        []string{"Billing"},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.auth)},
		Errors:      []int{400, 403, 404},
	}, h.getOffer)

	huma.Register(api, huma.Operation{
		OperationID: "cancel-plan",
		Method:      http.MethodPost,
		Path:        "/billing/cancel",
		Summary:     "Cancel the plan",
		Description: "Ends the plan when the paid period or the free trial is over, without another payment. at_once ends it now. Canceling twice changes nothing. A refusal answers 409 and names its reason in errors[0].message.",
		Tags:        []string{"Billing"},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.auth)},
		Errors:      []int{400, 403, 409, 501, 502},
	}, h.cancelPlan)

	huma.Register(api, huma.Operation{
		OperationID: "keep-plan",
		Method:      http.MethodPost,
		Path:        "/billing/keep",
		Summary:     "Take back a cancellation",
		Description: "Keeps a plan that was canceled and has not ended yet. It goes on being billed as before.",
		Tags:        []string{"Billing"},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.auth)},
		Errors:      []int{400, 403, 409, 501, 502},
	}, h.keepPlan)
}

type GetPlanOfferInput struct {
	WorkspaceID string `query:"workspace_id" required:"true" doc:"Workspace ID"`
}

type PlanOfferResponse struct {
	OnSale           bool     `json:"on_sale" doc:"Whether a plan can be bought on this instance now"`
	CanManageBilling bool     `json:"can_manage_billing" doc:"Whether the signed-in person may choose a plan for this organization"`
	AskPeople        []string `json:"ask_people" doc:"Names of the people who may, when the signed-in person may not"`
	TrialDays        int      `json:"trial_days" doc:"Days of free trial the first plan starts with. Zero when the trial was used before; the first payment is then due today."`
	FirstChargeAt    string   `json:"first_charge_at" format:"date-time" doc:"When the first payment would be due if the plan started now (UTC)"`
	SuggestedPlanID  string   `json:"suggested_plan_id" enum:"founder,team,agency" doc:"The smallest plan with room for what the organization uses now"`
	SocialAccounts   int64    `json:"social_accounts" doc:"Connected accounts of the organization"`
	TeamMembers      int64    `json:"team_members" doc:"Members and open invitations of the organization"`
}

type PlanOfferOutput struct{ Body PlanOfferResponse }

func (h *BillingHandler) getOffer(ctx context.Context, input *GetPlanOfferInput) (*PlanOfferOutput, error) {
	userID := middleware.GetUserID(ctx)
	if err := h.ensureReady(); err != nil {
		return nil, err
	}
	organizationID, workspaceID, err := h.resolveBillingScope(ctx, "", input.WorkspaceID, userID)
	if err != nil {
		return nil, err
	}
	offer, err := h.billing.Offer(ctx, organizationID, userID)
	if err != nil {
		return nil, billingAPIError(err)
	}
	body := PlanOfferResponse{
		OnSale: h.billing.CheckoutAvailable(), AskPeople: []string{},
		TrialDays: offer.TrialDays, FirstChargeAt: offer.FirstChargeAt.Format(time.RFC3339),
	}
	if body.CanManageBilling, err = h.canManageOrganizationBilling(ctx, organizationID, userID); err != nil {
		return nil, err
	}
	if !body.CanManageBilling {
		if body.AskPeople, err = h.billingManagers(ctx, organizationID); err != nil {
			return nil, huma.Error500InternalServerError("failed to load who manages the plan")
		}
	}
	if err := h.suggestPlan(ctx, organizationID, workspaceID, &body); err != nil {
		return nil, huma.Error500InternalServerError("failed to load what the organization uses")
	}
	return &PlanOfferOutput{Body: body}, nil
}

// billingManagers names the people who can choose a plan, so somebody who may
// not knows whom to ask.
func (h *BillingHandler) billingManagers(ctx context.Context, organizationID string) ([]string, error) {
	names := []string{}
	err := h.db.NewSelect().
		TableExpr("organization_members AS member").
		ColumnExpr("COALESCE(NULLIF(person.display_name, ''), NULLIF(person.username, ''), person.email)").
		Join("JOIN users AS person ON person.id = member.user_id").
		Where("member.organization_id = ?", organizationID).
		Where("member.role IN (?)", bun.List([]string{models.OrganizationRoleOwner, models.OrganizationRoleAdmin})).
		OrderExpr("CASE member.role WHEN ? THEN 0 ELSE 1 END, person.created_at ASC", models.OrganizationRoleOwner).
		Limit(3).Scan(ctx, &names)
	return names, err
}

// suggestPlan picks the smallest plan that holds what is in use: accounts,
// members, Workspaces, and approvals, which need somebody else to approve.
func (h *BillingHandler) suggestPlan(ctx context.Context, organizationID, workspaceID string, offer *PlanOfferResponse) error {
	var err error
	if offer.SocialAccounts, err = entitlements.AccountsInUse(ctx, h.db, workspaceID); err != nil {
		return err
	}
	if offer.TeamMembers, err = workspaceteam.CountSeats(ctx, h.db, workspaceID, time.Now().UTC()); err != nil {
		return err
	}
	workspaces := h.db.NewSelect().Model((*models.Workspace)(nil)).Where("organization_id = ?", organizationID)
	count, err := workspaces.Clone().Count(ctx)
	if err != nil {
		return err
	}
	approvals, err := workspaces.Where("require_client_review").Exists(ctx)
	if err != nil {
		return err
	}
	members := offer.TeamMembers
	if approvals {
		members = max(members, 2)
	}
	offer.SuggestedPlanID = billing.SmallestPlanFor(map[entitlements.LimitKey]int64{
		entitlements.LimitSocialAccounts: offer.SocialAccounts,
		entitlements.LimitTeamMembers:    members,
		entitlements.LimitWorkspaces:     count,
	})
	return nil
}

type CancelPlanInput struct {
	Body struct {
		WorkspaceID    string `json:"workspace_id,omitempty" doc:"Workspace ID"`
		OrganizationID string `json:"organization_id,omitempty" doc:"Organization ID"`
		AtOnce         bool   `json:"at_once,omitempty" doc:"End the plan now instead of with its period. Nothing is paid back for the rest."`
	}
}

type CancelPlanOutput struct {
	Body struct {
		EndsAt string `json:"ends_at" format:"date-time" doc:"When the plan ends (UTC)"`
	}
}

type KeepPlanInput struct {
	Body struct {
		WorkspaceID    string `json:"workspace_id,omitempty" doc:"Workspace ID"`
		OrganizationID string `json:"organization_id,omitempty" doc:"Organization ID"`
	}
}

func (h *BillingHandler) cancelPlan(ctx context.Context, input *CancelPlanInput) (*CancelPlanOutput, error) {
	organizationID, _, err := h.managedBillingScope(ctx, input.Body.OrganizationID, input.Body.WorkspaceID)
	if err != nil {
		return nil, err
	}
	endsAt, err := h.billing.CancelPlan(ctx, organizationID, input.Body.AtOnce)
	if err != nil {
		return nil, billingAPIError(err)
	}
	output := &CancelPlanOutput{}
	output.Body.EndsAt = endsAt.UTC().Format(time.RFC3339)
	return output, nil
}

func (h *BillingHandler) keepPlan(ctx context.Context, input *KeepPlanInput) (*struct{}, error) {
	organizationID, _, err := h.managedBillingScope(ctx, input.Body.OrganizationID, input.Body.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if err := h.billing.KeepPlan(ctx, organizationID); err != nil {
		return nil, billingAPIError(err)
	}
	return nil, nil
}

// managedBillingScope resolves the organization a request about its plan is
// for, and requires that the signed-in person may manage it.
func (h *BillingHandler) managedBillingScope(ctx context.Context, organizationID, workspaceID string) (string, string, error) {
	userID := middleware.GetUserID(ctx)
	if err := h.ensureReady(); err != nil {
		return "", "", err
	}
	organizationID, workspaceID, err := h.resolveBillingScope(ctx, organizationID, workspaceID, userID)
	if err != nil {
		return "", "", err
	}
	if workspaceID != "" {
		allowed, accessErr := workspaceAdminAllowed(ctx, h.db, workspaceID, userID)
		if accessErr != nil {
			return "", "", huma.Error500InternalServerError("failed to check workspace admin access")
		}
		if !allowed {
			return "", "", huma.Error403Forbidden("workspace admin role required")
		}
	}
	return organizationID, workspaceID, h.checkOrganizationAccess(ctx, organizationID, userID, true)
}

// billingRefusal turns a refusal the customer can act on into a 409 with a
// sentence, and returns nil for any other error.
func billingRefusal(err error) error {
	var change *billing.PlanChangeError
	if errors.As(err, &change) {
		return huma.NewError(http.StatusConflict, planChangeRefusalDetail(change.Problem),
			&huma.ErrorDetail{Location: "plan_change", Message: string(change.Problem)})
	}
	var checkout *billing.CheckoutError
	if errors.As(err, &checkout) {
		return huma.NewError(http.StatusConflict, checkoutRefusalDetail(checkout.Problem),
			&huma.ErrorDetail{Location: "checkout", Message: string(checkout.Problem)})
	}
	return nil
}

func checkoutRefusalDetail(problem billing.CheckoutProblem) string {
	switch problem {
	case billing.CheckoutPastDue:
		return "The last payment failed. Update the payment method, and the plan goes on."
	case billing.CheckoutGifted:
		return "This organization's plan is a gift. There is nothing to pay."
	case billing.CheckoutBoughtInApp:
		return "This plan was bought in the phone app. Change it in the app store it was bought in."
	case billing.CheckoutBoughtByAnother:
		return "Somebody else on your team bought this plan in the app store. Only they can change it there."
	case billing.CheckoutPaysForAnotherTeam:
		return "Your account in this app store already pays for another team's plan. Once that plan has ended, you can buy one here."
	case billing.CheckoutOfAnotherTeam:
		return "This purchase already belongs to another team. Sign in with the account it was bought for."
	case billing.CheckoutClosed:
		return "This checkout is closed. Choose a plan again."
	default:
		return "This organization already has a plan. Change it on the plan page."
	}
}

func planChangeRefusalDetail(problem billing.PlanChangeProblem) string {
	switch problem {
	case billing.PlanChangeNoSubscription:
		return "This organization has no plan to change. Choose one first."
	case billing.PlanChangeSamePlan:
		return "The subscription is already on this plan and billing period."
	case billing.PlanChangePastDue:
		return "The last payment failed. Update the payment method before changing the plan."
	case billing.PlanChangeCancellationScheduled:
		return "The plan is set to end with this period. Keep it before changing it."
	case billing.PlanChangePaymentDeclined:
		return "The payment for the change was declined, and the plan was not changed."
	case billing.PlanChangeRenewalDue:
		return "The next bill is being prepared. Change the plan again in an hour."
	case billing.PlanChangeGifted:
		return checkoutRefusalDetail(billing.CheckoutGifted)
	case billing.PlanChangeBoughtInApp:
		return checkoutRefusalDetail(billing.CheckoutBoughtInApp)
	default:
		return "The subscription is not active, so its plan cannot be changed."
	}
}
