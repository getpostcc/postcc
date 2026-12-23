package platform

import (
	"net/url"
	"strings"
)

// InDisplayLanguage asks a platform to show its own sign-in and permission
// pages in the language the person uses PostCC in. Google documents a parameter
// for that; TikTok's page reads one it does not document, and ignores a
// language it does not have. Other addresses come back unchanged.
func InDisplayLanguage(authURL, language string) string {
	if language == "" {
		return authURL
	}
	switch {
	case strings.HasPrefix(authURL, googleOAuthURL+"?"):
		switch language {
		case "zh":
			language = "zh-CN"
		case "pt":
			language = "pt-PT"
		}
		return authURL + "&hl=" + url.QueryEscape(language)
	case strings.HasPrefix(authURL, tiktokAuthURL+"?"):
		if language == "zh" {
			language = "zh-Hans"
		}
		return authURL + "&lang=" + url.QueryEscape(language)
	}
	return authURL
}
