package accountpreflight

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/openpost/backend/internal/jobregistry"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/notifications"
	"github.com/openpost/backend/internal/services/organizationguard"
	"github.com/openpost/backend/internal/services/publicationauth"
	"github.com/openpost/backend/internal/services/reconnectwait"
	"github.com/openpost/backend/internal/services/transactionalmail"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

type noEmail struct{}

func (noEmail) DeliverNotificationEmail(context.Context, notifications.EmailMessage) error {
	return nil
}

func (noEmail) DeliverWorkspaceInvitationEmail(context.Context, transactionalmail.WorkspaceInvitationMessage) error {
	return nil
}

// seedReconnectWait lets the seeded post and an older one of the same account
// wait for it since the given time.
func seedReconnectWait(t *testing.T, db *bun.DB, since time.Time) {
	t.Helper()
	seedPreflightCandidate(t, db, since)
	seedPreflightReconnectRecipients(t, db, "connector-1")
	var publication models.Publication
	require.NoError(t, db.NewSelect().Model(&publication).Where("id = 'publication-1'").Scan(t.Context()))
	publication.ID, publication.ScheduledAt, publication.ActualRunAt = "publication-0", since.Add(-time.Hour), since.Add(-time.Hour)
	_, err := db.NewInsert().Model(&publication).Exec(t.Context())
	require.NoError(t, err)
	var rendition models.Rendition
	require.NoError(t, db.NewSelect().Model(&rendition).Where("id = 'rendition-1'").Scan(t.Context()))
	rendition.ID, rendition.PublicationID = "rendition-0", "publication-0"
	_, err = db.NewInsert().Model(&rendition).Exec(t.Context())
	require.NoError(t, err)
	_, err = db.NewUpdate().Model((*models.SocialAccount)(nil)).
		Set("preflight_failure = 'reconnect_required', credential_failure_generation = 1").Where("id = 'account-1'").Exec(t.Context())
	require.NoError(t, err)
	require.NoError(t, db.RunInTx(t.Context(), nil, func(ctx context.Context, tx bun.Tx) error {
		for id, planned := range map[string]time.Time{"1": since, "0": since.Add(-time.Hour)} {
			if err := reconnectwait.Start(ctx, tx, reconnectwait.Wait{
				PublicationID: "publication-" + id, RenditionID: "rendition-" + id, ExecutionIntent: "production",
				Actor:     publicationauth.Actor{Origin: publicationauth.OriginLegacy, UserID: "user-1"},
				PlannedAt: planned, Since: since,
			}, since); err != nil {
				return err
			}
		}
		return nil
	}))
}

func TestPeopleAreRemindedOfAnAccountPostsWaitFor(t *testing.T) {
	db := preflightTestDB(t)
	start := time.Now().UTC().Truncate(time.Second)
	seedReconnectWait(t, db, start)
	now := start
	adapter := &preflightAdapter{err: &platform.HTTPError{StatusCode: http.StatusUnauthorized}}
	service := NewService(db, preflightTokens{}, notifications.NewService(db, notifications.Options{EmailDelivery: noEmail{}, PublicURL: "https://app.example"}))
	service.now = func() time.Time { return now }
	service.SetProvider("x", adapter)
	runUntil := func(end time.Duration) {
		for ; now.Before(start.Add(end)); now = now.Add(15 * time.Minute) {
			require.NoError(t, service.HandleJob(t.Context(), JobType))
		}
	}
	requireTold := func(user string, notices, emails int) {
		t.Helper()
		require.Len(t, preflightNotificationRows(t, db, user), notices, user)
		sent, err := db.NewSelect().Model((*models.Job)(nil)).
			Where("type = ? AND payload ->> 'user_id' = ?", notifications.JobTypeEmailDelivery, user).Count(t.Context())
		require.NoError(t, err)
		require.EqualValues(t, emails, sent, user)
	}

	runUntil(24 * time.Hour)
	require.Equal(t, 11, adapter.calls, "often in the first two hours, then every six")
	// Whoever can reconnect the account already got an email about the break.
	requireTold("connector-1", 1, 0)
	requireTold("admin-1", 1, 0)
	requireTold("user-1", 1, 1)
	requireTold("editor-1", 0, 0)

	runUntil(4 * 24 * time.Hour)
	requireTold("connector-1", 2, 1)
	requireTold("user-1", 2, 2)
	runUntil(6*24*time.Hour + 6*time.Hour)
	requireTold("connector-1", 3, 2)
	requireTold("user-1", 3, 3)
	var last models.UserNotification
	require.NoError(t, db.NewSelect().Model(&last).Where("user_id = 'user-1'").OrderExpr("created_at DESC, id DESC").
		Where("payload_json ->> 'wait_stage' = 'last_day'").Scan(t.Context()))
	require.Equal(t, "Last day to reconnect X @Founder", last.Title)
	require.Contains(t, last.Body, reconnectwait.Until(start).Format("2006-01-02"))

	// The account works again without anybody reconnecting it in PostCC. It is
	// days too late for these posts, so their author is asked, once about both.
	adapter.err = nil
	now = now.Add(6 * time.Hour)
	reconnected := now
	require.NoError(t, service.HandleJob(t.Context(), JobType))
	for _, publication := range []string{"publication-0", "publication-1"} {
		require.WithinDuration(t, reconnectwait.Until(now), postJob(t, db, publication).RunAt, time.Second)
	}
	asked, err := db.NewSelect().Model((*models.Rendition)(nil)).Where("reconnect_wait_at IS NULL AND reconnect_ask_at IS NOT NULL").Count(t.Context())
	require.NoError(t, err)
	require.EqualValues(t, 2, asked)
	for now = now.Add(15 * time.Minute); now.Before(reconnected.Add(24 * time.Hour)); now = now.Add(15 * time.Minute) {
		require.NoError(t, service.HandleJob(t.Context(), JobType))
	}
	requireTold("user-1", 4, 4)
	requireTold("connector-1", 3, 2)
	var question models.UserNotification
	require.NoError(t, db.NewSelect().Model(&question).Where("user_id = 'user-1' AND payload_json ->> 'kind' = ?", notifications.LatePostsKind).Scan(t.Context()))
	require.Equal(t, "Still send these posts to X @Founder?", question.Title)
	require.Equal(t, "/publications?tab=scheduled&workspace_id="+question.WorkspaceID, question.Href)
}

func postJob(t *testing.T, db *bun.DB, publication string) models.Job {
	t.Helper()
	var job models.Job
	require.NoError(t, db.NewSelect().Model(&job).Where("type = 'publish_publication' AND status = 'pending' AND scope_id = ?", publication).Scan(t.Context()))
	return job
}

// Posts that are up to a day late go out by themselves, in their old order and
// at least five minutes away from each other and from what else is planned.
func TestPostsGoOutInTheirOldOrderFiveMinutesApart(t *testing.T) {
	db := preflightTestDB(t)
	now := time.Now().UTC().Truncate(time.Second)
	// One was planned 24.5 hours ago, the other 23.5 hours ago.
	seedReconnectWait(t, db, now.Add(-23*time.Hour-30*time.Minute))
	var publication models.Publication
	require.NoError(t, db.NewSelect().Model(&publication).Where("id = 'publication-1'").Scan(t.Context()))
	var rendition models.Rendition
	require.NoError(t, db.NewSelect().Model(&rendition).Where("id = 'rendition-1'").Scan(t.Context()))
	add := func(id string, runAt time.Time, waits bool) {
		publication.ID, publication.ScheduledAt, publication.ActualRunAt = "publication-"+id, runAt, runAt
		rendition.ID, rendition.PublicationID, rendition.ReconnectWaitAt = "rendition-"+id, "publication-"+id, time.Time{}
		for _, row := range []any{&publication, &rendition} {
			_, err := db.NewInsert().Model(row).Exec(t.Context())
			require.NoError(t, err)
		}
		require.NoError(t, db.RunInTx(t.Context(), nil, func(ctx context.Context, tx bun.Tx) error {
			return reconnectwait.Start(ctx, tx, reconnectwait.Wait{
				PublicationID: publication.ID, RenditionID: rendition.ID, ExecutionIntent: "production",
				Actor:     publicationauth.Actor{Origin: publicationauth.OriginLegacy, UserID: "user-1"},
				PlannedAt: runAt, Since: runAt,
			}, runAt)
		}))
		if waits {
			return
		}
		for _, change := range []string{
			"UPDATE renditions SET reconnect_wait_at = NULL WHERE id = 'rendition-" + id + "'",
			"UPDATE jobs SET run_at = '" + runAt.Format(time.RFC3339) + "' WHERE scope_id = 'publication-" + id + "'",
		} {
			_, err := db.ExecContext(t.Context(), change)
			require.NoError(t, err)
		}
	}
	add("2", now.Add(-2*time.Hour), true)
	add("3", now.Add(-time.Hour), true)
	add("planned", now.Add(10*time.Minute), false)
	add("sent", now.Add(-time.Minute), false)

	_, err := db.ExecContext(t.Context(), "UPDATE social_accounts SET preflight_failure = ''")
	require.NoError(t, err)
	for range 2 {
		require.NoError(t, reconnectwait.Release(t.Context(), db, now))
	}
	sends := func(id string) time.Duration { return postJob(t, db, "publication-"+id).RunAt.Sub(now) }
	require.Equal(t, 4*time.Minute, sends("1"), "five minutes after the last post")
	require.Equal(t, 15*time.Minute, sends("2"), "five minutes after the planned one")
	require.Equal(t, 20*time.Minute, sends("3"))
	require.Equal(t, 10*time.Minute, sends("planned"))
	require.Equal(t, reconnectwait.Limit, sends("0"), "more than a day late")
}

// The post also goes to another account, which answers slowly and is tried
// again in an hour. Its job covers both accounts.
func TestAReleaseLeavesTheOtherAccountsAlone(t *testing.T) {
	db := preflightTestDB(t)
	now := time.Now().UTC().Truncate(time.Second)
	seedReconnectWait(t, db, now.Add(-time.Hour))
	inAnHour := now.Add(time.Hour)
	shared := jobregistry.Spec{Type: jobregistry.TypePublishPublication, Payload: `{"publication_id":"publication-1","authorization_batch_id":"shared"}`, RunAt: inAnHour, ID: "shared"}
	_, _, err := jobregistry.Enqueue(t.Context(), db, shared)
	require.NoError(t, err)
	for _, change := range []string{
		"UPDATE jobs SET attempts = 2 WHERE id = 'shared'",
		"UPDATE social_accounts SET preflight_failure = ''",
	} {
		_, err = db.ExecContext(t.Context(), change)
		require.NoError(t, err)
	}
	var receipt models.PublicationAuthorization
	require.NoError(t, db.NewSelect().Model(&receipt).Where("rendition_id = 'rendition-1'").Scan(t.Context()))
	receipt.ID, receipt.BatchID, receipt.JobID, receipt.ConfirmedAt = "shared", "shared", "shared", receipt.ConfirmedAt.Add(-time.Hour)
	_, err = db.NewInsert().Model(&receipt).Exec(t.Context())
	require.NoError(t, err)

	require.NoError(t, reconnectwait.Release(t.Context(), db, now))
	var other models.Job
	require.NoError(t, db.NewSelect().Model(&other).Where("id = 'shared'").Scan(t.Context()))
	require.True(t, other.RunAt.Equal(inAnHour))
	require.Equal(t, 2, other.Attempts)
	released, err := db.NewSelect().Model((*models.Rendition)(nil)).Where("reconnect_wait_at IS NULL").Count(t.Context())
	require.NoError(t, err)
	require.EqualValues(t, 2, released)
}

// Somebody reconnects the account while the check of it runs. The second release
// has read what waits before the first one is through, and must not pull
// forward what that one put in line.
func TestTwoReleasesAtOnceSendEachPostInItsTurn(t *testing.T) {
	db := preflightTestDB(t)
	now := time.Now().UTC().Truncate(time.Second)
	seedReconnectWait(t, db, now.Add(-time.Hour))
	_, err := db.ExecContext(t.Context(), "UPDATE social_accounts SET preflight_failure = ''")
	require.NoError(t, err)
	inLine := now.Add(5 * time.Minute)
	second := make(chan error, 1)
	require.NoError(t, db.RunInTx(t.Context(), nil, func(ctx context.Context, tx bun.Tx) error {
		if err := organizationguard.LockWorkspace(ctx, tx, "workspace-1"); err != nil {
			return err
		}
		go func() { second <- reconnectwait.Release(t.Context(), db, now.Add(time.Second)) }()
		require.Eventually(t, func() bool {
			var waiting int
			return db.NewRaw("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(ctx, &waiting) == nil && waiting > 0
		}, 10*time.Second, 20*time.Millisecond)
		// The first release: one post is sent already, the other is in line.
		for _, change := range []string{
			"UPDATE jobs SET status = 'completed', run_at = ?0 WHERE scope_id = 'publication-0'",
			"UPDATE renditions SET status = 'published', reconnect_wait_at = NULL WHERE id = 'rendition-0'",
			"UPDATE jobs SET run_at = ?1 WHERE scope_id = 'publication-1'",
			"UPDATE renditions SET reconnect_wait_at = NULL WHERE id = 'rendition-1'",
		} {
			if _, err := tx.ExecContext(ctx, change, now, inLine); err != nil {
				return err
			}
		}
		return nil
	}))
	require.NoError(t, <-second)
	require.True(t, postJob(t, db, "publication-1").RunAt.Equal(inLine))
}
