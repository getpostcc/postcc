package billing

import (
	"errors"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/stretchr/testify/require"
)

func (s *shop) extension(id string) models.TrialExtension {
	s.t.Helper()
	var extension models.TrialExtension
	require.NoError(s.t, s.db.NewSelect().Model(&extension).Where("id = ?", id).Scan(s.t.Context()))
	return extension
}

func TestTheBackOfficeAsksForALongerTrial(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	subscription := s.subscribe("founder")
	until := s.clock.AddDate(0, 0, 30)
	ask := func(id, organizationID, subscriptionID string, endsAt time.Time) {
		t.Helper()
		insert(t, s.db, &models.TrialExtension{
			ID: id, OrganizationID: organizationID, ProviderSubscriptionID: subscriptionID, TrialEndsAt: endsAt, RequestedAt: s.clock,
		})
	}
	ask("good", "org-1", subscription.ID, until)
	ask("other", "org-1", "sub_other", until)
	ask("past", "org-1", subscription.ID, s.clock.Add(-time.Hour))
	ask("typo", "org-1", subscription.ID, s.clock.AddDate(10, 0, 0))

	// Paddle does not answer: the request waits for the next minute.
	s.paddle.ChangeErr = errors.New("connection reset")
	require.NoError(t, s.ApplyTrialExtensions(t.Context()))
	require.True(t, s.extension("good").AppliedAt.IsZero())
	require.Empty(t, s.extension("good").Refusal)
	require.Equal(t, "another_subscription", s.extension("other").Refusal)
	require.Equal(t, "date_too_soon", s.extension("past").Refusal)
	require.Equal(t, "date_too_late", s.extension("typo").Refusal)

	s.paddle.ChangeErr = nil
	require.NoError(t, s.ApplyTrialExtensions(t.Context()))
	require.False(t, s.extension("good").AppliedAt.IsZero())
	require.JSONEq(t, `{"next_billed_at":"2027-01-26T12:00:00Z","proration_billing_mode":"do_not_bill"}`, sent(t, s.paddle.Updated))
	require.True(t, until.Equal(s.stored().CurrentPeriodEnd), "the new date shows at once")

	s.paddle.Updated = nil
	require.NoError(t, s.ApplyTrialExtensions(t.Context()))
	require.Nil(t, s.paddle.Updated, "a request is carried out once")

	s.set("status", "active")
	ask("late", "org-1", subscription.ID, until)
	require.NoError(t, s.ApplyTrialExtensions(t.Context()))
	require.Equal(t, "not_trialing", s.extension("late").Refusal)
}
