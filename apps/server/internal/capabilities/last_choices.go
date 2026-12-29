package capabilities

import (
	"slices"

	"github.com/openpost/backend/internal/localizedcopy"
)

// lastChoiceSettings names, per provider, the destination settings an account
// usually keeps from one post to the next: who can see the post, where it
// goes and how it is filed. The simple publish page offers the account's
// previous choice for these on a new post.
//
// Left out on purpose:
//   - anything written or picked for one post: titles, tags, links, polls,
//     covers, playlists and places;
//   - statements about one post's content: paid promotion, AI-made, sensitive;
//   - TikTok's audience and interaction settings. TikTok's content sharing
//     guidelines require that the viewer choice has no default and that
//     comments, Duet and Stitch start unchecked on every post.
//
// YouTube's "made for kids" is the one statement kept: a channel is aimed at
// children or it is not, and the answer rarely changes between videos.
var lastChoiceSettings = map[string][]string{
	ProviderYouTube: {
		"privacy", "category_id", localizedcopy.SettingLanguage, "license", "embeddable",
		"self_declared_made_for_kids", "notify_subscribers",
	},
	ProviderTikTok:         {"content_posting_method", localizedcopy.SettingLanguage},
	ProviderTelegram:       {"chat_id", "disable_notification", "protect_content"},
	ProviderDiscord:        {"channel_id"},
	ProviderPinterest:      {"board_id"},
	ProviderLinkedIn:       {"visibility", "reshare_disabled"},
	ProviderMastodon:       {"visibility"},
	ProviderX:              {"reply_settings"},
	ProviderBluesky:        {"reply_gate"},
	ProviderThreads:        {"reply_control"},
	ProviderGoogleBusiness: {"location_id"},
	ProviderTumblr:         {"blog"},
	ProviderWhop:           {"post_to", "forum", "chat"},
	ProviderPeerTube:       {"channel", "privacy", "category", "licence", "comments_policy", "download_enabled"},
}

// LastChoiceSettings returns the destination settings whose previous value is
// offered again on the account's next post. Providers without any return nil.
func LastChoiceSettings(provider string) []string {
	return slices.Clone(lastChoiceSettings[provider])
}
