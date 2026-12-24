package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/medialifecycle"
	"github.com/openpost/backend/internal/services/signuptrial"
	"github.com/openpost/backend/internal/services/usage"
	"github.com/openpost/backend/internal/services/workspaceaccess"
)

type GetWorkspaceAllowanceInput struct {
	PathID string `path:"id" doc:"Workspace ID"`
}

type WorkspaceAllowanceItem struct {
	Key       string `json:"key" enum:"publications_monthly,social_accounts,team_members,ai_actions_monthly,media_bytes_stored" doc:"What is limited"`
	Unlimited bool   `json:"unlimited" doc:"Whether the plan sets no limit on this"`
	Limit     int64  `json:"limit" doc:"The limit in force, including granted amounts. Zero when unlimited."`
	Granted   int64  `json:"granted" doc:"The part of the limit added by starter tasks, a trial or an administrator"`
	Used      int64  `json:"used" doc:"How much is used now. Accounts, members and stored media are counted across every Workspace of the organization. For monthly posts: posts that went out this month, or whose outcome is still unknown."`
	Queued    int64  `json:"queued" doc:"Monthly posts only: posts waiting to go out this month that are not counted in used yet"`
}

type WorkspaceAllowanceCount struct {
	Unlimited bool  `json:"unlimited" doc:"Whether the plan sets no limit on this"`
	Limit     int64 `json:"limit" doc:"The limit in force. Zero when unlimited."`
	Used      int64 `json:"used" doc:"How many there are now"`
}

type WorkspaceAllowanceTrial struct {
	PlanID string    `json:"plan_id" doc:"The paid plan whose limits the trial lends"`
	EndsAt time.Time `json:"ends_at" doc:"When the limits go back to the free plan's (UTC)"`
}

type WorkspaceAllowanceResponse struct {
	PlanID               string                   `json:"plan_id" doc:"The plan the limits come from: free, a paid plan ID, or selfhost"`
	SubscriptionRequired bool                     `json:"subscription_required" doc:"Whether nothing is allowed until a subscription is active"`
	PeriodStart          time.Time                `json:"period_start" doc:"Start of the month the monthly counts belong to (UTC)"`
	RenewsAt             time.Time                `json:"renews_at" doc:"When the monthly counts start again (UTC)"`
	Items                []WorkspaceAllowanceItem `json:"items" doc:"Limits and usage, in display order"`
	Workspaces           WorkspaceAllowanceCount  `json:"workspaces" doc:"Workspaces the plan includes for the organization, and how many it has"`
	PublishedVideoDays   int64                    `json:"published_video_days" doc:"Days a video's file is kept after its post went out, before the daily cleanup moves it to the trash. Zero when the plan keeps every file."`
	Trial                *WorkspaceAllowanceTrial `json:"trial,omitempty" doc:"The sign-up trial that is raising the free plan's limits now. Absent when none is running."`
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

func (h *WorkspaceHandler) runningTrial(ctx context.Context, workspaceID string, now time.Time) (*WorkspaceAllowanceTrial, error) {
	var organizationID string
	err := h.db.NewSelect().Model((*models.Workspace)(nil)).Column("organization_id").
		Where("id = ?", workspaceID).Scan(ctx, &organizationID)
	if err != nil {
		return nil, err
	}
	trial, err := signuptrial.Current(ctx, h.db, organizationID, now)
	if err != nil || trial == nil {
		return nil, err
	}
	return &WorkspaceAllowanceTrial{PlanID: trial.PlanID, EndsAt: trial.EndsAt}, nil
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

	if plan.Free {
		trial, err := h.runningTrial(ctx, workspaceID, now)
		if err != nil {
			return WorkspaceAllowanceResponse{}, err
		}
		response.Trial = trial
	}

	posts, err := usage.MonthlyPublicationAllowance(ctx, h.db, workspaceID, now, "")
	if err != nil {
		return WorkspaceAllowanceResponse{}, err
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

	item := func(key entitlements.LimitKey, used, queued int64) WorkspaceAllowanceItem {
		limit, limited := plan.Limits[key]
		return WorkspaceAllowanceItem{
			Key: string(key), Unlimited: !limited && !plan.SubscriptionRequired,
			Limit: limit, Granted: plan.Granted[key], Used: used, Queued: queued,
		}
	}
	if !plan.SubscriptionRequired {
		response.PublishedVideoDays = plan.Limits[entitlements.LimitPublishedVideoDays]
	}
	response.Items = []WorkspaceAllowanceItem{
		item(entitlements.LimitPublicationsMonthly, posts.Used, posts.Queued),
		item(entitlements.LimitSocialAccounts, accounts, 0),
		item(entitlements.LimitTeamMembers, seats, 0),
		item(entitlements.LimitAIActionsMonthly, aiActions, 0),
		item(entitlements.LimitMediaBytesStored, stored, 0),
	}
	workspaces, err := h.db.NewSelect().Model((*models.Workspace)(nil)).
		Where("organization_id = (SELECT organization_id FROM workspaces WHERE id = ?)", workspaceID).Count(ctx)
	if err != nil {
		return WorkspaceAllowanceResponse{}, err
	}
	workspaceLimit, limited := plan.Limits[entitlements.LimitWorkspaces]
	response.Workspaces = WorkspaceAllowanceCount{
		Unlimited: !limited && !plan.SubscriptionRequired, Limit: workspaceLimit, Used: int64(workspaces),
	}
	return response, nil
}
