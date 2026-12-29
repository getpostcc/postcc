package capabilities

import (
	"strings"

	"github.com/openpost/backend/internal/providerlimits"
)

// Settings of Tumblr, Twitch, Kick, Whop and Dribbble.
// Ported from PostMovo, commit 3249c1e (see NOTICE.md).

func networkPictures() []string {
	return []string{"image/jpeg", "image/png", "image/webp", "image/gif"}
}

func tumblrSettings() []SettingDefinition {
	return []SettingDefinition{
		{Key: "blog", Label: "Blog", Type: "select", Control: "remote_picker", OptionsSource: "tumblr_blogs", Help: "Leave empty to post to your main blog."},
		{Key: "title", Label: "Title", Type: "text"},
		{Key: "tags", Label: "Tags", Type: "tags"},
		{Key: "status", Label: "Publish as", Type: "select", Default: "published", Options: []string{"published", "queue", "draft", "private"}},
		{Key: "source_url", Label: "Source link", Type: "url"},
	}
}

var (
	forAnnouncements = []SettingCondition{{Key: "message_type", Operator: "equals", Value: "announcement"}}
	forStreamInfo    = []SettingCondition{{Key: "message_type", Operator: "equals", Value: "stream_info"}}
)

func twitchSettings() []SettingDefinition {
	return []SettingDefinition{
		{Key: "message_type", Label: "Send as", Type: "select", Default: "message", Options: []string{"message", "announcement", "stream_info"}, Help: "Stream info makes the text the title of your stream. Nothing goes to the chat."},
		{Key: "announcement_color", Label: "Announcement color", Type: "select", Default: "primary", Options: []string{"primary", "blue", "green", "orange", "purple"}, Dependencies: forAnnouncements},
		{Key: "category_id", Label: "Stream category", Type: "select", Control: "remote_picker", OptionsSource: "twitch_categories", Help: "Leave empty to keep the current one.", Dependencies: forStreamInfo},
	}
}

func kickSettings() []SettingDefinition {
	return []SettingDefinition{
		{Key: "message_type", Label: "Send as", Type: "select", Default: "message", Options: []string{"message", "stream_info"}, Help: "Stream info makes the text the title of your stream. Nothing goes to the chat."},
		{Key: "category_id", Label: "Stream category", Type: "select", Control: "remote_picker", OptionsSource: "kick_categories", Help: "Leave empty to keep the current one.", Dependencies: forStreamInfo},
	}
}

// A Whop post goes to a forum unless post_to says "chat".
var (
	forWhopForum = []SettingCondition{{Key: "post_to", Operator: "not_equals", Value: "chat"}}
	forWhopChat  = []SettingCondition{{Key: "post_to", Operator: "equals", Value: "chat"}}
)

func whopSettings() []SettingDefinition {
	return []SettingDefinition{
		{Key: "post_to", Label: "Post to", Type: "select", Default: "forum", Options: []string{"forum", "chat"}},
		{Key: "forum", Label: "Forum", Type: "select", Control: "remote_picker", OptionsSource: "whop_forums", Required: true, Help: "The forums of your own Whop business.", Dependencies: forWhopForum},
		{Key: "chat", Label: "Chat", Type: "select", Control: "remote_picker", OptionsSource: "whop_chats", Required: true, Help: "The community chats of your own Whop business.", Dependencies: forWhopChat},
		{Key: "title", Label: "Title", Type: "text", Dependencies: forWhopForum},
		{Key: "pinned", Label: "Pin to the top of the forum", Type: "boolean", Dependencies: forWhopForum},
	}
}

func dribbbleSettings() []SettingDefinition {
	return []SettingDefinition{
		{Key: "title", Label: "Title", Type: "text", Required: true, Constraints: SettingConstraint{MaxLength: providerlimits.DribbbleMaxTitle}},
		{Key: "tags", Label: "Tags", Type: "tags", Constraints: SettingConstraint{MaxItems: providerlimits.DribbbleMaxTags}},
		{Key: "low_profile", Label: "Low profile", Type: "boolean", Help: "The shot stays public but does not appear on your Dribbble profile."},
	}
}

// validateNetworkText adds the text limits that TextLimit cannot express: a
// Twitch stream title is shorter than a chat message, Kick also counts bytes,
// and a Whop chat takes less than a Whop forum.
func validateNetworkText(capability Capability, body string, settings map[string]any) []ValidationIssue {
	kind, text := settingsValue(settings, "message_type"), body
	switch capability.Provider {
	case ProviderTwitch, ProviderKick:
		text = strings.Join(strings.Fields(body), " ") // Chat gets one line.
	case ProviderWhop:
		kind = settingsValue(settings, "post_to")
	default:
		return nil
	}
	if providerlimits.TextLength(capability.Provider, body) > capability.TextLimit {
		return nil // Reported already.
	}
	if problem := providerlimits.ChatTextProblem(capability.Provider, kind, text); problem != "" {
		return []ValidationIssue{{Severity: "error", Code: "text_too_long", Message: problem, Provider: capability.Provider, Profile: capability.Profile, Field: "body"}}
	}
	return nil
}
