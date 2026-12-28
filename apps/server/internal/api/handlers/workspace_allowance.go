package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/billing"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/medialifecycle"
	"github.com/openpost/backend/internal/services/usage"
	"github.com/openpost/backend/internal/services/workspaceaccess"
)

type GetWorkspaceAllowanceInput struct {
	PathID string `path:"id" doc:"Workspace ID"`
}

type WorkspaceAllowanceItem struct {
	Key       string `json:"key" enum:"social_accounts,team_members,ai_actions_monthly,media_bytes_stored" doc:"What is limited"`
	Unlimited bool   `json:"unlimited" doc:"Whether the plan sets no limit on this"`
	Limit     int64  `json:"limit" doc:"The limit in force. Zero when unlimited."`
	Used      int64  `json:"used" doc:"How much is used now. Accounts, members and stored media are counted across every Workspace of the organization."`
}

type WorkspaceAllowanceCount struct {
	Unlimited bool  `json:"unlimited" doc:"Whether the plan sets no limit on this"`
	Limit     int64 `json:"limit" doc:"The limit in force. Zero when unlimited."`
	Used      int64 `json:"used" doc:"How many there are now"`
}

// WorkspacePlanStanding is where the Workspace's organization stands with its
// plan.
type WorkspacePlanStanding struct {
	State             string     `json:"state" enum:"self_hosted,none,trialing,active,past_due,ended,gift" doc:"self_hosted: this instance has no plans. none: no plan yet. trialing: the free trial runs. active: paid. past_due: a payment failed. ended: the plan is over. gift: the plan is given, and nothing is ever charged."`
	PlanID            string     `json:"plan_id,omitempty" doc:"The plan the organization has, also while a payment is missing, or had last. Absent when it never had one."`
	CanPublish        bool       `json:"can_publish" doc:"Whether posts, replies and messages can go out now. Connecting accounts, writing and planning work either way."`
	OnSale            bool       `json:"on_sale" doc:"Whether a plan can be bought on this instance now"`
	Provider          string     `json:"provider,omitempty" enum:"paddle,app_store,google_play" doc:"Where the plan is paid. A plan of a phone store is changed and canceled there. Absent when nobody is billed."`
	BillingPeriod     string     `json:"billing_period,omitempty" enum:"monthly,annual" doc:"How often the plan is billed. Absent when nobody is billed."`
	EndsAt            *time.Time `json:"ends_at,omitempty" doc:"When the trial or the paid period ends (UTC): the day of the next payment, or the last day when the plan was canceled"`
	CancelAtPeriodEnd bool       `json:"cancel_at_period_end" doc:"Whether the plan was canceled and ends on ends_at without another payment"`
	PastDueSince      *time.Time `json:"past_due_since,omitempty" doc:"When the payment first failed (UTC)"`
	GraceEndsAt       *time.Time `json:"grace_ends_at,omitempty" doc:"Until when publishing goes on although the payment of a renewal failed (UTC)"`
	EndedAt           *time.Time `json:"ended_at,omitempty" doc:"When the plan ended (UTC)"`
	WaitingPosts      int64      `json:"waiting_posts" doc:"Scheduled posts of this Workspace that wait because no plan is running. Zero while one runs."`
	MissedPosts       int64      `json:"missed_posts" doc:"Scheduled posts of this Workspace whose time passed while no plan was running. They go out once somebody gives them a new time, and are counted until then."`
}

type WorkspaceAllowanceResponse struct {
	PlanID               string                   `json:"plan_id" doc:"The plan the limits come from: a plan ID, none while there is no plan, or selfhost"`
	SubscriptionRequired bool                     `json:"subscription_required" doc:"Whether nothing is allowed until a subscription is active"`
	Standing             WorkspacePlanStanding    `json:"standing" doc:"Where the organization stands with its plan"`
	PeriodStart          time.Time                `json:"period_start" doc:"Start of the month the monthly counts belong to (UTC)"`
	RenewsAt             time.Time                `json:"renews_at" doc:"When the monthly counts start again (UTC)"`
	Items                []WorkspaceAllowanceItem `json:"items" doc:"Limits and usage, in display order"`
	Workspaces           WorkspaceAllowanceCount  `json:"workspaces" doc:"Workspaces the plan includes for the organization, and how many it has"`
}

type GetWorkspaceAllowanceOutput struct {
	Body WorkspaceAllowanceResponse
}

func (h *WorkspaceHandler) GetWorkspaceAllowance(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "get-workspace-allowance",
		Method:      http.MethodGet,
		Path:        "/workspaces/{id}/allowance",
		Summary:     "Get what the Workspace's plan allows and how much is used",
		Description: "Reads the plan in force for the Workspace with its limits and current usage from stored state. A self-hosted instance reports every item as unlimited.",
		Tags:        []string{tagWorkspaces},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.auth)},
		Errors:      []int{403, 404},
	}, func(ctx context.Context, input *GetWorkspaceAllowanceInput) (*GetWorkspaceAllowanceOutput, error) {
		userID := middleware.GetUserID(ctx)
		if err := requireWorkspaceLevel(ctx, h.db, input.PathID, userID, workspaceaccess.LevelRead); err != nil {
			return nil, err
		}
		response, err := h.workspaceAllowance(ctx, input.PathID, time.Now().UTC())
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to load the workspace allowance")
		}
		return &GetWorkspaceAllowanceOutput{Body: response}, nil
	})
}

func (h *WorkspaceHandler) workspaceAllowance(ctx context.Context, workspaceID string, now time.Time) (WorkspaceAllowanceResponse, error) {
	var plan entitlements.Plan
	if describer, ok := h.entitlement.(entitlements.PlanDescriber); ok {
		described, err := describer.DescribePlan(ctx, entitlements.Request{WorkspaceID: workspaceID})
		if err != nil {
			return WorkspaceAllowanceResponse{}, err
		}
		plan = described
	}
	periodStart := usage.MonthStart(now)
	response := WorkspaceAllowanceResponse{
		PlanID: plan.ID, SubscriptionRequired: plan.SubscriptionRequired,
		PeriodStart: periodStart, RenewsAt: periodStart.AddDate(0, 1, 0),
	}
	var organizationID string
	if err := h.db.NewSelect().Model((*models.Workspace)(nil)).Column("organization_id").
		Where("id = ?", workspaceID).Scan(ctx, &organizationID); err != nil {
		return WorkspaceAllowanceResponse{}, err
	}
	standing, err := h.planStanding(ctx, organizationID, workspaceID, now)
	if err != nil {
		return WorkspaceAllowanceResponse{}, err
	}
	response.Standing = standing

	count := func(key entitlements.LimitKey, used int64) WorkspaceAllowanceCount {
		limit, limited := plan.Limits[key]
		return WorkspaceAllowanceCount{Unlimited: !limited && !plan.SubscriptionRequired, Limit: limit, Used: used}
	}
	accounts, err := entitlements.AccountsInUse(ctx, h.db, workspaceID)
	if err != nil {
		return WorkspaceAllowanceResponse{}, err
	}
	seats, err := h.team.SeatsInUse(ctx, workspaceID)
	if err != nil {
		return WorkspaceAllowanceResponse{}, err
	}
	aiActions, err := usage.NewService(h.db).CurrentMonthly(ctx, workspaceID, entitlements.LimitAIActionsMonthly, now)
	if err != nil {
		return WorkspaceAllowanceResponse{}, err
	}
	stored, err := medialifecycle.StoredBytes(ctx, h.db, workspaceID, "")
	if err != nil {
		return WorkspaceAllowanceResponse{}, err
	}
	for _, item := range []struct {
		key  entitlements.LimitKey
		used int64
	}{
		{entitlements.LimitSocialAccounts, accounts},
		{entitlements.LimitTeamMembers, seats},
		{entitlements.LimitAIActionsMonthly, aiActions},
		{entitlements.LimitMediaBytesStored, stored},
	} {
		counted := count(item.key, item.used)
		response.Items = append(response.Items, WorkspaceAllowanceItem{
			Key: string(item.key), Unlimited: counted.Unlimited, Limit: counted.Limit, Used: counted.Used,
		})
	}
	workspaces, err := h.db.NewSelect().Model((*models.Workspace)(nil)).Where("organization_id = ?", organizationID).Count(ctx)
	if err != nil {
		return WorkspaceAllowanceResponse{}, err
	}
	response.Workspaces = count(entitlements.LimitWorkspaces, workspaces)
	return response, nil
}

// planStanding reads where the organization stands with its plan, and what
// waits while it has none.
func (h *WorkspaceHandler) planStanding(ctx context.Context, organizationID, workspaceID string, now time.Time) (WorkspacePlanStanding, error) {
	if _, hosted := h.entitlement.(*entitlements.SubscriptionService); !hosted {
		return WorkspacePlanStanding{State: "self_hosted", CanPublish: true}, nil
	}
	standing, err := billing.StandingOf(ctx, h.db, organizationID, now)
	if err != nil {
		return WorkspacePlanStanding{}, err
	}
	moment := func(value time.Time) *time.Time {
		if value.IsZero() {
			return nil
		}
		value = value.UTC()
		return &value
	}
	provider := standing.Provider
	if provider == models.BillingProviderAdmin {
		provider = ""
	}
	response := WorkspacePlanStanding{
		State: string(standing.State), PlanID: standing.PlanID, CanPublish: standing.CanPublish, OnSale: entitlements.PlansOnSale(),
		Provider: provider, BillingPeriod: standing.BillingPeriod, CancelAtPeriodEnd: standing.CancelAtPeriodEnd,
		EndsAt: moment(standing.PeriodEnd), PastDueSince: moment(standing.PastDueSince), GraceEndsAt: moment(standing.GraceEndsAt), EndedAt: moment(standing.EndedAt),
	}
	if response.CanPublish {
		// A post that is due goes out in a moment; only held ones were missed.
		missed, err := h.db.NewSelect().Model((*models.Publication)(nil)).
			Where("workspace_id = ? AND status = ? AND held_at IS NOT NULL", workspaceID, models.PublicationStatusScheduled).Count(ctx)
		response.MissedPosts = missed
		return response, err
	}
	waiting, err := billing.WaitingInWorkspace(ctx, h.db, workspaceID, now)
	response.WaitingPosts, response.MissedPosts = waiting.Posts, waiting.Missed
	return response, err
}
