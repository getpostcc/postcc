package billing

import (
	"testing"
	"time"

	paddle "github.com/PaddleHQ/paddle-go-sdk/v5"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/notifications"
	"github.com/openpost/backend/internal/userlanguage"
	"github.com/stretchr/testify/require"
)

// paidPlan is a plan whose first payment is in the books.
func (s *shop) paidPlan() *paddle.Subscription {
	s.t.Helper()
	s.trialUsed()
	order := s.checkout("founder", "monthly")
	subscription := s.paddle.Pay(order.TransactionID)
	require.NoError(s.t, s.event("transaction.completed", `{"id":"`+order.TransactionID+`"}`))
	require.Equal(s.t, "active", s.stored().Status)
	return subscription
}

// failPayment is Paddle not getting its money at the shop's time.
func (s *shop) failPayment(subscriptionID string) {
	s.t.Helper()
	late := *s.paddle.Subscriptions[subscriptionID]
	late.Status = paddle.SubscriptionStatusPastDue
	s.paddle.Touch(&late)
	require.NoError(s.t, s.event("subscription.past_due", `{"id":"`+subscriptionID+`"}`))
}

func (s *shop) standing() Standing {
	s.t.Helper()
	standing, err := StandingOf(s.t.Context(), s.db, "org-1", s.clock)
	require.NoError(s.t, err)
	return standing
}

// The renewal fails, and Paddle tries again every day. The three days run from
// the first failure; people hear of it when it fails and when posts begin to
// wait.
func TestAFailedRenewalStopsThePlanOnlyAfterThreeDays(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	subscription := s.paidPlan()
	s.clock = s.clock.AddDate(0, 1, 0)
	failed := s.clock
	book := &noticeBook{}
	kinds := func() []notifications.PlanNoticeKind {
		t.Helper()
		book.told = nil
		require.NoError(t, s.TellAboutPlans(t.Context(), book))
		kinds := make([]notifications.PlanNoticeKind, 0, len(book.told))
		for _, facts := range book.told {
			kinds = append(kinds, facts.Kind)
		}
		return kinds
	}

	for _, since := range []time.Duration{0, 24 * time.Hour, 48 * time.Hour, 72*time.Hour - time.Minute} {
		s.clock = failed.Add(since)
		s.failPayment(subscription.ID)
		standing := s.standing()
		require.Equal(t, PlanStatePastDue, standing.State)
		require.True(t, standing.CanPublish, "%s", since)
		require.True(t, failed.AddDate(0, 0, 3).Equal(standing.GraceEndsAt), "a later try starts nothing anew")
		require.Equal(t, []notifications.PlanNoticeKind{notifications.PlanNoticeRenewalFailed}, kinds())
		require.True(t, failed.AddDate(0, 0, 3).Equal(book.told[0].GraceEndsAt))
	}

	// Nothing happens at the end of the three days: it is only later.
	s.clock = failed.AddDate(0, 0, 3)
	require.False(t, s.standing().CanPublish)
	require.True(t, s.standing().GraceEndsAt.IsZero())
	require.Equal(t, []notifications.PlanNoticeKind{notifications.PlanNoticePaymentFailed}, kinds())

	// The payment succeeds, and the next failure gets its own three days.
	paid := *s.paddle.Subscriptions[subscription.ID]
	paid.Status = paddle.SubscriptionStatusActive
	s.paddle.Touch(&paid)
	require.NoError(t, s.reload(subscription.ID))
	require.Equal(t, PlanStateActive, s.standing().State)
	require.True(t, s.standing().CanPublish)
	s.clock = s.clock.AddDate(0, 1, 0)
	s.failPayment(subscription.ID)
	require.True(t, s.standing().CanPublish)
	require.True(t, s.clock.AddDate(0, 0, 3).Equal(s.standing().GraceEndsAt))
}

// Whether anything was ever paid counts, not what the plan was a moment ago.
func TestTheFirstPaymentAfterATrialHasNoGrace(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	subscription := s.subscribe("founder")
	s.clock = s.clock.AddDate(0, 0, 14)
	// Paddle says "active" for a moment before the payment fails.
	active := *s.paddle.Subscriptions[subscription.ID]
	active.Status = paddle.SubscriptionStatusActive
	s.paddle.Touch(&active)
	require.NoError(t, s.reload(subscription.ID))
	s.clock = s.clock.Add(time.Minute)
	s.failPayment(subscription.ID)
	require.Equal(t, PlanStatePastDue, s.standing().State)
	require.False(t, s.standing().CanPublish)
	book := &noticeBook{}
	require.NoError(t, s.TellAboutPlans(t.Context(), book))
	require.Len(t, book.told, 1)
	require.Equal(t, notifications.PlanNoticePaymentFailed, book.told[0].Kind)
}

// Canceling and giving the money back end the plan at once, three days or not.
func TestTheGraceCoversNeitherACancellationNorARefund(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*shop, *paddle.Subscription) error{
		"canceled here": func(s *shop, _ *paddle.Subscription) error {
			_, err := s.CancelPlan(s.t.Context(), "org-1", false)
			return err
		},
		"canceled at Paddle for later": func(s *shop, subscription *paddle.Subscription) error {
			if _, err := s.provider.Cancel(s.t.Context(), subscription.ID, false); err != nil {
				return err
			}
			return s.reload(subscription.ID)
		},
		"paid back": func(s *shop, _ *paddle.Subscription) error {
			_, err := s.RefundPayment(s.t.Context(), "txn_1", "", true)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newShop(t)
			subscription := s.paidPlan()
			s.clock = s.clock.AddDate(0, 1, 0)
			s.failPayment(subscription.ID)
			require.True(t, s.standing().CanPublish)
			s.clock = s.clock.Add(time.Hour)
			require.NoError(t, end(s, subscription))
			require.False(t, s.standing().CanPublish)
			require.True(t, s.standing().GraceEndsAt.IsZero())
		})
	}
}

// People read until when their posts go out, in their own language and in the
// time of their Workspace.
func TestTheMailAboutAFailedRenewalNamesTheHour(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	mails := notifications.NewService(s.db, notifications.Options{EmailDelivery: noMail{}, PublicURL: "https://app.example"})
	require.NoError(t, userlanguage.Remember(t.Context(), s.db, "owner", "zh", s.clock))
	_, err := s.db.NewUpdate().Model((*models.Workspace)(nil)).Set("timezone = 'Asia/Shanghai'").Where("id = 'ws-1'").Exec(t.Context())
	require.NoError(t, err)
	insert(t, s.db, &models.OrganizationMember{OrganizationID: "org-1", UserID: "user-1", Role: models.OrganizationRoleAdmin, CreatedAt: s.clock})
	subscription := s.paidPlan()
	s.clock = time.Date(2027, 1, 27, 20, 30, 0, 0, time.UTC)
	s.failPayment(subscription.ID)
	require.NoError(t, s.TellAboutPlans(t.Context(), mails))

	bodies := map[string]string{}
	var rows []models.UserNotification
	require.NoError(t, s.db.NewSelect().Model(&rows).Scan(t.Context()))
	for _, row := range rows {
		bodies[row.UserID] = row.Body
	}
	require.Equal(t, map[string]string{
		"owner":  "你的作品会照常发布到 2027 年 1 月 31 日 04:30。请在这之前到套餐页更换付款方式。过了这个时间，到点的作品会停下来等，直到付清为止。",
		"user-1": "Your posts go out as planned until 31 January 2027, 04:30. Update the payment method on the plan page by then. After that they wait until the payment is made.",
	}, bodies)
}
