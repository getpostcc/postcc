package deliveryfailure

import (
	"fmt"
	"io"
	"testing"

	"github.com/openpost/backend/internal/platform"
	"github.com/stretchr/testify/require"
)

func TestAFileThatCouldNotBeReadHereIsTriedAgain(t *testing.T) {
	t.Parallel()
	failure := Classify(fmt.Errorf("tumblr post: %w", &platform.LocalMediaError{Err: io.ErrUnexpectedEOF}))
	require.True(t, failure.Retryable)
	require.Equal(t, ActionRetry, failure.Action)
	require.Equal(t, "local_media_unreadable", failure.Code)
	require.Equal(t, failure.Message, failure.Named("tumblr").Message, "the network has no part in it, and the app looks the sentence up")
}
