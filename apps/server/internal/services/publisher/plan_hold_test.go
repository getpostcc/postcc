package publisher

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/deliveryfailure"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/reconnectwait"
	"github.com/stretchr/testify/require"
)

// planRequired makes sending need a plan, as on the hosted service. The rule is
// the process's, so a test that uses it does not run in parallel.
func planRequired(t *testing.T, srv *publisherLifecycleTestServer) {
	t.Helper()
	plans := entitlements.NewSubscriptionService(srv.db, entitlements.NewCloudBootstrapService()).
		WithoutPlan(map[entitlements.LimitKey]int64{entitlements.LimitSocialAccounts: 5})
	entitlements.RequirePlanToPublish(&entitlements.Publishing{Plans: plans, OnSale: func() bool { return true }})
	t.Cleanup(func() { entitlements.RequirePlanToPublish(nil) })
}

func startPlan(t *testing.T, srv *publisherLifecycleTestServer, status string) {
	t.Helper()
	_, err := srv.db.NewInsert().Model(&models.BillingSubscription{
		OrganizationID: "org-1", Provider: "paddle", ProviderCustomerID: "ctm_1", ProviderSubscriptionID: "sub_1",
		Status: status, PlanID: "founder", EntitlementSnapshot: `{"limits":{}}`,
	}).On("CONFLICT (organization_id) DO UPDATE").Set("status = EXCLUDED.status").Exec(t.Context())
	require.NoError(t, err)
}

func lifecyclePost(t *testing.T, srv *publisherLifecycleTestServer) (models.Publication, models.Rendition) {
	t.Helper()
	var publication models.Publication
	require.NoError(t, srv.db.NewSelect().Model(&publication).Where("id = ?", "publication-1").Scan(t.Context()))
	var rendition models.Rendition
	require.NoError(t, srv.db.NewSelect().Model(&rendition).Where("id = ?", "rendition-1").Scan(t.Context()))
	return publication, rendition
}

func setPostStatus(t *testing.T, srv *publisherLifecycleTestServer, publication, rendition string) {
	t.Helper()
	_, err := srv.db.NewUpdate().Model((*models.Publication)(nil)).Set("status = ?", publication).Where("id = ?", "publication-1").Exec(t.Context())
	require.NoError(t, err)
	_, err = srv.db.NewUpdate().Model((*models.Rendition)(nil)).Set("status = ?", rendition).Where("id = ?", "rendition-1").Exec(t.Context())
	require.NoError(t, err)
}

// The plan ended after the post was scheduled. Its time comes: nothing is sent,
// nothing failed, and the post is still there as it was.
func TestAScheduledPostIsHeldWhileNoPlanRuns(t *testing.T) {
	adapter := &fakePublisherAdapter{externalID: "remote-post"}
	srv := newPublisherLifecycleTestServer(t, adapter)
	planRequired(t, srv)
	setPostStatus(t, srv, models.PublicationStatusScheduled, models.RenditionStatusScheduled)

	for _, status := range []string{"", "past_due", "canceled"} {
		if status != "" {
			startPlan(t, srv, status)
		}
		require.NoError(t, srv.publishPublication(t), "the job is done, not failed: %q", status)
		require.Zero(t, adapter.publishCalls, status)
		publication, rendition := lifecyclePost(t, srv)
		require.Equal(t, models.PublicationStatusScheduled, publication.Status)
		require.False(t, publication.HeldAt.IsZero())
		require.Equal(t, models.RenditionStatusScheduled, rendition.Status)
		require.Empty(t, rendition.ErrorMessage)
	}
	first, _ := lifecyclePost(t, srv)
	require.WithinDuration(t, time.Now(), first.HeldAt, time.Minute)

	// With a plan the same post goes out, once.
	startPlan(t, srv, "active")
	require.NoError(t, srv.publishPublication(t))
	require.Equal(t, 1, adapter.publishCalls)
	_, rendition := lifecyclePost(t, srv)
	require.Equal(t, models.RenditionStatusPublished, rendition.Status)
}

// The payment of a renewal failed. What is due goes out for three more days and
// is held from then on, although no job changed anything in between. An account
// that was switched off stays off.
func TestAPostStillGoesOutForThreeDaysAfterAFailedRenewal(t *testing.T) {
	for name, test := range map[string]struct {
		failed    time.Duration
		accountOn bool
		sent      int
		held      bool
	}{
		"within the three days":   {failed: 71 * time.Hour, accountOn: true, sent: 1},
		"after the three days":    {failed: 73 * time.Hour, accountOn: true, held: true},
		"an account switched off": {failed: time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			adapter := &fakePublisherAdapter{externalID: "remote-post"}
			srv := newPublisherLifecycleTestServer(t, adapter)
			planRequired(t, srv)
			setPostStatus(t, srv, models.PublicationStatusScheduled, models.RenditionStatusScheduled)
			startPlan(t, srv, "past_due")
			now := time.Now().UTC()
			_, err := srv.db.NewUpdate().Model((*models.BillingSubscription)(nil)).Set("past_due_since = ?", now.Add(-test.failed)).Where("TRUE").Exec(t.Context())
			require.NoError(t, err)
			_, err = srv.db.NewInsert().Model(&models.BillingPayment{
				ID: "txn-1", Provider: "paddle", Kind: models.BillingPaymentReceived, OrganizationID: "org-1",
				ProviderSubscriptionID: "sub_1", Currency: "USD", AmountMinor: 1900, PaidAt: now.AddDate(0, -1, 0),
			}).Exec(t.Context())
			require.NoError(t, err)
			_, err = srv.db.NewUpdate().Model((*models.SocialAccount)(nil)).Set("is_active = ?", test.accountOn).Where("TRUE").Exec(t.Context())
			require.NoError(t, err)

			_ = srv.publishPublication(t)

			require.Equal(t, test.sent, adapter.publishCalls)
			publication, _ := lifecyclePost(t, srv)
			require.Equal(t, test.held, !publication.HeldAt.IsZero())
		})
	}
}

// A post that somebody sent now, when the plan ended a moment before, is
// refused at the write itself and says why.
func TestAPostSentNowWithoutAPlanSaysWhy(t *testing.T) {
	adapter := &fakePublisherAdapter{externalID: "remote-post"}
	srv := newPublisherLifecycleTestServer(t, adapter)
	planRequired(t, srv)

	_ = srv.publishPublication(t)

	require.Nil(t, adapter.lastRequest, "the platform is asked for nothing")
	publication, rendition := lifecyclePost(t, srv)
	require.True(t, publication.HeldAt.IsZero())
	require.Equal(t, models.RenditionStatusFailed, rendition.Status)
	require.Equal(t, deliveryfailure.CodePlanRequired, rendition.ErrorCode)
	require.Equal(t, "Choose a plan to publish, schedule or reply. Nothing was sent.", rendition.ErrorMessage)
}

// A post that waits for its account to be reconnected does not go out without a
// plan once the account works, and its seven days end as always.
func TestAPostThatWaitsForItsAccountIsHeldOnlyOnceTheAccountWorks(t *testing.T) {
	adapter := &fakePublisherAdapter{externalID: "remote-post"}
	srv := newPublisherLifecycleTestServer(t, adapter)
	planRequired(t, srv)
	startPlan(t, srv, "active")
	srv.plannedFor(t, false)
	srv.accountHealth(t, deliveryfailure.KindReconnectRequired)
	require.NoError(t, srv.publishPublication(t))
	require.False(t, srv.rendition(t, "rendition-1").ReconnectWaitAt.IsZero())

	startPlan(t, srv, "canceled")
	srv.accountHealth(t, "")
	require.NoError(t, reconnectwait.Release(t.Context(), srv.db, time.Now()))
	require.NoError(t, srv.runWaiting(t))
	require.Zero(t, adapter.publishCalls)
	publication, rendition := lifecyclePost(t, srv)
	require.False(t, publication.HeldAt.IsZero(), "it waits for a plan now")
	require.Equal(t, models.RenditionStatusScheduled, rendition.Status)
	require.True(t, rendition.ReconnectWaitAt.IsZero())
}

func TestTheWaitForAnAccountEndsWithoutAPlanToo(t *testing.T) {
	adapter := &fakePublisherAdapter{externalID: "remote-post"}
	srv := newPublisherLifecycleTestServer(t, adapter)
	planRequired(t, srv)
	startPlan(t, srv, "active")
	srv.plannedFor(t, false)
	srv.accountHealth(t, deliveryfailure.KindReconnectRequired)
	require.NoError(t, srv.publishPublication(t))
	_, err := srv.db.NewUpdate().Model((*models.Job)(nil)).
		Set("payload = jsonb_set(payload, '{waiting_since}', to_jsonb(?::text))", time.Now().UTC().Add(-reconnectwait.Limit-time.Minute).Format(time.RFC3339Nano)).
		Where("id = ?", srv.waitingJobs(t)[0].ID).Exec(t.Context())
	require.NoError(t, err)

	startPlan(t, srv, "canceled")
	require.NoError(t, srv.runWaiting(t))
	require.Zero(t, adapter.publishCalls)
	publication, rendition := lifecyclePost(t, srv)
	require.True(t, publication.HeldAt.IsZero())
	require.Equal(t, models.RenditionStatusFailed, rendition.Status)
	require.Equal(t, deliveryfailure.CodeNotReconnected, rendition.ErrorCode)
}
