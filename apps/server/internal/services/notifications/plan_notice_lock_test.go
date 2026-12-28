package notifications

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openpost/backend/internal/services/organizationguard"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// Whoever deletes an organization holds its lock. A notice about its plan has to
// wait for that lock before it notes that it was told, or each would wait for
// the other.
func TestAPlanNoticeWaitsForTheOrganizationWithEmptyHands(t *testing.T) {
	t.Parallel()
	db := notificationsTestDB(t)
	service := NewService(db, Options{EmailDelivery: &recordingNotificationSender{}, PublicURL: "https://app.openpost.test"})
	var organizationID string
	require.NoError(t, db.NewRaw("SELECT organization_id FROM workspaces WHERE id = 'workspace-1'").Scan(t.Context(), &organizationID))
	_, err := db.ExecContext(t.Context(), "INSERT INTO organization_members (organization_id, user_id, role) VALUES (?, 'user-1', 'owner') ON CONFLICT DO NOTHING", organizationID)
	require.NoError(t, err)

	told := make(chan error, 1)
	require.NoError(t, db.RunInTx(t.Context(), nil, func(ctx context.Context, tx bun.Tx) error {
		if err := organizationguard.LockOrganization(ctx, tx, organizationID); err != nil {
			return err
		}
		go func() {
			told <- service.TellAboutPlan(t.Context(), PlanNoticeFacts{OrganizationID: organizationID, Kind: PlanNoticePaymentFailed, Period: "2026-12"})
		}()
		require.Eventually(t, func() bool {
			var waiting int
			return db.NewRaw("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(ctx, &waiting) == nil && waiting > 0
		}, 10*time.Second, 20*time.Millisecond, "the notice waits for the Organization")
		if _, err := tx.ExecContext(ctx, "SET LOCAL lock_timeout = '200ms'"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "SELECT id FROM organizations WHERE id = ? FOR UPDATE", organizationID); err != nil {
			return errors.Join(errors.New("the notice holds on to the Organization"), err)
		}
		return nil
	}))
	require.NoError(t, <-told)
}
