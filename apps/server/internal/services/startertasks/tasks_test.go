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

func TestEvaluatePlacesTheTasksAnOrganizationIsOffered(t *testing.T) {
	t.Parallel()
	done := map[string]bool{FirstAccount: true, FirstPost: true}
	skipped := map[string]bool{FirstPost: true}

	// This instance cannot translate and one person has nobody to invite, so
	// two tasks nobody could finish are left out.
	require.Equal(t, map[string]State{
		FirstDraft: StateOpen, FirstAccount: StateDone, FirstPost: StateSkipped,
		WeeklyGoal: StateOpen, SecondPlatform: StateOpen, ThreeInWeek: StateOpen,
	}, states(Evaluate(Scope{}, done, skipped)))

	all := Evaluate(Scope{Translation: true, Team: true}, done, skipped)
	require.Len(t, all, 8)
	keys := make([]string, 0, len(all))
	for _, task := range all {
		require.True(t, Known(task.Key), task.Key)
		keys = append(keys, task.Key)
	}
	require.Equal(t, []string{FirstAccount, FirstDraft, FirstPost, InviteMember}, keys[:4])
	require.False(t, Known("buy_something"))
}

func TestOnlyAPlanWithMembersOffersToInviteOne(t *testing.T) {
	t.Parallel()
	alone := map[entitlements.LimitKey]int64{entitlements.LimitTeamMembers: 1}
	require.False(t, hasRoomForMembers(entitlements.Plan{Limits: alone, None: true}))
	require.False(t, hasRoomForMembers(entitlements.Plan{Limits: alone}))
	require.True(t, hasRoomForMembers(entitlements.Plan{Limits: map[entitlements.LimitKey]int64{entitlements.LimitTeamMembers: 3}}))
	require.True(t, hasRoomForMembers(entitlements.Plan{}), "no limit on members")
}

func TestValidProfileAcceptsOnlyTheOfferedAnswers(t *testing.T) {
	t.Parallel()
	require.True(t, ValidProfile("", ""), "both questions can be skipped")
	require.True(t, ValidProfile(ContentShortVideo, UseTeam))
	require.True(t, ValidProfile(ContentImagesText, UseSolo))
	require.False(t, ValidProfile("podcast", ""))
	require.False(t, ValidProfile("", "company"))
}
