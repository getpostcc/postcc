package publisher

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/openpost/backend/internal/jobregistry"
	"github.com/openpost/backend/internal/models"
	servicecrypto "github.com/openpost/backend/internal/services/crypto"
	"github.com/openpost/backend/internal/services/notifications"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

type silentPush struct{}

func (silentPush) SendPush(context.Context, notifications.PushMessage) error { return nil }

// giveUpPublishing does what the worker does when a destination's last retry
// is used up.
func giveUpPublishing(ctx context.Context, tx bun.Tx, service *Service, renditionID string) error {
	payload := `{"publication_id":"publication-1","rendition_id":"` + renditionID + `"}`
	if err := service.LockPublishTarget(ctx, tx, payload); err != nil {
		return err
	}
	return service.MarkTerminalPublishFailure(ctx, tx, "job-"+renditionID, jobregistry.TypePublishPublication, payload)
}

// A post to two platforms is pushed once, when both have their final result.
func TestAPushWaitsForEveryDestination(t *testing.T) {
	t.Parallel()
	const waiting, publishing, published, failed = models.RenditionStatusScheduled, models.RenditionStatusPublishing, models.RenditionStatusPublished, models.RenditionStatusFailed
	type state struct {
		status    string
		retryable bool
		reconnect bool // it waits for its account, which can take days
	}
	for name, test := range map[string]struct {
		first, second state
		giveUp        string // the destination whose last retry is used up afterwards
		before, after int64
		topic         string
	}{
		"both published":            {first: state{status: published}, second: state{status: published}, before: 1, after: 1, topic: "post_published"},
		"one failed for good":       {first: state{status: published}, second: state{status: failed}, before: 1, after: 1, topic: "publish_failed"},
		"one failed, one waits":     {first: state{status: failed}, second: state{status: waiting}},
		"one waits for its account": {first: state{status: waiting, reconnect: true}, second: state{status: failed}, before: 1, after: 1, topic: "publish_failed"},
		"one failed, one is going":  {first: state{status: failed}, second: state{status: publishing}},
		"one is tried again":        {first: state{status: published}, second: state{status: failed, retryable: true}},
		"the last retry failed":     {first: state{status: published}, second: state{status: failed, retryable: true}, giveUp: "rendition-2", after: 1, topic: "publish_failed"},
		"another retry remains":     {first: state{status: failed, retryable: true}, second: state{status: failed, retryable: true}, giveUp: "rendition-2"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			srv := newPublisherLifecycleTestServer(t, &fakePublisherAdapter{})
			service := notifications.NewService(srv.db, notifications.Options{Push: silentPush{}, Encryptor: servicecrypto.NewTokenEncryptor("push-test")})
			srv.service.SetNotificationService(service)
			_, err := srv.db.NewInsert().Model(&models.UserSession{ID: "phone-1", UserID: "user-1", Client: "ios", ExpiresAt: time.Now().Add(time.Hour)}).Exec(ctx)
			require.NoError(t, err)
			require.NoError(t, service.SavePushDevice(ctx, notifications.PushDeviceInput{UserID: "user-1", SessionID: "phone-1", DeviceID: "device-1", Platform: "ios", Token: "token-1"}))
			_, err = srv.db.NewInsert().Model(&models.Rendition{ID: "rendition-2", PublicationID: "publication-1", SocialAccountID: "account-1", TargetKey: "second", Platform: "youtube", Profile: models.ContentProfileShortText}).Exec(ctx)
			require.NoError(t, err)
			for id, state := range map[string]state{"rendition-1": test.first, "rendition-2": test.second} {
				_, err := srv.db.NewUpdate().Model((*models.Rendition)(nil)).Set("status = ?", state.status).Set("error_retryable = ?", state.retryable).Where("id = ?", id).Exec(ctx)
				require.NoError(t, err)
				if state.reconnect {
					_, err := srv.db.NewUpdate().Model((*models.Rendition)(nil)).Set("reconnect_wait_at = now()").Where("id = ?", id).Exec(ctx)
					require.NoError(t, err)
				}
			}
			var publication models.Publication
			require.NoError(t, srv.db.NewSelect().Model(&publication).Where("id = ?", "publication-1").Scan(ctx))
			pushes := func() []models.Job {
				var jobs []models.Job
				require.NoError(t, srv.db.NewSelect().Model(&jobs).Where("type = ?", jobregistry.TypeNotificationPush).Scan(ctx))
				return jobs
			}

			require.NoError(t, srv.service.finalizePublication(ctx, &publication))
			require.NoError(t, srv.service.finalizePublication(ctx, &publication))
			require.Len(t, pushes(), int(test.before))

			if test.giveUp != "" {
				require.NoError(t, srv.db.RunInTx(ctx, &sql.TxOptions{}, func(ctx context.Context, tx bun.Tx) error {
					return giveUpPublishing(ctx, tx, srv.service, test.giveUp)
				}))
			}
			jobs := pushes()
			require.Len(t, jobs, int(test.after))
			for _, job := range jobs {
				require.Contains(t, job.Payload, `"topic": "`+test.topic+`"`)
				if test.topic == "publish_failed" {
					require.Contains(t, job.Payload, `["YouTube"]`)
				}
			}
		})
	}
}

// Two destinations that use up their last retry at the same moment still
// settle the post: the second one sees the first one's result.
func TestTwoLastRetriesFailingTogetherArePushedOnce(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	srv := newPublisherLifecycleTestServer(t, &fakePublisherAdapter{})
	service := notifications.NewService(srv.db, notifications.Options{Push: silentPush{}, Encryptor: servicecrypto.NewTokenEncryptor("push-test")})
	srv.service.SetNotificationService(service)
	_, err := srv.db.NewInsert().Model(&models.UserSession{ID: "phone-1", UserID: "user-1", Client: "ios", ExpiresAt: time.Now().Add(time.Hour)}).Exec(ctx)
	require.NoError(t, err)
	require.NoError(t, service.SavePushDevice(ctx, notifications.PushDeviceInput{UserID: "user-1", SessionID: "phone-1", DeviceID: "device-1", Platform: "ios", Token: "token-1"}))
	seedFailedRetryableRenditions(t, srv)

	firstMarked, firstMayCommit, results := make(chan struct{}), make(chan struct{}), make(chan error, 2)
	giveUp := func(renditionID string, marked chan struct{}, mayCommit chan struct{}) {
		results <- srv.db.RunInTx(ctx, &sql.TxOptions{}, func(ctx context.Context, tx bun.Tx) error {
			err := giveUpPublishing(ctx, tx, srv.service, renditionID)
			if marked != nil {
				close(marked)
				<-mayCommit
			}
			return err
		})
	}
	go giveUp("rendition-1", firstMarked, firstMayCommit)
	<-firstMarked
	go giveUp("rendition-2", nil, nil)
	require.Eventually(t, func() bool {
		var waiting int
		return srv.db.NewRaw("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(ctx, &waiting) == nil && waiting > 0
	}, 10*time.Second, 20*time.Millisecond, "the second one waits for the first")
	close(firstMayCommit)
	require.NoError(t, <-results)
	require.NoError(t, <-results)

	pushes, err := srv.db.NewSelect().Model((*models.Job)(nil)).Where("type = ?", jobregistry.TypeNotificationPush).Count(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, pushes)
}
