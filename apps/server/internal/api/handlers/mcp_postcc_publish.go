package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/openpost/backend/internal/capabilities"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/productbrand"
	"github.com/openpost/backend/internal/services/byhand"
	"github.com/openpost/backend/internal/services/providerreadiness"
	"github.com/uptrace/bun"
)

// PostCC expects most people to publish through their own assistant. An
// assistant reads the whole tool list at the start of every conversation, so
// the default list holds what publishing a post needs and nothing else; the
// editors, the inbox, the Scratchpad and tracked links stay callable and are
// listed in full at /mcp/all. Enforcement is the same in every mode.

// mcpToolModePublish lists the publishing tools only.
const mcpToolModePublish mcpToolMode = "publish"

const (
	mcpToolDescribeDestinations = "describe_destinations"
	mcpToolCreateMediaUpload    = "create_media_upload"
	mcpToolListSettingOptions   = "list_setting_options"
)

// mcpPublishToolNames is the default list, in the order an assistant works:
// where to post, what each place asks for, the file, the post, its checks,
// its schedule, and what happened to it.
var mcpPublishToolNames = []string{
	mcpToolWorkspaces,
	mcpToolAccounts,
	mcpToolDescribeDestinations,
	mcpToolListSettingOptions,
	mcpToolGetAllowance,
	mcpToolListMedia,
	mcpToolGetMedia,
	mcpToolCreateMediaUpload,
	mcpToolUploadURL,
	mcpToolUploadBase64,
	mcpToolCreatePub,
	mcpToolGetPub,
	mcpToolListPubs,
	mcpToolUpdatePub,
	mcpToolPubRenditions,
	mcpToolValidatePub,
	mcpToolSuggestSlot,
	mcpToolRecommendTimes,
	mcpToolListPostingPlans,
	mcpToolSavePostingPlan,
	mcpToolSchedulePub,
	mcpToolCancelPub,
	mcpToolPublishPubNow,
	mcpToolDeletePub,
	mcpToolRetryFailed,
	mcpToolPubEvents,
	mcpToolPostMetrics,
	mcpToolDashboardLink,
	mcpToolSearchDocs,
}

// mcpPublishToolsForScope is the publishing list for a connection. The local
// upload picker follows it because a chat client has no other way to hand
// over a file from the person's device.
func mcpPublishToolsForScope(scope string) []map[string]any {
	byName := map[string]map[string]any{}
	for _, tool := range mcpDirectToolsForScope(scope) {
		name, _ := tool["name"].(string)
		byName[name] = tool
	}
	names := append(slices.Clone(mcpPublishToolNames), mcpToolRenderUpload, mcpToolCreateTicket)
	tools := make([]map[string]any, 0, len(names))
	for _, name := range names {
		// A read-only connection has no tool that changes anything.
		if tool, ok := byName[name]; ok {
			tools = append(tools, mcpSlimTool(mcpBrandedTool(tool)))
		}
	}
	return tools
}

// mcpBrandedTool names the product as its users know it. The descriptors are
// shared with upstream, where they say OpenPost.
func mcpBrandedTool(tool map[string]any) map[string]any {
	encoded, err := json.Marshal(tool)
	if err != nil {
		return tool
	}
	var branded map[string]any
	if err := json.Unmarshal(encoded, &branded); err != nil {
		return tool
	}
	mcpReplaceBrand(branded)
	return branded
}

// mcpThreadPartsStub stands in for the shape of a post's ordered parts. That
// shape is two thirds of what create_post, update_post and set_post_variants
// say about themselves, and a single post, which is what this list is for,
// never sends it. The server accepts the full shape as before.
var mcpThreadPartsStub = map[string]any{
	"type":  "array",
	"items": map[string]any{"type": "object", "additionalProperties": true},
	"description": "Only for a thread, or for a setting describe_destinations places under segments[]: the post's ordered parts, each an object with body, title, description, media and settings. " +
		"Leave it out for a single post. /mcp/all lists the full shape.",
}

// mcpSlimTool shortens a tool's description of itself for the publishing
// list. It takes a copy made by mcpBrandedTool, so the catalog is untouched.
func mcpSlimTool(tool map[string]any) map[string]any {
	mcpDropExamples(tool)
	schema, _ := tool["inputSchema"].(map[string]any)
	properties, _ := schema["properties"].(map[string]any)
	if _, ok := properties["segments"]; ok {
		properties["segments"] = mcpThreadPartsStub
	}
	variants, _ := properties["variants"].(map[string]any)
	items, _ := variants["items"].(map[string]any)
	variant, _ := items["properties"].(map[string]any)
	if _, ok := variant["segments"]; ok {
		variant["segments"] = mcpThreadPartsStub
	}
	return tool
}

// mcpDropExamples removes sample values. The field descriptions and
// describe_destinations say what goes where; the samples repeat it. A map of
// properties is a list of field names, so a field called "examples" stays.
func mcpDropExamples(value any) {
	switch value := value.(type) {
	case map[string]any:
		delete(value, "examples")
		for key, field := range value {
			if properties, ok := field.(map[string]any); ok && key == "properties" {
				for _, property := range properties {
					mcpDropExamples(property)
				}
				continue
			}
			mcpDropExamples(field)
		}
	case []any:
		for _, field := range value {
			mcpDropExamples(field)
		}
	}
}

// mcpBrandedForMode names PostCC in a prompt or resource answer of the
// publish mode that hosted PostCC runs. Other modes keep the upstream text.
func mcpBrandedForMode(value any, mode mcpToolMode) any {
	if mode != mcpToolModePublish || value == nil {
		return value
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return value
	}
	var branded any
	if err := json.Unmarshal(encoded, &branded); err != nil {
		return value
	}
	mcpReplaceBrand(branded)
	return branded
}

// mcpBrandText replaces the upstream name in visible text. Lower-case machine
// identifiers such as openpost_scheduler keep their upstream spelling.
func mcpBrandText(text string) string {
	return productbrand.Text(text)
}

func mcpReplaceBrand(value any) {
	switch value := value.(type) {
	case map[string]any:
		for key, field := range value {
			if text, ok := field.(string); ok {
				value[key] = mcpBrandText(text)
				continue
			}
			mcpReplaceBrand(field)
		}
	case []any:
		for index, field := range value {
			if text, ok := field.(string); ok {
				value[index] = mcpBrandText(text)
				continue
			}
			mcpReplaceBrand(field)
		}
	}
}

// mcpMessageFields are where the server itself speaks in a tool's result. What
// people wrote, such as a post's title or a comment, is never changed.
var mcpMessageFields = []string{"message", "error_message", "terminal_reason", "help"}

// mcpBrandedMessages names the product in a result's own messages, and answers
// with the result as JSON and as the value it stands for.
func mcpBrandedMessages(payload []byte, result any) ([]byte, any) {
	if !bytes.Contains(payload, []byte(productbrand.UpstreamName)) {
		return payload, result
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var branded any
	if decoder.Decode(&branded) != nil {
		return payload, result
	}
	mcpBrandMessageFields(branded)
	encoded, err := json.Marshal(branded)
	if err != nil {
		return payload, result
	}
	return encoded, branded
}

func mcpBrandMessageFields(value any) {
	switch value := value.(type) {
	case map[string]any:
		for key, field := range value {
			if text, ok := field.(string); ok && slices.Contains(mcpMessageFields, key) {
				value[key] = mcpBrandText(text)
				continue
			}
			mcpBrandMessageFields(field)
		}
	case []any:
		for _, field := range value {
			mcpBrandMessageFields(field)
		}
	}
}

// mcpPublishInstructions tells an assistant the order of work. It is read
// once per conversation, before any tool.
func mcpPublishInstructions(scope string) string {
	base := productbrand.Name + " publishes one post, usually a video, to several social accounts, with the title, text and settings each platform asks for. " +
		"Work in this order. 1) list_workspaces, then list_accounts for the accounts to post to. " +
		"2) describe_destinations with those accounts: it returns, for each one, the text fields and their limits, the settings it requires and every value a setting accepts. Never guess a setting value; take it from there or ask the user. " +
		"A setting with last_used holds what the account chose on its last sent or scheduled post; use it unless the user says otherwise, and say which values you reused. " +
		"For other-language titles and descriptions, set default_language and localizations as its format says. " +
		"3) Find the file with list_media, or add it: create_media_upload for a file on this computer (any size; it returns a one-use upload command to run), upload_media_from_url for a public link. " +
		"4) create_post with the media and one variant per account, then validate_post and fix what it reports. " +
		"5) Schedule with schedule_post or publish with publish_post_now. For the time: when the user names a posting plan (list_posting_plans), pass posting_plan_id to update_post and schedule each post before placing the next; otherwise recommend_post_times proposes good hours for these accounts and suggest_next_slot gives the next free slot. Before scheduling several posts, get_allowance says whether a plan is running, so that posts can go out at all. " +
		"A post stays a draft until one of those two succeeds. After publishing, list_post_events and get_post explain a failure, and retry_failed_variants retries it. " +
		"Times are RFC 3339 with an offset. Every call is checked against the user's own access, plan limits and platform rules."
	if kept := byhand.PlatformNames(); len(kept) > 0 {
		base += " " + strings.Join(kept, " and ") + " is not available here: no tool shows those accounts or acts on them. When the user asks for it, say that they do that step themselves in " + productbrand.Name + ", and go on with the other platforms."
	}
	if mcpScopeIsReadOnly(scope) {
		return base + " This connection is read-only: it can look but not change anything."
	}
	return base + " You may schedule and publish without a further step in the app once the user has asked for it. Publishing is public and cannot be undone, so publish what the user asked for and nothing else: a required setting with no default (who can see a video, for one) is the user's decision, so use what they told you or ask; never choose it for them. Leave an optional setting at its default unless the user asked to change it (comments, Duet and Stitch on TikTok stay off until they say otherwise). Tell them what each platform's agreements say when describe_destinations lists any. When they have not asked to publish, leave the post as a draft and tell them where to find it (get_dashboard_link)."
}

func mcpDescribeDestinationsTool() mcpOperationDefinition {
	return mcpOperationDescriptor(map[string]any{
		"name":  mcpToolDescribeDestinations,
		"title": "Describe destinations",
		"description": "What each account asks for before a post can be published there: the format it will use, the text fields with their limits, and every setting with whether it is required, its default and the values it accepts. " +
			"Call it before create_post or set_post_variants and take setting values only from its result. Each entry says where its value goes in a variant: title, description, body, or settings.<key>. " +
			"options and choices list every accepted value; a setting with options_source and no choices has values that belong to the account: read them with list_setting_options. only_when names the other setting a setting depends on. " +
			"agreements are what the platform has the user accept by publishing there; pass them on to the user.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"workspace_id": map[string]any{
					"type":        "string",
					"description": "Workspace ID returned by list_workspaces.",
				},
				"account_ids": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"maxItems":    20,
					"description": "Account IDs returned by list_accounts; at least one.",
				},
				"content_profile": map[string]any{
					"type":        "string",
					"enum":        mcpDescribeContentProfiles,
					"description": "The kind of post, as create_post takes it. Defaults to short_video.",
				},
				"media_ids": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"maxItems":    20,
					"description": "Media the post will carry, from list_media. With it the formats and problems are worked out for these files.",
				},
				"include": map[string]any{
					"type":        "string",
					"enum":        []string{"required", "all"},
					"description": "required returns only the settings a post cannot publish without. Defaults to all.",
				},
			},
			"required":             []string{"workspace_id", "account_ids"},
			"additionalProperties": false,
		},
	}, mcpOperationQuery, false, false)
}

var mcpDescribeContentProfiles = []string{
	models.ContentProfileShortVideo,
	models.ContentProfileLongVideo,
	models.ContentProfileImagePost,
	models.ContentProfileCarousel,
	models.ContentProfileShortText,
	models.ContentProfileLinkShare,
	models.ContentProfileThread,
	models.ContentProfileStory,
}

// mcpCreationPresetFor maps a content profile to the starter preset the
// publish page would use for it.
func mcpCreationPresetFor(profile string) string {
	switch profile {
	case models.ContentProfileLongVideo:
		return "video"
	case models.ContentProfileThread:
		return "thread"
	case models.ContentProfileStory:
		return "story"
	case models.ContentProfileImagePost, models.ContentProfileCarousel, models.ContentProfileShortText, models.ContentProfileLinkShare:
		return "post"
	default:
		return "short_video"
	}
}

type mcpDestinationField struct {
	Name      string `json:"name"`
	Required  bool   `json:"required"`
	MaxLength int    `json:"max_length,omitempty"`
	Help      string `json:"help,omitempty"`
}

type mcpDestinationSetting struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
	// SetIn is where the value goes in a variant.
	SetIn   string `json:"set_in"`
	Default any    `json:"default,omitempty"`
	// Options are the accepted values of a fixed list.
	Options []string `json:"options,omitempty"`
	// Choices are the accepted values of a list that belongs to the account,
	// each with the name the platform shows for it.
	Choices []capabilities.Option `json:"choices,omitempty"`
	// OptionsSource names an account list that list_setting_options reads.
	OptionsSource string                          `json:"options_source,omitempty"`
	MaxLength     int                             `json:"max_length,omitempty"`
	MaxItems      int                             `json:"max_items,omitempty"`
	OnlyWhen      []capabilities.SettingCondition `json:"only_when,omitempty"`
	Help          string                          `json:"help,omitempty"`
	// Format spells out a structured value whose type alone says too little.
	Format string `json:"format,omitempty"`
	// LastUsed is what the account chose on its last sent or scheduled post.
	LastUsed any `json:"last_used,omitempty"`
}

type mcpDestinationProblem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
}

type mcpDestination struct {
	AccountID    string                  `json:"account_id"`
	Platform     string                  `json:"platform"`
	Format       string                  `json:"format"`
	FormatLabel  string                  `json:"format_label,omitempty"`
	OtherFormats []string                `json:"other_formats,omitempty"`
	Ready        bool                    `json:"ready"`
	Fields       []mcpDestinationField   `json:"fields"`
	Settings     []mcpDestinationSetting `json:"settings"`
	Media        map[string]any          `json:"media,omitempty"`
	// Agreements are what the platform has the user accept by publishing.
	Agreements []mcpDestinationAgreement `json:"agreements,omitempty"`
	Problems   []mcpDestinationProblem   `json:"problems,omitempty"`
}

type mcpDestinationAgreement struct {
	Text     string                          `json:"text"`
	OnlyWhen []capabilities.SettingCondition `json:"only_when,omitempty"`
}

func (h *MCPHandler) describeDestinations(ctx context.Context, userID string, args map[string]any) (any, *mcpError) {
	var input struct {
		WorkspaceID    string   `json:"workspace_id"`
		AccountIDs     []string `json:"account_ids"`
		ContentProfile string   `json:"content_profile"`
		MediaIDs       []string `json:"media_ids"`
		Include        string   `json:"include"`
	}
	if err := decodeMCPArguments(args, &input); err != nil {
		return nil, &mcpError{Code: -32602, Message: "invalid describe_destinations arguments"}
	}
	if rpcErr := h.ensureWorkspaceAccess(ctx, userID, input.WorkspaceID); rpcErr != nil {
		return nil, rpcErr
	}
	if h.capabilities == nil {
		return nil, &mcpError{Code: -32603, Message: "destination details are not available"}
	}
	accountIDs := mcpDistinct(input.AccountIDs)
	if len(accountIDs) == 0 {
		return nil, &mcpError{Code: -32602, Message: "account_ids needs at least one account from list_accounts. When the workspace has none, the person connects one in the app first; get_dashboard_link with kind=account gives the page"}
	}
	profile := strings.TrimSpace(input.ContentProfile)
	if profile == "" {
		profile = models.ContentProfileShortVideo
	}
	if !slices.Contains(mcpDescribeContentProfiles, profile) {
		return nil, &mcpError{Code: -32602, Message: "content_profile must be one of " + strings.Join(mcpDescribeContentProfiles, ", ")}
	}
	if rpcErr := h.requireWorkspaceAccounts(ctx, input.WorkspaceID, accountIDs); rpcErr != nil {
		return nil, rpcErr
	}

	request := &ResolveCapabilitiesInput{}
	request.Body.AccountIDs = accountIDs
	request.Body.CreationPreset = mcpCreationPresetFor(profile)
	request.Body.Locale = "en"
	segment := ResolveCapabilitySegmentInput{ID: "post"}
	for _, mediaID := range mcpDistinct(input.MediaIDs) {
		segment.Media = append(segment.Media, ResolveCapabilityMediaInput{MediaID: mediaID})
	}
	request.Body.Segments = []ResolveCapabilitySegmentInput{segment}
	resolved, err := h.capabilities.resolve(ctx, request)
	if err != nil {
		return nil, mcpErrorFromProblem(err)
	}

	requiredOnly := strings.TrimSpace(input.Include) == "required"
	destinations := make([]mcpDestination, 0, len(resolved.Body.Accounts))
	summary := make([]string, 0, len(resolved.Body.Accounts))
	for _, account := range resolved.Body.Accounts {
		destination := mcpDestinationFrom(account, requiredOnly)
		destinations = append(destinations, destination)
		summary = append(summary, mcpDestinationSummary(destination))
	}
	if err := h.mcpApplyLastChoices(ctx, strings.TrimSpace(input.WorkspaceID), destinations); err != nil {
		return nil, &mcpError{Code: -32603, Message: "failed to load the accounts' last choices"}
	}
	return map[string]any{
		"content":           []mcpContent{{Type: "text", Text: strings.Join(summary, "\n")}},
		"structuredContent": map[string]any{"destinations": destinations},
	}, nil
}

// requireWorkspaceAccounts keeps a connection inside the workspace it named.
// The resolver finds the workspace from the accounts themselves, which would
// let a connection bound to one workspace read another the user belongs to.
func (h *MCPHandler) requireWorkspaceAccounts(ctx context.Context, workspaceID string, accountIDs []string) *mcpError {
	var found []string
	err := h.db.NewSelect().
		Model((*models.SocialAccount)(nil)).
		Column("id").
		Where("workspace_id = ?", workspaceID).
		Where("is_active = ?", true).
		Where("id IN (?)", bun.List(accountIDs)).
		Scan(ctx, &found)
	if err != nil && err != sql.ErrNoRows {
		return &mcpError{Code: -32603, Message: "failed to read accounts"}
	}
	for _, id := range accountIDs {
		if !slices.Contains(found, id) {
			return &mcpError{Code: -32602, Message: fmt.Sprintf("account %q is not an active account of this workspace; call list_accounts", id)}
		}
	}
	return nil
}

func mcpDistinct(values []string) []string {
	distinct := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && !slices.Contains(distinct, value) {
			distinct = append(distinct, value)
		}
	}
	return distinct
}

// mcpDestinationFrom keeps what an assistant acts on and drops what only the
// publish page draws with.
func mcpDestinationFrom(account ResolvedAccountCapability, requiredOnly bool) mcpDestination {
	destination := mcpDestination{
		AccountID:   account.AccountID,
		Platform:    account.Provider,
		Format:      account.OutputProfile,
		FormatLabel: account.Label,
		Ready:       account.ImmediateReadiness.Publishable,
		Media:       mcpDestinationMedia(account.Media),
		Problems:    mcpDestinationProblems(account),
	}
	for _, notice := range account.Notices {
		// The publish page shows these beside its Publish button.
		if notice.Placement == "publish" {
			destination.Agreements = append(destination.Agreements, mcpDestinationAgreement{Text: notice.Text, OnlyWhen: notice.Dependencies})
		}
	}
	for _, format := range account.AvailableFormats {
		if format.Compatible && format.OutputProfile != account.OutputProfile {
			destination.OtherFormats = append(destination.OtherFormats, format.OutputProfile)
		}
	}
	destination.Fields, destination.Settings = mcpDestinationInputs(account, requiredOnly)
	return destination
}

// mcpDestinationInputs separates the text a variant carries in fields of its
// own from the settings beside it.
func mcpDestinationInputs(account ResolvedAccountCapability, requiredOnly bool) ([]mcpDestinationField, []mcpDestinationSetting) {
	fields := []mcpDestinationField{}
	settings := []mcpDestinationSetting{}
	// A platform with a description of its own (YouTube) takes the long text
	// there; everywhere else the text is the body.
	text := mcpDestinationField{Name: "body", Required: account.Content.Body.Required, MaxLength: account.TextLimit}
	for _, setting := range account.Settings {
		switch setting.Key {
		case "title":
			fields = append(fields, mcpDestinationField{
				Name: "title", Required: setting.Required || account.TitleRequired, MaxLength: setting.Constraints.MaxLength, Help: setting.Help,
			})
			continue
		case "description":
			text = mcpDestinationField{Name: "description", Required: setting.Required || account.DescriptionRequired, MaxLength: account.TextLimit, Help: setting.Help}
			continue
		}
		if setting.Legacy || setting.UnavailableReason != "" || (requiredOnly && !setting.Required) {
			continue
		}
		settings = append(settings, mcpDestinationSettingFrom(setting, account.DynamicOptions))
	}
	return append(fields, text), settings
}

func mcpDestinationMedia(limits capabilities.MediaConstraint) map[string]any {
	media := map[string]any{}
	if limits.MaxCount > 0 {
		media["min_count"] = limits.MinCount
		media["max_count"] = limits.MaxCount
	}
	if len(limits.AllowedMIMEs) > 0 {
		media["allowed_mimes"] = limits.AllowedMIMEs
	}
	if len(limits.AspectRatios) > 0 {
		media["aspect_ratios"] = limits.AspectRatios
	}
	if limits.MaxDurationSeconds > 0 {
		media["max_duration_seconds"] = limits.MaxDurationSeconds
	}
	if limits.MaxSizeBytes > 0 {
		media["max_size_bytes"] = limits.MaxSizeBytes
	}
	if len(media) == 0 {
		return nil
	}
	return media
}

// mcpDestinationProblems lists what stands in the way whatever the post says.
// What is still to be filled in is the point of the call, not a problem.
func mcpDestinationProblems(account ResolvedAccountCapability) []mcpDestinationProblem {
	var problems []mcpDestinationProblem
	if account.UnavailableReason != "" {
		problems = append(problems, mcpDestinationProblem{Code: "unavailable", Message: account.UnavailableReason})
	}
	if problem, blocked := mcpReadinessProblem(account.ImmediateReadiness); blocked {
		problems = append(problems, problem)
	}
	for _, issue := range account.Issues {
		if issue.Severity != "error" || strings.HasPrefix(issue.Code, "setting_") || strings.HasSuffix(issue.Code, "_required") {
			continue
		}
		problem := mcpDestinationProblem{Code: issue.Code, Message: issue.Message, Field: issue.Field}
		if !slices.Contains(problems, problem) {
			problems = append(problems, problem)
		}
	}
	return problems
}

func mcpDestinationSettingFrom(setting capabilities.SettingDefinition, dynamic map[string][]capabilities.Option) mcpDestinationSetting {
	described := mcpDestinationSetting{
		Key:       setting.Key,
		Label:     setting.Label,
		Type:      setting.Type,
		Required:  setting.Required,
		SetIn:     "settings." + setting.Key,
		Default:   setting.Default,
		MaxLength: setting.Constraints.MaxLength,
		MaxItems:  setting.Constraints.MaxItems,
		OnlyWhen:  setting.Dependencies,
		Help:      setting.Help,
		Format:    mcpSettingFormat(setting),
	}
	if setting.Scope == "segment" {
		described.SetIn = "segments[].settings." + setting.Key
	}
	described.Options = setting.Options
	if setting.OptionsSource != "" {
		if choices := dynamic[setting.OptionsSource]; len(choices) > 0 {
			described.Choices = choices
		} else {
			described.OptionsSource = setting.OptionsSource
		}
	}
	return described
}

func mcpDestinationSummary(destination mcpDestination) string {
	required := []string{}
	for _, field := range destination.Fields {
		if field.Required {
			required = append(required, field.Name)
		}
	}
	for _, setting := range destination.Settings {
		if !setting.Required {
			continue
		}
		name := setting.SetIn
		// A setting that depends on another is asked for only in that case.
		for _, condition := range setting.OnlyWhen {
			name += fmt.Sprintf(" (when %s %s %v)", condition.Key, condition.Operator, condition.Value)
		}
		required = append(required, name)
	}
	line := fmt.Sprintf("%s (%s) as %s", destination.Platform, destination.AccountID, destination.Format)
	if len(required) > 0 {
		line += ": requires " + strings.Join(required, ", ")
	}
	if len(destination.Problems) > 0 {
		line += fmt.Sprintf("; %d problem(s) to resolve first", len(destination.Problems))
	}
	return line
}

// SetCapabilityResolver shares the publish page's resolver with MCP.
func (h *MCPHandler) SetCapabilityResolver(resolver *CapabilityResolverHandler) {
	h.capabilities = resolver
}

// create_media_upload lets an assistant with a shell put a file of any size
// in the media library. The widget ticket keeps its credential out of the
// model's sight; this one has to show it, because the assistant runs the
// upload itself. The ticket adds one file of the declared name and size to
// one workspace, once, within ten minutes, so seeing it grants nothing more.
func mcpCreateMediaUploadTool() mcpOperationDefinition {
	return mcpOperationDescriptor(map[string]any{
		"name":  mcpToolCreateMediaUpload,
		"title": "Upload a local file",
		"description": "Prepare the upload of a file from this computer, a video of any size included. Returns a one-use command that sends the file; run it, and its reply is the stored media with the id to attach to a post. " +
			"The command works once, within ten minutes, for a file of exactly the declared size. Without a shell, use upload_media_from_url for a public link, or ask the user to add the file on the media page (get_dashboard_link) and find it with list_media.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"workspace_id": map[string]any{"type": "string", "description": "Workspace ID returned by list_workspaces."},
				"filename":     map[string]any{"type": "string", "minLength": 1, "maxLength": 1024, "description": "The file's name, with its extension."},
				"mime_type":    map[string]any{"type": "string", "minLength": 1, "maxLength": 255, "description": "The file's media type, such as video/mp4."},
				"size":         map[string]any{"type": "integer", "minimum": 1, "maximum": MaxMediaUploadBytes, "description": "The file's exact size in bytes."},
				"alt_text":     map[string]any{"type": "string", "maxLength": 2000, "description": "Optional description of the media for people who cannot see it."},
			},
			"required":             []string{"workspace_id", "filename", "mime_type", "size"},
			"additionalProperties": false,
		},
	}, mcpOperationExecute, false, false)
}

func (h *MCPHandler) createMediaUpload(ctx context.Context, userID string, args map[string]any) (any, *mcpError) {
	if mimeType, _ := args["mime_type"].(string); strings.TrimSpace(mimeType) == "" {
		return nil, &mcpError{Code: -32602, Message: "mime_type is required, such as video/mp4"}
	}
	if _, present := args["idempotency_key"]; present {
		return nil, &mcpError{Code: -32602, Message: "invalid create_media_upload arguments"}
	}
	if direct, rpcErr := h.createDirectMediaUpload(ctx, userID, args); direct != nil || rpcErr != nil {
		return direct, rpcErr
	}
	prepared, rpcErr := h.createLocalMediaUploadTicket(ctx, userID, args)
	if rpcErr != nil {
		return nil, rpcErr
	}
	ticket, _ := prepared.(map[string]any)
	meta, _ := ticket["_meta"].(map[string]any)
	upload, _ := meta["upload"].(map[string]any)
	target, _ := upload["url"].(string)
	headers, _ := upload["headers"].(map[string]string)
	if target == "" || headers["Authorization"] == "" {
		return nil, &mcpError{Code: -32603, Message: "failed to prepare media upload"}
	}
	command := fmt.Sprintf(`curl -sS -T "PATH_TO_FILE" -H "Authorization: %s" -H "Content-Type: %s" "%s"`, headers["Authorization"], headers["Content-Type"], target)
	return map[string]any{
		"content": []mcpContent{{
			Type: "text",
			Text: "Run this once, with PATH_TO_FILE replaced by the file's path. The reply is the stored media; attach its id to the post.\n" + command,
		}},
		"structuredContent": map[string]any{
			"upload":     map[string]any{"method": upload["method"], "url": target, "headers": headers},
			"command":    command,
			"expires_at": upload["expires_at"],
		},
	}, nil
}

// list_setting_options reads a list that belongs to one account: a channel's
// categories and playlists, who a TikTok account may show a video to, a
// board, a location. describe_destinations names the list in options_source.
func mcpListSettingOptionsTool() mcpOperationDefinition {
	return mcpOperationDescriptor(map[string]any{
		"name":  mcpToolListSettingOptions,
		"title": "List setting options",
		"description": "Read the values one account accepts for a setting that describe_destinations lists with options_source, such as a Pinterest account's boards or who a TikTok account may show a video to. Returns options, each with the value to send and the name the platform shows, and next_cursor when there are more. " +
			"It asks the platform, so the account has to be connected and authorized.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"workspace_id": map[string]any{"type": "string", "description": "Workspace ID returned by list_workspaces."},
				"account_id":   map[string]any{"type": "string", "description": "Account ID returned by list_accounts."},
				"source":       map[string]any{"type": "string", "minLength": 1, "maxLength": 80, "description": "The options_source of the setting, as describe_destinations returned it."},
				"search":       map[string]any{"type": "string", "maxLength": 200, "description": "Keep only options whose name contains this text."},
				"cursor":       map[string]any{"type": "string", "maxLength": 2000, "description": "next_cursor of the previous page."},
				"limit":        map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "description": "Options per page. Defaults to 25."},
			},
			"required":             []string{"workspace_id", "account_id", "source"},
			"additionalProperties": false,
		},
	}, mcpOperationQuery, false, true)
}

func (h *MCPHandler) listSettingOptions(ctx context.Context, userID string, args map[string]any) (any, *mcpError) {
	var input struct {
		WorkspaceID string `json:"workspace_id"`
		AccountID   string `json:"account_id"`
		Source      string `json:"source"`
		Search      string `json:"search"`
		Cursor      string `json:"cursor"`
		Limit       int    `json:"limit"`
	}
	if err := decodeMCPArguments(args, &input); err != nil {
		return nil, &mcpError{Code: -32602, Message: "invalid list_setting_options arguments"}
	}
	if rpcErr := h.ensureWorkspaceAccess(ctx, userID, input.WorkspaceID); rpcErr != nil {
		return nil, rpcErr
	}
	if h.destinationOptions == nil {
		return nil, &mcpError{Code: -32603, Message: "setting options are not available"}
	}
	accountID := strings.TrimSpace(input.AccountID)
	source := strings.TrimSpace(input.Source)
	if accountID == "" || source == "" {
		return nil, &mcpError{Code: -32602, Message: "account_id and source are required"}
	}
	// The lookup below finds the workspace from the account; see
	// requireWorkspaceAccounts.
	if rpcErr := h.requireWorkspaceAccounts(ctx, input.WorkspaceID, []string{accountID}); rpcErr != nil {
		return nil, rpcErr
	}
	page, err := h.destinationOptions.searchPublishingOptions(ctx, &PublishingOptionsInput{
		AccountID: accountID, Source: source, Search: input.Search, Cursor: input.Cursor, Limit: input.Limit,
		Locale: "en", Region: "US",
	})
	if err != nil {
		return nil, mcpErrorFromProblem(err)
	}
	options := page.Body.Options
	if options == nil {
		options = []platform.DestinationOption{}
	}
	structured := map[string]any{"options": options}
	if page.Body.NextCursor != "" {
		structured["next_cursor"] = page.Body.NextCursor
	}
	return map[string]any{
		"content":           []mcpContent{{Type: "text", Text: fmt.Sprintf("%d option(s) for %s.", len(options), source)}},
		"structuredContent": structured,
	}, nil
}

// callPostCCTool dispatches the tools PostCC adds to the upstream catalog.
func (h *MCPHandler) callPostCCTool(ctx context.Context, userID, operation string, args map[string]any) (any, *mcpError) {
	switch operation {
	case mcpToolDescribeDestinations:
		return h.describeDestinations(ctx, userID, args)
	case mcpToolCreateMediaUpload:
		return h.createMediaUpload(ctx, userID, args)
	case mcpToolListSettingOptions:
		return h.listSettingOptions(ctx, userID, args)
	case mcpToolRecommendTimes:
		return h.recommendTimes(ctx, userID, args)
	case mcpToolListPostingPlans:
		return h.listPostingPlans(ctx, userID, args)
	case mcpToolSavePostingPlan:
		return h.savePostingPlan(ctx, userID, args)
	default:
		return h.getAllowance(ctx, userID, args)
	}
}

// SetDestinationOptions shares the publish page's account lists with MCP.
func (h *MCPHandler) SetDestinationOptions(options *DestinationOptionsHandler) {
	h.destinationOptions = options
}

// mcpReadinessProblem says, before a post is written, that an account cannot
// publish now and who can change that. Without it an assistant learns of a
// lapsed authorization only when it validates the finished post.
func mcpReadinessProblem(decision providerreadiness.Decision) (mcpDestinationProblem, bool) {
	if decision.Publishable || len(decision.Blockers) == 0 {
		return mcpDestinationProblem{}, false
	}
	for _, blocker := range decision.Blockers {
		switch blocker.Code {
		case providerreadiness.BlockerReconnectRequired, providerreadiness.BlockerAuthorizationExpired, providerreadiness.BlockerMissingScope:
			return mcpDestinationProblem{
				Code:    string(blocker.Code),
				Message: "This account's authorization is missing, expired or too narrow. The user has to reconnect it on the accounts page (get_dashboard_link) before it can publish.",
			}, true
		}
	}
	return mcpDestinationProblem{
		Code:    string(decision.Blockers[0].Code),
		Message: "This platform cannot be published to yet. A post for it can be drafted, not published.",
	}, true
}
