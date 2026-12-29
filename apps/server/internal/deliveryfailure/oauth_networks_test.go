package deliveryfailure

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/servertext"
	"github.com/stretchr/testify/require"
)

func TestNetworkRefusalsSayWhatToDo(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		code, kind, action string
		status             int
		retryable          bool
	}{
		// Tumblr answers 403 to a used-up limit; reconnecting would not help.
		{"tumblr:daily_media_limit", KindRateLimited, ActionEdit, http.StatusForbidden, false},
		{"tumblr:daily_video_limit", KindRateLimited, ActionEdit, http.StatusForbidden, false},
		{"tumblr:daily_post_limit", KindRateLimited, ActionEdit, http.StatusForbidden, false},
		{"tumblr:video_transcoding", KindProviderProcessing, ActionRetry, http.StatusForbidden, true},
		{"tumblr:queue_full", KindValidation, ActionEdit, http.StatusForbidden, false},
		{"tumblr:media_format", KindValidation, ActionEdit, http.StatusBadRequest, false},
		{"tumblr:too_many_paragraphs", KindValidation, ActionEdit, http.StatusUnprocessableEntity, false},
		{"twitch:message_dropped", KindValidation, ActionEdit, http.StatusUnprocessableEntity, false},
		{"kick:message_dropped", KindValidation, ActionEdit, http.StatusUnprocessableEntity, false},
	} {
		failure := Classify(fmt.Errorf("post: %w", &platform.HTTPError{StatusCode: tc.status, Code: tc.code}))
		require.Equal(t, tc.kind, failure.Kind, tc.code)
		require.Equal(t, tc.action, failure.Action, tc.code)
		require.Equal(t, tc.retryable, failure.Retryable, tc.code)
		require.Equal(t, tc.status, failure.HTTPStatus, tc.code)
	}
	for code, refusal := range networkRefusals {
		require.NotEqual(t, refusal.message, servertext.Translate("zh", refusal.message), "%s has no Chinese text", code)
	}
}
