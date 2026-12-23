package handlers

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/providerreadiness"
	"github.com/openpost/backend/internal/services/usage"
	"github.com/stretchr/testify/require"
)

func TestQueueingCountsWaitingPostsAgainstTheMonthlyPostLimit(t *testing.T) {
	t.Parallel()
	srv := newMCPTestServer(t)
	handler := srv.handler.publicationHandler()
	handler.entitlement = entitlements.NewStaticService(entitlements.PlanSnapshot{
		PlanID: "free", Limits: map[entitlements.LimitKey]int64{entitlements.LimitPublicationsMonthly: 2},
	})
	// Mid-month times keep every post of the test in one calendar month.
	month := usage.MonthStart(time.Now().UTC()).AddDate(0, 1, 14)
	following := month.AddDate(0, 1, 0)
	schedule := func(text string, at time.Time) (string, error) {
		publication, err := handler.publicationApplication().Create(t.Context(), "user-1", CreatePublicationBody{
			WorkspaceID: "ws-1", ContentProfile: models.ContentProfileShortText, SourceText: text,
			ScheduledAt: &at, SocialAccountIDs: []string{"account-1"},
		})
		require.NoError(t, err)
		_, err = handler.publicationApplication().Schedule(t.Context(), "user-1", publication.ID, 1, providerreadiness.ExecutionIntentProduction)
		return publication.ID, err
	}

	_, err := schedule("First post", month)
	require.NoError(t, err)
	_, err = schedule("Second post", month.Add(time.Hour))
	require.NoError(t, err)

	refused, err := schedule("Third post", month.Add(2*time.Hour))
	var status huma.StatusError
	require.True(t, errors.As(err, &status), "got %v", err)
	require.Equal(t, http.StatusPaymentRequired, status.GetStatus())
	require.Contains(t, err.Error(), "Monthly post limit reached")
	require.Contains(t, err.Error(), "The count starts again on "+usage.MonthStart(following).Format("January 2")+".")
	// Over HTTP it stays a plan limit, not an outage of the service.
	require.True(t, errors.As(publicationMutationHTTPError(err, "failed to enqueue publication"), &status))
	require.Equal(t, http.StatusPaymentRequired, status.GetStatus())
	jobs, err := srv.db.NewSelect().Model((*models.Job)(nil)).Where("scope_id = ?", refused).Count(t.Context())
	require.NoError(t, err)
	require.Zero(t, jobs)

	// Another month has its own allowance.
	_, err = schedule("The following month", following)
	require.NoError(t, err)
}

func TestQueueingCountsPostsThatWentOutAgainstTheMonthlyPostLimit(t *testing.T) {
	t.Parallel()
	srv := newMCPTestServer(t)
	handler := srv.handler.publicationHandler()
	handler.entitlement = entitlements.NewStaticService(entitlements.PlanSnapshot{
		PlanID: "free", Limits: map[entitlements.LimitKey]int64{entitlements.LimitPublicationsMonthly: 1},
	})
	at := usage.MonthStart(time.Now().UTC()).AddDate(0, 1, 14)
	_, err := handler.usage.IncrementMonthly(t.Context(), "ws-1", entitlements.LimitPublicationsMonthly, 1, at)
	require.NoError(t, err)
	publication, err := handler.publicationApplication().Create(t.Context(), "user-1", CreatePublicationBody{
		WorkspaceID: "ws-1", ContentProfile: models.ContentProfileShortText, SourceText: "One too many",
		ScheduledAt: &at, SocialAccountIDs: []string{"account-1"},
	})
	require.NoError(t, err)

	_, err = handler.publicationApplication().Schedule(t.Context(), "user-1", publication.ID, 1, providerreadiness.ExecutionIntentProduction)

	require.ErrorContains(t, err, "Monthly post limit reached")
	// A post that already holds its unit, such as one being retried, is not counted twice.
	_, err = srv.db.NewInsert().Model(&models.MonthlyUsageReservation{
		OperationKey: usage.PublicationReceiptKey(publication.ID), WorkspaceID: "ws-1",
		Metric: string(entitlements.LimitPublicationsMonthly), PeriodStart: usage.MonthStart(at), State: "held",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}).Exec(t.Context())
	require.NoError(t, err)
	_, err = handler.publicationApplication().Schedule(t.Context(), "user-1", publication.ID, 1, providerreadiness.ExecutionIntentProduction)
	require.NoError(t, err)
}

func TestQueueingRefusesAPostToAnAccountThePlanDoesNotCover(t *testing.T) {
	t.Parallel()
	srv := newMCPTestServer(t)
	handler := srv.handler.publicationHandler()
	handler.entitlement = entitlements.NewStaticService(entitlements.PlanSnapshot{
		PlanID: "free", Limits: map[entitlements.LimitKey]int64{entitlements.LimitSocialAccounts: 1},
	})
	var first models.SocialAccount
	require.NoError(t, srv.db.NewSelect().Model(&first).Where("id = ?", "account-1").Scan(t.Context()))
	later := first
	later.ID, later.AccountID, later.Slug, later.AccountUsername = "account-2", "second-remote", "second", "second-channel"
	later.CreatedAt = first.CreatedAt.Add(time.Hour)
	_, err := srv.db.NewInsert().Model(&later).Exec(t.Context())
	require.NoError(t, err)
	at := time.Now().UTC().Add(48 * time.Hour)
	schedule := func(accountID string) (string, error) {
		publication, err := handler.publicationApplication().Create(t.Context(), "user-1", CreatePublicationBody{
			WorkspaceID: "ws-1", ContentProfile: models.ContentProfileShortText, SourceText: "Launch update",
			ScheduledAt: &at, SocialAccountIDs: []string{accountID},
		})
		require.NoError(t, err)
		_, err = handler.publicationApplication().Schedule(t.Context(), "user-1", publication.ID, 1, providerreadiness.ExecutionIntentProduction)
		return publication.ID, err
	}

	_, err = schedule("account-1")
	require.NoError(t, err, "the account connected first stays in use")

	refused, err := schedule("account-2")
	var status huma.StatusError
	require.True(t, errors.As(err, &status), "got %v", err)
	require.Equal(t, http.StatusPaymentRequired, status.GetStatus())
	require.Contains(t, err.Error(), "Paused accounts: second-channel. This plan includes 1 accounts")
	jobs, err := srv.db.NewSelect().Model((*models.Job)(nil)).Where("scope_id = ?", refused).Count(t.Context())
	require.NoError(t, err)
	require.Zero(t, jobs)

	// Removing the earlier account brings the later one back under the plan.
	_, err = srv.db.NewUpdate().Model((*models.SocialAccount)(nil)).Set("is_active = ?", false).Where("id = ?", "account-1").Exec(t.Context())
	require.NoError(t, err)
	_, err = schedule("account-2")
	require.NoError(t, err)
}
