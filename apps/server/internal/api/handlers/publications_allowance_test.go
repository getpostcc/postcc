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
	"github.com/stretchr/testify/require"
)

func TestQueueingRefusesAPostToAnAccountThePlanDoesNotCover(t *testing.T) {
	t.Parallel()
	srv := newMCPTestServer(t)
	handler := srv.handler.publicationHandler()
	handler.entitlement = entitlements.NewStaticService(entitlements.PlanSnapshot{
		PlanID: "founder", Limits: map[entitlements.LimitKey]int64{entitlements.LimitSocialAccounts: 1},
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
