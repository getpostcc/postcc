package handlers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/publishingrhythm"
	"github.com/openpost/backend/internal/services/workspaceaccess"
	"github.com/uptrace/bun"
)

type WorkspaceRhythmResponse struct {
	Goal        int    `json:"goal" doc:"Posts the Workspace means to send each week. Zero when no goal is set."`
	WeekStart   string `json:"week_start" format:"date" doc:"First day of the current week in the Workspace's time zone"`
	WeekEnd     string `json:"week_end" format:"date" doc:"Last day of the current week in the Workspace's time zone"`
	Published   int    `json:"published" doc:"Posts that reached at least one destination this week"`
	Scheduled   int    `json:"scheduled" doc:"Posts still waiting to go out this week"`
	StreakWeeks int    `json:"streak_weeks" doc:"Unbroken run of weeks with a post sent. The current week counts once a post went out and does not break the run before it ends."`
	State       string `json:"state" enum:"none,scheduled,published,paused" doc:"Where the current week stands"`
	PausedUntil string `json:"paused_until" doc:"Last day of the pause in force (YYYY-MM-DD): one that covers this week, or begins next week when this week already has a post. Empty when there is none."`
}

type GetWorkspaceRhythmInput struct {
	PathID string `path:"id" doc:"Workspace ID"`
}

type WorkspaceRhythmOutput struct {
	Body WorkspaceRhythmResponse
}

type SetWorkspaceWeeklyGoalInput struct {
	PathID string `path:"id" doc:"Workspace ID"`
	Body   struct {
		Posts     int  `json:"posts" minimum:"0" maximum:"50" doc:"Posts to send each week. Zero removes the goal."`
		PlanTimes bool `json:"plan_times,omitempty" doc:"Also create weekly posting times that fit the goal when the Workspace has none"`
	}
}

type SetWorkspaceStreakPauseInput struct {
	PathID string `path:"id" doc:"Workspace ID"`
	Body   struct {
		Weeks int `json:"weeks" minimum:"0" maximum:"4" doc:"Weeks the streak waits, starting with the current one, or the next when the current week already has a post. Zero resumes at once."`
	}
}

// RegisterRhythmRoutes registers a Workspace's weekly goal and publishing streak.
func (h *WorkspaceHandler) RegisterRhythmRoutes(api huma.API) {
	authenticated := huma.Middlewares{middleware.AuthMiddleware(api, h.auth)}
	huma.Register(api, huma.Operation{
		OperationID: "get-workspace-rhythm",
		Method:      http.MethodGet,
		Path:        "/workspaces/{id}/rhythm",
		Summary:     "Get the Workspace's weekly goal, progress and publishing streak",
		Description: "Counts from stored posts. Weeks follow the Workspace's time zone and first weekday.",
		Tags:        []string{tagWorkspaces},
		Middlewares: authenticated,
		Errors:      []int{403, 404},
	}, func(ctx context.Context, input *GetWorkspaceRhythmInput) (*WorkspaceRhythmOutput, error) {
		workspace, err := h.rhythmWorkspace(ctx, input.PathID, workspaceaccess.LevelRead)
		if err != nil {
			return nil, err
		}
		return h.workspaceRhythm(ctx, workspace)
	})

	huma.Register(api, huma.Operation{
		OperationID: "set-workspace-weekly-goal",
		Method:      http.MethodPut,
		Path:        "/workspaces/{id}/weekly-goal",
		Summary:     "Set how many posts the Workspace means to send each week",
		Tags:        []string{tagWorkspaces},
		Middlewares: authenticated,
		Errors:      []int{403, 404, 422},
	}, func(ctx context.Context, input *SetWorkspaceWeeklyGoalInput) (*WorkspaceRhythmOutput, error) {
		workspace, err := h.rhythmWorkspace(ctx, input.PathID, workspaceaccess.LevelAdminister)
		if err != nil {
			return nil, err
		}
		err = h.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
			if goalErr := publishingrhythm.SetGoal(ctx, tx, workspace.ID, middleware.GetUserID(ctx), input.Body.Posts, time.Now().UTC()); goalErr != nil {
				return goalErr
			}
			if !input.Body.PlanTimes || input.Body.Posts == 0 {
				return nil
			}
			return planPostingTimesForGoal(ctx, tx, workspace.ID, input.Body.Posts)
		})
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to save the weekly goal")
		}
		return h.workspaceRhythm(ctx, workspace)
	})

	huma.Register(api, huma.Operation{
		OperationID: "set-workspace-streak-pause",
		Method:      http.MethodPut,
		Path:        "/workspaces/{id}/streak-pause",
		Summary:     "Pause or resume the Workspace's publishing streak",
		Description: "A paused week neither breaks the streak nor adds to it. A streak waits for 4 weeks in a row at most.",
		Tags:        []string{tagWorkspaces},
		Middlewares: authenticated,
		Errors:      []int{403, 404, 409, 422},
	}, func(ctx context.Context, input *SetWorkspaceStreakPauseInput) (*WorkspaceRhythmOutput, error) {
		workspace, err := h.rhythmWorkspace(ctx, input.PathID, workspaceaccess.LevelAdminister)
		if err != nil {
			return nil, err
		}
		err = publishingrhythm.Pause(ctx, h.db, workspace, input.Body.Weeks, time.Now().UTC())
		if errors.Is(err, publishingrhythm.ErrPauseTooLong) {
			return nil, huma.Error409Conflict("The streak has already been paused for part of this stretch. It can stay paused for 4 weeks in a row at most.")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to pause the streak")
		}
		return h.workspaceRhythm(ctx, workspace)
	})
}

func (h *WorkspaceHandler) rhythmWorkspace(ctx context.Context, workspaceID string, level workspaceaccess.Level) (models.Workspace, error) {
	if err := requireWorkspaceLevel(ctx, h.db, workspaceID, middleware.GetUserID(ctx), level); err != nil {
		return models.Workspace{}, err
	}
	var workspace models.Workspace
	if err := h.db.NewSelect().Model(&workspace).Where("id = ?", workspaceID).Scan(ctx); err != nil {
		return models.Workspace{}, huma.Error404NotFound("workspace not found")
	}
	return workspace, nil
}

func (h *WorkspaceHandler) workspaceRhythm(ctx context.Context, workspace models.Workspace) (*WorkspaceRhythmOutput, error) {
	rhythm, err := publishingrhythm.Load(ctx, h.db, workspace, time.Now().UTC())
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to load the publishing rhythm")
	}
	response := WorkspaceRhythmResponse{
		Goal:        rhythm.Goal,
		WeekStart:   rhythm.WeekStart.Format(time.DateOnly),
		WeekEnd:     rhythm.WeekEnd.Format(time.DateOnly),
		Published:   rhythm.Published,
		Scheduled:   rhythm.Scheduled,
		StreakWeeks: rhythm.StreakWeeks,
		State:       string(rhythm.State),
	}
	if !rhythm.PausedUntil.IsZero() {
		response.PausedUntil = rhythm.PausedUntil.Format(time.DateOnly)
	}
	return &WorkspaceRhythmOutput{Body: response}, nil
}

// goalDays spreads up to seven posts over the week, one a day, leaving the
// weekend free for as long as the goal allows. Days are 0 (Sunday) to 6.
var goalDays = map[int][]int{
	1: {3},
	2: {2, 4},
	3: {1, 3, 5},
	4: {1, 2, 4, 5},
	5: {1, 2, 3, 4, 5},
	6: {1, 2, 3, 4, 5, 6},
	7: {0, 1, 2, 3, 4, 5, 6},
}

// planPostingTimesForGoal gives a Workspace without posting times enough
// weekly slots to meet its goal. A Workspace that already has times keeps
// them untouched: they are its own choice.
func planPostingTimesForGoal(ctx context.Context, tx bun.Tx, workspaceID string, posts int) error {
	exists, err := tx.NewSelect().Model((*models.PostingSchedule)(nil)).Where("workspace_id = ?", workspaceID).Where(defaultPlanSharedTimes).Exists(ctx)
	if err != nil || exists {
		return err
	}
	days, perDay := goalDays[posts], 1
	if days == nil {
		days = goalDays[7]
		perDay = min((posts+6)/7, 10)
	}
	schedules := buildSuggestedSchedules(workspaceID, days, suggestionTemplates[perDay], map[[3]int]bool{})
	if len(schedules) == 0 {
		return nil
	}
	_, err = tx.NewInsert().Model(&schedules).Exec(ctx)
	return err
}
