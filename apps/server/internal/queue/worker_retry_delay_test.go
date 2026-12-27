package queue

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/openpost/backend/internal/jobregistry"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/notifications"
	"github.com/stretchr/testify/require"
)

func TestAJobWaitsAsLongAsTheServiceAsked(t *testing.T) {
	worker := &BackgroundWorker{}
	job := &models.Job{Type: jobregistry.TypeNotificationPush}
	failure := worker.classifyJobFailure(t.Context(), job, fmt.Errorf("send: %w", &notifications.PushDelayError{Reason: "busy", Delay: 90 * time.Second}))
	require.True(t, failure.retryable)
	require.Equal(t, 90*time.Second, failure.retryAfter)
	require.Zero(t, worker.classifyJobFailure(t.Context(), job, errors.New("no answer")).retryAfter)
}
