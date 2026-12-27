package publisher

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/notifications"
	"github.com/openpost/backend/internal/services/organizationguard"
	"github.com/openpost/backend/internal/services/publicationauth"
	"github.com/openpost/backend/internal/services/publishrecovery"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// Somebody publishes a post again while the worker is still at it. That person
// locks the Organization, the post and its jobs, one after the other. Whatever
// the worker writes has to wait for the first of them with empty hands, or each
// would wait for what the other holds.
func TestTheWorkerWaitsWithEmptyHandsForSomeonePublishingAgain(t *testing.T) {
	t.Parallel()
	for name, write := range map[string]func(context.Context, *Service, *models.Publication) error{
		"starting": func(ctx context.Context, service *Service, publication *models.Publication) error {
			return service.markPublicationPublishing(ctx, publication)
		},
		"settling": func(ctx context.Context, service *Service, publication *models.Publication) error {
			return service.finalizePublication(ctx, publication)
		},
		"refused before anything was sent": func(ctx context.Context, service *Service, _ *models.Publication) error {
			return service.persistTerminalPreflightFailure(ctx, "publication-1", "rendition-1", Failure{Kind: "authorization", Code: "expired", Message: "authorization expired"})
		},
		"keeping it for a reconnection": func(ctx context.Context, service *Service, publication *models.Publication) error {
			var rendition models.Rendition
			var receipt models.PublicationAuthorization
			if err := errors.Join(
				service.db.NewSelect().Model(&rendition).Where("id = 'rendition-1'").Scan(ctx),
				service.db.NewSelect().Model(&receipt).Where("rendition_id = 'rendition-1'").Limit(1).Scan(ctx),
			); err != nil {
				return err
			}
			receipt.PolicyMode = publicationauth.PolicyScheduled
			return service.keepForReconnect(ctx, publication, &rendition, &receipt, "", &credentialError{operation: "test", cause: errors.New("revoked")})
		},
		"the last try used up": func(ctx context.Context, service *Service, _ *models.Publication) error {
			return service.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
				return giveUpPublishing(ctx, tx, service, "rendition-1")
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv := newPublisherLifecycleTestServer(t, &fakePublisherAdapter{})
			srv.service.SetNotificationService(notifications.NewService(srv.db, notifications.Options{}))
			ctx, _ := srv.authorizedPublicationJob(t)
			for _, change := range []string{
				"UPDATE publications SET status = 'scheduled' WHERE id = 'publication-1'",
				"UPDATE renditions SET status = 'scheduled' WHERE id = 'rendition-1'",
			} {
				_, err := srv.db.ExecContext(ctx, change)
				require.NoError(t, err)
			}
			written := make(chan error, 1)
			require.NoError(t, srv.db.RunInTx(t.Context(), nil, func(lockCtx context.Context, tx bun.Tx) error {
				if err := organizationguard.LockWorkspace(lockCtx, tx, "ws-1"); err != nil {
					return err
				}
				go func() {
					written <- write(ctx, srv.service, &models.Publication{ID: "publication-1", WorkspaceID: "ws-1", CreatedByID: "user-1"})
				}()
				require.Eventually(t, func() bool {
					var waiting int
					return srv.db.NewRaw("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(lockCtx, &waiting) == nil && waiting > 0
				}, 10*time.Second, 20*time.Millisecond, "the worker waits for the Organization")
				if _, err := tx.ExecContext(lockCtx, "SET LOCAL lock_timeout = '200ms'"); err != nil {
					return err
				}
				if err := publishrecovery.LockPublicationRow(lockCtx, tx, "publication-1"); err != nil {
					return errors.Join(errors.New("the worker holds the post"), err)
				}
				if _, err := tx.NewSelect().Model((*models.Job)(nil)).Where("id = ?", srv.jobID).For("UPDATE").Exec(lockCtx); err != nil {
					return errors.Join(errors.New("the worker holds its job"), err)
				}
				return nil
			}))
			require.NoError(t, <-written)
		})
	}
}
