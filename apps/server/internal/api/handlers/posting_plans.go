package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/postingplans"
	"github.com/openpost/backend/internal/services/workspaceaccess"
	"github.com/uptrace/bun"
)

// Posting plans: named weekly posting times a post is queued into. The
// Workspace's own posting schedule is the plan with ID "default".

type PostingPlansOutput struct {
	Body struct {
		Timezone string              `json:"timezone" doc:"Time zone the plan times are in"`
		Plans    []postingplans.Plan `json:"plans" doc:"The default plan first, then the named plans"`
		// Suggestions let an editor fill unsaved times with what posts_per_day would save.
		Suggestions []PostingPlanSuggestion `json:"suggestions" doc:"The times posts_per_day fills in, for 1 to 10 posts a day"`
	}
}

type PostingPlanSuggestion struct {
	PostsPerDay int                `json:"posts_per_day"`
	Times       []PostingPlanClock `json:"times"`
}

type PostingPlanClock struct {
	Hour   int `json:"hour"`
	Minute int `json:"minute"`
}

func postingPlanSuggestions() []PostingPlanSuggestion {
	suggestions := make([]PostingPlanSuggestion, 0, len(suggestionTemplates))
	for perDay := 1; perDay <= len(suggestionTemplates); perDay++ {
		suggestion := PostingPlanSuggestion{PostsPerDay: perDay, Times: []PostingPlanClock{}}
		for _, slot := range suggestionTemplates[perDay] {
			suggestion.Times = append(suggestion.Times, PostingPlanClock{Hour: slot.Hour, Minute: slot.Minute})
		}
		suggestions = append(suggestions, suggestion)
	}
	return suggestions
}

type PostingPlanOutput struct {
	Body postingplans.Plan
}

type ListPostingPlansInput struct {
	WorkspaceID string `query:"workspace_id" required:"true" doc:"Workspace ID"`
}

// PostingPlanBody creates or changes a plan. times replaces every time of
// the plan; posts_per_day fills it with suggested times instead.
type PostingPlanBody struct {
	WorkspaceID string                    `json:"workspace_id" minLength:"1" doc:"Workspace ID"`
	Name        *string                   `json:"name,omitempty" maxLength:"80" doc:"Plan name; required for a new plan. The default plan keeps its name."`
	Times       *[]postingplans.TimeInput `json:"times,omitempty" maxItems:"200" doc:"Complete replacement list of weekly times. An empty list removes every time."`
	PostsPerDay int                       `json:"posts_per_day,omitempty" minimum:"0" maximum:"10" doc:"Fill the plan with suggested times for this many posts a day, replacing its times. Do not combine with times."`
	Days        []int                     `json:"days,omitempty" maxItems:"7" doc:"Days for posts_per_day, 0=Sunday to 6=Saturday. Omit for every day."`
	AccountID   string                    `json:"account_id,omitempty" doc:"With posts_per_day: make the suggested times apply to this account only, keeping the plan's other times."`
}

type CreatePostingPlanInput struct {
	Body PostingPlanBody
}

type UpdatePostingPlanInput struct {
	PlanID string `path:"id" doc:"Plan ID, or default"`
	Body   PostingPlanBody
}

type DeletePostingPlanInput struct {
	PlanID      string `path:"id" doc:"Plan ID"`
	WorkspaceID string `query:"workspace_id" required:"true" doc:"Workspace ID"`
}

type PlacePostingPlanInput struct {
	PlanID string `path:"id" doc:"Plan ID, or default"`
	Body   struct {
		WorkspaceID   string   `json:"workspace_id" minLength:"1" doc:"Workspace ID"`
		AccountIDs    []string `json:"account_ids" minItems:"1" maxItems:"100" doc:"Accounts the post goes to"`
		Count         int      `json:"count,omitempty" minimum:"0" maximum:"20" doc:"How many posts to place in a row; defaults to 1"`
		ExcludePostID string   `json:"exclude_post_id,omitempty" doc:"Post being placed again, left out of the busy times"`
	}
}

type PlacePostingPlanOutput struct {
	Body struct {
		Timezone   string                   `json:"timezone" doc:"Workspace time zone"`
		Customary  bool                     `json:"customary" doc:"The default plan has no times yet, so 08:00, 12:00 and 18:00 were used"`
		Placements []postingplans.Placement `json:"placements" doc:"One entry per post, earliest first. at is the post's scheduled_at; destinations gives each account's time."`
	}
}

// RegisterPlans adds the posting plan operations.
func (h *PostingScheduleHandler) RegisterPlans(api huma.API) {
	auth := huma.Middlewares{middleware.AuthMiddleware(api, h.auth)}
	huma.Register(api, huma.Operation{
		OperationID: "list-posting-plans", Method: http.MethodGet, Path: "/posting-plans",
		Summary: "List posting plans", Tags: []string{tagPostingSchedules}, Middlewares: auth, Errors: []int{403},
	}, h.listPlans)
	huma.Register(api, huma.Operation{
		OperationID: "create-posting-plan", Method: http.MethodPost, Path: "/posting-plans",
		Summary: "Create a posting plan", Tags: []string{tagPostingSchedules}, Middlewares: auth, Errors: []int{400, 403},
	}, h.createPlan)
	huma.Register(api, huma.Operation{
		OperationID: "update-posting-plan", Method: http.MethodPatch, Path: "/posting-plans/{id}",
		Summary: "Rename a posting plan or replace its times", Tags: []string{tagPostingSchedules}, Middlewares: auth, Errors: []int{400, 403, 404},
	}, h.updatePlan)
	huma.Register(api, huma.Operation{
		OperationID: "delete-posting-plan", Method: http.MethodDelete, Path: "/posting-plans/{id}",
		Summary:     "Delete a posting plan",
		Description: "Removes the plan and its times. Posts already scheduled from it keep their times.",
		Tags:        []string{tagPostingSchedules}, Middlewares: auth, Errors: []int{400, 403, 404},
	}, h.deletePlan)
	huma.Register(api, huma.Operation{
		OperationID: "place-in-posting-plan", Method: http.MethodPost, Path: "/posting-plans/{id}/placement",
		Summary:     "Find the next free times of a posting plan",
		Description: "Changes nothing. Save the result on the post as scheduled_at and destination_schedules, then schedule it.",
		Tags:        []string{tagPostingSchedules}, Middlewares: auth, Errors: []int{400, 403, 404, 409},
	}, h.placeInPlan)
}

func (h *PostingScheduleHandler) listPlans(ctx context.Context, input *ListPostingPlansInput) (*PostingPlansOutput, error) {
	if err := requireWorkspaceLevel(ctx, h.db, input.WorkspaceID, middleware.GetUserID(ctx), workspaceaccess.LevelRead); err != nil {
		return nil, err
	}
	workspace, _, err := loadPlanWorkspace(ctx, h.db, input.WorkspaceID)
	if err != nil {
		return nil, err
	}
	plans, err := postingplans.List(ctx, h.db, input.WorkspaceID)
	if err != nil {
		return nil, postingPlanError(err)
	}
	if plans, err = plansWithinReach(ctx, h.db, plans); err != nil {
		return nil, err
	}
	output := &PostingPlansOutput{}
	output.Body.Timezone = workspace.Timezone
	output.Body.Plans = plans
	output.Body.Suggestions = postingPlanSuggestions()
	return output, nil
}

func (h *PostingScheduleHandler) createPlan(ctx context.Context, input *CreatePostingPlanInput) (*PostingPlanOutput, error) {
	return h.savePlan(ctx, "", input.Body)
}

func (h *PostingScheduleHandler) updatePlan(ctx context.Context, input *UpdatePostingPlanInput) (*PostingPlanOutput, error) {
	return h.savePlan(ctx, input.PlanID, input.Body)
}

func (h *PostingScheduleHandler) savePlan(ctx context.Context, planID string, body PostingPlanBody) (*PostingPlanOutput, error) {
	if err := requireWorkspaceLevel(ctx, h.db, body.WorkspaceID, middleware.GetUserID(ctx), workspaceaccess.LevelAdminister); err != nil {
		return nil, err
	}
	plan, err := savePostingPlan(ctx, h.db, planID, body)
	if err != nil {
		return nil, err
	}
	return &PostingPlanOutput{Body: plan}, nil
}

// savePostingPlan saves a plan for the REST and MCP operations alike, after
// the caller checked that the user administers the Workspace.
func savePostingPlan(ctx context.Context, db *bun.DB, planID string, body PostingPlanBody) (postingplans.Plan, error) {
	save := postingplans.SaveInput{PlanID: planID, Name: body.Name, Times: body.Times}
	if body.PostsPerDay > 0 {
		if body.Times != nil {
			return postingplans.Plan{}, huma.Error400BadRequest("Send either times or posts_per_day, not both.")
		}
		times, err := suggestedPlanTimes(ctx, db, planID, body)
		if err != nil {
			return postingplans.Plan{}, err
		}
		save.Times = &times
	}
	if err := keepPlanTimesOutOfReach(ctx, db, body.WorkspaceID, &save); err != nil {
		return postingplans.Plan{}, err
	}
	plan, err := postingplans.Save(ctx, db, body.WorkspaceID, save)
	if err != nil {
		return postingplans.Plan{}, postingPlanError(err)
	}
	plan, _, err = planWithinReach(ctx, db, plan)
	return plan, err
}

// suggestedPlanTimes builds the suggested times for posts_per_day. With an
// account, they replace only that account's times and the plan's others stay.
func suggestedPlanTimes(ctx context.Context, db bun.IDB, planID string, body PostingPlanBody) ([]postingplans.TimeInput, error) {
	days, err := suggestionDays(body.Days)
	if err != nil {
		return nil, err
	}
	times := []postingplans.TimeInput{}
	if planID != "" && body.AccountID != "" {
		current, err := postingplans.Get(ctx, db, body.WorkspaceID, planID)
		if err != nil {
			return nil, postingPlanError(err)
		}
		if current, _, err = planWithinReach(ctx, db, current); err != nil {
			return nil, err
		}
		for _, slot := range current.Times {
			if slot.AccountID != body.AccountID {
				times = append(times, postingplans.TimeInput{Days: []int{slot.Day}, Hour: slot.Hour, Minute: slot.Minute, AccountID: slot.AccountID, Label: slot.Label})
			}
		}
	}
	for _, slot := range suggestionTemplates[body.PostsPerDay] {
		times = append(times, postingplans.TimeInput{Days: days, Hour: slot.Hour, Minute: slot.Minute, AccountID: body.AccountID, Label: slot.Label})
	}
	return times, nil
}

func (h *PostingScheduleHandler) deletePlan(ctx context.Context, input *DeletePostingPlanInput) (*struct{}, error) {
	if err := requireWorkspaceLevel(ctx, h.db, input.WorkspaceID, middleware.GetUserID(ctx), workspaceaccess.LevelAdminister); err != nil {
		return nil, err
	}
	if err := postingplans.Delete(ctx, h.db, input.WorkspaceID, input.PlanID); err != nil {
		return nil, postingPlanError(err)
	}
	return nil, nil
}

func (h *PostingScheduleHandler) placeInPlan(ctx context.Context, input *PlacePostingPlanInput) (*PlacePostingPlanOutput, error) {
	if err := requireWorkspaceLevel(ctx, h.db, input.Body.WorkspaceID, middleware.GetUserID(ctx), workspaceaccess.LevelRead); err != nil {
		return nil, err
	}
	workspace, loc, err := loadPlanWorkspace(ctx, h.db, input.Body.WorkspaceID)
	if err != nil {
		return nil, err
	}
	result, err := postingplans.Place(ctx, h.db, postingplans.PlaceInput{
		WorkspaceID: workspace.ID, PlanID: input.PlanID, AccountIDs: input.Body.AccountIDs,
		Count: max(input.Body.Count, 1), After: time.Now(), Location: loc,
		DelayMinutes: workspace.RandomDelayMinutes, ExcludePublicationID: input.Body.ExcludePostID,
	})
	if err != nil {
		return nil, postingPlanError(err)
	}
	output := &PlacePostingPlanOutput{}
	output.Body.Timezone = loc.String()
	output.Body.Customary = result.Customary
	output.Body.Placements = result.Placements
	return output, nil
}

// loadPlanWorkspace reads the Workspace and its time zone, falling back to
// UTC like the other schedule operations.
func loadPlanWorkspace(ctx context.Context, db bun.IDB, workspaceID string) (models.Workspace, *time.Location, error) {
	var workspace models.Workspace
	if err := db.NewSelect().Model(&workspace).Where("id = ?", workspaceID).Scan(ctx); err != nil {
		return workspace, nil, huma.Error500InternalServerError("failed to fetch workspace")
	}
	loc, err := time.LoadLocation(workspace.Timezone)
	if err != nil || workspace.Timezone == "" {
		loc = time.UTC
		workspace.Timezone = "UTC"
	}
	return workspace, loc, nil
}

func postingPlanError(err error) error {
	var status huma.StatusError
	switch {
	case errors.As(err, &status):
		return err
	case errors.Is(err, postingplans.ErrInvalid):
		return huma.Error400BadRequest(postingPlanMessage(err))
	case errors.Is(err, postingplans.ErrNotFound):
		return huma.Error404NotFound("Posting plan not found.")
	case errors.Is(err, postingplans.ErrNoFreeTime):
		return huma.Error409Conflict("This plan has no free time in the next three months. Add times or choose another plan.")
	default:
		return huma.Error500InternalServerError("failed to use the posting plan")
	}
}

// postingPlanMessage turns a service validation error into a sentence.
func postingPlanMessage(err error) string {
	message := strings.TrimPrefix(err.Error(), postingplans.ErrInvalid.Error()+": ")
	if message == "" {
		return "Check the posting plan and try again."
	}
	return strings.ToUpper(message[:1]) + message[1:] + "."
}
