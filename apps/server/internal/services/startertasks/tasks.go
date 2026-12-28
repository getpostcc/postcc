// Package startertasks is the first steps of a new organization: a short list
// of tasks that lead to a regular publishing habit.
//
// Nothing here records that a task is done. Completion is read from what the
// organization has: its posts, accounts and weekly goal. What is stored is
// that a task was skipped.
package startertasks

// Task keys, in the order the tasks appear.
const (
	FirstDraft     = "first_draft"
	FirstAccount   = "first_account"
	FirstPost      = "first_post"
	InviteMember   = "invite_colleague"
	WeeklyGoal     = "weekly_goal"
	SecondLanguage = "second_language"
	SecondPlatform = "second_platform"
	ThreeInWeek    = "three_in_week"
)

// busyWeekPosts is how many posts within seven days finish ThreeInWeek.
const busyWeekPosts = 3

// Content kinds and ways of use an organization can name after signing up.
const (
	ContentShortVideo = "short_video"
	ContentLongVideo  = "long_video"
	ContentImagesText = "images_text"

	UseSolo = "solo"
	UseTeam = "team"
)

// Profile is what the organization said about itself after signing up.
type Profile struct {
	// Answered means the questions were answered or skipped.
	Answered    bool
	ContentKind string
	TeamUse     string
}

// ValidProfile reports whether both answers are ones the questions offer. An
// empty answer is a skipped question.
func ValidProfile(contentKind, teamUse string) bool {
	switch contentKind {
	case "", ContentShortVideo, ContentLongVideo, ContentImagesText:
	default:
		return false
	}
	return teamUse == "" || teamUse == UseSolo || teamUse == UseTeam
}

// Scope is what decides which tasks an organization is offered.
type Scope struct {
	// Translation says whether this instance can translate copy; without it
	// nobody could finish the second-language task.
	Translation bool
	// Team says the organization is used by a team and its plan has room for
	// a colleague. One person has nobody to invite.
	Team bool
}

// order lists the tasks as they appear: the way to a first post leads.
var order = []string{
	FirstAccount, FirstDraft, FirstPost, InviteMember, WeeklyGoal, SecondLanguage, SecondPlatform, ThreeInWeek,
}

// Known reports whether key names a starter task.
func Known(key string) bool {
	for _, known := range order {
		if known == key {
			return true
		}
	}
	return false
}

// State is where a task stands for an organization.
type State string

const (
	// StateOpen means the task can be done now.
	StateOpen State = "open"
	// StateDone means the task is finished.
	StateDone State = "done"
	// StateSkipped means the organization chose not to do the task.
	StateSkipped State = "skipped"
)

// Task is one starter task as it stands for an organization.
type Task struct {
	Key   string
	State State
}

// Evaluate places every task the organization is offered. done says which
// tasks the organization's data shows as finished.
func Evaluate(scope Scope, done, skipped map[string]bool) []Task {
	tasks := make([]Task, 0, len(order))
	for _, key := range order {
		if key == SecondLanguage && !scope.Translation {
			continue
		}
		if key == InviteMember && !scope.Team {
			continue
		}
		task := Task{Key: key, State: StateOpen}
		switch {
		case skipped[key]:
			task.State = StateSkipped
		case done[key]:
			task.State = StateDone
		}
		tasks = append(tasks, task)
	}
	return tasks
}
