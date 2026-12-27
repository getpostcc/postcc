package notifications

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/organizationguard"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// Whoever deletes a workspace holds its Organization and removes the reminders
// told. A reminder has to wait for the Organization before it notes that it was
// told, or each would wait for the other.
func TestAReminderWaitsForTheOrganizationWithEmptyHands(t *testing.T) {
	t.Parallel()
	db := notificationsTestDB(t)
	service := NewService(db, Options{EmailDelivery: &recordingNotificationSender{}, PublicURL: "https://app.openpost.test"})
	tell := func(workspaceID string) error {
		return service.tellOnce(t.Context(), workspaceID, TypeWeekUnplanned, "2026-09-14", func(userID string) (Outcome, error) {
			return NewWeekUnplannedOutcome(WeekUnplannedFacts{RecipientUserID: userID, WorkspaceID: workspaceID, WeekStart: "2026-09-14"})
		})
	}

	told := make(chan error, 1)
	require.NoError(t, db.RunInTx(t.Context(), nil, func(ctx context.Context, tx bun.Tx) error {
		if err := organizationguard.LockWorkspace(ctx, tx, "workspace-1"); err != nil {
			return err
		}
		go func() { told <- tell("workspace-1") }()
		require.Eventually(t, func() bool {
			var waiting int
			return db.NewRaw("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(ctx, &waiting) == nil && waiting > 0
		}, 10*time.Second, 20*time.Millisecond, "the reminder waits for the Organization")
		if _, err := tx.ExecContext(ctx, "SET LOCAL lock_timeout = '200ms'"); err != nil {
			return err
		}
		marker := models.WorkspaceNudge{WorkspaceID: "workspace-1", Kind: TypeWeekUnplanned, Period: "2026-09-14", CreatedAt: time.Now().UTC()}
		if _, err := tx.NewInsert().Model(&marker).Exec(ctx); err != nil {
			return errors.Join(errors.New("the reminder holds its marker"), err)
		}
		_, err := tx.NewDelete().Model(&marker).WherePK().Exec(ctx)
		return err
	}))
	require.NoError(t, <-told)
	require.Len(t, nudgeNotifications(t, db, "user-1"), 1)

	require.NoError(t, tell("gone"), "a deleted workspace has nobody to tell")
}
