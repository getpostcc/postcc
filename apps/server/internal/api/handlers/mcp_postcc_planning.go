package handlers

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/openpost/backend/internal/capabilities"
	"github.com/openpost/backend/internal/localizedcopy"
	analyticsservice "github.com/openpost/backend/internal/services/analytics"
	"github.com/openpost/backend/internal/services/lastchoices"
)

// What the publish page offers a person, an assistant gets too: the hours an
// account's own results favour, the choices an account made on its last post,
// and the shape of a post's other-language versions.

const mcpToolRecommendTimes = "recommend_post_times"

func mcpRecommendTimesTool() mcpOperationDefinition {
	return mcpOperationDescriptor(map[string]any{
		"name":  mcpToolRecommendTimes,
		"title": "Recommend posting times",
		"description": "Propose up to three upcoming times to schedule a post for these accounts, in the workspace time zone. " +
			"basis own means earlier posts of these accounts did better than usual at that hour (stored results of the last 90 days; an account needs 10 measured posts); " +
			"basis common is a customary hour, offered when their results say nothing yet. Say which it is when you suggest a time. YouTube results are never scored.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"workspace_id": map[string]any{"type": "string", "description": "Workspace ID returned by list_workspaces."},
				"account_ids":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 50, "description": "Accounts the post will go to. Every active account of the workspace when omitted."},
			},
			"required":             []string{"workspace_id"},
			"additionalProperties": false,
		},
	}, mcpOperationQuery, false, false)
}

func (h *MCPHandler) recommendTimes(ctx context.Context, userID string, args map[string]any) (any, *mcpError) {
	var input struct {
		WorkspaceID string   `json:"workspace_id"`
		AccountIDs  []string `json:"account_ids"`
	}
	if err := decodeMCPArguments(args, &input); err != nil {
		return nil, &mcpError{Code: -32602, Message: "invalid recommend_post_times arguments"}
	}
	if rpcErr := h.ensureWorkspaceAccess(ctx, userID, input.WorkspaceID); rpcErr != nil {
		return nil, rpcErr
	}
	if h.analytics == nil {
		return nil, &mcpError{Code: -32603, Message: "posting time recommendations are not available on this server"}
	}
	accountIDs := mcpDistinct(input.AccountIDs)
	if len(accountIDs) > 0 {
		if rpcErr := h.requireWorkspaceAccounts(ctx, input.WorkspaceID, accountIDs); rpcErr != nil {
			return nil, rpcErr
		}
	}
	times, err := h.analytics.RecommendedTimes(ctx, strings.TrimSpace(input.WorkspaceID), analyticsservice.RecommendedTimesOptions{
		AccountIDs: accountIDs, CommonHours: commonPostingHours(),
	})
	if err != nil {
		return nil, &mcpError{Code: -32603, Message: "failed to load posting time recommendations"}
	}
	lines := make([]string, 0, len(times.Times))
	location, locErr := time.LoadLocation(times.TimeZone)
	if locErr != nil {
		location = time.UTC
	}
	for _, at := range times.Times {
		basis := "a customary hour"
		if at.Basis == "own" {
			basis = "these accounts' own results"
		}
		lines = append(lines, fmt.Sprintf("%s (%s)", at.At.In(location).Format(time.RFC3339), basis))
	}
	text := "No time to recommend."
	if len(lines) > 0 {
		text = "Recommended times in " + times.TimeZone + ": " + strings.Join(lines, "; ") + "."
	}
	recommended := make([]map[string]any, 0, len(times.Times))
	for _, at := range times.Times {
		recommended = append(recommended, map[string]any{"at": at.At.In(location).Format(time.RFC3339), "basis": at.Basis})
	}
	return map[string]any{
		"content": []mcpContent{{Type: "text", Text: text}},
		"structuredContent": map[string]any{
			"time_zone": times.TimeZone, "sample": times.Sample, "times": recommended,
		},
	}, nil
}

// SetAnalytics shares the stored results service, which recommends times.
func (h *MCPHandler) SetAnalytics(service *analyticsservice.Service) {
	h.analytics = service
}

// mcpLocalizationsFormat describes a value of the other-language versions
// setting, which describe_destinations otherwise lists only as "json".
const mcpLocalizationsFormat = `JSON array, one object per other language: [{"language":"ja","title":"...","description":"...","link":"https://..."}]. ` +
	`language is one of default_language's options and differs from default_language, which must be set; title and description are written in that language; link is optional.`

// mcpApplyLastChoices marks each setting an account chose on its most recent
// sent or scheduled post, the values the publish page fills in for a person.
// The service leaves out what is written for one post and TikTok's audience
// and interaction settings, which TikTok forbids defaulting.
func (h *MCPHandler) mcpApplyLastChoices(ctx context.Context, workspaceID string, destinations []mcpDestination) error {
	accounts, err := lastchoices.ForWorkspace(ctx, h.db, workspaceID)
	if err != nil {
		return err
	}
	chosen := make(map[string]map[string]any, len(accounts))
	for _, account := range accounts {
		chosen[account.SocialAccountID] = account.Settings
	}
	for d := range destinations {
		previous := chosen[destinations[d].AccountID]
		for s := range destinations[d].Settings {
			setting := &destinations[d].Settings[s]
			if value, ok := previous[setting.Key]; ok && strings.HasPrefix(setting.SetIn, "settings.") {
				setting.LastUsed = value
			}
		}
	}
	return nil
}

func mcpSettingFormat(setting capabilities.SettingDefinition) string {
	if setting.Control == localizedcopy.Control {
		return mcpLocalizationsFormat
	}
	// "language" settings of this type hold one language code.
	if setting.Type == "tags" && (setting.Control != "language" || setting.Key == "languages") {
		return `A list of strings, one per value: ["first value", "second value"].`
	}
	return ""
}
