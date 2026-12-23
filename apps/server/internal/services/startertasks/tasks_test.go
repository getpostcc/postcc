package startertasks

import (
	"testing"

	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/stretchr/testify/require"
)

func states(tasks []Task) map[string]State {
	result := make(map[string]State, len(tasks))
	for _, task := range tasks {
		result[task.Key] = task.State
	}
	return result
}

func find(t *testing.T, tasks []Task, key string) Task {
	t.Helper()
	for _, task := range tasks {
		if task.Key == key {
			return task
		}
	}
	require.FailNow(t, "task not found", key)
	return Task{}
}

func TestEvaluateUnlocksATaskOnItsDayWhileRewardsApply(t *testing.T) {
	t.Parallel()
	done := map[string]bool{FirstDraft: true, SecondPlatform: true}

	dayOne := Evaluate(1, Scope{Rewards: true, Translation: true}, done, nil, nil)
	require.Equal(t, map[string]State{
		FirstDraft: StateDone, FirstAccount: StateOpen, FirstPost: StateLocked, WeeklyGoal: StateLocked,
		SecondLanguage: StateLocked, SecondPlatform: StateLocked, ThreeInWeek: StateLocked,
	}, states(dayOne))
	require.True(t, find(t, dayOne, FirstDraft).RewardPending)
	require.False(t, find(t, dayOne, SecondPlatform).RewardPending, "a task finished early pays on its day")

	dayFive := Evaluate(5, Scope{Rewards: true, Translation: true}, done, nil, nil)
	require.Equal(t, StateDone, find(t, dayFive, SecondPlatform).State)
	require.True(t, find(t, dayFive, SecondPlatform).RewardPending)
	require.Equal(t, StateLocked, find(t, dayFive, ThreeInWeek).State)
	require.Equal(t, StateOpen, find(t, Evaluate(6, Scope{Rewards: true, Translation: true}, done, nil, nil), ThreeInWeek).State)
}

func TestEvaluateHasNoDaysAndNoRewardsOffTheFreePlan(t *testing.T) {
	t.Parallel()
	tasks := Evaluate(1, Scope{}, map[string]bool{FirstAccount: true}, nil, nil)

	for _, task := range tasks {
		require.NotEqual(t, StateLocked, task.State, task.Key)
		require.Equal(t, Reward{}, task.Reward, task.Key)
		require.False(t, task.RewardPending, task.Key)
	}
	require.Equal(t, StateDone, find(t, tasks, FirstAccount).State)
	// This instance cannot translate, so the task nobody could finish is left out.
	require.NotContains(t, states(tasks), SecondLanguage)
	// One person has nobody to invite.
	require.NotContains(t, states(tasks), InviteMember)
	require.Len(t, tasks, 6)
}

// Nobody can be invited without a seat, so a team's seat is paid before the
// task is done and the task stays open until a colleague is invited.
func TestEvaluateKeepsAPrepaidTaskOpenUntilItIsDone(t *testing.T) {
	t.Parallel()
	team := Scope{Rewards: true, Translation: true, Team: true}
	prepaid := map[string]bool{InviteMember: true}

	offered := find(t, Evaluate(1, team, nil, nil, prepaid), InviteMember)
	require.Equal(t, StateOpen, offered.State)
	require.True(t, offered.Rewarded)
	require.False(t, offered.RewardPending)
	require.Equal(t, Reward{Limit: entitlements.LimitTeamMembers, Amount: 1}, offered.Reward)

	invited := find(t, Evaluate(1, team, map[string]bool{InviteMember: true}, nil, prepaid), InviteMember)
	require.Equal(t, StateDone, invited.State)
	require.False(t, invited.RewardPending, "the seat was paid before")

	// A team that invited someone before its seat was paid is still owed it.
	late := find(t, Evaluate(1, team, map[string]bool{InviteMember: true}, nil, nil), InviteMember)
	require.True(t, late.RewardPending)
}

func TestValidProfileAcceptsOnlyTheOfferedAnswers(t *testing.T) {
	t.Parallel()
	require.True(t, ValidProfile("", ""), "both questions can be skipped")
	require.True(t, ValidProfile(ContentShortVideo, UseTeam))
	require.True(t, ValidProfile(ContentImagesText, UseSolo))
	require.False(t, ValidProfile("podcast", ""))
	require.False(t, ValidProfile("", "company"))
}

func TestEvaluateKeepsAPaidTaskDoneAndASkippedOneUnpaid(t *testing.T) {
	t.Parallel()
	tasks := Evaluate(7, Scope{Rewards: true, Translation: true},
		map[string]bool{FirstPost: true},
		map[string]bool{FirstPost: true, FirstAccount: true},
		map[string]bool{FirstAccount: true, WeeklyGoal: true},
	)

	// The account was removed and the task later skipped: the reward was paid, so it stays done.
	paid := find(t, tasks, FirstAccount)
	require.Equal(t, StateDone, paid.State)
	require.True(t, paid.Rewarded)
	require.False(t, paid.RewardPending)
	require.True(t, find(t, tasks, WeeklyGoal).Rewarded)
	// Skipped and finished anyway: nothing to pay.
	skipped := find(t, tasks, FirstPost)
	require.Equal(t, StateSkipped, skipped.State)
	require.False(t, skipped.RewardPending)
}

func TestPermanentRewardsAddUpToThePromisedFreePlan(t *testing.T) {
	t.Parallel()
	totals := map[entitlements.LimitKey]int64{}
	for _, definition := range definitions {
		require.True(t, Known(definition.Key))
		totals[definition.Reward.Limit] += definition.Reward.Amount
	}

	// 30 posts to begin with, so 60 when every task is done, on an instance
	// that offers the translation task or not.
	require.EqualValues(t, 30, totals[entitlements.LimitPublicationsMonthly])
	require.EqualValues(t, 10, totals[entitlements.LimitAIActionsMonthly])
	// The accounts are the plan's; no task adds one.
	require.Zero(t, totals[entitlements.LimitSocialAccounts])
	// A team gets one more member.
	require.EqualValues(t, 1, totals[entitlements.LimitTeamMembers])
	for _, definition := range definitions {
		if definition.Key == SecondLanguage {
			require.Equal(t, entitlements.LimitAIActionsMonthly, definition.Reward.Limit)
		}
	}
}
