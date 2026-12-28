package notifications

import (
	"strings"
	"testing"

	"github.com/openpost/backend/internal/userlanguage"
	"github.com/stretchr/testify/require"
)

func TestEveryLanguageSaysThatAnAccountIsDisabled(t *testing.T) {
	t.Parallel()
	texts := loadAccountLetter()
	english := texts["en"]
	require.Len(t, texts, len(loadPushText()))
	for language, words := range texts {
		// The app is not offered in Slovak until all of it is translated.
		if language != "sk" {
			require.Equal(t, language, userlanguage.Normalize(language))
		}
		require.Len(t, words, len(english), language)
		for key := range english {
			require.NotEmpty(t, strings.TrimSpace(words[key]), "%s %s", language, key)
		}
		require.Contains(t, words["data"], "{email}", language)
		title, body := AccountDisabledFacts{Reason: "legal", Held: true, PlanStopped: true, BoughtInAppStore: true, BoughtInGooglePlay: true}.letter(language)
		require.LessOrEqual(t, len([]rune(title)), 160, language)
		require.LessOrEqual(t, len([]rune(body)), 2_000, language)
		require.NotContains(t, body, "{", language)
		require.Len(t, strings.Split(body, "\n\n"), 8, language)
		require.Contains(t, body, "support@getpostcc.com", language)
	}

	for _, reason := range []string{"abuse", "security", "legal", "payment_fraud"} {
		title, body := AccountDisabledFacts{Reason: reason}.letter("nl")
		require.Equal(t, "Your PostCC account is disabled", title, "other languages read English")
		require.NotEmpty(t, english["reason."+reason], reason)
		require.Equal(t, strings.Join([]string{
			english["off"], english["reason."+reason],
			"To get your data back, write to support@getpostcc.com within 30 days.",
			"If you have a question, or think this is a mistake, write to the same address.",
		}, "\n\n"), body)
	}
}
