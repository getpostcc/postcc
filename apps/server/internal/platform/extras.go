package platform

import (
	"context"
	"errors"
	"net/http"
)

// What a provider takes only once it has the post.
const (
	ExtraThumbnail = "thumbnail"
	ExtraCaption   = "caption"
	ExtraPlaylist  = "playlist"
)

// ExtraOutcome is how adding one extra to a post that is out ended. Without an
// error the provider has it.
type ExtraOutcome struct {
	Extra string
	Err   error
}

// ExtrasAdder adds an extra to a post that is already out. It has no way to
// create a post, so it can run as often as needed.
type ExtrasAdder interface {
	AddExtra(ctx context.Context, accessToken, postID, extra string, req UploadMediaRequest) error
}

// leaveOutExtra reports whether the post stands without an extra that failed
// with err. The post is out by then: calling it failed would have people
// publish it a second time.
func leaveOutExtra(ctx context.Context, req UploadMediaRequest, err error) bool {
	return req.LeaveOutExtra != nil && ctx.Err() == nil && req.LeaveOutExtra(err)
}

// addExtraGuarded runs one step that adds an extra. stopped is the reason the
// owner of the post forbids writing now, which says nothing about the extra.
func addExtraGuarded(req UploadMediaRequest, add func(UploadMediaRequest) error) (stopped, err error) {
	guarded := req
	guarded.BeforeWrite = func(ctx context.Context) error {
		stopped = checkUploadWrite(ctx, req)
		return stopped
	}
	err = add(guarded)
	return stopped, err
}

// youtubeExtraError is youtubeAPIError for what is sent after the video. Google
// answers 403 when requests come too fast. That passes, so it counts as a 429.
// A used-up daily quota (quotaExceeded, dailyLimitExceeded) stays a refusal: it
// returns at midnight in California.
// Reasons: developers.google.com/youtube/v3/docs/errors and /core_errors.
func youtubeExtraError(response *youtubeHTTPResponse) error {
	err := youtubeAPIError(response)
	var answer *HTTPError
	if response.statusCode != http.StatusForbidden || !errors.As(err, &answer) {
		return err
	}
	switch youtubeErrorReason(response.body) {
	case "rateLimitExceeded", "userRateLimitExceeded", "concurrentLimitExceeded", "servingLimitExceeded":
		answer.StatusCode = http.StatusTooManyRequests
	case "quotaExceeded", "dailyLimitExceeded":
		answer.Code = YouTubeDailyQuotaCode
	}
	return err
}

const (
	// YouTubeDailyQuotaCode marks an extra YouTube did not take because the
	// day's quota is used up.
	YouTubeDailyQuotaCode = "youtube:daily_quota_exceeded"
	// YouTubeThumbnailVerificationCode marks a cover YouTube takes only from
	// channels with a verified phone number.
	YouTubeThumbnailVerificationCode = "youtube:thumbnail_channel_verification_required"
)
