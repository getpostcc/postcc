package capabilities_test

import (
	"testing"

	"github.com/openpost/backend/internal/capabilities"
	"github.com/stretchr/testify/require"
)

// A remembered setting has to be a choice the provider's catalogue still
// offers on a destination. Written text, files and settings that belong to one
// post never carry over.
func TestLastChoiceSettingsAreCatalogueChoicesOfTheirProvider(t *testing.T) {
	t.Parallel()

	providers := map[string]bool{}
	fields := map[string]map[string]capabilities.SettingDefinition{}
	for _, capability := range capabilities.All() {
		providers[capability.Provider] = true
		if fields[capability.Provider] == nil {
			fields[capability.Provider] = map[string]capabilities.SettingDefinition{}
		}
		for _, field := range capability.Settings {
			fields[capability.Provider][field.Key] = field
		}
	}

	checked := 0
	for provider := range providers {
		for _, key := range capabilities.LastChoiceSettings(provider) {
			checked++
			field, ok := fields[provider][key]
			require.Truef(t, ok, "%s has no setting %q", provider, key)
			require.Equalf(t, capabilities.SettingScopeDestination, field.Scope, "%s %s", provider, key)
			require.Falsef(t, field.PostOnly, "%s %s must be chosen on each post", provider, key)
			require.Containsf(t, []string{"select", "boolean"}, field.Type, "%s %s is not a choice", provider, key)
		}
	}
	require.Positive(t, checked)
	require.Contains(t, capabilities.LastChoiceSettings(capabilities.ProviderYouTube), "privacy")
	require.Contains(t, capabilities.LastChoiceSettings(capabilities.ProviderYouTube), "category_id")
	require.Contains(t, capabilities.LastChoiceSettings(capabilities.ProviderYouTube), "self_declared_made_for_kids")
	require.Empty(t, capabilities.LastChoiceSettings("unknown"))
}

// TikTok's Content Sharing Guidelines ("Required UX Implementation in Your
// App") require that the viewer choice has no default value, that comments,
// Duet and Stitch are not checked by default and that the commercial content
// disclosure starts off. None of them may come back from an earlier post.
func TestLastChoiceSettingsLeaveTikTokAudienceAndInteractionToEachPost(t *testing.T) {
	t.Parallel()

	remembered := capabilities.LastChoiceSettings(capabilities.ProviderTikTok)
	for _, key := range []string{
		"privacy_level", "comment", "duet", "stitch",
		"commercial_content", "brand_organic_toggle", "brand_content_toggle", "is_aigc",
	} {
		require.NotContains(t, remembered, key)
	}
}
