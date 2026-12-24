package handlers

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/lifecycle"
	"github.com/stretchr/testify/require"
)

// Publishing at once clears the schedule on the way; the history must not call
// that a cancelled schedule when the post never had one.
func TestClearingAScheduleIsOnlyReportedWhenThereWasOne(t *testing.T) {
	t.Parallel()
	srv := newMCPTestServer(t)
	app := srv.handler.publicationHandler().publicationApplication()
	cancelled := func(publicationID string) int64 {
		count, err := srv.db.NewSelect().Model((*models.PublicationLifecycleEvent)(nil)).
			Where("publication_id = ? AND type = ?", publicationID, lifecycle.EventCancelled).Count(t.Context())
		require.NoError(t, err)
		return count
	}
	text := "Out at once"
	draft, err := app.Create(t.Context(), "user-1", CreatePublicationBody{WorkspaceID: "ws-1", ContentProfile: models.ContentProfileShortText, SourceText: text})
	require.NoError(t, err)
	require.NoError(t, app.Update(t.Context(), "user-1", draft.ID, PublicationUpdateBody{ExpectedRevision: draft.Revision, SourceText: &text, ClearSchedule: true}))
	require.Zero(t, cancelled(draft.ID))

	later := time.Now().UTC().Add(24 * time.Hour)
	planned, err := app.Create(t.Context(), "user-1", CreatePublicationBody{WorkspaceID: "ws-1", ContentProfile: models.ContentProfileShortText, SourceText: text, ScheduledAt: &later})
	require.NoError(t, err)
	require.NoError(t, app.Update(t.Context(), "user-1", planned.ID, PublicationUpdateBody{ExpectedRevision: planned.Revision, ClearSchedule: true}))
	require.EqualValues(t, 1, cancelled(planned.ID))
}
