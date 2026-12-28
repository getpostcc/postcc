package billing

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	paddle "github.com/PaddleHQ/paddle-go-sdk/v5"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/notifications"
	"github.com/openpost/backend/internal/userlanguage"
	"github.com/stretchr/testify/require"
)

type noticeBook struct {
	told []notifications.PlanNoticeFacts
	err  error
}

func (b *noticeBook) TellAboutPlan(_ context.Context, facts notifications.PlanNoticeFacts) error {
	b.told = append(b.told, facts)
	return b.err
}

// noMail stands for a server that can send mail. The tests read the mail that
// waits to be sent instead.
type noMail struct {
	notifications.EmailDeliveryPort
}

// nextPayment sets what Paddle says the first payment will be.
func (s *shop) nextPayment(subscriptionID, total string) {
	subscription := *s.paddle.Subscriptions[subscriptionID]
	subscription.NextTransaction = &paddle.NextTransaction{
		Details: paddle.TransactionDetailsPreview{Totals: paddle.TransactionTotals{GrandTotal: total, CurrencyCode: paddle.CurrencyCodeEUR}},
	}
	s.paddle.Subscriptions[subscriptionID] = &subscription
}

func TestPeopleHearOfTheFirstPaymentThreeDaysBefore(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	subscription := s.subscribe("founder")
	s.nextPayment(subscription.ID, "2280")
	start := s.clock
	book := &noticeBook{}
	tell := func() []notifications.PlanNoticeFacts {
		t.Helper()
		book.told = nil
		require.NoError(t, s.TellAboutPlans(t.Context(), book))
		return book.told
	}
	s.clock = start.AddDate(0, 0, 11).Add(-time.Minute)
	require.Empty(t, tell())
	s.clock = start.AddDate(0, 0, 11).Add(time.Minute)
	told := tell()
	require.Len(t, told, 1)
	require.Equal(t, notifications.PlanNoticeFacts{
		OrganizationID: "org-1", Kind: notifications.PlanNoticeTrialEnding, Period: told[0].Period,
		PlanName: "Starter", Amount: "EUR 22.80", ChargeAt: start.AddDate(0, 0, 14),
	}, told[0])

	// Somebody who canceled is not charged, so there is nothing to warn of.
	_, err := s.CancelPlan(t.Context(), "org-1", false)
	require.NoError(t, err)
	require.Empty(t, tell())
}

func TestPeopleHearThatAPaymentFailedAndThatAPlanEnded(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	subscription := s.subscribe("founder")
	insert(t, s.db, &models.Publication{
		ID: "waiting", WorkspaceID: "ws-1", CreatedByID: "owner", ContentProfile: models.ContentProfileShortText,
		Status: models.PublicationStatusScheduled, ActualRunAt: s.clock.AddDate(0, 1, 0),
	})
	mails := notifications.NewService(s.db, notifications.Options{EmailDelivery: noMail{}, PublicURL: "https://app.example"})
	require.NoError(t, userlanguage.Remember(t.Context(), s.db, "owner", "zh", s.clock))
	inbox := func() []models.UserNotification {
		t.Helper()
		var rows []models.UserNotification
		require.NoError(t, s.db.NewSelect().Model(&rows).OrderExpr("created_at ASC, id ASC").Scan(t.Context()))
		return rows
	}
	emails := func() []string {
		t.Helper()
		var payloads []string
		require.NoError(t, s.db.NewSelect().Model((*models.Job)(nil)).Column("payload").
			Where("type = ?", notifications.JobTypeEmailDelivery).OrderExpr("created_at ASC").Scan(t.Context(), &payloads))
		return payloads
	}

	s.clock = s.clock.AddDate(0, 0, 14)
	late := *s.paddle.Subscriptions[subscription.ID]
	late.Status = paddle.SubscriptionStatusPastDue
	s.paddle.Touch(&late)
	require.NoError(t, s.reload(subscription.ID))
	for range 3 {
		require.NoError(t, s.TellAboutPlans(t.Context(), mails))
	}
	require.Len(t, inbox(), 1, "one failure is told once")
	require.Equal(t, "套餐扣款没有成功", inbox()[0].Title)
	require.Contains(t, inbox()[0].Body, "有 1 条排好的作品在等。")
	require.Equal(t, "/settings?tab=plan&workspace_id=ws-1", inbox()[0].Href)
	require.Len(t, emails(), 1)
	var mail struct {
		UserID string `json:"user_id"`
		Title  string `json:"title"`
	}
	require.NoError(t, json.Unmarshal([]byte(emails()[0]), &mail))
	require.Equal(t, "owner", mail.UserID)
	require.Equal(t, "套餐扣款没有成功", mail.Title)

	s.clock = s.clock.AddDate(0, 0, 20)
	_, err := s.provider.Cancel(t.Context(), subscription.ID, true)
	require.NoError(t, err)
	require.NoError(t, s.reload(subscription.ID))
	for range 2 {
		require.NoError(t, s.TellAboutPlans(t.Context(), mails))
	}
	require.Len(t, inbox(), 2)
	require.Len(t, emails(), 2)
}

// A plan that was given ends no trial and fails no payment, so nobody is
// written to about it: not while it runs, and not when it is taken back.
func TestAGiftedPlanSendsNoMail(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	require.NoError(t, UpsertAdminSubscription(t.Context(), s.db, "org-1", "team", s.clock))
	book := &noticeBook{}
	for _, later := range []time.Time{s.clock, s.clock.AddDate(0, 0, 11), s.clock.AddDate(1, 0, 0), s.clock.AddDate(10, 0, -2)} {
		s.clock = later
		require.NoError(t, s.TellAboutPlans(t.Context(), book))
	}
	taken, err := RemoveAdminSubscription(t.Context(), s.db, "org-1")
	require.NoError(t, err)
	require.True(t, taken)
	require.NoError(t, s.TellAboutPlans(t.Context(), book))
	require.Empty(t, book.told)
}

func TestANoticeThatFailsIsTriedAgain(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.subscribe("founder")
	s.set("status", "past_due")
	s.set("past_due_since", s.clock)
	book := &noticeBook{err: errors.New("mail is down")}
	require.Error(t, s.TellAboutPlans(t.Context(), book))
	require.Error(t, s.TellAboutPlans(t.Context(), book))
	require.Len(t, book.told, 2)
	require.Equal(t, book.told[0].Period, book.told[1].Period)
}

// A webhook that never came must not leave a plan running that nobody pays.
func TestAPlanNothingWasHeardOfIsAskedAbout(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	subscription := s.subscribe("founder")
	s.clock = s.clock.AddDate(0, 0, 14).Add(30 * time.Minute)
	ended := *s.paddle.Subscriptions[subscription.ID]
	ended.Status = paddle.SubscriptionStatusCanceled
	s.paddle.Touch(&ended)
	require.NoError(t, s.RefreshOverduePlans(t.Context()))
	require.Equal(t, "trialing", s.stored().Status, "Paddle has an hour to report by itself")
	s.clock = s.clock.Add(time.Hour)
	require.NoError(t, s.RefreshOverduePlans(t.Context()))
	require.Equal(t, "canceled", s.stored().Status)
}

func TestAUsedTrialIsForgottenAYearAfterItsOrganizationIsGone(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	insert(t, s.db,
		&models.PlanTrial{OrganizationID: "org-gone", MailboxKey: "a", StartedAt: s.clock},
		&models.PlanTrial{OrganizationID: "org-1", MailboxKey: "b", StartedAt: s.clock},
	)
	left := func() int {
		count, err := s.db.NewSelect().Model((*models.PlanTrial)(nil)).Count(t.Context())
		require.NoError(t, err)
		return int(count)
	}
	s.clock = s.clock.AddDate(0, 0, 364)
	require.NoError(t, s.ForgetOldTrials(t.Context()))
	require.Equal(t, 2, left())
	s.clock = s.clock.AddDate(0, 0, 2)
	require.NoError(t, s.ForgetOldTrials(t.Context()))
	require.Equal(t, 1, left())
}
