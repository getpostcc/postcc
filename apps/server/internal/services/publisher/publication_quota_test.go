package publisher

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/deliveryfailure"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/usage"
	"github.com/stretchr/testify/require"
)

// monthlyPostLimit puts the lifecycle server on a plan that counts whole posts.
func monthlyPostLimit(srv *publisherLifecycleTestServer, limit int64) {
	srv.service.SetEntitlement(entitlements.NewStaticService(entitlements.PlanSnapshot{
		PlanID: "free", Limits: map[entitlements.LimitKey]int64{entitlements.LimitPublicationsMonthly: limit},
	}))
}

func monthlyPostsUsed(t *testing.T, srv *publisherLifecycleTestServer) int64 {
	t.Helper()
	used, err := usage.NewService(srv.db).CurrentMonthly(t.Context(), "ws-1", entitlements.LimitPublicationsMonthly, time.Now().UTC())
	require.NoError(t, err)
	return used
}

func monthlyPostReceipts(t *testing.T, srv *publisherLifecycleTestServer) []models.MonthlyUsageReservation {
	t.Helper()
	var receipts []models.MonthlyUsageReservation
	require.NoError(t, srv.db.NewSelect().Model(&receipts).
		Where("metric = ?", string(entitlements.LimitPublicationsMonthly)).Scan(t.Context()))
	return receipts
}

func TestPostToTwoDestinationsUsesOneMonthlyUnit(t *testing.T) {
	adapter := &fakePublisherAdapter{externalID: "remote-post"}
	srv := newPublisherLifecycleTestServer(t, adapter)
	monthlyPostLimit(srv, 1)
	ctx := t.Context()
	var first models.SocialAccount
	require.NoError(t, srv.db.NewSelect().Model(&first).Where("id = ?", "account-1").Scan(ctx))
	second := first
	second.ID, second.AccountID, second.Slug = "account-2", "x-second", "x-second"
	_, err := srv.db.NewInsert().Model(&second).Exec(ctx)
	require.NoError(t, err)
	_, err = srv.db.NewInsert().Model(&models.Rendition{
		ID: "rendition-2", PublicationID: "publication-1", SocialAccountID: "account-2", Platform: "x",
		Profile: models.ContentProfileShortText, Body: "Launch update", Status: models.RenditionStatusReady, Position: 1,
	}).Exec(ctx)
	require.NoError(t, err)

	require.NoError(t, srv.publishPublication(t))

	// With a limit of one, the second destination goes out only if it costs nothing more.
	require.Equal(t, 2, adapter.publishCalls)
	var renditions []models.Rendition
	require.NoError(t, srv.db.NewSelect().Model(&renditions).Where("publication_id = ?", "publication-1").Scan(ctx))
	require.Len(t, renditions, 2)
	for _, rendition := range renditions {
		require.Equal(t, models.RenditionStatusPublished, rendition.Status, rendition.ID)
	}
	require.Equal(t, int64(1), monthlyPostsUsed(t, srv))
	receipts := monthlyPostReceipts(t, srv)
	require.Len(t, receipts, 1)
	require.Equal(t, "publication:publication-1", receipts[0].OperationKey)
	require.Equal(t, "committed", receipts[0].State)
}

func TestPostThatFailsEverywhereReturnsItsMonthlyUnit(t *testing.T) {
	adapter := &fakePublisherAdapter{publishErr: &platform.HTTPError{StatusCode: 400, Code: "invalid_request"}}
	srv := newPublisherLifecycleTestServer(t, adapter)
	monthlyPostLimit(srv, 1)

	require.NoError(t, srv.publishPublication(t))

	require.Equal(t, 1, adapter.publishCalls)
	var rendition models.Rendition
	require.NoError(t, srv.db.NewSelect().Model(&rendition).Where("id = ?", "rendition-1").Scan(t.Context()))
	require.Equal(t, models.RenditionStatusFailed, rendition.Status)
	require.Equal(t, int64(0), monthlyPostsUsed(t, srv))
	receipts := monthlyPostReceipts(t, srv)
	require.Len(t, receipts, 1)
	require.Equal(t, "released", receipts[0].State)
}

func TestMonthlyPostLimitStopsThePostBeforeTheProviderCall(t *testing.T) {
	adapter := &fakePublisherAdapter{externalID: "remote-post"}
	srv := newPublisherLifecycleTestServer(t, adapter)
	monthlyPostLimit(srv, 1)
	// Another post already used this month's only unit.
	_, err := usage.NewService(srv.db).IncrementMonthly(t.Context(), "ws-1", entitlements.LimitPublicationsMonthly, 1, time.Now().UTC())
	require.NoError(t, err)

	_ = srv.publishPublication(t)

	require.Zero(t, adapter.publishCalls)
	var rendition models.Rendition
	require.NoError(t, srv.db.NewSelect().Model(&rendition).Where("id = ?", "rendition-1").Scan(t.Context()))
	require.Equal(t, models.RenditionStatusFailed, rendition.Status)
	// The person is told it is the plan's limit, not a provider refusal.
	require.Equal(t, deliveryfailure.KindBillingRequired, rendition.ErrorKind)
	require.Equal(t, deliveryfailure.MonthlyPostLimitMessage, rendition.ErrorMessage)
	require.Equal(t, int64(1), monthlyPostsUsed(t, srv))
	require.Empty(t, monthlyPostReceipts(t, srv))
}

// After a trial ends or a plan is given up, a Workspace can hold more accounts
// than its plan includes. The account connected first stays in use and the
// later one waits, with nothing sent to it.
func TestPostStopsAtAnAccountThePlanDoesNotCoverAndGoesOutToTheCoveredOne(t *testing.T) {
	adapter := &fakePublisherAdapter{externalID: "remote-post"}
	srv := newPublisherLifecycleTestServer(t, adapter)
	srv.service.SetEntitlement(entitlements.NewStaticService(entitlements.PlanSnapshot{
		PlanID: "free", Limits: map[entitlements.LimitKey]int64{entitlements.LimitSocialAccounts: 1},
	}))
	ctx := t.Context()
	var first models.SocialAccount
	require.NoError(t, srv.db.NewSelect().Model(&first).Where("id = ?", "account-1").Scan(ctx))
	later := first
	later.ID, later.AccountID, later.Slug = "account-2", "x-second", "x-second"
	later.CreatedAt = first.CreatedAt.Add(time.Hour)
	_, err := srv.db.NewInsert().Model(&later).Exec(ctx)
	require.NoError(t, err)
	_, err = srv.db.NewInsert().Model(&models.Rendition{
		ID: "rendition-2", PublicationID: "publication-1", SocialAccountID: "account-2", Platform: "x",
		Profile: models.ContentProfileShortText, Body: "Launch update", Status: models.RenditionStatusReady, Position: 1,
	}).Exec(ctx)
	require.NoError(t, err)

	_ = srv.publishPublication(t)

	require.Equal(t, 1, adapter.publishCalls)
	var covered, paused models.Rendition
	require.NoError(t, srv.db.NewSelect().Model(&covered).Where("id = ?", "rendition-1").Scan(ctx))
	require.NoError(t, srv.db.NewSelect().Model(&paused).Where("id = ?", "rendition-2").Scan(ctx))
	require.Equal(t, models.RenditionStatusPublished, covered.Status)
	require.Equal(t, models.RenditionStatusFailed, paused.Status)
	require.Equal(t, deliveryfailure.KindBillingRequired, paused.ErrorKind)
	require.Equal(t, deliveryfailure.AccountPausedMessage, paused.ErrorMessage)
}
