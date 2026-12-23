package localizedcopy

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseAcceptsTheStoredJSONStringAndTheArrayItself(t *testing.T) {
	fromString, err := Parse(`[{"language":" zh-Hans ","title":" 新预告 ","description":"现已上线\n","link":" https://example.com/cn "}]`)
	require.NoError(t, err)
	require.Equal(t, []Entry{{Language: "zh-Hans", Title: "新预告", Description: "现已上线", Link: "https://example.com/cn"}}, fromString)

	fromArray, err := Parse([]any{map[string]any{"language": "en", "title": "New trailer"}})
	require.NoError(t, err)
	require.Equal(t, []Entry{{Language: "en", Title: "New trailer"}}, fromArray)
}

func TestParseTreatsMissingAndBlankValuesAsNoVersions(t *testing.T) {
	for _, value := range []any{nil, "", "   "} {
		entries, err := Parse(value)
		require.NoError(t, err)
		require.Empty(t, entries)
	}
}

func TestParseRejectsValuesThatAreNotAListOfVersions(t *testing.T) {
	for name, value := range map[string]any{
		"object":        `{"language":"en"}`,
		"unknown field": `[{"language":"en","body":"text"}]`,
		"not json":      `en: title`,
		"two documents": `[] []`,
		"number":        42,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(value)
			require.Error(t, err)
		})
	}
}

func TestWithLinkPutsTheLinkOnItsOwnLineOnce(t *testing.T) {
	require.Equal(t, "Play now\n\nhttps://example.com/app", WithLink(" Play now ", " https://example.com/app "))
	require.Equal(t, "https://example.com/app", WithLink("", "https://example.com/app"))
	require.Equal(t, "Play now", WithLink("Play now", ""))
	require.Equal(t, "Get it: https://example.com/app today", WithLink("Get it: https://example.com/app today", "https://example.com/app"))
}

func TestValidateLinkAcceptsOnlyAbsoluteWebURLs(t *testing.T) {
	require.NoError(t, ValidateLink(""))
	require.NoError(t, ValidateLink("https://play.google.com/store/apps/details?id=com.example"))
	require.NoError(t, ValidateLink("http://example.com"))
	for _, link := range []string{"example.com/app", "ftp://example.com/app", "javascript:alert(1)", "https://example.com/a b", "https://"} {
		require.Error(t, ValidateLink(link), link)
	}
}

func TestLanguageTagsFollowBCP47Shape(t *testing.T) {
	for _, tag := range []string{"en", "zh-Hans", "pt-BR", "es-419", "fil"} {
		require.True(t, ValidLanguage(tag), tag)
	}
	for _, tag := range []string{"", "e", "english", "zh_Hans", "zh-", "en US"} {
		require.False(t, ValidLanguage(tag), tag)
	}
	require.True(t, SameLanguage("zh-hans", " zh-Hans "))
	require.False(t, SameLanguage("zh-Hans", "zh-Hant"))
}

func TestEveryOfferedLanguageIsAValidTagListedOnce(t *testing.T) {
	seen := map[string]bool{}
	for _, tag := range Languages() {
		require.True(t, ValidLanguage(tag), tag)
		require.True(t, SupportedLanguage(tag), tag)
		require.False(t, seen[tag], "%s is listed twice", tag)
		seen[tag] = true
	}
	require.True(t, seen["en"])
	require.True(t, seen["zh-Hans"])
	require.False(t, SupportedLanguage("tlh"))
}
