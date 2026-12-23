package capabilities_test

import (
	"testing"

	"github.com/openpost/backend/internal/capabilities"
	"github.com/openpost/backend/internal/models"
	"github.com/stretchr/testify/require"
)

// The YouTube API Services Terms of Service (section 9.1, "Required Notice")
// give the warning an upload screen must show and the URL it must name:
// https://developers.google.com/youtube/terms/api-services-terms-of-service#notices-to-users
func TestYouTubeUploadsCarryTheRequiredNotice(t *testing.T) {
	t.Parallel()
	for _, profile := range []string{models.ContentProfileShortVideo, models.ContentProfileLongVideo} {
		capability, ok := capabilities.Find(capabilities.ProviderYouTube, profile)
		require.True(t, ok, profile)
		require.Len(t, capability.Notices, 1, profile)

		notice := capability.Notices[0]
		require.Equal(t, "publish", notice.Placement, "shown with the button that starts the upload")
		require.Empty(t, notice.Dependencies, "every upload carries the warning")
		require.Contains(t, notice.Text, "you certify that the content you are uploading complies with the YouTube Terms of Service (including the YouTube Community Guidelines)")
		require.Contains(t, notice.Text, "Please be sure not to violate others' copyright or privacy rights.")
		require.Contains(t, notice.Links, capabilities.NoticeLink{Label: "YouTube Terms of Service", URL: "https://www.youtube.com/t/terms"})
		for _, link := range notice.Links {
			require.Contains(t, notice.Text, link.Label, "a link label must appear in the text to become a link")
		}
	}
}
