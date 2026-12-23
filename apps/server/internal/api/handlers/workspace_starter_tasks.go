package handlers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/startertasks"
	"github.com/openpost/backend/internal/services/workspaceaccess"
)

type StarterTaskReward struct {
	LimitKey string `json:"limit_key" doc:"The limit the reward raises for good"`
	Amount   int64  `json:"amount" doc:"How much the reward adds to the limit"`
}

type StarterTask struct {
	Key           string             `json:"key" doc:"Task key: first_draft, first_account, invite_colleague, first_post, weekly_goal, second_language, second_platform or three_in_week"`
	State         string             `json:"state" enum:"locked,open,done,skipped" doc:"Where the task stands"`
	UnlockDay     int                `json:"unlock_day" doc:"The day, counted from 1, on which the task unlocks while rewards apply"`
	Reward        *StarterTaskReward `json:"reward,omitempty" doc:"What finishing the task gives. Absent when rewards do not apply."`
	Rewarded      bool               `json:"rewarded" doc:"Whether the reward was paid. The seat of invite_colleague is paid before the task is done."`
	RewardPending bool               `json:"reward_pending" doc:"Whether the task is finished and its reward not yet paid"`
}

type StarterProfile struct {
	Answered    bool   `json:"answered" doc:"Whether the sign-up questions were answered or skipped"`
	ContentKind string `json:"content_kind" enum:",short_video,long_video,images_text" doc:"What the organization mostly posts; empty when not said"`
	TeamUse     string `json:"team_use" enum:",solo,team" doc:"Whether one person or a team uses it; empty when not said"`
}

type StarterTasksResponse struct {
	Profile StarterProfile `json:"profile" doc:"What the organization said about itself after signing up"`
	Rewards bool           `json:"rewards" doc:"Whether days and rewards apply: the organization is on the free plan"`
	Day     int            `json:"day" doc:"Day of the organization's life, counted from 1 in the Workspace's time zone"`
	Tasks   []StarterTask  `json:"tasks" doc:"The starter tasks in order"`
	DraftID string         `json:"draft_id" doc:"The Workspace's most recently edited draft with content, so the publish task can open it; empty when there is none"`
	Paid    []string       `json:"paid" doc:"Keys of the tasks whose reward this request paid. Always empty on a read."`
}

type StarterTasksInput struct {
	PathID string `path:"id" doc:"Workspace ID"`
}

type StarterTasksOutput struct {
	Body StarterTasksResponse
}

type SkipStarterTaskInput struct {
	PathID  string `path:"id" doc:"Workspace ID"`
	TaskKey string `path:"task_key" doc:"Task key"`
	Body    struct {
		Skipped bool `json:"skipped" doc:"True skips the task; false puts it back"`
	}
}

type SaveStarterProfileInput struct {
	PathID string `path:"id" doc:"Workspace ID"`
	Body   struct {
		ContentKind string `json:"content_kind" enum:",short_video,long_video,images_text" doc:"What the organization mostly posts; empty skips the question"`
		TeamUse     string `json:"team_use" enum:",solo,team" doc:"Whether one person or a team uses it; empty skips the question"`
	}
}

// SetTranslationAvailable says whether this instance can translate copy, which
// decides whether the second-language starter task is offered.
func (h *WorkspaceHandler) SetTranslationAvailable(available bool) {
	h.translationAvailable = available
}

// RegisterStarterTaskRoutes registers the first-week tasks of an organization.
func (h *WorkspaceHandler) RegisterStarterTaskRoutes(api huma.API) {
	authenticated := huma.Middlewares{middleware.AuthMiddleware(api, h.auth)}
	huma.Register(api, huma.Operation{
		OperationID: "get-starter-tasks",
		Method:      http.MethodGet,
		Path:        "/workspaces/{id}/starter-tasks",
		Summary:     "Get the organization's starter tasks",
		Description: "Whether a task is finished is read from the organization's posts, accounts and weekly goal. On the free plan one more task unlocks each day and a finished task has a reward.",
		Tags:        []string{tagWorkspaces},
		Middlewares: authenticated,
		Errors:      []int{403, 404},
	}, func(ctx context.Context, input *StarterTasksInput) (*StarterTasksOutput, error) {
		workspace, err := h.rhythmWorkspace(ctx, input.PathID, workspaceaccess.LevelRead)
		if err != nil {
			return nil, err
		}
		_, progress, err := h.starterTasks(ctx, workspace)
		if err != nil {
			return nil, err
		}
		return &StarterTasksOutput{Body: starterTasksResponse(progress, nil)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "claim-starter-task-rewards",
		Method:      http.MethodPost,
		Path:        "/workspaces/{id}/starter-tasks/rewards",
		Summary:     "Pay the rewards of finished starter tasks",
		Description: "Pays every reward that is pending and returns the tasks as they stand afterwards. Each reward is paid once per organization.",
		Tags:        []string{tagWorkspaces},
		Middlewares: authenticated,
		Errors:      []int{403, 404},
	}, func(ctx context.Context, input *StarterTasksInput) (*StarterTasksOutput, error) {
		workspace, err := h.rhythmWorkspace(ctx, input.PathID, workspaceaccess.LevelEdit)
		if err != nil {
			return nil, err
		}
		plan, progress, err := h.starterTasks(ctx, workspace)
		if err != nil {
			return nil, err
		}
		paid, err := startertasks.Claim(ctx, h.db, workspace.OrganizationID, middleware.GetUserID(ctx), progress.Tasks, plan, time.Now().UTC())
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to pay starter task rewards")
		}
		if len(paid) > 0 {
			if _, progress, err = h.starterTasks(ctx, workspace); err != nil {
				return nil, err
			}
		}
		return &StarterTasksOutput{Body: starterTasksResponse(progress, paid)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "skip-starter-task",
		Method:      http.MethodPut,
		Path:        "/workspaces/{id}/starter-tasks/{task_key}/skip",
		Summary:     "Skip a starter task or put it back",
		Description: "A skipped task pays no reward. Skipping applies to the whole organization.",
		Tags:        []string{tagWorkspaces},
		Middlewares: authenticated,
		Errors:      []int{403, 404},
	}, h.skipStarterTask)

	huma.Register(api, huma.Operation{
		OperationID: "save-starter-profile",
		Method:      http.MethodPut,
		Path:        "/workspaces/{id}/starter-profile",
		Summary:     "Answer or skip the sign-up questions",
		Description: "Stores what the organization mostly posts and whether a team uses it. Empty answers record that the questions were skipped. A team on the free plan gets the seat it needs to invite a colleague.",
		Tags:        []string{tagWorkspaces},
		Middlewares: authenticated,
		Errors:      []int{403, 404, 422},
	}, h.saveStarterProfile)
}

func (h *WorkspaceHandler) skipStarterTask(ctx context.Context, input *SkipStarterTaskInput) (*StarterTasksOutput, error) {
	workspace, err := h.rhythmWorkspace(ctx, input.PathID, workspaceaccess.LevelAdminister)
	if err != nil {
		return nil, err
	}
	if !startertasks.Known(input.TaskKey) {
		return nil, huma.Error404NotFound("starter task not found")
	}
	if err := startertasks.SetSkipped(ctx, h.db, workspace.OrganizationID, input.TaskKey, input.Body.Skipped, time.Now().UTC()); err != nil {
		return nil, huma.Error500InternalServerError("failed to skip the starter task")
	}
	_, progress, err := h.starterTasks(ctx, workspace)
	if err != nil {
		return nil, err
	}
	return &StarterTasksOutput{Body: starterTasksResponse(progress, nil)}, nil
}

func (h *WorkspaceHandler) saveStarterProfile(ctx context.Context, input *SaveStarterProfileInput) (*StarterTasksOutput, error) {
	workspace, err := h.rhythmWorkspace(ctx, input.PathID, workspaceaccess.LevelAdminister)
	if err != nil {
		return nil, err
	}
	plan, _, err := h.starterTasks(ctx, workspace)
	if err != nil {
		return nil, err
	}
	profile := startertasks.Profile{ContentKind: input.Body.ContentKind, TeamUse: input.Body.TeamUse}
	if err := startertasks.SaveProfile(ctx, h.db, workspace.OrganizationID, middleware.GetUserID(ctx), profile, plan, time.Now().UTC()); err != nil {
		if errors.Is(err, startertasks.ErrInvalidProfile) {
			return nil, huma.Error422UnprocessableEntity("This answer is not one of the choices.")
		}
		return nil, huma.Error500InternalServerError("failed to save the answers")
	}
	_, progress, err := h.starterTasks(ctx, workspace)
	if err != nil {
		return nil, err
	}
	return &StarterTasksOutput{Body: starterTasksResponse(progress, nil)}, nil
}

func (h *WorkspaceHandler) starterTasks(ctx context.Context, workspace models.Workspace) (entitlements.Plan, startertasks.Progress, error) {
	var plan entitlements.Plan
	if describer, ok := h.entitlement.(entitlements.PlanDescriber); ok {
		described, err := describer.DescribePlan(ctx, entitlements.Request{WorkspaceID: workspace.ID})
		if err != nil {
			return plan, startertasks.Progress{}, huma.Error500InternalServerError("failed to load the plan")
		}
		plan = described
	}
	progress, err := startertasks.Load(ctx, h.db, workspace, plan, h.translationAvailable, time.Now().UTC())
	if err != nil {
		return plan, startertasks.Progress{}, huma.Error500InternalServerError("failed to load starter tasks")
	}
	return plan, progress, nil
}

func starterTasksResponse(progress startertasks.Progress, paid []string) StarterTasksResponse {
	response := StarterTasksResponse{
		Rewards: progress.Rewards, Day: progress.Day, DraftID: progress.DraftID,
		Profile: StarterProfile{Answered: progress.Profile.Answered, ContentKind: progress.Profile.ContentKind, TeamUse: progress.Profile.TeamUse},
		Tasks:   make([]StarterTask, 0, len(progress.Tasks)), Paid: []string{},
	}
	if paid != nil {
		response.Paid = paid
	}
	for _, task := range progress.Tasks {
		item := StarterTask{
			Key: task.Key, State: string(task.State), UnlockDay: task.UnlockDay,
			Rewarded: task.Rewarded, RewardPending: task.RewardPending,
		}
		if task.Reward != (startertasks.Reward{}) {
			item.Reward = &StarterTaskReward{LimitKey: string(task.Reward.Limit), Amount: task.Reward.Amount}
		}
		response.Tasks = append(response.Tasks, item)
	}
	return response
}
