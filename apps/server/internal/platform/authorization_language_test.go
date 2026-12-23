package platform

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInDisplayLanguage(t *testing.T) {
	t.Parallel()

	google, _ := (&YouTubeAdapter{clientID: "client", redirectURI: "https://app.example/callback"}).GenerateAuthURL("state-1")
	for language, want := range map[string]string{"en": "en", "zh": "zh-CN", "pt": "pt-PT", "pt-BR": "pt-BR", "": ""} {
		shown, err := url.Parse(InDisplayLanguage(google, language))
		require.NoError(t, err)
		require.Equal(t, want, shown.Query().Get("hl"))
		require.Equal(t, "state-1", shown.Query().Get("state"))
	}

	for language, want := range map[string]string{"en": "en", "zh": "zh-Hans", "": ""} {
		shown, err := url.Parse(InDisplayLanguage(tiktokAuthURL+"?state=state-1", language))
		require.NoError(t, err)
		require.Equal(t, want, shown.Query().Get("lang"))
		require.Equal(t, "state-1", shown.Query().Get("state"))
	}

	elsewhere := "https://www.pinterest.com/oauth/?state=1"
	require.Equal(t, elsewhere, InDisplayLanguage(elsewhere, "en"))
}
