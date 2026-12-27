package deliveryfailure

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/openpost/backend/internal/platform"
	"github.com/stretchr/testify/require"
)

// signInFailure is what the publisher makes of a sign-in it could not get.
type signInFailure struct{ error }

func (f signInFailure) CredentialCause() error { return f.error }
func (f signInFailure) Unwrap() error          { return f.error }

func TestMissingExtraReason(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		err    error
		reason string
		passes bool
	}{
		{&platform.HTTPError{StatusCode: http.StatusServiceUnavailable}, ExtraBusy, true},
		{&platform.HTTPError{StatusCode: http.StatusTooManyRequests}, ExtraBusy, true},
		{fmt.Errorf("sending the cover: %w", io.ErrUnexpectedEOF), ExtraBusy, true},
		{&platform.MediaUploadError{RetryClassification: platform.MediaRetrySafeResume, Err: errors.New("the Short is still processing")}, ExtraBusy, true},
		{&platform.HTTPError{StatusCode: http.StatusUnauthorized}, ExtraReconnect, false},
		{&platform.HTTPError{StatusCode: http.StatusForbidden}, ExtraPermission, false},
		{&platform.HTTPError{StatusCode: http.StatusForbidden, Code: platform.YouTubeThumbnailVerificationCode}, ExtraVerifyPhone, false},
		{&platform.HTTPError{StatusCode: http.StatusForbidden, Code: platform.YouTubeDailyQuotaCode}, ExtraDailyQuota, false},
		{&platform.HTTPError{StatusCode: http.StatusNotFound}, ExtraNotFound, false},
		{&platform.HTTPError{StatusCode: http.StatusBadRequest}, ExtraRefused, false},
		// What PostCC could not read itself is not the platform's refusal.
		{errors.New("opening thumbnail media: the bucket answered 403 access denied, unauthorized"), ExtraBusy, true},
		{fmt.Errorf("loading the caption file: %w", sql.ErrConnDone), ExtraBusy, true},
		{signInFailure{errors.New("the refresh token was revoked")}, ExtraReconnect, false},
		{signInFailure{sql.ErrConnDone}, ExtraBusy, true},
	} {
		reason, passes := MissingExtraReason(tc.err)
		require.Equal(t, tc.reason, reason, "%v", tc.err)
		require.Equal(t, tc.passes, passes, "%v", tc.err)
	}
}
