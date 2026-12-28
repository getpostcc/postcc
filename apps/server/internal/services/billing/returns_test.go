package billing

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	paddle "github.com/PaddleHQ/paddle-go-sdk/v5"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/notifications"
	"github.com/stretchr/testify/require"
)

func (s *shop) owed() []models.BillingReturn {
	s.t.Helper()
	var owed []models.BillingReturn
	require.NoError(s.t, s.db.NewSelect().Model(&owed).OrderExpr("created_at ASC, provider_subscription_id ASC").Scan(s.t.Context()))
	return owed
}

type operators struct {
	told []notifications.OperatorNotice
}

func (o *operators) TellOperators(_ context.Context, notice notifications.OperatorNotice) error {
	o.told = append(o.told, notice)
	return nil
}

// Two pages, two payments. The first is the plan. The second ends at once, all
// of its money goes back, the books show both, and the page says so instead of
// asking the customer to pay again.
func TestASecondPlanIsEndedAndPaidBackByItself(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.trialUsed()
	second := s.checkout("team", "annual")
	require.Equal(t, 390, second.DueTodayUSD)
	first := s.subscribe("founder")
	require.Equal(t, paddle.TransactionStatusCanceled, s.paddle.Transactions[second.TransactionID].Status,
		"the plan that runs takes back what is open in another tab")

	extra := s.paddle.PayAnyway(second.TransactionID)
	confirmed, err := s.ConfirmCheckout(t.Context(), second.ID, "owner")
	require.NoError(t, err)
	require.Equal(t, "failed", confirmed.Status)
	require.Equal(t, "second_plan", confirmed.Refused)
	require.True(t, confirmed.PaidBack)
	require.Equal(t, first.ID, s.stored().ProviderSubscriptionID)

	// Every notice of Paddle's about it, and the server's own round, change
	// nothing any more.
	require.NoError(t, s.reload(extra.ID))
	require.NoError(t, s.event("transaction.completed", `{"id":"`+second.TransactionID+`"}`))
	require.NoError(t, s.SettleReturns(t.Context(), nil))
	require.NoError(t, s.event("adjustment.updated", refundNotice("adj_1", second.TransactionID, "full", "approved")))
	require.Len(t, s.paddle.Canceled, 1)
	require.Equal(t, extra.ID, s.paddle.Canceled[0].SubscriptionID)
	require.Equal(t, paddle.EffectiveFromImmediately, *s.paddle.Canceled[0].EffectiveFrom)
	require.Len(t, s.paddle.Refunded, 1)
	require.Equal(t, second.TransactionID, s.paddle.Refunded[0].TransactionID)
	require.Equal(t, paddle.AdjustmentTypeFull, *s.paddle.Refunded[0].Type)
	require.Equal(t, first.ID, s.stored().ProviderSubscriptionID)
	require.Equal(t, "active", s.stored().Status)
	require.Len(t, s.books(), 2, "what came in and what went back")
	require.False(t, s.owed()[0].SettledAt.IsZero())
}

// The trial is given once, also to somebody who opened several checkouts while
// it was still on offer.
func TestCheckoutsOpenedInAdvanceGiveOneTrial(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	insert(t, s.db, &models.Organization{ID: "org-2", Name: "Second", CreatedByID: "owner", CreatedAt: s.clock, UpdatedAt: s.clock})
	first, later := s.checkout("agency", "monthly"), s.checkout("agency", "monthly")
	elsewhere, err := s.CreateCheckout(t.Context(), CreateCheckoutInput{
		OrganizationID: "org-2", UserID: "owner", CustomerEmail: "owner@example.com", PlanID: "agency", BillingPeriod: "monthly",
	})
	require.NoError(t, err)
	require.Equal(t, 14, elsewhere.TrialDays)

	subscription := s.paddle.Pay(first.TransactionID)
	_, err = s.ConfirmCheckout(t.Context(), first.ID, "owner")
	require.NoError(t, err)
	_, err = s.provider.Cancel(t.Context(), subscription.ID, true)
	require.NoError(t, err)
	require.NoError(t, s.reload(subscription.ID))
	require.Equal(t, "canceled", s.stored().Status)

	for _, order := range []CheckoutResult{later, elsewhere} {
		s.clock = s.clock.Add(24 * time.Hour)
		again := s.paddle.PayAnyway(order.TransactionID)
		confirmed, err := s.ConfirmCheckout(t.Context(), order.ID, "owner")
		require.NoError(t, err)
		require.Equal(t, "failed", confirmed.Status)
		require.Equal(t, "trial_used", confirmed.Refused)
		require.False(t, confirmed.PaidBack)
		require.Equal(t, paddle.SubscriptionStatusCanceled, s.paddle.Subscriptions[again.ID].Status)
		require.Equal(t, "canceled", s.stored().Status)
	}
	require.Empty(t, s.paddle.Refunded, "a trial has taken no money")
}

// One person pays for two organizations in the same moment.
func TestTwoTrialsAtTheSameMomentAreOne(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	insert(t, s.db, &models.Organization{ID: "org-2", Name: "Second", CreatedByID: "owner", CreatedAt: s.clock, UpdatedAt: s.clock})
	states := make([]SubscriptionState, 0, 2)
	for _, organizationID := range []string{"org-1", "org-2"} {
		order, err := s.CreateCheckout(t.Context(), CreateCheckoutInput{
			OrganizationID: organizationID, UserID: "owner", CustomerEmail: "owner@example.com", PlanID: "founder", BillingPeriod: "monthly",
		})
		require.NoError(t, err)
		state, err := s.provider.Subscription(t.Context(), s.paddle.Pay(order.TransactionID).ID)
		require.NoError(t, err)
		states = append(states, state)
	}
	// Both have read that nobody had a trial before either writes.
	var both sync.WaitGroup
	both.Add(len(states))
	s.beforeSubscriptionApply = func() { both.Done(); both.Wait() }
	failures := make(chan error, len(states))
	for _, state := range states {
		go func() { failures <- s.applySubscription(t.Context(), state) }()
	}
	for range states {
		require.NoError(t, <-failures)
	}
	trials, err := s.db.NewSelect().Model((*models.BillingSubscription)(nil)).Where("status = 'trialing'").Count(t.Context())
	require.NoError(t, err)
	require.EqualValues(t, 1, trials)
	require.Len(t, s.owed(), 1)
}

// Two orders of one checkout are paid. The first keeps the plan, the other one
// ends, and its payment is in the books before it goes back.
func TestACheckoutThatIsPaidTwiceKeepsOneSubscription(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	order := s.checkout("team", "monthly")
	s.trialUsed()
	again, err := s.ResumeCheckout(t.Context(), order.ID, "owner", "owner@example.com")
	require.NoError(t, err)
	kept := s.paddle.Pay(again.TransactionID)
	_, err = s.ConfirmCheckout(t.Context(), order.ID, "owner")
	require.NoError(t, err)

	s.paddle.Transactions[order.TransactionID].Items[0].Price = *s.paddle.Price("pri_team:monthly")
	extra := s.paddle.PayAnyway(order.TransactionID)
	require.NoError(t, s.event("transaction.completed", `{"id":"`+order.TransactionID+`"}`))
	require.Equal(t, paddle.SubscriptionStatusCanceled, s.paddle.Subscriptions[extra.ID].Status)
	require.Len(t, s.paddle.Refunded, 1)
	require.Equal(t, order.TransactionID, s.paddle.Refunded[0].TransactionID)
	require.Len(t, s.books(), 1)

	require.Equal(t, paddle.SubscriptionStatusActive, s.paddle.Subscriptions[kept.ID].Status)
	require.NoError(t, s.reload(kept.ID))
	require.Equal(t, kept.ID, s.stored().ProviderSubscriptionID)
	require.Equal(t, "active", s.stored().Status)
	confirmed, err := s.ConfirmCheckout(t.Context(), order.ID, "owner")
	require.NoError(t, err)
	require.Equal(t, "success", confirmed.Status, "the page still answers for the plan that runs")
}

// The old order was paid in the moment the checkout wants a new one.
func TestAnOrderThatWasPaidIsNotReplaced(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	order := s.checkout("team", "monthly")
	paid := s.paddle.Pay(order.TransactionID)
	for _, price := range s.paddle.Prices {
		if price.ID == "pri_team:monthly:trial" {
			price.ID += "_new"
		}
	}
	s.clock = s.clock.Add(2 * time.Hour)
	_, err := s.ResumeCheckout(t.Context(), order.ID, "owner", "owner@example.com")
	var refusal *CheckoutError
	require.ErrorAs(t, err, &refusal)
	require.Equal(t, CheckoutClosed, refusal.Problem)
	require.Len(t, s.paddle.Transactions, 1, "no second order was opened")
	require.Equal(t, paid.ID, s.stored().ProviderSubscriptionID)
}

// Paddle does not answer, or has not finished the payment. Nothing counts as
// done until the subscription has ended and the money goes back; after half an
// hour the operators hear of it, once.
func TestAReturnIsTriedUntilBothHalvesAreDone(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.trialUsed()
	second := s.checkout("team", "monthly")
	s.subscribe("founder")
	s.paddle.RefundErr = errors.New("503")
	extra := s.paddle.PayAnyway(second.TransactionID)
	require.NoError(t, s.reload(extra.ID), "it is noted, so the notice is dealt with")
	require.Equal(t, paddle.SubscriptionStatusCanceled, s.paddle.Subscriptions[extra.ID].Status)
	require.True(t, s.owed()[0].SettledAt.IsZero())
	require.Contains(t, s.owed()[0].LastError, "503")

	var told operators
	require.NoError(t, s.SettleReturns(t.Context(), &told), "it is not due again yet")
	require.Equal(t, 1, s.owed()[0].Attempts)
	for range 5 {
		s.clock = s.owed()[0].NextAttemptAt
		require.Error(t, s.SettleReturns(t.Context(), &told))
	}
	require.Len(t, told.told, 1)
	require.Contains(t, told.told[0].Body, extra.ID)
	require.Less(t, s.clock.Sub(s.owed()[0].CreatedAt), time.Hour)

	s.paddle.RefundErr = nil
	s.clock = s.owed()[0].NextAttemptAt
	require.NoError(t, s.SettleReturns(t.Context(), &told))
	require.False(t, s.owed()[0].SettledAt.IsZero())
	require.Len(t, s.paddle.Refunded, 1)
	require.Len(t, told.told, 1)
	s.clock = s.clock.AddDate(0, 0, 1)
	require.NoError(t, s.SettleReturns(t.Context(), &told))
	require.Len(t, s.paddle.Refunded, 1, "done is done")
}

// Paddle refunds a payment only once it is completed, and lists it a moment
// after it was made.
func TestAPaymentThatIsNotReadyYetIsPaidBackLater(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.trialUsed()
	second := s.checkout("team", "monthly")
	s.subscribe("founder")
	extra := s.paddle.PayAnyway(second.TransactionID)
	transaction := s.paddle.Transactions[second.TransactionID]
	subscriptionID := transaction.SubscriptionID
	transaction.Status, transaction.SubscriptionID = paddle.TransactionStatusPaid, nil
	require.NoError(t, s.reload(extra.ID))
	require.True(t, s.owed()[0].SettledAt.IsZero(), "no payment is listed yet")

	transaction.SubscriptionID = subscriptionID
	s.clock = s.owed()[0].NextAttemptAt
	require.ErrorIs(t, s.SettleReturns(t.Context(), nil), errPaymentNotReady)
	require.Empty(t, s.paddle.Refunded)

	transaction.Status = paddle.TransactionStatusCompleted
	s.clock = s.owed()[0].NextAttemptAt
	require.NoError(t, s.SettleReturns(t.Context(), nil))
	require.Len(t, s.paddle.Refunded, 1)
}

// Paddle can turn a refund down. Asking again by itself would only be turned
// down again, so a person has to look.
func TestARefundThatIsTurnedDownGoesToTheOperators(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.trialUsed()
	second := s.checkout("team", "monthly")
	s.subscribe("founder")
	extra := s.paddle.PayAnyway(second.TransactionID)
	require.NoError(t, s.reload(extra.ID))
	require.False(t, s.owed()[0].SettledAt.IsZero())

	notice := refundNotice("adj_1", second.TransactionID, "full", "rejected")
	require.NoError(t, s.event("adjustment.updated", strings.Replace(notice, "{", `{"subscription_id":"`+extra.ID+`",`, 1)))
	var told operators
	for range 3 {
		s.clock = s.clock.Add(24 * time.Hour)
		require.NoError(t, s.SettleReturns(t.Context(), &told))
	}
	require.Len(t, told.told, 1)
	require.Contains(t, told.told[0].Body, extra.ID)
	require.Len(t, s.paddle.Refunded, 1)
}

// The customer pays and the operator gives a plan before the payment is heard
// of. What is paid for has to be known here, or Paddle goes on charging for
// nothing.
func TestAPaymentIsNotLostBehindAGift(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	order := s.checkout("founder", "monthly")
	paid := s.paddle.Pay(order.TransactionID)
	s.clock = s.clock.Add(time.Minute)
	require.NoError(t, UpsertAdminSubscription(t.Context(), s.db, "org-1", GiftedPlanID, s.clock))
	require.NoError(t, s.reload(paid.ID))
	require.Equal(t, "paddle", s.stored().Provider)
	require.Equal(t, paid.ID, s.stored().ProviderSubscriptionID)
	confirmed, err := s.ConfirmCheckout(t.Context(), order.ID, "owner")
	require.NoError(t, err)
	require.Equal(t, "success", confirmed.Status)
}

// The organization is gone when its order is paid.
func TestAnOrderPaidAfterItsOrganizationIsGoneIsPaidBack(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.trialUsed()
	order := s.checkout("team", "monthly")
	insert(t, s.db, &models.BillingCheckoutCancellation{
		CheckoutAttemptID: order.ID, OrganizationID: "org-1", Provider: ProviderPaddle, CanceledAt: s.clock,
	})
	_, err := s.db.NewDelete().Model((*models.Organization)(nil)).Where("id = 'org-1'").Exec(t.Context())
	require.NoError(t, err)

	late := s.paddle.Pay(order.TransactionID)
	require.NoError(t, s.event("transaction.completed", `{"id":"`+order.TransactionID+`"}`))
	require.Equal(t, paddle.SubscriptionStatusCanceled, s.paddle.Subscriptions[late.ID].Status)
	require.Len(t, s.paddle.Refunded, 1)
	require.Len(t, s.books(), 1)
	require.Equal(t, "checkout_canceled", s.owed()[0].Reason)
}

// The operators are the administrators of the server. They get a mail each.
func TestTheOperatorsGetAMail(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	_, err := s.db.NewUpdate().Model((*models.User)(nil)).Set("is_admin = TRUE").Where("id = 'user-1'").Exec(t.Context())
	require.NoError(t, err)
	insert(t, s.db, &models.BillingReturn{
		ProviderSubscriptionID: "sub_1", Provider: ProviderPaddle, OrganizationID: "org-1", Reason: "second_plan", Charged: true,
		CreatedAt: s.clock, Attempts: returnAttemptsAlone, NextAttemptAt: s.clock.Add(time.Hour), LastError: "Paddle answered 503",
	})
	mails := notifications.NewService(s.db, notifications.Options{EmailDelivery: noMail{}, PublicURL: "https://app.example"})
	for range 2 {
		require.NoError(t, s.SettleReturns(t.Context(), mails))
	}
	var payloads []string
	require.NoError(t, s.db.NewSelect().Model((*models.Job)(nil)).Column("payload").
		Where("type = ?", notifications.JobTypeEmailDelivery).Scan(t.Context(), &payloads))
	require.Len(t, payloads, 1)
	require.Contains(t, payloads[0], `"user_id": "user-1"`)
	require.Contains(t, payloads[0], "sub_1")
}

// The refund fails for half an hour and the operators hear of it. It works in
// the end, and then Paddle turns it down: that is a second mail.
func TestTheOperatorsHearAgainWhenTheRefundIsTurnedDown(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	_, err := s.db.NewUpdate().Model((*models.User)(nil)).Set("is_admin = TRUE").Where("id = 'user-1'").Exec(t.Context())
	require.NoError(t, err)
	s.trialUsed()
	second := s.checkout("team", "monthly")
	s.subscribe("founder")
	s.paddle.RefundErr = errors.New("503")
	extra := s.paddle.PayAnyway(second.TransactionID)
	require.NoError(t, s.reload(extra.ID))
	mails := notifications.NewService(s.db, notifications.Options{EmailDelivery: noMail{}, PublicURL: "https://app.example"})
	sent := func() int {
		t.Helper()
		count, err := s.db.NewSelect().Model((*models.Job)(nil)).Where("type = ?", notifications.JobTypeEmailDelivery).Count(t.Context())
		require.NoError(t, err)
		return int(count)
	}
	for range returnAttemptsAlone {
		s.clock = s.owed()[0].NextAttemptAt
		require.Error(t, s.SettleReturns(t.Context(), mails))
	}
	s.paddle.RefundErr = nil
	s.clock = s.owed()[0].NextAttemptAt
	require.NoError(t, s.SettleReturns(t.Context(), mails))
	require.False(t, s.owed()[0].SettledAt.IsZero())
	require.Equal(t, 1, sent())

	notice := refundNotice("adj_1", second.TransactionID, "full", "rejected")
	require.NoError(t, s.event("adjustment.updated", strings.Replace(notice, "{", `{"subscription_id":"`+extra.ID+`",`, 1)))
	s.clock = s.clock.Add(time.Hour)
	require.NoError(t, s.SettleReturns(t.Context(), mails))
	require.Equal(t, 2, sent())
}

// Webhooks, the browser and the rounds of two servers in the same moment.
func TestHoweverManyHearOfItTheMoneyGoesBackOnce(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.trialUsed()
	second := s.checkout("team", "monthly")
	first := s.subscribe("founder")
	extra := s.paddle.PayAnyway(second.TransactionID)
	state, err := s.provider.Subscription(t.Context(), extra.ID)
	require.NoError(t, err)
	var group sync.WaitGroup
	for index := range 8 {
		group.Go(func() {
			if index%4 == 3 {
				_ = s.SettleReturns(t.Context(), nil)
				return
			}
			if err := s.applySubscription(t.Context(), state); err != nil {
				t.Errorf("applying the second subscription: %v", err)
			}
		})
	}
	group.Wait()
	require.Len(t, s.paddle.Refunded, 1)
	require.Len(t, s.paddle.Canceled, 1)
	require.Equal(t, first.ID, s.stored().ProviderSubscriptionID)
	require.Equal(t, "active", s.stored().Status)
}
