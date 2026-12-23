// Package startertasks is the first week of a new organization: a short list
// of tasks, one more unlocked each day, that lead to a regular publishing
// habit. On the free plan each finished task raises a limit for good.
//
// Nothing here records that a task is done. Completion is read from what the
// organization has: its posts, accounts and weekly goal. What is stored is the
// reward once paid (an allowance grant) and a skip.
package startertasks

import "github.com/openpost/backend/internal/services/entitlements"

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

// Reward is what a finished task gives on the free plan: a permanent addition
// to one limit.
type Reward struct {
	Limit  entitlements.LimitKey
	Amount int64
}

// Definition is one starter task.
type Definition struct {
	Key string
	// Day is the day of the organization's life, counted from 1, on which the
	// task unlocks while rewards apply.
	Day    int
	Reward Reward
	// Prepaid means the reward is paid when the task is offered, because the
	// task cannot be done without it: a colleague needs a seat to be invited.
	Prepaid bool
}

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

// Scope is what decides which tasks an organization is offered and how.
type Scope struct {
	// Rewards says whether the organization is on the free plan, the only
	// place where days and rewards apply.
	Rewards bool
	// Translation says whether this instance can translate copy; without it
	// nobody could finish the second-language task.
	Translation bool
	// Team says the organization is used by a team. One person has nobody to invite.
	Team bool
}

// definitions lists the tasks in order. The six tasks every organization has
// take the free plan from 30 posts a month to 60. The translation task, which
// only some instances offer, adds AI actions instead, so the posts end at the
// same number everywhere. A team goes from 1 member to 2.
var definitions = []Definition{
	{Key: FirstDraft, Day: 1, Reward: Reward{Limit: entitlements.LimitPublicationsMonthly, Amount: 5}},
	{Key: FirstAccount, Day: 1, Reward: Reward{Limit: entitlements.LimitPublicationsMonthly, Amount: 5}},
	{Key: InviteMember, Day: 1, Reward: Reward{Limit: entitlements.LimitTeamMembers, Amount: 1}, Prepaid: true},
	{Key: FirstPost, Day: 2, Reward: Reward{Limit: entitlements.LimitPublicationsMonthly, Amount: 5}},
	{Key: WeeklyGoal, Day: 3, Reward: Reward{Limit: entitlements.LimitPublicationsMonthly, Amount: 5}},
	{Key: SecondLanguage, Day: 4, Reward: Reward{Limit: entitlements.LimitAIActionsMonthly, Amount: 10}},
	{Key: SecondPlatform, Day: 5, Reward: Reward{Limit: entitlements.LimitPublicationsMonthly, Amount: 5}},
	{Key: ThreeInWeek, Day: 6, Reward: Reward{Limit: entitlements.LimitPublicationsMonthly, Amount: 5}},
}

// Known reports whether key names a starter task.
func Known(key string) bool {
	for _, definition := range definitions {
		if definition.Key == key {
			return true
		}
	}
	return false
}

// State is where a task stands for an organization.
type State string

const (
	// StateLocked means the task's day has not come yet.
	StateLocked State = "locked"
	// StateOpen means the task can be done now.
	StateOpen State = "open"
	// StateDone means the task is finished.
	StateDone State = "done"
	// StateSkipped means the organization chose not to do the task.
	StateSkipped State = "skipped"
)

// Task is one starter task as it stands for an organization.
type Task struct {
	Key       string
	UnlockDay int
	State     State
	Reward    Reward
	// Rewarded means the reward was paid.
	Rewarded bool
	// RewardPending means the task is finished and its reward not yet paid.
	RewardPending bool
}

// Evaluate places every task the organization is offered. done says which
// tasks the organization's data shows as finished.
//
// A paid reward keeps its task done whatever happens later, for example when
// the account that finished it is removed. A prepaid reward is different: it
// is paid before the task is done, so the task stays open until it is. A
// skipped task pays nothing even when it is finished anyway.
func Evaluate(day int, scope Scope, done, skipped, rewarded map[string]bool) []Task {
	tasks := make([]Task, 0, len(definitions))
	for _, definition := range definitions {
		if definition.Key == SecondLanguage && !scope.Translation {
			continue
		}
		if definition.Key == InviteMember && !scope.Team {
			continue
		}
		task := Task{Key: definition.Key, UnlockDay: definition.Day}
		if scope.Rewards {
			task.Reward = definition.Reward
		}
		paid := rewarded[definition.Key]
		switch {
		case paid && !definition.Prepaid:
			task.State, task.Rewarded = StateDone, true
		case scope.Rewards && day < definition.Day:
			task.State = StateLocked
		case skipped[definition.Key]:
			task.State = StateSkipped
		case done[definition.Key]:
			task.State, task.RewardPending = StateDone, scope.Rewards && !paid
		default:
			task.State = StateOpen
		}
		if definition.Prepaid {
			task.Rewarded = paid
		}
		tasks = append(tasks, task)
	}
	return tasks
}
