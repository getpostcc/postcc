package entitlements

import (
	"fmt"
	"strconv"
	"strings"
)

// LimitReason says that a plan's limit is reached. People read it as it is, so
// it names what the plan includes and never the counters behind the check.
func LimitReason(key LimitKey, limit int64) string {
	if limit <= 0 {
		return "Your plan does not include this."
	}
	switch key {
	case LimitWorkspaces:
		return "Your plan includes " + counted(limit, "workspace") + "."
	case LimitSocialAccounts:
		return "Your plan includes " + counted(limit, "connected account") + ". Remove one or upgrade to connect another."
	case LimitTeamMembers:
		return "Your plan includes " + counted(limit, "member") + ". Upgrade to add more."
	case LimitScheduledPostsMonthly, LimitPublishedPostsMonthly:
		return "Your plan includes " + counted(limit, "post") + " a month, and this month's are used up."
	case LimitXPostsMonthly:
		return "Your plan includes " + counted(limit, "post") + " to X a month, and this month's are used up. X charges for every post."
	case LimitAIActionsMonthly:
		return "Your plan includes " + counted(limit, "AI action") + " a month, and this month's are used up."
	case LimitTrackedLinksMonthly:
		return "Your plan includes " + counted(limit, "tracked link") + " a month, and this month's are used up."
	case LimitMediaBytesStored:
		return "Your plan includes " + storage(limit) + " of storage, and this file does not fit in what is left. Delete files you no longer need or upgrade."
	case LimitMediaBytesUploadedMonthly:
		return "Your plan includes " + storage(limit) + " of uploads a month, and this file does not fit in what is left."
	case LimitProviderWriteCallsMonthly:
		return "This month's actions on the platforms are used up."
	}
	return "Your plan's limit is reached."
}

// LimitReasonWithoutPlan is LimitReason for somebody who has not chosen a plan
// yet: what they can use before that, and that a plan has more.
func LimitReasonWithoutPlan(key LimitKey, limit int64) string {
	if limit <= 0 {
		return "This comes with a plan. Choose one to use it."
	}
	switch key {
	case LimitWorkspaces:
		return "Without a plan you have " + counted(limit, "workspace") + ". Choose a plan with more workspaces to add another."
	case LimitSocialAccounts:
		return "Without a plan you can connect " + counted(limit, "account") + ". Choose a plan with more accounts to connect another."
	case LimitTeamMembers:
		return "Without a plan you work alone. Choose a plan with members to invite someone."
	case LimitAIActionsMonthly:
		return "Without a plan you have " + counted(limit, "AI action") + " a month, and this month's are used up."
	case LimitMediaBytesStored:
		return "Without a plan you have " + storage(limit) + " of storage, and this file does not fit in what is left. Delete files you no longer need or choose a plan."
	case LimitMediaBytesUploadedMonthly:
		return "Without a plan you have " + storage(limit) + " of uploads a month, and this file does not fit in what is left. Choose a plan to upload it."
	}
	return "Choose a plan to use more of this."
}

func counted(count int64, noun string) string {
	if count == 1 {
		return "1 " + noun
	}
	return strconv.FormatInt(count, 10) + " " + noun + "s"
}

// storage writes bytes the way plans count them: decimal gigabytes.
func storage(bytes int64) string {
	const megabyte = 1_000_000
	if bytes < 1000*megabyte {
		return fmt.Sprintf("%d MB", bytes/megabyte)
	}
	value := strconv.FormatFloat(float64(bytes)/(1000*megabyte), 'f', 1, 64)
	return strings.TrimSuffix(value, ".0") + " GB"
}
