package engagement

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Every connected channel shares the instance's daily YouTube quota.
func TestYouTubeCommentReadsSpareTheSharedQuota(t *testing.T) {
	t.Parallel()
	published := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	reads := func(from, until time.Duration) int {
		count := 0
		for now := published.Add(from); now.Before(published.Add(until)); now = now.Add(youtubeEngagementCadence(published, now, true)) {
			count++
		}
		return count
	}
	day := 24 * time.Hour
	require.Equal(t, 6, reads(0, time.Hour))
	require.LessOrEqual(t, reads(0, day), 60)
	require.LessOrEqual(t, reads(day, 7*day), 50)
	require.LessOrEqual(t, reads(7*day, 30*day), 25)
	require.Equal(t, 7*day, youtubeEngagementCadence(published, published.Add(60*day), true))
}
