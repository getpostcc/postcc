package accountpreflight

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/notifications"
	"github.com/openpost/backend/internal/services/organizationguard"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// Whoever holds the Organization goes on to change its accounts, for example
// to connect one again. A check that found a refused credential has to wait for
// the Organization with empty hands, or each would wait for the other.
func TestAFailedCheckWaitsForTheOrganizationWithEmptyHands(t *testing.T) {
	t.Parallel()
	db := preflightTestDB(t)
	now := time.Now().UTC()
	seedPreflightCandidate(t, db, now.Add(time.Hour))
	seedPreflightReconnectRecipients(t, db, "connector-1")
	service := &Service{db: db, notifications: notifications.NewService(db, notifications.Options{})}
	group := []upcomingCandidate{{SocialAccountID: "account-1", WorkspaceID: "workspace-1", Platform: "x"}}

	recorded := make(chan error, 1)
	require.NoError(t, db.RunInTx(t.Context(), nil, func(ctx context.Context, tx bun.Tx) error {
		if err := organizationguard.LockWorkspace(ctx, tx, "workspace-1"); err != nil {
			return err
		}
		go func() { recorded <- service.recordConfirmedFailure(t.Context(), group, now, "revoked", false) }()
		require.Eventually(t, func() bool {
			var waiting int
			return db.NewRaw("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(ctx, &waiting) == nil && waiting > 0
		}, 10*time.Second, 20*time.Millisecond, "the check waits for the Organization")
		if _, err := tx.ExecContext(ctx, "SET LOCAL lock_timeout = '200ms'"); err != nil {
			return err
		}
		if _, err := tx.NewUpdate().Model((*models.SocialAccount)(nil)).Set("is_active = TRUE").Where("id = ?", "account-1").Exec(ctx); err != nil {
			return errors.Join(errors.New("the check holds the account"), err)
		}
		return nil
	}))
	require.NoError(t, <-recorded)
	requirePreflightAccountState(t, db, 1, "revoked")

	group[0].WorkspaceID = "gone"
	require.NoError(t, service.recordConfirmedFailure(t.Context(), group, now, "revoked", false), "a deleted workspace has nobody to tell")
}
