package capabilities

import (
	"fmt"
	"strings"

	"github.com/openpost/backend/internal/localizedcopy"
	"github.com/openpost/backend/internal/providerlimits"
)

// youtubeLocalizedTitleMaxRunes matches the title setting's limit.
const youtubeLocalizedTitleMaxRunes = 100

// validateMainCopyLink checks the main description or caption with its link
// appended, because that joined text is what the provider receives.
func validateMainCopyLink(capability Capability, body, description string, settings map[string]any) []ValidationIssue {
	field, ok := capabilitySetting(capability, localizedcopy.SettingLink)
	if !ok {
		return nil
	}
	link := localizedcopy.Link(settings)
	if link == "" {
		return nil
	}
	if err := localizedcopy.ValidateLink(link); err != nil {
		return []ValidationIssue{settingValidationIssue(capability, field, "setting_url_invalid", fmt.Sprintf("%s must be an http or https URL", field.Label))}
	}
	switch capability.Provider {
	case ProviderYouTube:
		text := body
		if setting := settingsValue(settings, "description"); setting != "" {
			text = setting
		}
		if strings.TrimSpace(description) != "" {
			text = description
		}
		if err := providerlimits.ValidateYouTubeDescription(localizedcopy.WithLink(text, link)); err != nil {
			return []ValidationIssue{settingValidationIssue(capability, field, "copy_link_too_long", "The description and its link are over YouTube's 5,000 byte limit.")}
		}
	case ProviderTikTok:
		if providerlimits.UTF16Length(localizedcopy.WithLink(body, link)) > providerlimits.TikTokCaptionMaxUTF16 {
			return []ValidationIssue{settingValidationIssue(capability, field, "copy_link_too_long", fmt.Sprintf("The caption and its link are over TikTok's %d character limit.", providerlimits.TikTokCaptionMaxUTF16))}
		}
	}
	return nil
}

// validateLocalizationsSetting checks every other-language version against the
// limits of the provider that will receive or keep it.
func validateLocalizationsSetting(capability Capability, field SettingDefinition, settings map[string]any) []ValidationIssue {
	entries, err := localizedcopy.FromSettings(settings)
	if err != nil {
		return []ValidationIssue{settingValidationIssue(capability, field, "setting_json_invalid", fmt.Sprintf("%s must be a list of language versions", field.Label))}
	}
	if field.Constraints.MaxItems > 0 && len(entries) > field.Constraints.MaxItems {
		return []ValidationIssue{settingValidationIssue(capability, field, "setting_max_items", fmt.Sprintf("%s supports at most %d languages", field.Label, field.Constraints.MaxItems))}
	}
	mainLanguage := localizedcopy.Language(settings)
	seen := map[string]bool{}
	issues := []ValidationIssue{}
	for _, entry := range entries {
		name := entry.Language
		if !localizedcopy.ValidLanguage(entry.Language) || !localizedcopy.SupportedLanguage(entry.Language) {
			issues = append(issues, settingValidationIssue(capability, field, "localization_language_invalid", "Choose a language for every version."))
			continue
		}
		key := strings.ToLower(entry.Language)
		if seen[key] {
			issues = append(issues, settingValidationIssue(capability, field, "localization_language_duplicate", fmt.Sprintf("%s is listed twice. Keep one version per language.", name)))
			continue
		}
		seen[key] = true
		if localizedcopy.SameLanguage(entry.Language, mainLanguage) {
			issues = append(issues, settingValidationIssue(capability, field, "localization_language_duplicate", fmt.Sprintf("%s is already the main language. Remove that version or change the main language.", name)))
			continue
		}
		if err := localizedcopy.ValidateLink(entry.Link); err != nil {
			issues = append(issues, settingValidationIssue(capability, field, "localization_link_invalid", fmt.Sprintf("The %s link must be an http or https URL.", name)))
		}
		issues = append(issues, validateLocalizationEntry(capability, field, entry)...)
	}
	return issues
}

func validateLocalizationEntry(capability Capability, field SettingDefinition, entry localizedcopy.Entry) []ValidationIssue {
	name := entry.Language
	issues := []ValidationIssue{}
	switch capability.Provider {
	case ProviderYouTube:
		if entry.Title == "" {
			issues = append(issues, settingValidationIssue(capability, field, "localization_title_required", fmt.Sprintf("Add a %s title.", name)))
		}
		if len([]rune(entry.Title)) > youtubeLocalizedTitleMaxRunes {
			issues = append(issues, settingValidationIssue(capability, field, "localization_title_too_long", fmt.Sprintf("The %s title is over YouTube's %d character limit.", name, youtubeLocalizedTitleMaxRunes)))
		}
		if err := providerlimits.ValidateYouTubeTitleCharacters(entry.Title); err != nil {
			issues = append(issues, settingValidationIssue(capability, field, "localization_title_invalid", fmt.Sprintf("The %s title cannot contain < or >.", name)))
		}
		description := localizedcopy.WithLink(entry.Description, entry.Link)
		if len(description) > providerlimits.YouTubeDescriptionMaxBytes {
			issues = append(issues, settingValidationIssue(capability, field, "localization_description_too_long", fmt.Sprintf("The %s description and its link are over YouTube's 5,000 byte limit.", name)))
		} else if err := providerlimits.ValidateYouTubeDescription(description); err != nil {
			issues = append(issues, settingValidationIssue(capability, field, "localization_description_invalid", fmt.Sprintf("The %s description cannot contain < or >.", name)))
		}
	case ProviderTikTok:
		if entry.Description == "" {
			issues = append(issues, settingValidationIssue(capability, field, "localization_description_required", fmt.Sprintf("Add a %s caption.", name)))
		}
		if providerlimits.UTF16Length(localizedcopy.WithLink(entry.Description, entry.Link)) > providerlimits.TikTokCaptionMaxUTF16 {
			issues = append(issues, settingValidationIssue(capability, field, "localization_description_too_long", fmt.Sprintf("The %s caption and its link are over TikTok's %d character limit.", name, providerlimits.TikTokCaptionMaxUTF16)))
		}
	}
	return issues
}

func capabilitySetting(capability Capability, key string) (SettingDefinition, bool) {
	for _, field := range capability.Settings {
		if field.Key == key {
			return field, true
		}
	}
	return SettingDefinition{}, false
}
