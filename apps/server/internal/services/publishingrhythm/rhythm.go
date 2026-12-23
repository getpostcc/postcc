// Package publishingrhythm answers how regularly a Workspace publishes: its
// weekly goal, this week's progress and the run of weeks with at least one
// post sent. Weeks follow the Workspace's time zone and first weekday.
package publishingrhythm

import "time"

const (
	// MaxGoal bounds the weekly goal a Workspace can set.
	MaxGoal = 50
	// MaxPauseWeeks is the longest unbroken pause a streak survives.
	MaxPauseWeeks = 4
	// streakLookbackWeeks bounds how far back a streak is counted.
	streakLookbackWeeks = 156
)

// State describes the current week of a streak.
type State string

const (
	// StateNone means nothing is sent or scheduled this week.
	StateNone State = "none"
	// StateScheduled means a post is scheduled this week and none went out yet.
	StateScheduled State = "scheduled"
	// StatePublished means a post went out this week.
	StatePublished State = "published"
	// StatePaused means the streak waits this week.
	StatePaused State = "paused"
)

// Day returns the calendar day of t in loc, held at UTC midnight so days can
// be compared and stepped without daylight-saving surprises.
func Day(t time.Time, loc *time.Location) time.Time {
	year, month, day := t.In(loc).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// WeekOf returns the first day of the week that holds day. firstWeekday is 0
// for a week that starts on Sunday and 1 for Monday.
func WeekOf(day time.Time, firstWeekday int) time.Time {
	offset := (int(day.Weekday()) - firstWeekday + 7) % 7
	return day.AddDate(0, 0, -offset)
}

// Weeks is a set of weeks, each named by its first day.
type Weeks map[time.Time]bool

// WeeksOf groups calendar days into the weeks that hold them.
func WeeksOf(days []time.Time, firstWeekday int) Weeks {
	weeks := make(Weeks, len(days))
	for _, day := range days {
		weeks[WeekOf(day, firstWeekday)] = true
	}
	return weeks
}

// Streak counts the unbroken run of weeks with a post sent, ending at the
// current week. The current week counts once a post went out and never breaks
// the run before it ends. A paused week without a post is passed over.
func Streak(current time.Time, published, paused Weeks) int {
	count := 0
	if published[current] {
		count = 1
	}
	week := current
	for range streakLookbackWeeks {
		week = week.AddDate(0, 0, -7)
		switch {
		case published[week]:
			count++
		case paused[week]:
		default:
			return count
		}
	}
	return count
}

// PauseStart returns the first week a pause can still help: the current week,
// or the next one when the current week already has a post.
func PauseStart(current time.Time, published Weeks) time.Time {
	if published[current] {
		return current.AddDate(0, 0, 7)
	}
	return current
}

// PausedBefore counts the paused weeks without a post that directly precede
// the given week.
func PausedBefore(start time.Time, published, paused Weeks) int {
	count := 0
	for week := start.AddDate(0, 0, -7); paused[week] && !published[week]; week = week.AddDate(0, 0, -7) {
		count++
	}
	return count
}

// PausedUntil returns the last day of the pause that begins with the given
// week, or the zero time when that week is not paused.
func PausedUntil(start time.Time, paused Weeks) time.Time {
	var until time.Time
	for week := start; paused[week]; week = week.AddDate(0, 0, 7) {
		until = week.AddDate(0, 0, 6)
	}
	return until
}

// CurrentState reports where the current week stands.
func CurrentState(current time.Time, published, paused Weeks, scheduled int) State {
	switch {
	case published[current]:
		return StatePublished
	case paused[current]:
		return StatePaused
	case scheduled > 0:
		return StateScheduled
	default:
		return StateNone
	}
}
