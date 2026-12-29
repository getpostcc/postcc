package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/postingplans"
	"github.com/openpost/backend/internal/services/workspaceaccess"
)

// Posting plans for assistants: read the plans, set one up, and queue a post
// into one with update_post's posting_plan_id instead of picking a time.

const (
	mcpToolListPostingPlans = "list_posting_plans"
	mcpToolSavePostingPlan  = "save_posting_plan"
)

var mcpWeekdays = [7]string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}

func mcpListPostingPlansTool() mcpOperationDefinition {
	return mcpOperationDescriptor(map[string]any{
		"name":  mcpToolListPostingPlans,
		"title": "List posting plans",
		"description": "List the workspace's posting plans: named weekly posting times a post is queued into with update_post's posting_plan_id. " +
			"The plan with id default is the workspace's own posting schedule. A time with account_id applies to that account only; an account with times of its own in a plan uses only those. Times are in the workspace time zone.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"workspace_id": map[string]any{"type": "string", "description": "Workspace ID returned by list_workspaces."},
			},
			"required":             []string{"workspace_id"},
			"additionalProperties": false,
		},
	}, mcpOperationQuery, false, false)
}

func mcpSavePostingPlanTool() mcpOperationDefinition {
	timeSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"days":       map[string]any{"type": "array", "items": map[string]any{"type": "integer", "minimum": 0, "maximum": 6}, "minItems": 1, "maxItems": 7, "description": "Days of week, 0=Sunday to 6=Saturday."},
			"hour":       map[string]any{"type": "integer", "minimum": 0, "maximum": 23},
			"minute":     map[string]any{"type": "integer", "minimum": 0, "maximum": 59},
			"account_id": map[string]any{"type": "string", "description": "Make the time apply to this account only."},
		},
		"required":             []string{"days", "hour", "minute"},
		"additionalProperties": false,
	}
	return mcpOperationDescriptor(map[string]any{
		"name":  mcpToolSavePostingPlan,
		"title": "Save posting plan",
		"description": "Create a posting plan, or rename one and replace its times. Needs workspace admin access. " +
			"Give times for exact hours, or posts_per_day for suggested ones. Posts already scheduled keep their times. Say what you set up.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"workspace_id":  map[string]any{"type": "string", "description": "Workspace ID returned by list_workspaces."},
				"plan_id":       map[string]any{"type": "string", "description": "Plan to change, from list_posting_plans; default for the workspace's own schedule. Omit to create a plan."},
				"name":          map[string]any{"type": "string", "maxLength": postingplans.MaxNameLength, "description": "Plan name, required for a new plan. The default plan keeps its name."},
				"times":         map[string]any{"type": "array", "items": timeSchema, "maxItems": 200, "description": "Complete replacement list of weekly times. An empty list removes every time."},
				"posts_per_day": map[string]any{"type": "integer", "minimum": 1, "maximum": 10, "description": "Fill the plan with suggested times for this many posts a day instead of times."},
				"days":          map[string]any{"type": "array", "items": map[string]any{"type": "integer", "minimum": 0, "maximum": 6}, "maxItems": 7, "description": "Days for posts_per_day; every day when omitted."},
				"account_id":    map[string]any{"type": "string", "description": "With posts_per_day: the suggested times apply to this account only and the plan's other times stay."},
			},
			"required":             []string{"workspace_id"},
			"additionalProperties": false,
		},
	}, mcpOperationExecute, false, false)
}

func (h *MCPHandler) listPostingPlans(ctx context.Context, userID string, args map[string]any) (any, *mcpError) {
	var input struct {
		WorkspaceID string `json:"workspace_id"`
	}
	if err := decodeMCPArguments(args, &input); err != nil {
		return nil, &mcpError{Code: -32602, Message: "invalid list_posting_plans arguments"}
	}
	if rpcErr := h.ensureWorkspaceAccess(ctx, userID, input.WorkspaceID); rpcErr != nil {
		return nil, rpcErr
	}
	workspace, _, err := loadPlanWorkspace(ctx, h.db, input.WorkspaceID)
	if err != nil {
		return nil, mcpPlanError(err)
	}
	plans, err := postingplans.List(ctx, h.db, input.WorkspaceID)
	if err != nil {
		return nil, mcpPlanError(postingPlanError(err))
	}
	if plans, err = plansWithinReach(ctx, h.db, plans); err != nil {
		return nil, mcpPlanError(err)
	}
	lines := make([]string, 0, len(plans))
	for _, plan := range plans {
		lines = append(lines, mcpPlanSummary(plan))
	}
	return map[string]any{
		"content":           []mcpContent{{Type: "text", Text: "Posting plans (" + workspace.Timezone + "):\n" + strings.Join(lines, "\n")}},
		"structuredContent": map[string]any{"time_zone": workspace.Timezone, "plans": plans},
	}, nil
}

func (h *MCPHandler) savePostingPlan(ctx context.Context, userID string, args map[string]any) (any, *mcpError) {
	var input struct {
		PostingPlanBody
		PlanID string `json:"plan_id"`
	}
	if err := decodeMCPArguments(args, &input); err != nil {
		return nil, &mcpError{Code: -32602, Message: "invalid save_posting_plan arguments"}
	}
	if rpcErr := h.ensureWorkspaceAccess(ctx, userID, input.WorkspaceID); rpcErr != nil {
		return nil, rpcErr
	}
	if err := requireWorkspaceLevel(ctx, h.db, input.WorkspaceID, userID, workspaceaccess.LevelAdminister); err != nil {
		return nil, mcpPlanError(err)
	}
	plan, err := savePostingPlan(ctx, h.db, strings.TrimSpace(input.PlanID), input.PostingPlanBody)
	if err != nil {
		return nil, mcpPlanError(err)
	}
	return map[string]any{
		"content":           []mcpContent{{Type: "text", Text: "Posting plan saved. " + mcpPlanSummary(plan)}},
		"structuredContent": map[string]any{"plan": plan},
	}, nil
}

// applyMCPPostingPlan turns update_post's posting_plan_id into the post's
// scheduled_at and per-account times: the plan's next free time for each
// account the post goes to.
func (h *MCPHandler) applyMCPPostingPlan(ctx context.Context, userID, postID, planID string, body *PublicationUpdateBody) *mcpError {
	if body.ScheduledAt != nil || body.ClearSchedule {
		return &mcpError{Code: -32602, Message: "posting_plan_id cannot be combined with scheduled_at or clear_schedule"}
	}
	post, err := h.publicationHandler().loadPublication(ctx, postID, userID)
	if err != nil {
		return mcpPlanError(err)
	}
	if rpcErr := h.ensureWorkspaceAccess(ctx, userID, post.WorkspaceID); rpcErr != nil {
		return rpcErr
	}
	var renditions []models.Rendition
	if err := h.db.NewSelect().Model(&renditions).Column("social_account_id", "status").
		Where("publication_id = ?", post.ID).Order("position ASC", "id ASC").Scan(ctx); err != nil {
		return &mcpError{Code: -32603, Message: "failed to load the post's accounts"}
	}
	accounts := []string{}
	for _, rendition := range renditions {
		if rendition.Status != models.RenditionStatusPublished {
			accounts = append(accounts, rendition.SocialAccountID)
		}
	}
	if len(renditions) == 0 {
		return &mcpError{Code: -32602, Message: "the post has no accounts yet; add them with set_post_variants first"}
	}
	if len(accounts) == 0 {
		return &mcpError{Code: -32602, Message: "every account on this post has already published it"}
	}
	workspace, loc, err := loadPlanWorkspace(ctx, h.db, post.WorkspaceID)
	if err != nil {
		return mcpPlanError(err)
	}
	result, err := postingplans.Place(ctx, h.db, postingplans.PlaceInput{
		WorkspaceID: workspace.ID, PlanID: planID, AccountIDs: mcpDistinct(accounts), Count: 1,
		After: time.Now(), Location: loc, DelayMinutes: workspace.RandomDelayMinutes, ExcludePublicationID: post.ID,
	})
	if err != nil {
		return mcpPlanError(postingPlanError(err))
	}
	placement := result.Placements[0]
	scheduledAt := placement.At
	schedules := []PublicationDestinationSchedule{}
	if !placement.SameTime() {
		for _, destination := range placement.Destinations {
			schedules = append(schedules, PublicationDestinationSchedule{SocialAccountID: destination.AccountID, ScheduledAt: destination.At})
		}
	}
	body.ScheduledAt = &scheduledAt
	body.DestinationSchedules = &schedules
	return nil
}

// mcpPlanSummary writes a plan as one line: its name and its times grouped
// by hour, such as "every day 09:00, 12:00; Mon, Wed 21:30 for account x".
func mcpPlanSummary(plan postingplans.Plan) string {
	name := fmt.Sprintf("%q (id %s)", plan.Name, plan.ID)
	if plan.Default {
		name = "Default plan, the workspace's posting schedule (id default)"
	}
	if len(plan.Times) == 0 {
		return name + ": no times yet."
	}
	type group struct {
		account string
		days    string
	}
	clocks := map[group][]string{}
	daysByClock := map[string][]int{}
	for _, slot := range plan.Times {
		if !slot.Active {
			continue
		}
		key := fmt.Sprintf("%02d:%02d|%s", slot.Hour, slot.Minute, slot.AccountID)
		daysByClock[key] = append(daysByClock[key], slot.Day)
	}
	for key, days := range daysByClock {
		clock, account, _ := strings.Cut(key, "|")
		clocks[group{account: account, days: mcpDayList(days)}] = append(clocks[group{account: account, days: mcpDayList(days)}], clock)
	}
	parts := make([]string, 0, len(clocks))
	for g, list := range clocks {
		sort.Strings(list)
		part := g.days + " " + strings.Join(list, ", ")
		if g.account != "" {
			part += " for account " + g.account
		}
		parts = append(parts, part)
	}
	sort.Strings(parts)
	return name + ": " + strings.Join(parts, "; ") + "."
}

func mcpDayList(days []int) string {
	seen := [7]bool{}
	for _, day := range days {
		seen[day] = true
	}
	names := []string{}
	for day, on := range seen {
		if on {
			names = append(names, mcpWeekdays[day])
		}
	}
	if len(names) == 7 {
		return "every day"
	}
	return strings.Join(names, ", ")
}

func mcpPlanError(err error) *mcpError {
	var status huma.StatusError
	if errors.As(err, &status) && status.GetStatus() < http.StatusInternalServerError {
		return mcpErrorFromProblem(status)
	}
	return &mcpError{Code: -32603, Message: "failed to use the posting plan"}
}
