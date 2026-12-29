package platform

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// A hosted service may only ask users for the permissions a platform approved.
// The approved list narrows each connection's request and can never widen it.
func TestApprovedScopesNarrowWhatAConnectionAsksFor(t *testing.T) {
	t.Parallel()

	callback := "https://app.test/api/v1/accounts/%s/callback"
	apps := []AppConfig{
		{Provider: "facebook", ClientID: "meta", ClientSecret: "s", RedirectURI: strings.Replace(callback, "%s", "facebook", 1),
			Scopes: []string{"pages_manage_posts", " pages_show_list ", "pages_show_list", "business_management", "pages_read_engagement"}},
		{Provider: "instagram", ClientID: "meta", ClientSecret: "s", RedirectURI: strings.Replace(callback, "%s", "instagram", 1),
			Scopes: []string{"instagram_basic", "instagram_content_publish", "pages_show_list", "business_management"}},
		{Provider: "threads", ClientID: "threads", ClientSecret: "s", RedirectURI: strings.Replace(callback, "%s", "threads", 1),
			Scopes: []string{"threads_content_publish", "threads_basic"}},
		{Provider: "youtube", ClientID: "google", ClientSecret: "s", RedirectURI: strings.Replace(callback, "%s", "youtube", 1),
			Scopes: []string{"https://www.googleapis.com/auth/youtube.force-ssl", "https://www.googleapis.com/auth/youtube.readonly"}},
	}
	adapters, _, err := BuildAdapterRegistry(apps, RegistryOptions{})
	require.NoError(t, err)

	requested := func(provider, separator string) []string {
		authURL, _ := adapters[provider].(interface {
			GenerateAuthURL(string) (string, map[string]string)
		}).GenerateAuthURL("state")
		return strings.Split(mustParseQuery(t, authURL).Get("scope"), separator)
	}
	// The adapter's own order is kept and each permission is asked for once.
	require.Equal(t, []string{"business_management", "pages_show_list", "pages_read_engagement", "pages_manage_posts"}, requested("facebook", ","))
	require.Equal(t, []string{"business_management", "instagram_basic", "instagram_content_publish", "pages_show_list"}, requested("instagram", ","))
	require.Equal(t, []string{"threads_basic", "threads_content_publish"}, requested("threads", " "))
	require.Equal(t, []string{"https://www.googleapis.com/auth/youtube.readonly", "https://www.googleapis.com/auth/youtube.force-ssl"}, requested("youtube", " "))

	// Without a list every permission is asked for, as before.
	full, _, err := BuildAdapterRegistry([]AppConfig{{Provider: "youtube", ClientID: "google", ClientSecret: "s", RedirectURI: "https://app.test/cb"}}, RegistryOptions{})
	require.NoError(t, err)
	authURL, _ := full["youtube"].(*YouTubeAdapter).GenerateAuthURL("state")
	require.Equal(t, strings.Join(youtubeScopes(), " "), mustParseQuery(t, authURL).Get("scope"))
	// Google reviews this list: a permission that another one covers does not belong in it.
	require.Equal(t, []string{
		"https://www.googleapis.com/auth/youtube.readonly",
		"https://www.googleapis.com/auth/yt-analytics.readonly",
		"https://www.googleapis.com/auth/youtube.force-ssl",
	}, youtubeScopes())
}

func TestApprovedScopesRejectWhatTheyCannotNarrow(t *testing.T) {
	t.Parallel()

	// A permission the connection never asks for is a mistake, not a widening.
	_, _, err := BuildAdapterRegistry([]AppConfig{{Provider: "facebook", ClientID: "meta", ClientSecret: "s", RedirectURI: "https://app.test/cb",
		Scopes: []string{"pages_manage_posts", "ads_management"}}}, RegistryOptions{})
	require.ErrorContains(t, err, `"ads_management"`)

	// A platform whose connection ignores the list says so instead of asking for everything.
	_, _, err = BuildAdapterRegistry([]AppConfig{{Provider: "tiktok", ClientID: "key", ClientSecret: "s", RedirectURI: "https://app.test/cb",
		Scopes: []string{"video.publish"}}}, RegistryOptions{})
	require.ErrorContains(t, err, "tiktok provider app does not support scopes")
	_, _, err = BuildAdapterRegistry([]AppConfig{{Provider: "instagram", ConnectionMode: ConnectionModeInstagramLogin, ClientID: "ig", ClientSecret: "s", RedirectURI: "https://app.test/cb",
		Scopes: []string{"instagram_business_basic"}}}, RegistryOptions{})
	require.ErrorContains(t, err, "does not support scopes")
	for provider, scope := range map[string]string{"facebook": "pages_manage_posts", "instagram": "instagram_basic"} {
		_, _, err = BuildAdapterRegistry([]AppConfig{{Provider: provider, ClientID: "meta", ClientSecret: "s", RedirectURI: "https://app.test/cb",
			ConfigID: "1234", Scopes: []string{scope}}}, RegistryOptions{})
		require.ErrorContains(t, err, provider+" provider app with config_id takes its permissions from that configuration")
	}
}
