package publisher

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/openpost/backend/internal/deliveryfailure"
	"github.com/openpost/backend/internal/jobregistry"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/lifecycle"
	"github.com/openpost/backend/internal/services/notifications"
	"github.com/openpost/backend/internal/services/providerreadiness"
	"github.com/openpost/backend/internal/services/reconnectwait"
	"github.com/stretchr/testify/require"
)

// plannedFor makes the fixture's post one that was planned and is due now, for
// one more account besides the first.
func (s *publisherLifecycleTestServer) plannedFor(t *testing.T, otherAccount bool) {
	t.Helper()
	s.runAt = time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond)
	_, err := s.db.NewUpdate().Model((*models.Publication)(nil)).
		Set("status = ?, scheduled_at = ?, actual_run_at = ?", models.PublicationStatusScheduled, s.runAt, s.runAt).
		Where("id = 'publication-1'").Exec(t.Context())
	require.NoError(t, err)
	_, err = s.db.NewUpdate().Model((*models.Rendition)(nil)).
		Set("status = ?", models.RenditionStatusScheduled).Where("id = 'rendition-1'").Exec(t.Context())
	require.NoError(t, err)
	if !otherAccount {
		return
	}
	var account models.SocialAccount
	require.NoError(t, s.db.NewSelect().Model(&account).Where("id = 'account-1'").Scan(t.Context()))
	account.ID, account.AccountID, account.Slug = "account-2", "x-second", "x-second"
	_, err = s.db.NewInsert().Model(&account).Exec(t.Context())
	require.NoError(t, err)
	rendition := s.rendition(t, "rendition-1")
	rendition.ID, rendition.SocialAccountID = "rendition-2", "account-2"
	_, err = s.db.NewInsert().Model(&rendition).Exec(t.Context())
	require.NoError(t, err)
}

func (s *publisherLifecycleTestServer) accountHealth(t *testing.T, failure string) {
	t.Helper()
	_, err := s.db.NewUpdate().Model((*models.SocialAccount)(nil)).
		Set("preflight_failure = ?", failure).Where("id = 'account-1'").Exec(t.Context())
	require.NoError(t, err)
}

func (s *publisherLifecycleTestServer) rendition(t *testing.T, id string) models.Rendition {
	t.Helper()
	var rendition models.Rendition
	require.NoError(t, s.db.NewSelect().Model(&rendition).Where("id = ?", id).Scan(t.Context()))
	return rendition
}

func (s *publisherLifecycleTestServer) publicationStatus(t *testing.T) string {
	t.Helper()
	var publication models.Publication
	require.NoError(t, s.db.NewSelect().Model(&publication).Where("id = 'publication-1'").Scan(t.Context()))
	return publication.Status
}

func (s *publisherLifecycleTestServer) waitingJobs(t *testing.T) []models.Job {
	t.Helper()
	var jobs []models.Job
	require.NoError(t, s.db.NewSelect().Model(&jobs).
		Where("type = ? AND status = ? AND payload ->> 'waiting_since' <> ''", jobregistry.TypePublishPublication, jobregistry.StatusPending).
		Scan(t.Context()))
	return jobs
}

// runWaiting runs the one waiting job the way the worker would.
func (s *publisherLifecycleTestServer) runWaiting(t *testing.T) error {
	t.Helper()
	jobs := s.waitingJobs(t)
	require.Len(t, jobs, 1)
	job := &jobs[0]
	_, err := s.db.NewUpdate().Model(job).Set("status = 'processing', locked_at = ?, lease_generation = lease_generation + 1", time.Now().UTC()).WherePK().Exec(t.Context())
	require.NoError(t, err)
	require.NoError(t, s.db.NewSelect().Model(job).WherePK().Scan(t.Context()))
	runErr := s.service.HandlePublishPublicationJob(WithJobExecution(t.Context(), job.ID, job.Attempts, job.LockedAt, job.LeaseGeneration), job.Payload)
	_, err = s.db.NewUpdate().Model(job).Set("status = 'completed', locked_at = NULL").WherePK().Exec(t.Context())
	require.NoError(t, err)
	return runErr
}

func TestAPlannedPostWaitsForItsAccountWhileTheOthersGoOut(t *testing.T) {
	t.Parallel()
	adapter := &fakePublisherAdapter{externalID: "post"}
	srv := newPublisherLifecycleTestServer(t, adapter)
	srv.service.SetNotificationService(notifications.NewService(srv.db))
	srv.plannedFor(t, true)
	srv.accountHealth(t, deliveryfailure.KindReconnectRequired)

	require.NoError(t, srv.publishPublication(t))
	require.Equal(t, 1, adapter.publishCalls, "the account that works got its post")
	require.Equal(t, models.RenditionStatusPublished, srv.rendition(t, "rendition-2").Status)
	waiting := srv.rendition(t, "rendition-1")
	require.Equal(t, models.RenditionStatusScheduled, waiting.Status)
	require.Empty(t, waiting.ErrorKind, "it did not fail")
	require.WithinDuration(t, time.Now(), waiting.ReconnectWaitAt, time.Minute)
	require.Equal(t, models.PublicationStatusScheduled, srv.publicationStatus(t))
	jobs := srv.waitingJobs(t)
	require.Len(t, jobs, 1)
	require.WithinDuration(t, reconnectwait.Until(waiting.ReconnectWaitAt), jobs[0].RunAt, time.Second)

	// The first job runs once more, for example because its worker was stopped.
	// The waiting destination belongs to its own job from now on.
	srv.accountHealth(t, "")
	require.NoError(t, srv.publishPublication(t))
	require.Equal(t, 1, adapter.publishCalls)
	require.Len(t, srv.waitingJobs(t), 1)

	// Nothing goes out while the account is broken, and once it works the post
	// goes out once, however often it is released.
	srv.accountHealth(t, "authentication")
	require.NoError(t, reconnectwait.Release(t.Context(), srv.db, time.Now()))
	require.False(t, srv.rendition(t, "rendition-1").ReconnectWaitAt.IsZero())
	srv.accountHealth(t, "")
	for range 2 {
		require.NoError(t, reconnectwait.Release(t.Context(), srv.db, time.Now()))
	}
	require.WithinDuration(t, time.Now(), srv.waitingJobs(t)[0].RunAt, time.Minute)
	require.NoError(t, srv.runWaiting(t))
	require.Equal(t, 2, adapter.publishCalls)
	require.Equal(t, models.RenditionStatusPublished, srv.rendition(t, "rendition-1").Status)
	require.Equal(t, models.PublicationStatusPublished, srv.publicationStatus(t))
	require.Empty(t, srv.waitingJobs(t))
}

func TestAPostFailsOnceItsAccountStayedBrokenForSevenDays(t *testing.T) {
	t.Parallel()
	adapter := &fakePublisherAdapter{}
	srv := newPublisherLifecycleTestServer(t, adapter)
	srv.plannedFor(t, false)
	srv.accountHealth(t, deliveryfailure.KindReconnectRequired)
	require.NoError(t, srv.publishPublication(t))

	begin := func(ago time.Duration) {
		since, err := json.Marshal(time.Now().UTC().Add(-ago).Format(time.RFC3339Nano))
		require.NoError(t, err)
		_, err = srv.db.NewUpdate().Model((*models.Job)(nil)).
			Set("payload = jsonb_set(payload, '{waiting_since}', ?::jsonb)", string(since)).
			Where("id = ?", srv.waitingJobs(t)[0].ID).Exec(t.Context())
		require.NoError(t, err)
	}
	// A run before the end changes nothing and does not start the week anew.
	begin(6 * 24 * time.Hour)
	require.NoError(t, srv.runWaiting(t))
	require.WithinDuration(t, time.Now().Add(-6*24*time.Hour), srv.rendition(t, "rendition-1").ReconnectWaitAt, time.Minute)
	require.WithinDuration(t, time.Now().Add(24*time.Hour), srv.waitingJobs(t)[0].RunAt, time.Minute)
	require.Equal(t, models.PublicationStatusScheduled, srv.publicationStatus(t))

	begin(reconnectwait.Limit + time.Minute)
	require.NoError(t, srv.runWaiting(t))
	failed := srv.rendition(t, "rendition-1")
	require.Equal(t, models.RenditionStatusFailed, failed.Status)
	require.Equal(t, deliveryfailure.CodeNotReconnected, failed.ErrorCode)
	require.Equal(t, FailureActionReconnect, failed.ErrorAction)
	require.False(t, failed.ErrorRetryable)
	require.True(t, failed.ReconnectWaitAt.IsZero())
	require.Equal(t, models.PublicationStatusFailed, srv.publicationStatus(t))
	require.Empty(t, srv.waitingJobs(t))
	require.Zero(t, adapter.publishCalls)
	requireLifecycleTypes(t, srv.lifecycleEvents(t), lifecycle.EventReconnectWait, lifecycle.EventFailed)
}

// The account looks fine until the platform refuses the post. That post waits
// as well, but one that is refused again after a reconnection fails.
func TestAPostThePlatformRefusesWaitsOnce(t *testing.T) {
	t.Parallel()
	adapter := &fakePublisherAdapter{publishErr: &platform.HTTPError{StatusCode: 401, Code: "unauthorized"}}
	srv := newPublisherLifecycleTestServer(t, adapter)
	srv.plannedFor(t, false)
	source := models.PublicationSegment{ID: "source", PublicationID: "publication-1", Body: "Launch update"}
	_, err := srv.db.NewInsert().Model(&source).Exec(t.Context())
	require.NoError(t, err)
	segment := models.RenditionSegment{ID: "output", RenditionID: "rendition-1", PublicationSegmentID: "source", Body: "Launch update", Status: models.RenditionStatusScheduled}
	_, err = srv.db.NewInsert().Model(&segment).Exec(t.Context())
	require.NoError(t, err)

	require.NoError(t, srv.publishPublication(t))
	refused := adapter.publishCalls
	require.Positive(t, refused)
	require.False(t, srv.rendition(t, "rendition-1").ReconnectWaitAt.IsZero())
	require.NoError(t, srv.db.NewSelect().Model(&segment).WherePK().Scan(t.Context()))
	require.Equal(t, models.RenditionStatusScheduled, segment.Status)
	require.Empty(t, segment.ErrorKind)
	var account models.SocialAccount
	require.NoError(t, srv.db.NewSelect().Model(&account).Where("id = 'account-1'").Scan(t.Context()))
	require.Contains(t, providerreadiness.CredentialRejections, account.PreflightFailure)

	srv.accountHealth(t, "")
	require.NoError(t, reconnectwait.Release(t.Context(), srv.db, time.Now(), "account-1"))
	require.NoError(t, srv.runWaiting(t))
	require.Greater(t, adapter.publishCalls, refused)
	failed := srv.rendition(t, "rendition-1")
	require.Equal(t, models.RenditionStatusFailed, failed.Status)
	require.Equal(t, FailureActionReconnect, failed.ErrorAction)
	require.Empty(t, srv.waitingJobs(t))
}

// The account breaks once, however many posts find out and however often one of
// them is let go too early. Its people hear of it once.
func TestOneBreakIsToldOnce(t *testing.T) {
	t.Parallel()
	srv := newPublisherLifecycleTestServer(t, &fakePublisherAdapter{})
	srv.service.SetNotificationService(notifications.NewService(srv.db))
	srv.plannedFor(t, false)
	_, err := srv.db.ExecContext(t.Context(), "UPDATE oauth_grants SET validation_status = 'invalid'")
	require.NoError(t, err)
	require.NoError(t, srv.publishPublication(t))
	told := func() (breaks int64) {
		var account models.SocialAccount
		require.NoError(t, srv.db.NewSelect().Model(&account).Where("id = 'account-1'").Scan(t.Context()))
		return account.CredentialFailureGeneration
	}
	require.EqualValues(t, 1, told())
	for range 8 {
		// The platform still answers the old access token, so the check finds
		// nothing wrong and clears the mark.
		srv.accountHealth(t, "")
		require.NoError(t, reconnectwait.Release(t.Context(), srv.db, time.Now()))
		require.False(t, srv.rendition(t, "rendition-1").ReconnectWaitAt.IsZero(), "nothing is let go while the authorization is void")
	}
	// Even if one is let go and refused again, it is still the same break.
	_, err = srv.db.ExecContext(t.Context(), "UPDATE renditions SET reconnect_wait_at = NULL")
	require.NoError(t, err)
	require.NoError(t, srv.runWaiting(t))
	require.False(t, srv.rendition(t, "rendition-1").ReconnectWaitAt.IsZero())
	require.EqualValues(t, 1, told())

	_, err = srv.db.ExecContext(t.Context(), "UPDATE oauth_grants SET validation_status = 'valid'; UPDATE social_accounts SET preflight_failure = ''")
	require.NoError(t, err)
	require.NoError(t, reconnectwait.Release(t.Context(), srv.db, time.Now()))
	require.True(t, srv.rendition(t, "rendition-1").ReconnectWaitAt.IsZero())
}

// lateBy moves the planned time of the waiting post into the past.
func (s *publisherLifecycleTestServer) lateBy(t *testing.T, late time.Duration) {
	t.Helper()
	planned := time.Now().UTC().Add(-late).Truncate(time.Microsecond)
	job := s.waitingJobs(t)[0]
	for _, change := range []string{
		"UPDATE publications SET scheduled_at = ?0, actual_run_at = ?0 WHERE id = 'publication-1'",
		"UPDATE publication_authorizations SET scheduled_at = ?0 WHERE job_id = ?1",
	} {
		_, err := s.db.ExecContext(t.Context(), change, planned, job.ID)
		require.NoError(t, err)
	}
	_, err := s.db.ExecContext(t.Context(), "UPDATE jobs SET payload = jsonb_set(payload, '{authorization_scheduled_at}', to_jsonb(?::text)) WHERE id = ?", planned.Format(time.RFC3339Nano), job.ID)
	require.NoError(t, err)
}

func TestALatePostNeverGoesOutByItself(t *testing.T) {
	t.Parallel()
	adapter := &fakePublisherAdapter{externalID: "post"}
	srv := newPublisherLifecycleTestServer(t, adapter)
	srv.plannedFor(t, false)
	srv.accountHealth(t, deliveryfailure.KindReconnectRequired)
	require.NoError(t, srv.publishPublication(t))
	srv.lateBy(t, reconnectwait.Late+time.Minute)

	// The account works again but nobody has noticed yet. The job of the wait
	// must not send the post, not even when it runs early.
	srv.accountHealth(t, "")
	require.NoError(t, srv.runWaiting(t))
	require.Zero(t, adapter.publishCalls)
	require.False(t, srv.rendition(t, "rendition-1").ReconnectWaitAt.IsZero())

	for range 2 {
		require.NoError(t, reconnectwait.Release(t.Context(), srv.db, time.Now()))
	}
	asked := srv.rendition(t, "rendition-1")
	require.WithinDuration(t, time.Now(), asked.ReconnectAskAt, time.Minute)
	require.True(t, asked.ReconnectWaitAt.IsZero())
	require.Equal(t, models.RenditionStatusScheduled, asked.Status)
	require.Equal(t, models.PublicationStatusScheduled, srv.publicationStatus(t))
	require.WithinDuration(t, reconnectwait.Until(asked.ReconnectAskAt), srv.waitingJobs(t)[0].RunAt, time.Second)

	// Seven days without an answer.
	require.NoError(t, srv.runWaiting(t))
	require.Zero(t, adapter.publishCalls)
	failed := srv.rendition(t, "rendition-1")
	require.Equal(t, models.RenditionStatusFailed, failed.Status)
	require.Equal(t, deliveryfailure.CodeNotAnswered, failed.ErrorCode)
	require.Equal(t, FailureActionRetry, failed.ErrorAction)
	require.True(t, failed.ReconnectAskAt.IsZero())
	require.False(t, failed.ErrorRetryable, "PostCC does not try it again by itself")
	require.Equal(t, models.PublicationStatusFailed, srv.publicationStatus(t))
	_, err := lifecycle.RetryableDelivery(t.Context(), srv.db, failed)
	require.NoError(t, err, "its author can still send it")
}

func TestWhatDoesNotWaitForAReconnection(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]string{
		"a post published right now":    "UPDATE publication_authorizations SET policy_mode = 'immediate'",
		"a post somebody sends again":   "UPDATE publication_authorizations SET policy_mode = 'retry'",
		"an account that was taken out": "UPDATE social_accounts SET is_active = FALSE",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			adapter := &fakePublisherAdapter{}
			srv := newPublisherLifecycleTestServer(t, adapter)
			srv.plannedFor(t, false)
			srv.accountHealth(t, deliveryfailure.KindReconnectRequired)
			ctx, payload := srv.authorizedPublicationJob(t)
			_, err := srv.db.ExecContext(t.Context(), change)
			require.NoError(t, err)
			require.NoError(t, srv.service.HandlePublishPublicationJob(ctx, payload))
			failed := srv.rendition(t, "rendition-1")
			require.Equal(t, models.RenditionStatusFailed, failed.Status)
			require.Equal(t, FailureActionReconnect, failed.ErrorAction)
			require.Empty(t, srv.waitingJobs(t))
			require.Zero(t, adapter.publishCalls)
		})
	}
}
