package entitlements

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLimitReasonSpeaksToPeople(t *testing.T) {
	require.Equal(t, "Your plan includes 1 workspace.", LimitReason(LimitWorkspaces, 1))
	require.Equal(t, "Your plan includes 3 workspaces.", LimitReason(LimitWorkspaces, 3))
	require.Contains(t, LimitReason(LimitMediaBytesStored, 2_500_000_000), "2.5 GB of storage")
	require.Contains(t, LimitReason(LimitMediaBytesUploadedMonthly, 500_000_000), "500 MB of uploads")
	require.Equal(t, "Your plan does not include this.", LimitReason(LimitFeatureAnalytics, 0))
	for _, key := range []LimitKey{
		LimitWorkspaces, LimitSocialAccounts, LimitScheduledPostsMonthly, LimitPublishedPostsMonthly, LimitXPostsMonthly,
		LimitAIActionsMonthly, LimitMediaBytesStored, LimitMediaBytesUploadedMonthly, LimitProviderWriteCallsMonthly,
		LimitTeamMembers, LimitPlatformX, LimitFeatureMessaging, LimitFeatureEngagement, LimitTrackedLinksMonthly,
	} {
		decision, err := NewStaticService(PlanSnapshot{Limits: map[LimitKey]int64{key: 3}}).Check(t.Context(), Request{Limit: key, Current: 3, Amount: 1})
		require.NoError(t, err)
		require.False(t, decision.Allowed)
		require.NotContains(t, decision.Reason, "_")
		require.NotContains(t, decision.Reason, "current")
		require.NotContains(t, LimitReasonWithoutPlan(key, 3), "_")
		require.NotContains(t, LimitReasonWithoutPlan(key, 3), "Your plan")
	}
	require.Equal(t, "Without a plan you can connect 5 accounts. Choose a plan with more accounts to connect another.", LimitReasonWithoutPlan(LimitSocialAccounts, 5))
	require.Equal(t, "This comes with a plan. Choose one to use it.", LimitReasonWithoutPlan(LimitPlatformX, 0))
}
