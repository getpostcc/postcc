package billing

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/appclient"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/milestones"
	"github.com/openpost/backend/internal/services/milestones/milestonestest"
	"github.com/stretchr/testify/require"
)

func TestTheStartOfATrialIsNotedOnce(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	fromTheWeb := appclient.NewContext(t.Context(), appclient.Client{Platform: appclient.Web})
	milestones.Expect(fromTheWeb, s.db, "owner", milestones.StartedTrial)

	order := s.checkout("founder", "monthly")
	require.Equal(t, "web ...", milestonestest.Of(t, s.db, "owner")["started_trial"], "opening the payment page starts no trial")
	subscription := s.paddle.Pay(order.TransactionID)
	_, err := s.ConfirmCheckout(t.Context(), order.ID, "owner")
	require.NoError(t, err)
	require.Equal(t, "web", milestonestest.Of(t, s.db, "owner")["started_trial"])
	noted := func() (at time.Time) {
		require.NoError(t, s.db.NewRaw("SELECT reached_at FROM user_milestones WHERE step = 'started_trial'").Scan(t.Context(), &at))
		return at
	}
	first := noted()

	// Paddle's own message about the same trial, and every later one, change nothing.
	require.NoError(t, s.reload(subscription.ID))
	require.NoError(t, s.reload(subscription.ID))
	require.Equal(t, first, noted())
}

func TestAPlanWithoutATrialIsNoStartOfOne(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	insert(t, s.db, &models.PlanTrial{OrganizationID: "org-1", MailboxKey: "used", StartedAt: s.clock})
	s.subscribe("founder")
	require.Equal(t, subscriptionActive, s.stored().Status)
	require.NotContains(t, milestonestest.Of(t, s.db, "owner"), "started_trial")
}
