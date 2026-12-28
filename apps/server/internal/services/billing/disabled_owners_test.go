package billing

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	paddle "github.com/PaddleHQ/paddle-go-sdk/v5"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/disabledaccounts/disabledtest"
	"github.com/openpost/backend/internal/services/notifications"
	"github.com/openpost/backend/internal/userlanguage"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

type letterBox struct {
	sent map[string][]notifications.AccountDisabledFacts
	err  error
}

func (b *letterBox) TellAccountDisabled(_ context.Context, _ bun.Tx, userID string, facts notifications.AccountDisabledFacts) error {
	if b.err != nil {
		return b.err
	}
	if b.sent == nil {
		b.sent = map[string][]notifications.AccountDisabledFacts{}
	}
	b.sent[userID] = append(b.sent[userID], facts)
	return nil
}

func (s *shop) disable(disabled bool) {
	s.t.Helper()
	disabledtest.Set(s.t, s.db, "owner", disabled)
}

// aMinuteLater is the server's next look.
func (s *shop) aMinuteLater(letters *letterBox) {
	s.t.Helper()
	s.clock = s.clock.Add(time.Minute)
	require.NoError(s.t, s.FollowDisabledAccounts(s.t.Context(), letters))
}

func (s *shop) disabledPlans() []models.DisabledAccountPlan {
	s.t.Helper()
	var plans []models.DisabledAccountPlan
	require.NoError(s.t, s.db.NewSelect().Model(&plans).Scan(s.t.Context()))
	return plans
}

func TestAPlanStopsWithItsOwnerAndGoesOnWhenTheyAreBack(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.subscribe("founder")
	letters := &letterBox{}
	s.aMinuteLater(letters)
	require.Empty(t, s.paddle.Canceled)
	require.Empty(t, letters.sent)

	s.disable(true)
	for range 3 {
		s.aMinuteLater(letters)
	}
	require.Len(t, s.paddle.Canceled, 1, "asked once")
	require.Equal(t, paddle.EffectiveFromNextBillingPeriod, *s.paddle.Canceled[0].EffectiveFrom, "the trial is not charged for")
	require.True(t, s.stored().CancelAtPeriodEnd)
	require.Equal(t, "trialing", s.stored().Status)
	require.Empty(t, s.paddle.Refunded, "nothing is paid back by itself")
	plans := s.disabledPlans()
	require.Len(t, plans, 1)
	require.False(t, plans[0].StoppedAt.IsZero())
	require.Empty(t, plans[0].LastError)
	letter := notifications.AccountDisabledFacts{Reason: disabledtest.Reason, Held: true, PlanStopped: true}
	require.Equal(t, []notifications.AccountDisabledFacts{letter}, letters.sent["owner"], "one letter")

	s.disable(false)
	s.paddle.Updated = nil
	s.aMinuteLater(letters)
	require.JSONEq(t, `{"scheduled_change":null}`, sent(t, s.paddle.Updated))
	require.False(t, s.stored().CancelAtPeriodEnd)
	require.Empty(t, s.disabledPlans())
	s.paddle.Updated = nil
	s.aMinuteLater(letters)
	require.Nil(t, s.paddle.Updated)
	require.Len(t, letters.sent["owner"], 1)

	// Off once more is a new occasion.
	s.disable(true)
	s.aMinuteLater(letters)
	require.Len(t, s.paddle.Canceled, 2)
	require.Len(t, letters.sent["owner"], 2)
}

// The back office sees what the payment provider did not do, and the server
// goes on asking. The letter does not promise what is not true yet.
func TestAPaymentProviderThatDoesNotAnswerIsAskedAgain(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	subscription := s.subscribe("founder")
	letters := &letterBox{}
	s.disable(true)
	s.paddle.ChangeErr = errors.New("connection reset")
	s.aMinuteLater(letters)
	plan := s.disabledPlans()[0]
	require.True(t, plan.StoppedAt.IsZero())
	require.Equal(t, 1, plan.Attempts)
	require.Contains(t, plan.LastError, "stop: ")
	require.Contains(t, plan.LastError, "connection reset")
	require.True(t, s.clock.Add(time.Minute).Equal(plan.RetryAt))
	require.Empty(t, letters.sent)

	s.aMinuteLater(letters)
	s.aMinuteLater(letters)
	require.Len(t, s.paddle.Canceled, 2, "the second wait is two minutes")
	s.clock = s.clock.Add(24 * time.Hour)
	for range 20 {
		s.aMinuteLater(letters)
	}
	require.LessOrEqual(t, s.disabledPlans()[0].RetryAt.Sub(s.clock), 10*time.Minute, "never left alone for long")

	// The back office need not wait for that: it asks for a try now.
	s.paddle.ChangeErr = nil
	_, err := s.db.NewUpdate().Model((*models.DisabledAccountPlan)(nil)).Set("retry_at = NULL").Where("organization_id = 'org-1'").Exec(t.Context())
	require.NoError(t, err)
	s.aMinuteLater(letters)
	plan = s.disabledPlans()[0]
	require.False(t, plan.StoppedAt.IsZero())
	require.Zero(t, plan.Attempts)
	require.Empty(t, plan.LastError)
	require.Len(t, letters.sent["owner"], 1)

	s.paddle.ChangeErr = errors.New("connection reset")
	s.disable(false)
	s.aMinuteLater(letters)
	require.Contains(t, s.disabledPlans()[0].LastError, "renew: ")
	require.True(t, s.stored().CancelAtPeriodEnd)
	s.paddle.ChangeErr = nil
	s.aMinuteLater(letters)
	require.False(t, s.stored().CancelAtPeriodEnd)
	require.Empty(t, s.disabledPlans())

	// Paddle canceled, but its answer was lost and the owner is back.
	s.paddle.ChangeErr = errors.New("timeout")
	s.disable(true)
	s.aMinuteLater(letters)
	s.paddle.ChangeErr = nil
	from := paddle.EffectiveFromNextBillingPeriod
	_, err = s.paddle.CancelSubscription(t.Context(), &paddle.CancelSubscriptionRequest{SubscriptionID: subscription.ID, EffectiveFrom: &from})
	require.NoError(t, err)
	require.False(t, s.stored().CancelAtPeriodEnd)
	s.disable(false)
	s.aMinuteLater(letters)
	require.Nil(t, s.paddle.Subscriptions[subscription.ID].ScheduledChange)
	require.Empty(t, s.disabledPlans())
}

func TestAPlanThatEndedMeanwhileStaysEnded(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	subscription := s.subscribe("founder")
	letters := &letterBox{}
	s.disable(true)
	s.aMinuteLater(letters)
	_, err := s.provider.Cancel(t.Context(), subscription.ID, true)
	require.NoError(t, err)
	require.NoError(t, s.reload(subscription.ID))
	book := &noticeBook{}
	require.NoError(t, s.TellAboutPlans(t.Context(), book))
	require.Empty(t, book.told, "nobody is asked to choose a plan while they cannot sign in")

	s.paddle.Updated = nil
	s.disable(false)
	s.aMinuteLater(letters)
	require.Nil(t, s.paddle.Updated)
	require.Equal(t, "canceled", s.stored().Status)
	require.Empty(t, s.disabledPlans())
	require.NoError(t, s.TellAboutPlans(t.Context(), book))
	require.Len(t, book.told, 1, "now they hear that it ended")
	require.Equal(t, notifications.PlanNoticeEnded, book.told[0].Kind)
}

// The plan ended at Paddle, and the news is still on its way.
func TestAPlanThatEndedAtPaddleIsNotAskedForAgain(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	subscription := s.subscribe("founder")
	_, err := s.provider.Cancel(t.Context(), subscription.ID, true)
	require.NoError(t, err)
	require.Equal(t, "trialing", s.stored().Status)
	s.paddle.Canceled = nil
	letters := &letterBox{}
	s.disable(true)
	s.aMinuteLater(letters)
	s.aMinuteLater(letters)
	require.Equal(t, "canceled", s.stored().Status)
	require.Empty(t, s.paddle.Canceled)
	require.Len(t, letters.sent["owner"], 1)
}

func TestWhatTheCustomerCanceledStaysCanceled(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.subscribe("founder")
	_, err := s.CancelPlan(t.Context(), "org-1", false)
	require.NoError(t, err)
	letters := &letterBox{}
	s.disable(true)
	s.aMinuteLater(letters)
	require.Len(t, s.paddle.Canceled, 1)
	require.Equal(t, []notifications.AccountDisabledFacts{{Reason: disabledtest.Reason, Held: true, PlanStopped: true}}, letters.sent["owner"])
	s.disable(false)
	s.aMinuteLater(letters)
	require.True(t, s.stored().CancelAtPeriodEnd)
}

// The customer canceled on Paddle's own page a moment before the account was
// disabled. That is theirs to take back, whether or not Paddle answers at once.
func TestTheCustomersOwnCancellationIsNotMistakenForOurs(t *testing.T) {
	t.Parallel()
	for name, silentFor := range map[string]int{"the news is still on its way": 0, "and Paddle does not answer at first": 2} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newShop(t)
			subscription := s.subscribe("founder")
			from := paddle.EffectiveFromNextBillingPeriod
			_, err := s.paddle.CancelSubscription(t.Context(), &paddle.CancelSubscriptionRequest{SubscriptionID: subscription.ID, EffectiveFrom: &from})
			require.NoError(t, err)
			canceled := s.paddle.Subscriptions[subscription.ID]
			require.False(t, s.stored().CancelAtPeriodEnd)
			letters := &letterBox{}
			s.disable(true)
			delete(s.paddle.Subscriptions, subscription.ID)
			for range silentFor {
				s.aMinuteLater(letters)
				require.Contains(t, s.disabledPlans()[0].LastError, "stop: ")
				require.Empty(t, letters.sent)
			}
			s.paddle.Subscriptions[subscription.ID] = canceled
			s.clock = s.clock.Add(10 * time.Minute)
			s.aMinuteLater(letters)
			require.True(t, s.stored().CancelAtPeriodEnd)
			require.Len(t, s.paddle.Canceled, 1, "their own")
			require.Empty(t, s.disabledPlans())
			require.Equal(t, []notifications.AccountDisabledFacts{{Reason: disabledtest.Reason, Held: true, PlanStopped: true}}, letters.sent["owner"])

			s.disable(false)
			s.aMinuteLater(letters)
			require.NotNil(t, s.paddle.Subscriptions[subscription.ID].ScheduledChange, "they are not charged again")
		})
	}
}

// Paddle was never asked for anything, so there is nothing to take back.
func TestAnOwnerWhoIsBackBeforePaddleAnsweredChangesNothing(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	subscription := s.subscribe("founder")
	letters := &letterBox{}
	running := s.paddle.Subscriptions[subscription.ID]
	delete(s.paddle.Subscriptions, subscription.ID)
	s.disable(true)
	s.aMinuteLater(letters)
	require.Len(t, s.disabledPlans(), 1)
	s.paddle.Subscriptions[subscription.ID] = running
	s.paddle.Updated = nil
	s.disable(false)
	s.aMinuteLater(letters)
	s.aMinuteLater(letters)
	require.Empty(t, s.disabledPlans())
	require.Empty(t, s.paddle.Canceled)
	require.Nil(t, s.paddle.Updated)
	require.Empty(t, letters.sent)
}

// Somebody pays an open order after the account was disabled.
func TestAnOrderPaidAfterDisablingIsStoppedToo(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	order := s.checkout("founder", "monthly")
	letters := &letterBox{}
	s.disable(true)
	s.aMinuteLater(letters)
	require.Len(t, letters.sent["owner"], 1)
	subscription := s.paddle.Pay(order.TransactionID)
	require.NoError(t, s.reload(subscription.ID))
	s.aMinuteLater(letters)
	require.True(t, s.stored().CancelAtPeriodEnd)
	require.Len(t, letters.sent["owner"], 1)
}

// Paddle goes on collecting an unpaid bill until the plan ends.
func TestAnUnpaidPlanOfADisabledOwnerEndsNow(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	late := *s.subscribe("founder")
	_, err := s.CancelPlan(t.Context(), "org-1", false)
	require.NoError(t, err)
	late.Status, late.ScheduledChange = paddle.SubscriptionStatusPastDue, s.paddle.Subscriptions[late.ID].ScheduledChange
	s.clock = s.clock.Add(time.Minute)
	s.paddle.Touch(&late)
	require.NoError(t, s.reload(late.ID))
	s.paddle.Canceled = nil
	letters := &letterBox{}
	s.disable(true)
	s.aMinuteLater(letters)
	s.aMinuteLater(letters)
	require.Len(t, s.paddle.Canceled, 1)
	require.Equal(t, paddle.EffectiveFromImmediately, *s.paddle.Canceled[0].EffectiveFrom)
	require.Equal(t, "canceled", s.stored().Status)
	require.Equal(t, []notifications.AccountDisabledFacts{{Reason: disabledtest.Reason, Held: true, PlanStopped: true}}, letters.sent["owner"])
}

func TestATeamWithAnotherOwnerGoesOnPaying(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.subscribe("founder")
	insert(t, s.db, &models.OrganizationMember{OrganizationID: "org-1", UserID: "user-1", Role: models.OrganizationRoleOwner})
	letters := &letterBox{}
	s.disable(true)
	s.aMinuteLater(letters)
	require.Empty(t, s.paddle.Canceled)
	require.Equal(t, map[string][]notifications.AccountDisabledFacts{"owner": {{Reason: disabledtest.Reason}}}, letters.sent)
}

func TestAPlanBoughtOnAPhoneIsLeftToItsBuyer(t *testing.T) {
	t.Parallel()
	for provider, facts := range map[string]notifications.AccountDisabledFacts{
		models.BillingProviderAppStore:   {Reason: disabledtest.Reason, Held: true, BoughtInAppStore: true},
		models.BillingProviderGooglePlay: {Reason: disabledtest.Reason, Held: true, BoughtInGooglePlay: true},
		models.BillingProviderAdmin:      {Reason: disabledtest.Reason, Held: true},
	} {
		s := newShop(t)
		s.subscribe("founder")
		s.set("provider", provider)
		if provider == models.BillingProviderGooglePlay {
			s.set("status", subscriptionPaused) // It charges again by itself.
		}
		letters := &letterBox{err: errors.New("the mail queue is full")}
		s.disable(true)
		require.Error(t, s.FollowDisabledAccounts(t.Context(), letters))
		letters.err = nil
		s.aMinuteLater(letters)
		require.Equal(t, []notifications.AccountDisabledFacts{facts}, letters.sent["owner"], provider)
		require.Empty(t, s.paddle.Canceled)
		require.Empty(t, s.disabledPlans())
	}
}

// The letter goes out although the account is disabled, and links nowhere.
func TestTheLetterIsQueuedInTheReadersLanguage(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.subscribe("founder")
	require.NoError(t, userlanguage.Remember(t.Context(), s.db, "owner", "zh", s.clock))
	mails := notifications.NewService(s.db, notifications.Options{EmailDelivery: noMail{}, PublicURL: "https://app.example"})
	s.disable(true)
	for range 2 {
		require.NoError(t, s.FollowDisabledAccounts(t.Context(), mails))
	}
	var payloads []string
	require.NoError(t, s.db.NewSelect().Model((*models.Job)(nil)).Column("payload").
		Where("type = ?", notifications.JobTypeEmailDelivery).Scan(t.Context(), &payloads))
	require.Len(t, payloads, 1)
	var mail map[string]any
	require.NoError(t, json.Unmarshal([]byte(payloads[0]), &mail))
	require.Equal(t, "owner", mail["user_id"])
	require.Equal(t, notifications.EmailClassificationRequired, mail["classification"])
	require.Equal(t, "你的 PostCC 账号已停用", mail["title"])
	require.Equal(t, "你的 PostCC 账号已经停用，暂时不能登录。你的作品、草稿和数据都还保留着。\n\n停用的原因是滥用或垃圾内容，这是服务条款不允许的。\n\n停用期间，排好的作品不会发出。\n\n你的套餐不会再续费，也不会再扣款。\n\n要取回你的数据，回信给 support@getpostcc.com，30 天内有效。\n\n如果有疑问，或者认为这是弄错了，也请写信到这个邮箱。", mail["body"])
	require.Empty(t, mail["href"])
}
