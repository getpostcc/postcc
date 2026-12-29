package deliveryfailure

import (
	"fmt"
	"testing"

	"github.com/openpost/backend/internal/platform"
	"github.com/stretchr/testify/require"
)

func TestTikTokDirectPostUnavailableAsksForAnEdit(t *testing.T) {
	failure := Classify(fmt.Errorf("publish: %w", platform.TikTokDirectPostUnavailable))
	require.Equal(t, KindValidation, failure.Kind)
	require.Equal(t, "tiktok_direct_post_unavailable", failure.Code)
	require.Equal(t, ActionEdit, failure.Action)
	require.False(t, failure.Retryable)
	require.Contains(t, failure.Message, "Choose Upload")
}
