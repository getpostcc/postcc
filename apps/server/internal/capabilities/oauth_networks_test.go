package capabilities

import (
	"strings"
	"testing"

	"github.com/openpost/backend/internal/models"
	"github.com/stretchr/testify/require"
)

func issueMessages(issues []ValidationIssue, code string) []string {
	messages := []string{}
	for _, issue := range issues {
		if issue.Severity == "error" && issue.Code == code {
			messages = append(messages, issue.Message)
		}
	}
	return messages
}

func TestChatNetworksCountTheirOwnWay(t *testing.T) {
	t.Parallel()
	family := "👨‍👩‍👧‍👦" // One character to Kick, 25 bytes.
	for _, tc := range []struct {
		provider, body string
		settings       map[string]any
		messages       []string
	}{
		{ProviderTwitch, strings.Repeat("a", 500), nil, []string{}},
		{ProviderTwitch, strings.Repeat("a", 501), nil, []string{"Text is over the 500 character limit"}},
		{ProviderTwitch, strings.Repeat("a", 140), map[string]any{"message_type": "stream_info"}, []string{}},
		{ProviderTwitch, strings.Repeat("a", 141), map[string]any{"message_type": "stream_info"}, []string{"A Twitch stream title has at most 140 characters. This one has 141."}},
		{ProviderKick, strings.Repeat(family, 81), nil, []string{}},
		{ProviderKick, strings.Repeat(family, 82), nil, []string{"Kick takes at most 2048 bytes of text, and this one has 2050. Many letters and all emoji take several bytes. Shorten the text."}},
		{ProviderKick, strings.Repeat("a", 501), nil, []string{"Text is over the 500 character limit"}},
	} {
		issues := Validate(tc.provider, models.ContentProfileShortText, tc.body, "", "", nil, tc.settings)
		require.Equal(t, tc.messages, issueMessages(issues, "text_too_long"), "%s %d", tc.provider, len(tc.body))
	}
}

func TestChatNetworksTakeNoFilesAndNeverCallAMessageAPost(t *testing.T) {
	t.Parallel()
	for _, provider := range []string{ProviderTwitch, ProviderKick} {
		for _, capability := range All() {
			if capability.Provider != provider {
				continue
			}
			require.Zero(t, capability.Media.MaxCount)
			require.Contains(t, capability.Label, "chat message")
			require.NotContains(t, capability.Label, "post")
		}
		issues := Validate(provider, models.ContentProfileShortText, "Hello", "", "", []MediaItem{{ID: "a", MimeType: "image/png"}}, nil)
		require.NotEmpty(t, issueMessages(issues, "media_count"))
	}
}

func TestStreamInfoSettingsOnlyApplyToStreamInfo(t *testing.T) {
	t.Parallel()
	capability, ok := Find(ProviderTwitch, models.ContentProfileShortText)
	require.True(t, ok)
	kept := NormalizeSettings(capability, map[string]any{"message_type": "message", "category_id": "1", "announcement_color": "blue"}, 0)
	require.NotContains(t, kept, "category_id")
	require.NotContains(t, kept, "announcement_color")
	kept = NormalizeSettings(capability, map[string]any{"message_type": "stream_info", "category_id": "1"}, 0)
	require.Equal(t, "1", kept["category_id"])
}

func TestWhopAsksForAForumOrAChat(t *testing.T) {
	t.Parallel()
	validate := func(body string, settings map[string]any) []ValidationIssue {
		return Validate(ProviderWhop, models.ContentProfileShortText, body, "", "", nil, settings)
	}
	require.Equal(t, []string{"Forum is required"}, issueMessages(validate("Hello", nil), "setting_required"))
	require.Equal(t, []string{"Chat is required"}, issueMessages(validate("Hello", map[string]any{"post_to": "chat", "forum": "exp_1"}), "setting_required"))

	long := strings.Repeat("a", 5001)
	require.Empty(t, issueMessages(validate(long, map[string]any{"forum": "exp_1"}), "text_too_long"))
	require.Equal(t, []string{"A Whop chat message has at most 5000 characters. This one has 5001."},
		issueMessages(validate(long, map[string]any{"post_to": "chat", "chat": "chat_1"}), "text_too_long"))

	// A title left over from a forum post never reaches a chat.
	capability, ok := Find(ProviderWhop, models.ContentProfileImagePost)
	require.True(t, ok)
	require.NotContains(t, NormalizeSettings(capability, map[string]any{"post_to": "chat", "chat": "chat_1", "title": "News", "pinned": true}, 1), "title")
}

func TestDribbbleSaysWhatIsWrongWithAPictureBeforeItIsSent(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		mime          string
		width, height int
		problems      []string
	}{
		{"image/png", 800, 600, []string{}},
		{"image/gif", 400, 300, []string{}},
		{"image/jpeg", 3200, 2400, []string{}}, // Scaled down for them.
		{"image/jpeg", 1366, 1024, []string{}}, // 4:3, rounded.
		{"image/png", 0, 0, []string{}},        // Not measured yet.
		{"image/png", 1080, 1080, []string{"Dribbble takes pictures of 800 × 600 or 400 × 300 pixels. This one is 1080 × 1080. Crop it to 4:3."}},
		{"image/png", 320, 240, []string{"Dribbble takes pictures of 800 × 600 or 400 × 300 pixels. This one is 320 × 240, which is too small."}},
		{"image/gif", 1600, 1200, []string{"A GIF for Dribbble must be exactly 800 × 600 or 400 × 300 pixels. This one is 1600 × 1200."}},
		{"image/png", 12000, 9000, []string{"This picture is 12000 × 9000 pixels, too large to scale down for Dribbble. Save it as 800 × 600."}},
	} {
		media := []MediaItem{{ID: "a", MimeType: tc.mime, Width: tc.width, Height: tc.height, Size: 1000}}
		issues := Validate(ProviderDribbble, models.ContentProfileImagePost, "A sketch", "", "", media, map[string]any{"title": "Red"})
		require.Equal(t, tc.problems, issueMessages(issues, "dribbble_picture_size"), "%s %d", tc.mime, tc.width)
		if len(tc.problems) == 0 {
			require.Empty(t, issues, "%s %d", tc.mime, tc.width)
		}
	}
	big := []MediaItem{{ID: "a", MimeType: "image/png", Width: 800, Height: 600, Size: 9 << 20}}
	require.NotEmpty(t, issueMessages(Validate(ProviderDribbble, models.ContentProfileImagePost, "", "", "", big, map[string]any{"title": "Red"}), "media_size"))
	require.NotEmpty(t, issueMessages(Validate(ProviderDribbble, models.ContentProfileImagePost, "", "", "", big[:0], map[string]any{"title": "Red"}), "media_required"))
	require.NotEmpty(t, issueMessages(Validate(ProviderDribbble, models.ContentProfileImagePost, "", "", "", big, nil), "title_required"))
	require.NotEmpty(t, Validate(ProviderDribbble, models.ContentProfileImagePost, "", "", "", nil, map[string]any{"title": strings.Repeat("a", 65)}))
}
