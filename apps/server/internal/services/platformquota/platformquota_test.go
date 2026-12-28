package platformquota

import (
	"sync"
	"testing"
	"time"

	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

func at(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	require.NoError(t, err)
	return parsed
}

func TestExtrasWaitForYouTubesNextDayFromFourFifths(t *testing.T) {
	t.Parallel()
	ctx, db := t.Context(), testdb.New(t)
	// 23:30 in Los Angeles on the 27th.
	late := at(t, "2026-12-28T07:30:00Z")
	wait := func(now time.Time) time.Time {
		until, err := ExtrasWaitUntil(ctx, db, now)
		require.NoError(t, err)
		return until
	}

	require.True(t, wait(late).IsZero(), "nothing was used yet")
	require.NoError(t, CountYouTube(ctx, db, 7_999, late))
	require.True(t, wait(late).IsZero())
	require.NoError(t, CountYouTube(ctx, db, 1, late))
	require.Equal(t, at(t, "2026-12-28T08:05:00Z"), wait(late))

	// Half an hour later YouTube counts anew.
	require.True(t, wait(at(t, "2026-12-28T08:05:00Z")).IsZero())

	// YouTube's own word counts more than the sum so far.
	next := at(t, "2026-12-28T20:00:00Z")
	require.NoError(t, CountYouTube(ctx, db, 50, next))
	require.True(t, wait(next).IsZero())
	require.NoError(t, MarkYouTubeSpent(ctx, db, next))
	require.Equal(t, at(t, "2026-12-29T08:05:00Z"), wait(next))
}

// Several servers count into the same day.
func TestCountingAddsUpAcrossServers(t *testing.T) {
	t.Parallel()
	ctx, db, now := t.Context(), testdb.New(t), at(t, "2026-07-01T12:00:00Z")
	var servers sync.WaitGroup
	for range 8 {
		servers.Go(func() {
			for range 5 {
				if err := CountYouTube(ctx, db, 3, now); err != nil {
					t.Error(err)
				}
			}
		})
	}
	servers.Wait()
	var used int
	require.NoError(t, db.NewRaw("SELECT used FROM platform_quota_days WHERE platform = 'youtube' AND day = '2026-07-01'").Scan(ctx, &used))
	require.Equal(t, 120, used)
}

func TestYouTubesDayFollowsDaylightSaving(t *testing.T) {
	t.Parallel()
	for now, next := range map[string]string{
		"2026-07-01T12:00:00Z": "2026-07-02T07:00:00Z",
		"2026-12-28T12:00:00Z": "2026-12-29T08:00:00Z",
		// The clocks change on 2026-11-01 at 02:00 in Los Angeles.
		"2026-11-01T07:30:00Z": "2026-11-02T08:00:00Z",
	} {
		require.Equal(t, at(t, next), NextYouTubeDay(at(t, now)), now)
	}
}
