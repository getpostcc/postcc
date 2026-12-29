package deliveryfailure

import (
	"strings"

	"github.com/openpost/backend/internal/platform"
)

// networkRefusal says what a refusal of Tumblr, Twitch, Kick, Whop or Dribbble
// means for the post. Their HTTP status alone would send people to the wrong
// place: Tumblr answers "403" to a used-up daily limit, for example.
type networkRefusal struct {
	kind    string
	message string
	// waits is set when the same request works later without a change.
	waits bool
}

var networkRefusals = map[string]networkRefusal{
	"tumblr:daily_media_limit": {
		kind:    KindRateLimited,
		message: "Tumblr takes at most 250 pictures a day from one account, and today's are used up. Reschedule this post for tomorrow.",
	},
	"tumblr:daily_video_limit": {
		kind:    KindRateLimited,
		message: "Tumblr takes at most 20 videos and 60 minutes of video a day from one account, and today's are used up. Reschedule this post for tomorrow.",
	},
	"tumblr:daily_post_limit": {
		kind:    KindRateLimited,
		message: "Tumblr takes at most 250 posts a day from one account, and today's are used up. Reschedule this post for tomorrow.",
	},
	"tumblr:video_transcoding": {
		kind:    KindProviderProcessing,
		message: "Tumblr is still processing another video of this account. OpenPost will retry.",
		waits:   true,
	},
	"tumblr:queue_full": {
		kind:    KindValidation,
		message: "The queue of this Tumblr blog is full. Make room in it on Tumblr, or choose another way to publish this post.",
	},
	"tumblr:media_format": {
		kind:    KindValidation,
		message: "Tumblr could not read one of the files. Use JPEG, PNG, WebP or GIF pictures, or an MP4 video.",
	},
	"tumblr:too_many_paragraphs": {
		kind:    KindValidation,
		message: "Tumblr takes at most 1,000 paragraphs in one post. Shorten the text.",
	},
	"twitch:message_dropped": {
		kind:    KindValidation,
		message: "Twitch did not show this message in the chat. Its filters or the settings of the chat held it back. Change the text or the chat settings, then publish again.",
	},
	"whop:media_format": {
		kind:    KindValidation,
		message: "Whop could not process one of the pictures. Save it again as JPEG or PNG and replace it.",
	},
	"whop:media_processing": {
		kind:    KindProviderProcessing,
		message: "Whop is still processing a picture. OpenPost will retry.",
		waits:   true,
	},
	"kick:message_dropped": {
		kind:    KindValidation,
		message: "Kick did not show this message in the chat. Its filters or the settings of the chat held it back. Change the text or the chat settings, then publish again.",
	},
}

func classifyNetworkRefusal(providerErr *platform.HTTPError) (Failure, bool) {
	refusal, ok := networkRefusals[strings.ToLower(providerErr.Code)]
	if !ok {
		return Failure{}, false
	}
	failure := failureForKind(refusal.kind, providerErr.Code, providerErr.StatusCode, providerErr.RetryAfter)
	failure.Message = refusal.message
	failure.Retryable = refusal.waits
	if !refusal.waits {
		failure.Action = ActionEdit
	}
	return failure, true
}
