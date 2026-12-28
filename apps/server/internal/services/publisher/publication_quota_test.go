package publisher

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/deliveryfailure"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/usage"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// After a move to a smaller plan, a Workspace can hold more accounts
// than its plan includes. The account connected first stays in use and the
// later one waits, with nothing sent to it.
func TestPostStopsAtAnAccountThePlanDoesNotCoverAndGoesOutToTheCoveredOne(t *testing.T) {
	adapter := &fakePublisherAdapter{externalID: "remote-post"}
	srv := newPublisherLifecycleTestServer(t, adapter)
	srv.service.SetEntitlement(entitlements.NewStaticService(entitlements.PlanSnapshot{
		PlanID: "founder", Limits: map[entitlements.LimitKey]int64{entitlements.LimitSocialAccounts: 1},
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

// X charges for every post: a plan includes a number of them a month, counted
// for the whole organization, and none with a link.
func TestPostsToXAreCountedAndNeverCarryALink(t *testing.T) {
	for name, test := range map[string]struct {
		body, reason string
		sent         int64
	}{
		"room for one more": {body: "Launch update"},
		"used up elsewhere": {body: "Launch update", sent: 2, reason: deliveryfailure.XPostsUsedUpMessage},
		"with a link":       {body: "Launch update https://example.com/launch", reason: deliveryfailure.XLinkMessage},
	} {
		t.Run(name, func(t *testing.T) {
			adapter := &fakePublisherAdapter{externalID: "remote-post"}
			srv := newPublisherLifecycleTestServer(t, adapter)
			ctx := t.Context()
			counts := usage.NewService(srv.db)
			srv.service.SetUsage(counts)
			srv.service.SetEntitlement(entitlements.NewStaticService(entitlements.PlanSnapshot{
				PlanID: "founder", Limits: map[entitlements.LimitKey]int64{entitlements.LimitXPostsMonthly: 2},
			}))
			_, err := srv.db.NewInsert().Model(&models.Workspace{ID: "ws-2", OrganizationID: "org-1", Name: "Second"}).Exec(ctx)
			require.NoError(t, err)
			if test.sent > 0 {
				_, err = counts.IncrementMonthly(ctx, "ws-2", entitlements.LimitXPostsMonthly, test.sent, time.Now().UTC())
				require.NoError(t, err)
			}
			for _, model := range []any{(*models.Publication)(nil), (*models.Rendition)(nil)} {
				column := "source_text"
				if _, rendition := model.(*models.Rendition); rendition {
					column = "body"
				}
				_, err = srv.db.NewUpdate().Model(model).Set("? = ?", bun.Ident(column), test.body).Where("TRUE").Exec(ctx)
				require.NoError(t, err)
			}

			_ = srv.publishPublication(t)

			var rendition models.Rendition
			require.NoError(t, srv.db.NewSelect().Model(&rendition).Where("id = ?", "rendition-1").Scan(ctx))
			if test.reason != "" {
				require.Equal(t, test.reason, rendition.ErrorMessage)
				require.Zero(t, adapter.publishCalls)
				return
			}
			require.Equal(t, models.RenditionStatusPublished, rendition.Status)
			require.Equal(t, 1, adapter.publishCalls)
			counted, err := counts.CurrentMonthly(ctx, "ws-1", entitlements.LimitXPostsMonthly, time.Now().UTC())
			require.NoError(t, err)
			require.EqualValues(t, 1, counted)
		})
	}
}
