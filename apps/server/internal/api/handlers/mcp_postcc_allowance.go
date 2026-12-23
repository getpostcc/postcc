package handlers

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/openpost/backend/internal/services/billing"
	"github.com/openpost/backend/internal/services/entitlements"
)

// get_allowance tells an assistant how much of the plan is left before it
// plans a week of posts, so it can say "3 posts left this month" instead of
// finding out from a refused schedule. It reads the same numbers as the plan
// page and the sidebar card.

const mcpToolGetAllowance = "get_allowance"

func mcpGetAllowanceTool() mcpOperationDefinition {
	return mcpOperationDescriptor(map[string]any{
		"name":  mcpToolGetAllowance,
		"title": "Get plan allowance",
		"description": "Read what the workspace's plan allows this month and how much is used: posts, connected accounts, team members, AI actions and stored media. " +
			"Each item gives limit, used, queued (posts scheduled for later this month) and left; unlimited items say so. renews_at is when the monthly counts start again. trial, when present, is a sign-up trial that lends a paid plan's limits until ends_at. " +
			"Check it before scheduling several posts, and tell the user when a post would go over.",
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
	Queued    int64  `json:"queued,omitempty"`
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
		return nil, &mcpError{Code: -32603, Message: "the plan allowance is not available on this server"}
	}
	allowance, err := h.allowance.workspaceAllowance(ctx, strings.TrimSpace(input.WorkspaceID), time.Now().UTC())
	if err != nil {
		return nil, &mcpError{Code: -32603, Message: "failed to load the plan allowance"}
	}

	items := make([]mcpAllowanceItem, 0, len(allowance.Items))
	summary := ""
	for _, item := range allowance.Items {
		out := mcpAllowanceItem{Key: item.Key, Unlimited: item.Unlimited, Used: item.Used, Queued: item.Queued}
		if !item.Unlimited {
			left := max(item.Limit-item.Used-item.Queued, 0)
			out.Limit, out.Left = item.Limit, &left
		}
		items = append(items, out)
		if item.Key == string(entitlements.LimitPublicationsMonthly) {
			summary = mcpAllowancePostsSummary(out, allowance.RenewsAt)
		}
	}
	if allowance.SubscriptionRequired {
		summary = "This workspace needs an active subscription before it can post."
	}
	structured := map[string]any{
		"plan_id":               allowance.PlanID,
		"subscription_required": allowance.SubscriptionRequired,
		"renews_at":             allowance.RenewsAt.Format(time.RFC3339),
		"items":                 items,
	}
	if allowance.Trial != nil {
		planName := allowance.Trial.PlanID
		if plan, known := billing.GetPlanConfig(allowance.Trial.PlanID); known {
			planName = plan.Name
		}
		structured["trial"] = map[string]any{
			"plan_id":   allowance.Trial.PlanID,
			"plan_name": planName,
			"ends_at":   allowance.Trial.EndsAt.Format(time.RFC3339),
		}
		summary += " A trial of the " + planName + " plan's limits runs until " + allowance.Trial.EndsAt.Format("2 January 2006") + " (UTC); after that the free plan's limits apply again."
	}
	return map[string]any{
		"content":           []mcpContent{{Type: "text", Text: summary}},
		"structuredContent": structured,
	}, nil
}

func mcpAllowancePostsSummary(posts mcpAllowanceItem, renewsAt time.Time) string {
	if posts.Unlimited {
		return "This plan has no monthly post limit."
	}
	text := fmt.Sprintf("%d of %d posts left this month", *posts.Left, posts.Limit)
	if posts.Queued > 0 {
		text += fmt.Sprintf(" (%d scheduled already counted)", posts.Queued)
	}
	return text + ". The count starts again on " + renewsAt.Format("2 January 2006") + " (UTC)."
}

// SetWorkspaceAllowance shares the plan page's allowance reader with MCP.
func (h *MCPHandler) SetWorkspaceAllowance(workspaces *WorkspaceHandler) {
	h.allowance = workspaces
}
