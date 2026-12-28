package billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	paddle "github.com/PaddleHQ/paddle-go-sdk/v5"
	"github.com/openpost/backend/internal/models"
	"github.com/stretchr/testify/require"
)

func paddleSignature(secret string, now time.Time, body []byte) string {
	timestamp := fmt.Sprintf("%d", now.Unix())
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(timestamp + ":" + string(body)))
	return "ts=" + timestamp + ";h1=" + hex.EncodeToString(mac.Sum(nil))
}

func TestAcceptPaddleWebhookQueuesSupportedEventOnce(t *testing.T) {
	t.Parallel()
	db := newBillingTestDB(t)
	secret := "pdl_webhook_secret"
	service := NewService(db, secret)
	body := []byte(`{"event_id":"evt_1","event_type":"subscription.updated","occurred_at":"2026-08-05T12:00:00Z","data":{"id":"sub_1"}}`)
	signature := paddleSignature(secret, time.Now(), body)

	first, err := service.AcceptPaddleWebhook(context.Background(), body, signature)
	require.NoError(t, err)
	require.False(t, first.Duplicate)
	second, err := service.AcceptPaddleWebhook(context.Background(), body, signature)
	require.NoError(t, err)
	require.True(t, second.Duplicate)

	var count int
	require.NoError(t, db.NewSelect().ColumnExpr("COUNT(*)").TableExpr("jobs").Where("type = ?", JobTypeWebhook).Scan(context.Background(), &count))
	require.Equal(t, 1, count)
	var event models.BillingWebhookEvent
	require.NoError(t, db.NewSelect().Model(&event).Where("event_id = ?", "evt_1").Scan(context.Background()))
	require.Equal(t, time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC), event.OccurredAt.UTC())
}

func (s *shop) books() []models.BillingPayment {
	s.t.Helper()
	var payments []models.BillingPayment
	require.NoError(s.t, s.db.NewSelect().Model(&payments).OrderExpr("paid_at ASC, id ASC").Scan(s.t.Context()))
	return payments
}

// A renewal is written into the books once, without tax and with Paddle's fee,
// however often Paddle reports it. The zero a trial starts with is not.
func TestPaymentsAreWrittenDownOnceWithoutTax(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	order := s.checkout("team", "annual")
	subscription := s.paddle.Pay(order.TransactionID)
	require.NoError(t, s.event("transaction.completed", `{"id":"`+order.TransactionID+`"}`))
	require.Equal(t, "trialing", s.stored().Status, "the notice about the payment starts the plan too")
	require.Empty(t, s.books(), "a trial starts without money")

	s.clock = s.clock.AddDate(0, 0, 14)
	fee, billed := "2445", s.clock.Format(time.RFC3339)
	s.paddle.Transactions["txn_renewal"] = &paddle.Transaction{
		ID: "txn_renewal", SubscriptionID: &subscription.ID, CurrencyCode: paddle.CurrencyCodeEUR, BilledAt: &billed,
		Items: []paddle.TransactionItem{{Price: subscription.Items[0].Price, Quantity: 1}},
		// 20 of credit from an earlier change were used up by this payment.
		Details: paddle.TransactionDetails{Totals: paddle.TransactionTotals{
			Total: "46800", Tax: "7800", Credit: "2000", GrandTotal: "44800", GrandTotalTax: "7467", Fee: &fee,
		}},
	}
	for range 3 {
		require.NoError(t, s.event("transaction.completed", `{"id":"txn_renewal"}`))
	}
	books := s.books()
	require.Len(t, books, 1)
	require.Equal(t, models.BillingPayment{
		ID: "txn_renewal", Provider: "paddle", Kind: "payment", OrganizationID: "org-1", ProviderSubscriptionID: subscription.ID,
		PlanID: "team", BillingPeriod: "annual", Currency: "EUR", AmountMinor: 37333, TaxMinor: 7467, FeeMinor: 2445,
		PaidAt: books[0].PaidAt,
	}, books[0])
	require.True(t, s.clock.Equal(books[0].PaidAt))
}

func refundNotice(id, transactionID, kind, status string) string {
	notice, _ := json.Marshal(map[string]any{
		"id": id, "action": "refund", "type": kind, "status": status, "transaction_id": transactionID, "currency_code": "USD",
		"totals": map[string]string{"subtotal": "3900", "tax": "0", "total": "3900", "fee": "245"},
	})
	return string(notice)
}

// Paddle looks at a refund first. It counts once it is approved, is written
// beside the payment it gives back, and ends the plan that payment was for.
func TestAnApprovedFullRefundEndsThePlan(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.trialUsed()
	order := s.checkout("team", "monthly")
	subscription := s.paddle.Pay(order.TransactionID)
	require.NoError(t, s.event("transaction.completed", `{"id":"`+order.TransactionID+`"}`))
	require.Len(t, s.books(), 1)

	require.NoError(t, s.event("adjustment.created", refundNotice("adj_1", order.TransactionID, "full", "pending_approval")))
	require.Len(t, s.books(), 1, "nothing went back yet")
	require.Equal(t, "active", s.stored().Status)

	s.clock = s.clock.Add(time.Hour)
	for range 2 {
		require.NoError(t, s.event("adjustment.updated", refundNotice("adj_1", order.TransactionID, "full", "approved")))
	}
	books := s.books()
	require.Len(t, books, 2)
	require.Equal(t, "refund", books[1].Kind)
	require.Equal(t, order.TransactionID, books[1].ProviderPaymentID)
	require.Equal(t, "org-1", books[1].OrganizationID)
	require.Equal(t, "team", books[1].PlanID)
	require.EqualValues(t, -3900, books[1].AmountMinor)
	require.EqualValues(t, -245, books[1].FeeMinor)
	require.Equal(t, "canceled", s.stored().Status)
	require.True(t, s.clock.Equal(s.stored().EndedAt))
	require.Len(t, s.paddle.Canceled, 1, "a repeated notice cancels nothing twice")
	require.Equal(t, subscription.ID, s.paddle.Canceled[0].SubscriptionID)
}

func TestAPartialRefundAndOneOfAnEarlierPaymentLeaveThePlan(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.trialUsed()
	order := s.checkout("team", "monthly")
	subscription := s.paddle.Pay(order.TransactionID)
	require.NoError(t, s.event("transaction.completed", `{"id":"`+order.TransactionID+`"}`))
	require.NoError(t, s.event("adjustment.created", refundNotice("adj_part", order.TransactionID, "partial", "approved")))
	require.Equal(t, "active", s.stored().Status)

	later := *s.paddle.Transactions[order.TransactionID]
	billed := s.clock.AddDate(0, 1, 0).Format(time.RFC3339)
	later.ID, later.BilledAt = "txn_later", &billed
	s.paddle.Transactions[later.ID] = &later
	require.NoError(t, s.event("transaction.completed", `{"id":"txn_later"}`))
	require.NoError(t, s.event("adjustment.created", refundNotice("adj_old", order.TransactionID, "full", "approved")))
	require.Equal(t, "active", s.stored().Status)
	require.Empty(t, s.paddle.Canceled)
	require.Len(t, s.books(), 4)
	require.Equal(t, subscription.ID, s.books()[0].ProviderSubscriptionID)
}

func TestCreditTowardLaterBillsIsNoMoney(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	require.NoError(t, s.event("adjustment.created", `{"id":"adj_1","action":"credit","status":"approved","transaction_id":"txn_1","totals":{"total":"500"}}`))
	require.Empty(t, s.books())
}

func TestTheOperatorGivesAPaymentBack(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.trialUsed()
	order := s.checkout("team", "monthly")
	s.paddle.Pay(order.TransactionID)
	require.NoError(t, s.event("transaction.completed", `{"id":"`+order.TransactionID+`"}`))

	_, err := s.RefundPayment(t.Context(), "txn_unknown", "", true)
	require.Error(t, err)
	looked, err := s.RefundPayment(t.Context(), order.TransactionID, "", false)
	require.NoError(t, err)
	require.EqualValues(t, 3900, looked.Amount)
	require.Empty(t, s.paddle.Refunded, "without a confirmation it only shows what it would do")

	done, err := s.RefundPayment(t.Context(), order.TransactionID, "", true)
	require.NoError(t, err)
	require.True(t, done.PlanEnded)
	require.Len(t, s.paddle.Refunded, 1)
	require.Equal(t, order.TransactionID, s.paddle.Refunded[0].TransactionID)
	require.Equal(t, paddle.AdjustmentTypeFull, *s.paddle.Refunded[0].Type)
	require.Equal(t, "canceled", s.stored().Status)

	require.NoError(t, s.event("adjustment.updated", refundNotice("adj_1", order.TransactionID, "full", "approved")))
	_, err = s.RefundPayment(t.Context(), order.TransactionID, "", true)
	require.ErrorContains(t, err, "given back before")
	require.Len(t, s.paddle.Refunded, 1)
}
