// Package localizedcopy owns the destination settings that carry one post's
// title, description and link in more than one language.
//
// A destination keeps its main title and description in the fields it already
// has. These settings add the language of that main copy, a link that follows
// the description, and the same three fields again for other languages. The
// capability catalogue validates the values and provider adapters deliver them.
package localizedcopy

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

const (
	// SettingLanguage is the language of the destination's main title and description.
	SettingLanguage = "default_language"
	// SettingLink is appended on its own line to the main description or caption.
	SettingLink = "cta_link"
	// SettingLocalizations holds the other-language versions as a JSON array of Entry.
	SettingLocalizations = "localizations"
	// Control is the catalogue control that edits SettingLocalizations.
	Control = "localizations"

	// MaxEntries bounds stored versions. YouTube accepts far more languages than
	// a team writes by hand; the bound keeps one setting small.
	MaxEntries = 20
)

// Entry is one other-language version of a destination's copy.
type Entry struct {
	Language    string `json:"language"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Link        string `json:"link,omitempty"`
}

// A language tag is a primary subtag with optional script, region or variant
// subtags, such as en, pt-BR or zh-Hans. Providers decide which tags they list.
var languageTag = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8}){0,3}$`)

// ValidLanguage reports whether tag has the shape of a BCP 47 language tag.
func ValidLanguage(tag string) bool {
	return languageTag.MatchString(strings.TrimSpace(tag))
}

// SameLanguage compares two language tags the way providers do, ignoring case.
func SameLanguage(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// ValidateLink accepts an absolute http or https URL without spaces.
func ValidateLink(link string) error {
	link = strings.TrimSpace(link)
	if link == "" {
		return nil
	}
	if strings.ContainsAny(link, " \t\r\n") {
		return errors.New("link cannot contain spaces")
	}
	parsed, err := url.Parse(link)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return errors.New("link must be an http or https URL")
	}
	return nil
}

// WithLink returns the exact text delivered when link follows text on its own
// line. A link the author already wrote into the text is not repeated.
func WithLink(text, link string) string {
	text = strings.TrimSpace(text)
	link = strings.TrimSpace(link)
	if link == "" || strings.Contains(text, link) {
		return text
	}
	if text == "" {
		return link
	}
	return text + "\n\n" + link
}

// Language returns the main copy's language from destination settings.
func Language(settings map[string]any) string {
	return settingString(settings, SettingLanguage)
}

// Link returns the main copy's link from destination settings.
func Link(settings map[string]any) string {
	return settingString(settings, SettingLink)
}

// FromSettings decodes the other-language versions from destination settings.
// A missing or empty setting yields no entries.
func FromSettings(settings map[string]any) ([]Entry, error) {
	if settings == nil {
		return nil, nil
	}
	return Parse(settings[SettingLocalizations])
}

// Parse decodes the stored setting value. The composer stores a JSON string;
// API callers may send the array itself.
func Parse(value any) ([]Entry, error) {
	var data []byte
	switch typed := value.(type) {
	case nil:
		return nil, nil
	case string:
		if strings.TrimSpace(typed) == "" {
			return nil, nil
		}
		data = []byte(typed)
	default:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return nil, fmt.Errorf("invalid localizations: %w", err)
		}
		data = encoded
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	var entries []Entry
	if err := decoder.Decode(&entries); err != nil {
		return nil, errors.New("localizations must be a list of language versions")
	}
	if decoder.More() {
		return nil, errors.New("localizations must be a single list of language versions")
	}
	for index := range entries {
		entries[index].Language = strings.TrimSpace(entries[index].Language)
		entries[index].Title = strings.TrimSpace(entries[index].Title)
		entries[index].Description = strings.TrimSpace(entries[index].Description)
		entries[index].Link = strings.TrimSpace(entries[index].Link)
	}
	return entries, nil
}

func settingString(settings map[string]any, key string) string {
	if settings == nil {
		return ""
	}
	value, ok := settings[key]
	if !ok || value == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(value))
}

// languages are the tags the composer offers for a destination's copy. The
// list is curated rather than exhaustive: each tag is one that video platforms
// list for titles and descriptions.
var languages = []string{
	"en", "en-GB", "zh-Hans", "zh-Hant", "ja", "ko", "es", "es-419", "pt-BR", "pt-PT",
	"fr", "de", "it", "ru", "tr", "ar", "hi", "id", "th", "vi", "ms", "fil", "nl", "pl", "uk", "sv",
}

// Languages returns the language tags offered for a destination's copy.
func Languages() []string {
	return append([]string(nil), languages...)
}

// SupportedLanguage reports whether tag is one of Languages.
func SupportedLanguage(tag string) bool {
	for _, language := range languages {
		if language == strings.TrimSpace(tag) {
			return true
		}
	}
	return false
}
