package handlers

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/openpost/backend/internal/services/billing"
)

// get_allowance tells an assistant whether anything can go out before it
// writes a week of posts, and how many accounts, members and AI actions the
// plan has left. It reads the same numbers as the plan page.

const mcpToolGetAllowance = "get_allowance"

func mcpGetAllowanceTool() mcpOperationDefinition {
	return mcpOperationDescriptor(map[string]any{
		"name":  mcpToolGetAllowance,
		"title": "Get plan allowance",
		"description": "Read the workspace's plan: whether posts can go out now (can_publish), whether a free trial runs and until when, and how much of the connected accounts, team members, AI actions and stored media is used. " +
			"Each item gives limit, used and left; unlimited items say so. renews_at is when the monthly AI actions start again. " +
			"Without a plan everything can still be prepared: when can_publish is false, save drafts and tell the user that a plan is needed before anything goes out.",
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

type mcpAllowanceItem struct {
	Key       string `json:"key"`
	Unlimited bool   `json:"unlimited"`
	Limit     int64  `json:"limit,omitempty"`
	Used      int64  `json:"used"`
	Left      *int64 `json:"left,omitempty"`
}

func (h *MCPHandler) getAllowance(ctx context.Context, userID string, args map[string]any) (any, *mcpError) {
	var input struct {
		WorkspaceID string `json:"workspace_id"`
	}
	if err := decodeMCPArguments(args, &input); err != nil {
		return nil, &mcpError{Code: -32602, Message: "invalid get_allowance arguments"}
	}
	if rpcErr := h.ensureWorkspaceAccess(ctx, userID, input.WorkspaceID); rpcErr != nil {
		return nil, rpcErr
	}
	if h.allowance == nil {
		return nil, &mcpError{Code: -32603, Message: "the plan allowance is not available"}
	}
	allowance, err := h.allowance.workspaceAllowance(ctx, strings.TrimSpace(input.WorkspaceID), time.Now().UTC())
	if err != nil {
		return nil, &mcpError{Code: -32603, Message: "failed to load the plan allowance"}
	}

	items := make([]mcpAllowanceItem, 0, len(allowance.Items))
	for _, item := range allowance.Items {
		out := mcpAllowanceItem{Key: item.Key, Unlimited: item.Unlimited, Used: item.Used}
		if !item.Unlimited {
			left := max(item.Limit-item.Used, 0)
			out.Limit, out.Left = item.Limit, &left
		}
		items = append(items, out)
	}
	return map[string]any{
		"content": []mcpContent{{Type: "text", Text: mcpAllowanceSummary(allowance)}},
		"structuredContent": map[string]any{
			"plan_id":               allowance.PlanID,
			"plan_state":            allowance.Standing.State,
			"can_publish":           allowance.Standing.CanPublish,
			"subscription_required": allowance.SubscriptionRequired,
			"ends_at":               allowance.Standing.EndsAt,
			"waiting_posts":         allowance.Standing.WaitingPosts,
			"renews_at":             allowance.RenewsAt.Format(time.RFC3339),
			"items":                 items,
		},
	}, nil
}

// mcpAllowanceSummary says in a sentence or two whether anything can go out. A
// gifted plan is told like any other that runs, without a word about paying.
func mcpAllowanceSummary(allowance WorkspaceAllowanceResponse) string {
	standing := allowance.Standing
	name := allowance.PlanID
	if plan, known := billing.GetPlanConfig(allowance.PlanID); known {
		name = plan.Name
	}
	switch standing.State {
	case string(billing.PlanStateTrialing):
		summary := "The free trial of the " + name + " plan is running, and posts can go out."
		if standing.EndsAt != nil {
			summary += " It ends on " + standing.EndsAt.Format("2 January 2006") + " (UTC)."
		}
		return summary
	case string(billing.PlanStateNone), string(billing.PlanStateEnded):
		summary := "No plan is running, so nothing can go out yet. Accounts can be connected and drafts written; publishing, scheduling and replying need a plan."
		if standing.WaitingPosts > 0 {
			summary += fmt.Sprintf(" %d scheduled posts wait for one.", standing.WaitingPosts)
		}
		return summary
	case string(billing.PlanStatePastDue):
		if standing.CanPublish && standing.GraceEndsAt != nil {
			return "The last payment for the plan failed. Posts still go out until " + standing.GraceEndsAt.Format("2 January 2006, 15:04") + " (UTC). The user should update the payment method on the plan page before then."
		}
		return "The last payment for the plan failed, so nothing can go out until it is made. The user can update the payment method on the plan page."
	default:
		return "Posts can go out. There is no limit on how many."
	}
}

// SetWorkspaceAllowance shares the plan page's allowance reader with MCP.
func (h *MCPHandler) SetWorkspaceAllowance(workspaces *WorkspaceHandler) {
	h.allowance = workspaces
}
