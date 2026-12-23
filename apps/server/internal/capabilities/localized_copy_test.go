package capabilities

import (
	"strings"
	"testing"

	"github.com/openpost/backend/internal/models"
	"github.com/stretchr/testify/require"
)

func localizedCopyCapability(t *testing.T, provider string) Capability {
	t.Helper()
	for _, capability := range All() {
		if capability.Provider != provider || capability.Profile != models.ContentProfileShortVideo {
			continue
		}
		if _, ok := capabilitySetting(capability, "localizations"); ok {
			return capability
		}
	}
	t.Fatalf("%s short video has no localizations setting", provider)
	return Capability{}
}

func localizedCopyIssueCodes(capability Capability, body string, settings map[string]any) []string {
	media := []MediaItem{{ID: "media-1", MimeType: "video/mp4", Size: 1024, DurationMS: 30_000, Width: 1080, Height: 1920}}
	codes := []string{}
	for _, issue := range validateCapability(capability, body, "", "", media, settings) {
		if issue.Field == "localizations" || issue.Field == "cta_link" || issue.Field == "default_language" {
			codes = append(codes, issue.Code)
		}
	}
	return codes
}

func TestYouTubeAndTikTokVideoOfferLocalizedCopySettings(t *testing.T) {
	for _, provider := range []string{ProviderYouTube, ProviderTikTok} {
		capability := localizedCopyCapability(t, provider)
		language, ok := capabilitySetting(capability, "default_language")
		require.True(t, ok, provider)
		require.Contains(t, language.Options, "zh-Hans")
		require.Contains(t, language.Options, "en")

		link, ok := capabilitySetting(capability, "cta_link")
		require.True(t, ok, provider)
		require.Equal(t, "url", link.Type)
		require.True(t, link.PostOnly, "a link belongs to one post, never to reusable defaults")

		versions, _ := capabilitySetting(capability, "localizations")
		require.Equal(t, "localizations", versions.Control)
		require.True(t, versions.PostOnly)
	}
}

func TestYouTubeLocalizationsAreValidatedAgainstYouTubeLimits(t *testing.T) {
	capability := localizedCopyCapability(t, ProviderYouTube)
	base := func(localizations string) map[string]any {
		return map[string]any{"title": "Launch trailer", "privacy": "private", "category_id": "20", "default_language": "en", "localizations": localizations}
	}

	require.Empty(t, localizedCopyIssueCodes(capability, "Play now", base(`[{"language":"zh-Hans","title":"上线预告","description":"现已上线","link":"https://example.com/cn"}]`)))

	for name, test := range map[string]struct {
		localizations string
		code          string
	}{
		"missing title":        {`[{"language":"zh-Hans","description":"现已上线"}]`, "localization_title_required"},
		"title too long":       {`[{"language":"zh-Hans","title":"` + strings.Repeat("长", 101) + `"}]`, "localization_title_too_long"},
		"title characters":     {`[{"language":"zh-Hans","title":"<新>"}]`, "localization_title_invalid"},
		"description and link": {`[{"language":"zh-Hans","title":"题","description":"` + strings.Repeat("a", 4990) + `","link":"https://example.com/app"}]`, "localization_description_too_long"},
		"description brackets": {`[{"language":"zh-Hans","title":"题","description":"a < b"}]`, "localization_description_invalid"},
		"repeats main":         {`[{"language":"en","title":"Again"}]`, "localization_language_duplicate"},
		"listed twice":         {`[{"language":"ja","title":"一"},{"language":"ja","title":"二"}]`, "localization_language_duplicate"},
		"unknown language":     {`[{"language":"tlh","title":"Qapla"}]`, "localization_language_invalid"},
		"bad link":             {`[{"language":"ja","title":"題","link":"example.com/app"}]`, "localization_link_invalid"},
		"not a list":           {`{"ja":{"title":"題"}}`, "setting_json_invalid"},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, []string{test.code}, localizedCopyIssueCodes(capability, "Play now", base(test.localizations)))
		})
	}
}

// The catalogue drops a setting whose dependency is unmet, so other-language
// versions without a main language never reach validation or delivery.
func TestLocalizationsAreDroppedUntilTheMainLanguageIsChosen(t *testing.T) {
	capability := localizedCopyCapability(t, ProviderYouTube)
	versions := `[{"language":"zh-Hans","title":"上线预告"}]`
	without := NormalizeSettings(capability, map[string]any{"privacy": "private", "localizations": versions}, 1)
	require.NotContains(t, without, "localizations")

	with := NormalizeSettings(capability, map[string]any{"privacy": "private", "default_language": "en", "localizations": versions}, 1)
	require.Equal(t, versions, with["localizations"])
}

func TestMainLinkCountsTowardTheProviderTextLimit(t *testing.T) {
	youtube := localizedCopyCapability(t, ProviderYouTube)
	youtubeSettings := map[string]any{"title": "Launch trailer", "privacy": "private", "category_id": "20", "cta_link": "https://example.com/app"}
	require.Empty(t, localizedCopyIssueCodes(youtube, "Play now", youtubeSettings))
	require.Equal(t, []string{"copy_link_too_long"}, localizedCopyIssueCodes(youtube, strings.Repeat("a", 4990), youtubeSettings))

	tiktok := localizedCopyCapability(t, ProviderTikTok)
	tiktokSettings := map[string]any{"content_posting_method": "DIRECT_POST", "privacy_level": "SELF_ONLY", "cta_link": "https://example.com/app"}
	require.Empty(t, localizedCopyIssueCodes(tiktok, "New trailer", tiktokSettings))
	require.Equal(t, []string{"copy_link_too_long"}, localizedCopyIssueCodes(tiktok, strings.Repeat("a", 2190), tiktokSettings))
}

func TestTikTokLocalizationsNeedACaptionWithinTheLimit(t *testing.T) {
	capability := localizedCopyCapability(t, ProviderTikTok)
	base := func(localizations string) map[string]any {
		return map[string]any{"content_posting_method": "DIRECT_POST", "privacy_level": "SELF_ONLY", "default_language": "en", "localizations": localizations}
	}
	require.Empty(t, localizedCopyIssueCodes(capability, "New trailer", base(`[{"language":"zh-Hans","description":"新预告来了","link":"https://example.com/cn"}]`)))
	require.Equal(t, []string{"localization_description_required"}, localizedCopyIssueCodes(capability, "New trailer", base(`[{"language":"zh-Hans","link":"https://example.com/cn"}]`)))
	require.Equal(t, []string{"localization_description_too_long"}, localizedCopyIssueCodes(capability, "New trailer", base(`[{"language":"zh-Hans","description":"`+strings.Repeat("长", 2190)+`","link":"https://example.com/cn"}]`)))
}
