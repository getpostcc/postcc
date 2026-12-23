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
	"github.com/openpost/backend/internal/services/medialifecycle"
	"github.com/openpost/backend/internal/services/workspaceteam"
)

type BillingPlanChangeInput struct {
	Body struct {
		WorkspaceID    string `json:"workspace_id,omitempty" doc:"Workspace ID"`
		OrganizationID string `json:"organization_id,omitempty" doc:"Organization ID"`
		PlanID         string `json:"plan_id" doc:"Plan to move to: founder (Starter), team (Pro), or agency (Team)"`
		BillingPeriod  string `json:"billing_period,omitempty" doc:"Billing period to move to" enum:"monthly,annual" default:"monthly"`
		AddOnQuantity  *int   `json:"add_on_quantity,omitempty" minimum:"0" doc:"Units of the plan's add-on to hold after the change: extra accounts on Starter and Pro, extra members on Team. Left out, the units held now are kept where the plan moved to offers the same add-on. Name the plan in force with a new number to change the units alone."`
	}
}

// BillingPlanChangeOverage is something the organization holds more of than
// the plan it would move to includes.
type BillingPlanChangeOverage struct {
	Key   string `json:"key" enum:"social_accounts,team_members,workspaces,media_bytes_stored" doc:"What is over. Accounts beyond the limit are paused, the ones connected last first. Members, Workspaces and stored media stay as they are, and none can be added until the organization is within the limit."`
	Limit int64  `json:"limit" doc:"What the new plan includes"`
	Used  int64  `json:"used" doc:"What the organization holds now, across all its Workspaces"`
}

type BillingPlanChangePreviewResponse struct {
	PlanID               string                     `json:"plan_id" doc:"Plan asked for"`
	BillingPeriod        string                     `json:"billing_period" enum:"monthly,annual" doc:"Billing period asked for"`
	CurrentPlanID        string                     `json:"current_plan_id,omitempty" doc:"Plan in force now"`
	CurrentBillingPeriod string                     `json:"current_billing_period,omitempty" doc:"Billing period in force now"`
	Blocked              string                     `json:"blocked,omitempty" enum:"no_subscription,same_plan,past_due,cancellation_scheduled,not_active,renewal_due" doc:"Why the plan cannot be changed now. Absent when it can; the amounts are then filled in."`
	Action               string                     `json:"action,omitempty" enum:"charge,credit,none" doc:"charge: amount is collected now. credit: amount is kept toward later bills. none: the change costs nothing now."`
	Amount               int64                      `json:"amount" doc:"What the change charges or credits now, in the currency's lowest denomination"`
	Currency             string                     `json:"currency,omitempty" doc:"ISO 4217 currency of the amounts"`
	RecurringAmount      int64                      `json:"recurring_amount" doc:"Each later bill, in the currency's lowest denomination, with tax where the provider adds it"`
	NextBilledAt         string                     `json:"next_billed_at,omitempty" doc:"When the next bill is due after the change (UTC)"`
	AddOnQuantity        int                        `json:"add_on_quantity" doc:"Units of the plan's add-on held after the change"`
	Over                 []BillingPlanChangeOverage `json:"over" doc:"What the organization holds beyond the new plan's limits. Empty when everything fits."`
}

type BillingPlanChangePreviewOutput struct {
	Body BillingPlanChangePreviewResponse
}

type BillingPlanChangeResponse struct {
	PlanID        string `json:"plan_id" doc:"Plan now in force"`
	BillingPeriod string `json:"billing_period" enum:"monthly,annual" doc:"Billing period now in force"`
	AddOnQuantity int    `json:"add_on_quantity" doc:"Units of the plan's add-on now held"`
}

type BillingPlanChangeOutput struct {
	Body BillingPlanChangeResponse
}

// planChangeScope resolves the organization a plan change is for and requires
// the same standing as starting a checkout does.
func (h *BillingHandler) planChangeScope(ctx context.Context, input *BillingPlanChangeInput) (billing.PlanChangeInput, error) {
	userID := middleware.GetUserID(ctx)
	if err := h.ensureReady(); err != nil {
		return billing.PlanChangeInput{}, err
	}
	organizationID, workspaceID, err := h.resolveBillingScope(ctx, input.Body.OrganizationID, input.Body.WorkspaceID, userID)
	if err != nil {
		return billing.PlanChangeInput{}, err
	}
	if workspaceID != "" {
		allowed, accessErr := workspaceAdminAllowed(ctx, h.db, workspaceID, userID)
		if accessErr != nil {
			return billing.PlanChangeInput{}, huma.Error500InternalServerError("failed to check workspace admin access")
		}
		if !allowed {
			return billing.PlanChangeInput{}, huma.Error403Forbidden("workspace admin role required")
		}
	}
	if err := h.checkOrganizationAccess(ctx, organizationID, userID, true); err != nil {
		return billing.PlanChangeInput{}, err
	}
	return billing.PlanChangeInput{
		OrganizationID: organizationID, PlanID: input.Body.PlanID, BillingPeriod: input.Body.BillingPeriod,
		AddOnQuantity: input.Body.AddOnQuantity,
	}, nil
}

func (h *BillingHandler) previewPlanChange(ctx context.Context, input *BillingPlanChangeInput) (*BillingPlanChangePreviewOutput, error) {
	change, err := h.planChangeScope(ctx, input)
	if err != nil {
		return nil, err
	}
	quote, err := h.billing.PreviewPlanChange(ctx, change)
	var refusal *billing.PlanChangeError
	if errors.As(err, &refusal) {
		return &BillingPlanChangePreviewOutput{Body: BillingPlanChangePreviewResponse{
			PlanID: change.PlanID, BillingPeriod: input.Body.BillingPeriod,
			Blocked: string(refusal.Problem), Over: []BillingPlanChangeOverage{},
		}}, nil
	}
	if err != nil {
		return nil, billingAPIError(err)
	}
	over, err := h.planChangeOverage(ctx, change.OrganizationID, quote.Limits)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to load what the organization uses")
	}
	response := BillingPlanChangePreviewResponse{
		PlanID: quote.PlanID, BillingPeriod: quote.BillingPeriod,
		CurrentPlanID: quote.CurrentPlanID, CurrentBillingPeriod: quote.CurrentBillingPeriod,
		Action: quote.Action, Amount: quote.Amount, Currency: quote.Currency,
		RecurringAmount: quote.RecurringAmount, AddOnQuantity: quote.AddOn.Quantity, Over: over,
	}
	if !quote.NextBilledAt.IsZero() {
		response.NextBilledAt = quote.NextBilledAt.UTC().Format(time.RFC3339)
	}
	return &BillingPlanChangePreviewOutput{Body: response}, nil
}

func (h *BillingHandler) changePlan(ctx context.Context, input *BillingPlanChangeInput) (*BillingPlanChangeOutput, error) {
	change, err := h.planChangeScope(ctx, input)
	if err != nil {
		return nil, err
	}
	result, err := h.billing.ChangePlan(ctx, change)
	var refusal *billing.PlanChangeError
	if errors.As(err, &refusal) {
		return nil, huma.NewError(http.StatusConflict, planChangeRefusalDetail(refusal.Problem),
			&huma.ErrorDetail{Location: "plan_change", Message: string(refusal.Problem)})
	}
	if err != nil {
		return nil, billingAPIError(err)
	}
	return &BillingPlanChangeOutput{Body: BillingPlanChangeResponse{
		PlanID: result.PlanID, BillingPeriod: result.BillingPeriod, AddOnQuantity: result.AddOn.Quantity,
	}}, nil
}

func planChangeRefusalDetail(problem billing.PlanChangeProblem) string {
	switch problem {
	case billing.PlanChangeNoSubscription:
		return "This organization has no subscription to change. Choose a plan at checkout."
	case billing.PlanChangeSamePlan:
		return "The subscription is already on this plan and billing period."
	case billing.PlanChangePastDue:
		return "A payment is overdue. Update the payment method before changing the plan."
	case billing.PlanChangeCancellationScheduled:
		return "The subscription is set to end with this period. Resume it before changing the plan."
	case billing.PlanChangePaymentDeclined:
		return "The payment for the change was declined, and the plan was not changed."
	case billing.PlanChangeRenewalDue:
		return "The next bill is being prepared. Change the plan again in an hour."
	default:
		return "The subscription is not active, so its plan cannot be changed."
	}
}

// planChangeOverage lists what the organization holds beyond the limits of the
// plan it would move to, counted the way the limits are enforced.
func (h *BillingHandler) planChangeOverage(ctx context.Context, organizationID string, limits map[entitlements.LimitKey]int64) ([]BillingPlanChangeOverage, error) {
	var workspaceIDs []string
	err := h.db.NewSelect().Model((*models.Workspace)(nil)).Column("id").
		Where("organization_id = ?", organizationID).OrderExpr("id ASC").Scan(ctx, &workspaceIDs)
	if err != nil {
		return nil, err
	}
	used := map[entitlements.LimitKey]int64{entitlements.LimitWorkspaces: int64(len(workspaceIDs))}
	if len(workspaceIDs) > 0 {
		// Every Workspace of the organization counts toward the same totals.
		anyWorkspace := workspaceIDs[0]
		if used[entitlements.LimitSocialAccounts], err = entitlements.AccountsInUse(ctx, h.db, anyWorkspace); err != nil {
			return nil, err
		}
		if used[entitlements.LimitTeamMembers], err = workspaceteam.CountSeats(ctx, h.db, anyWorkspace, time.Now().UTC()); err != nil {
			return nil, err
		}
		if used[entitlements.LimitMediaBytesStored], err = medialifecycle.StoredBytes(ctx, h.db, anyWorkspace, ""); err != nil {
			return nil, err
		}
	}
	over := []BillingPlanChangeOverage{}
	for _, key := range []entitlements.LimitKey{
		entitlements.LimitSocialAccounts, entitlements.LimitTeamMembers,
		entitlements.LimitWorkspaces, entitlements.LimitMediaBytesStored,
	} {
		if limit, limited := limits[key]; limited && used[key] > limit {
			over = append(over, BillingPlanChangeOverage{Key: string(key), Limit: limit, Used: used[key]})
		}
	}
	return over, nil
}
