package publishingrhythm

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func day(value string) time.Time {
	parsed, err := time.Parse(time.DateOnly, value)
	if err != nil {
		panic(err)
	}
	return parsed
}

func weeks(values ...string) Weeks {
	set := Weeks{}
	for _, value := range values {
		set[day(value)] = true
	}
	return set
}

func TestDayFollowsTheWorkspaceTimeZone(t *testing.T) {
	t.Parallel()
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)
	// 17:30 UTC on Sunday is already Monday morning in Shanghai.
	instant := time.Date(2026, 12, 13, 17, 30, 0, 0, time.UTC)

	require.Equal(t, day("2026-12-14"), Day(instant, shanghai))
	require.Equal(t, day("2026-12-13"), Day(instant, time.UTC))
}

func TestWeekOfStartsOnTheChosenWeekday(t *testing.T) {
	t.Parallel()
	// 2026-12-13 is a Sunday.
	require.Equal(t, day("2026-12-07"), WeekOf(day("2026-12-13"), 1))
	require.Equal(t, day("2026-12-13"), WeekOf(day("2026-12-13"), 0))
	require.Equal(t, day("2026-12-14"), WeekOf(day("2026-12-18"), 1))
	require.Equal(t, day("2026-12-13"), WeekOf(day("2026-12-18"), 0))
	require.Equal(t, day("2026-12-14"), WeekOf(day("2026-12-14"), 1))
}

func TestStreakCountsWeeksWithAPostAndPassesOverPausedOnes(t *testing.T) {
	t.Parallel()
	current := day("2026-12-14")
	cases := []struct {
		name      string
		published Weeks
		paused    Weeks
		want      int
	}{
		{name: "nothing sent yet", published: weeks(), paused: weeks(), want: 0},
		{name: "first post this week", published: weeks("2026-12-14"), paused: weeks(), want: 1},
		{name: "an open current week keeps the run", published: weeks("2026-12-07", "2026-11-30"), paused: weeks(), want: 2},
		{name: "the current week adds to the run", published: weeks("2026-12-14", "2026-12-07", "2026-11-30"), paused: weeks(), want: 3},
		{name: "a missed week ends the run", published: weeks("2026-12-14", "2026-11-30", "2026-11-23"), paused: weeks(), want: 1},
		{name: "a paused week is passed over", published: weeks("2026-12-14", "2026-11-30", "2026-11-23"), paused: weeks("2026-12-07"), want: 3},
		{name: "a post in a paused week still counts", published: weeks("2026-12-07", "2026-11-30"), paused: weeks("2026-12-07"), want: 2},
		{name: "a pause does not reach past a missed week", published: weeks("2026-11-16"), paused: weeks("2026-12-07"), want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, Streak(current, tc.published, tc.paused))
		})
	}
}

func TestPauseHelpersReadTheWeeksAroundTheCurrentOne(t *testing.T) {
	t.Parallel()
	current := day("2026-12-14")
	paused := weeks("2026-11-30", "2026-12-07", "2026-12-14", "2026-12-21")

	require.Equal(t, 2, PausedBefore(current, weeks(), paused))
	require.Equal(t, 0, PausedBefore(current, weeks("2026-12-07"), paused), "a week with a post ends the pause before it")
	require.Equal(t, day("2026-12-27"), PausedUntil(current, paused))
	require.True(t, PausedUntil(current, weeks("2026-12-21")).IsZero(), "a pause that starts next week does not cover this one")

	require.Equal(t, current, PauseStart(current, weeks("2026-12-07")))
	require.Equal(t, day("2026-12-21"), PauseStart(current, weeks("2026-12-14")), "a week with a post needs no pause")
}

func TestCurrentStatePrefersWhatAlreadyHappened(t *testing.T) {
	t.Parallel()
	current := day("2026-12-14")

	require.Equal(t, StatePublished, CurrentState(current, weeks("2026-12-14"), weeks("2026-12-14"), 2))
	require.Equal(t, StatePaused, CurrentState(current, weeks(), weeks("2026-12-14"), 2))
	require.Equal(t, StateScheduled, CurrentState(current, weeks(), weeks(), 2))
	require.Equal(t, StateNone, CurrentState(current, weeks(), weeks(), 0))
}

func TestWeeksOfGroupsDaysByWeek(t *testing.T) {
	t.Parallel()
	got := WeeksOf([]time.Time{day("2026-12-15"), day("2026-12-18"), day("2026-12-06")}, 1)

	require.Equal(t, weeks("2026-12-14", "2026-11-30"), got)
}
