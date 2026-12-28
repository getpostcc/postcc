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

type StarterTask struct {
	Key   string `json:"key" doc:"Task key: first_draft, first_account, invite_colleague, first_post, weekly_goal, second_language, second_platform or three_in_week"`
	State string `json:"state" enum:"open,done,skipped" doc:"Where the task stands"`
}

type StarterProfile struct {
	Answered    bool   `json:"answered" doc:"Whether the sign-up questions were answered or skipped"`
	ContentKind string `json:"content_kind" enum:",short_video,long_video,images_text" doc:"What the organization mostly posts; empty when not said"`
	TeamUse     string `json:"team_use" enum:",solo,team" doc:"Whether one person or a team uses it; empty when not said"`
}

type StarterTasksResponse struct {
	Profile StarterProfile `json:"profile" doc:"What the organization said about itself after signing up"`
	Tasks   []StarterTask  `json:"tasks" doc:"The starter tasks in order"`
	DraftID string         `json:"draft_id" doc:"The Workspace's most recently edited draft with content, so the publish task can open it; empty when there is none"`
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
		Description: "Whether a task is finished is read from the organization's posts, accounts and weekly goal.",
		Tags:        []string{tagWorkspaces},
		Middlewares: authenticated,
		Errors:      []int{403, 404},
	}, func(ctx context.Context, input *StarterTasksInput) (*StarterTasksOutput, error) {
		workspace, err := h.rhythmWorkspace(ctx, input.PathID, workspaceaccess.LevelRead)
		if err != nil {
			return nil, err
		}
		return h.starterTasks(ctx, workspace)
	})

	huma.Register(api, huma.Operation{
		OperationID: "skip-starter-task",
		Method:      http.MethodPut,
		Path:        "/workspaces/{id}/starter-tasks/{task_key}/skip",
		Summary:     "Skip a starter task or put it back",
		Description: "Skipping applies to the whole organization.",
		Tags:        []string{tagWorkspaces},
		Middlewares: authenticated,
		Errors:      []int{403, 404},
	}, h.skipStarterTask)

	huma.Register(api, huma.Operation{
		OperationID: "save-starter-profile",
		Method:      http.MethodPut,
		Path:        "/workspaces/{id}/starter-profile",
		Summary:     "Answer or skip the sign-up questions",
		Description: "Stores what the organization mostly posts and whether a team uses it. Empty answers record that the questions were skipped.",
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
	return h.starterTasks(ctx, workspace)
}

func (h *WorkspaceHandler) saveStarterProfile(ctx context.Context, input *SaveStarterProfileInput) (*StarterTasksOutput, error) {
	workspace, err := h.rhythmWorkspace(ctx, input.PathID, workspaceaccess.LevelAdminister)
	if err != nil {
		return nil, err
	}
	profile := startertasks.Profile{ContentKind: input.Body.ContentKind, TeamUse: input.Body.TeamUse}
	if err := startertasks.SaveProfile(ctx, h.db, workspace.OrganizationID, middleware.GetUserID(ctx), profile, time.Now().UTC()); err != nil {
		if errors.Is(err, startertasks.ErrInvalidProfile) {
			return nil, huma.Error422UnprocessableEntity("This answer is not one of the choices.")
		}
		return nil, huma.Error500InternalServerError("failed to save the answers")
	}
	return h.starterTasks(ctx, workspace)
}

func (h *WorkspaceHandler) starterTasks(ctx context.Context, workspace models.Workspace) (*StarterTasksOutput, error) {
	plan, err := entitlements.DescribeWithDB(ctx, h.entitlement, h.db, workspace.ID)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to load the plan")
	}
	progress, err := startertasks.Load(ctx, h.db, workspace, plan, h.translationAvailable)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to load starter tasks")
	}
	response := StarterTasksResponse{
		DraftID: progress.DraftID,
		Profile: StarterProfile{Answered: progress.Profile.Answered, ContentKind: progress.Profile.ContentKind, TeamUse: progress.Profile.TeamUse},
		Tasks:   make([]StarterTask, 0, len(progress.Tasks)),
	}
	for _, task := range progress.Tasks {
		response.Tasks = append(response.Tasks, StarterTask{Key: task.Key, State: string(task.State)})
	}
	return &StarterTasksOutput{Body: response}, nil
}
