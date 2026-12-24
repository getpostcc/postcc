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
	case LimitScheduledPostsMonthly, LimitPublishedPostsMonthly, LimitPublicationsMonthly:
		return "Your plan includes " + counted(limit, "post") + " a month, and this month's are used up."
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
