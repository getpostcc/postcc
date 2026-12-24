package capabilities

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMediaTooLargeNamesBothSizesAndAWayOut(t *testing.T) {
	t.Parallel()
	const discordLimit = 10 * 1024 * 1024
	message, parameters := MediaTooLarge(ProviderDiscord, "video/mp4", 45_000_000, discordLimit)
	require.Equal(t, "Video is 45 MB; this account takes at most 10.4 MB. Choose a smaller file, or remove the video and put a YouTube link in the text.", message)
	require.Equal(t, map[string]any{
		"size_bytes": int64(45_000_000), "max_size_bytes": int64(discordLimit), "media_kind": "video", "link_instead": true,
	}, parameters)

	message, _ = MediaTooLarge(ProviderDiscord, "video/mp4", discordLimit+1, discordLimit)
	require.Contains(t, message, "Video is 10.5 MB; this account takes at most 10.4 MB.", "just over never reads as equal")

	message, parameters = MediaTooLarge(ProviderDiscord, "image/png", 12_000_000, discordLimit)
	require.Equal(t, "Image is 12 MB; this account takes at most 10.4 MB. Choose a smaller file.", message)
	require.NotContains(t, parameters, "link_instead")

	// A post there is a video, so a link is no way out.
	for _, provider := range []string{ProviderYouTube, ProviderTikTok, ProviderInstagram, ProviderPinterest} {
		message, _ = MediaTooLarge(provider, "video/mp4", 300_000_000_000, 256*1024*1024*1024)
		require.Equal(t, "Video is 300 GB; this account takes at most 274.8 GB. Choose a smaller file.", message, provider)
	}
	for _, provider := range []string{ProviderBluesky, ProviderMastodon, ProviderX, ProviderThreads, ProviderFacebook, ProviderLinkedIn, ProviderTelegram} {
		_, parameters = MediaTooLarge(provider, "video/mp4", 2, 1)
		require.Contains(t, parameters, "link_instead", provider)
	}
}

func TestEveryPlatformWithASizeLimitSaysIt(t *testing.T) {
	t.Parallel()
	for _, capability := range All() {
		if capability.Media.MaxSizeBytes == 0 {
			continue
		}
		issues := validateMediaItem(capability, MediaItem{ID: "media", MimeType: "video/mp4", Size: capability.Media.MaxSizeBytes + 1})
		found := false
		for _, issue := range issues {
			if issue.Code == "media_size" {
				found = true
				require.Contains(t, issue.Message, "takes at most", capability.Label)
				require.Equal(t, capability.Media.MaxSizeBytes, issue.Parameters["max_size_bytes"], capability.Label)
			}
		}
		require.True(t, found, capability.Label)
	}
}
