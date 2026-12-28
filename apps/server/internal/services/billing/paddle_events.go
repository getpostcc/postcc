package billing

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	paddle "github.com/PaddleHQ/paddle-go-sdk/v5"
	"github.com/openpost/backend/internal/jobregistry"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/textutil"
	"github.com/uptrace/bun"
)

// What Paddle sends by itself. A notice is verified, recorded once and queued;
// the job then reads the object it is about as it is now, so a notice that
// comes late or out of order still ends in the current state.

type WebhookResult struct {
	EventID   string
	EventType string
	Duplicate bool
}

type paddleEvent struct {
	EventID    string          `json:"event_id"`
	EventType  string          `json:"event_type"`
	OccurredAt string          `json:"occurred_at"`
	Data       json.RawMessage `json:"data"`
}

func (s *Service) AcceptPaddleWebhook(ctx context.Context, body []byte, signature string) (WebhookResult, error) {
	if s.verifier == nil {
		return WebhookResult{}, configurationError("OPENPOST_PADDLE_WEBHOOK_SECRET is required")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/billing/paddle/webhook", bytes.NewReader(body))
	if err != nil {
		return WebhookResult{}, err
	}
	req.Header.Set("Paddle-Signature", strings.TrimSpace(signature))
	verified, err := s.verifier.Verify(req)
	if err != nil || !verified {
		if err == nil {
			err = errors.New("signature mismatch")
		}
		return WebhookResult{}, fmt.Errorf("invalid Paddle webhook signature: %w", err)
	}
	if s.db == nil {
		return WebhookResult{}, fmt.Errorf("billing database is not configured")
	}
	var event paddleEvent
	if err := json.Unmarshal(body, &event); err != nil {
		return WebhookResult{}, fmt.Errorf("invalid webhook payload: %w", err)
	}
	if strings.TrimSpace(event.EventID) == "" || strings.TrimSpace(event.EventType) == "" {
		return WebhookResult{}, fmt.Errorf("webhook event_id and event_type are required")
	}
	occurredAt, err := parseRequiredPaddleTime("webhook occurred_at", event.OccurredAt)
	if err != nil {
		return WebhookResult{}, err
	}

	result := WebhookResult{EventID: event.EventID, EventType: event.EventType}
	err = s.db.RunInTx(ctx, &sql.TxOptions{}, func(txCtx context.Context, tx bun.Tx) error {
		inserted, err := insertWebhookEvent(txCtx, tx, event.EventID, event.EventType, occurredAt, s.now())
		if err != nil {
			return err
		}
		if !inserted {
			result.Duplicate = true
			return nil
		}
		if !eventNeedsReconciliation(event.EventType) && !eventNeedsNotification(event.EventType) {
			return nil
		}
		return enqueueWebhookJob(txCtx, tx, body, s.now().UTC())
	})
	return result, err
}

func enqueueWebhookJob(ctx context.Context, db bun.IDB, body []byte, runAt time.Time) error {
	if _, _, err := jobregistry.Enqueue(ctx, db, jobregistry.Spec{Type: JobTypeWebhook, Payload: string(body), RunAt: runAt}); err != nil {
		return fmt.Errorf("queueing Paddle webhook: %w", err)
	}
	return nil
}

func eventNeedsReconciliation(eventType string) bool {
	switch eventType {
	case "customer.created", "customer.updated",
		"subscription.created", "subscription.updated", "subscription.activated", "subscription.trialing",
		"subscription.past_due", "subscription.paused", "subscription.resumed", "subscription.canceled",
		"transaction.completed",
		"adjustment.created", "adjustment.updated":
		return true
	default:
		return false
	}
}

func eventNeedsNotification(eventType string) bool {
	return strings.HasPrefix(eventType, "customer.") ||
		strings.HasPrefix(eventType, "subscription.") ||
		strings.HasPrefix(eventType, "transaction.")
}

func insertWebhookEvent(
	ctx context.Context,
	tx bun.Tx,
	eventID string,
	eventType string,
	occurredAt time.Time,
	processedAt time.Time,
) (bool, error) {
	event := &models.BillingWebhookEvent{
		EventID:     eventID,
		Provider:    ProviderPaddle,
		EventType:   eventType,
		OccurredAt:  occurredAt.UTC(),
		ProcessedAt: processedAt.UTC(),
	}
	res, err := tx.NewInsert().Model(event).On("CONFLICT (event_id) DO NOTHING").Exec(ctx)
	if err != nil {
		return false, fmt.Errorf("recording webhook event: %w", err)
	}
	rows, _ := res.RowsAffected()
	return rows > 0, nil
}

// HandleJob carries out a queued notice.
func (s *Service) HandleJob(ctx context.Context, jobType, payload string) error {
	if jobType != JobTypeWebhook {
		return fmt.Errorf("unsupported billing job type %q", jobType)
	}
	if _, err := s.payments(); err != nil {
		return err
	}
	var event paddleEvent
	if err := json.Unmarshal([]byte(payload), &event); err != nil {
		return fmt.Errorf("invalid queued Paddle webhook: %w", err)
	}
	entityID := eventEntityID(event.Data)
	if entityID == "" && (eventNeedsReconciliation(event.EventType) || eventNeedsNotification(event.EventType)) {
		return fmt.Errorf("paddle event missing entity id")
	}
	objects, err := s.processPaddleEvent(ctx, event, entityID)
	if err != nil {
		return err
	}
	if !eventNeedsNotification(event.EventType) {
		return nil
	}
	return s.notifyPaddleEvent(ctx, event, objects.customer, objects.subscription, objects.transaction)
}

type paddleEventObjects struct {
	customer     *paddle.Customer
	subscription *paddle.Subscription
	transaction  *paddle.Transaction
}

func (s *Service) processPaddleEvent(ctx context.Context, event paddleEvent, entityID string) (paddleEventObjects, error) {
	switch {
	case strings.HasPrefix(event.EventType, "subscription."):
		return s.processSubscriptionEvent(ctx, event.EventType, entityID)
	case strings.HasPrefix(event.EventType, "transaction."):
		return s.processTransactionEvent(ctx, event, entityID)
	case strings.HasPrefix(event.EventType, "adjustment."):
		return paddleEventObjects{}, s.processAdjustmentEvent(ctx, event)
	case strings.HasPrefix(event.EventType, "customer."):
		customer, err := s.paddleCustomer(ctx, entityID)
		return paddleEventObjects{customer: customer}, err
	default:
		return paddleEventObjects{}, nil
	}
}

func (s *Service) processSubscriptionEvent(ctx context.Context, eventType, entityID string) (paddleEventObjects, error) {
	subscription, err := s.api.GetSubscription(ctx, &paddle.GetSubscriptionRequest{SubscriptionID: entityID})
	if err != nil {
		return paddleEventObjects{}, fmt.Errorf("fetching current Paddle subscription: %w", err)
	}
	if eventNeedsReconciliation(eventType) {
		if err := s.applyPaddleSubscription(ctx, subscription, ""); err != nil {
			return paddleEventObjects{}, err
		}
	}
	if strings.TrimSpace(subscription.CustomerID) == "" {
		return paddleEventObjects{subscription: subscription}, nil
	}
	customer, err := s.paddleCustomer(ctx, subscription.CustomerID)
	if err != nil {
		return paddleEventObjects{}, err
	}
	return paddleEventObjects{customer: customer, subscription: subscription}, nil
}

// applyPaddleSubscription applies a subscription. A new one may not carry its
// checkout yet; the transaction that started it does.
func (s *Service) applyPaddleSubscription(ctx context.Context, subscription *paddle.Subscription, checkoutID string) error {
	state, err := paddleSubscriptionState(subscription)
	if err != nil {
		return err
	}
	state.CheckoutID = textutil.FirstNonEmpty(state.CheckoutID, checkoutID)
	return s.applySubscription(ctx, state)
}

func (s *Service) processTransactionEvent(ctx context.Context, event paddleEvent, entityID string) (paddleEventObjects, error) {
	transaction, err := s.api.GetTransaction(ctx, &paddle.GetTransactionRequest{TransactionID: entityID})
	if err != nil {
		return paddleEventObjects{}, fmt.Errorf("fetching current Paddle transaction: %w", err)
	}
	var subscription *paddle.Subscription
	if event.EventType == "transaction.completed" || event.EventType == "transaction.paid" {
		if subscription, err = s.applyPaidTransaction(ctx, transaction); err != nil {
			return paddleEventObjects{}, err
		}
	}
	if event.EventType == "transaction.completed" {
		if err := s.recordPaddleTransaction(ctx, transaction, event.OccurredAt); err != nil {
			return paddleEventObjects{}, err
		}
	}
	customerID := textutil.FirstNonEmpty(pointerString(transaction.CustomerID), transaction.Customer.ID)
	if customerID == "" && subscription != nil {
		customerID = subscription.CustomerID
	}
	var customer *paddle.Customer
	if customerID != "" {
		if customer, err = s.paddleCustomer(ctx, customerID); err != nil {
			return paddleEventObjects{}, err
		}
	}
	return paddleEventObjects{customer: customer, subscription: subscription, transaction: transaction}, nil
}

func (s *Service) applyPaidTransaction(ctx context.Context, transaction *paddle.Transaction) (*paddle.Subscription, error) {
	subscriptionID := pointerString(transaction.SubscriptionID)
	if subscriptionID == "" {
		return nil, nil
	}
	subscription, err := s.api.GetSubscription(ctx, &paddle.GetSubscriptionRequest{SubscriptionID: subscriptionID})
	if err != nil {
		return nil, fmt.Errorf("fetching Paddle subscription for transaction: %w", err)
	}
	return subscription, s.applyPaddleSubscription(ctx, subscription, customDataString(transaction.CustomData, paddleCheckoutField))
}

// recordPaddleTransaction puts a completed payment into the books: what was
// collected, after credit and without tax. Paddle has worked out its fee by the
// time a transaction is completed.
func (s *Service) recordPaddleTransaction(ctx context.Context, transaction *paddle.Transaction, occurredAt string) error {
	totals := transaction.Details.Totals
	amounts, err := paddleAmounts(totals.GrandTotal, totals.GrandTotalTax, pointerString(totals.Fee))
	if err != nil {
		return err
	}
	var offer Offer
	for _, item := range transaction.Items {
		if sold, known := offerFromKey(customDataString(item.Price.CustomData, paddlePriceField)); known {
			offer = sold
		}
	}
	return s.recordPayment(ctx, models.BillingPayment{
		ID: transaction.ID, Kind: models.BillingPaymentReceived,
		OrganizationID:         customDataString(transaction.CustomData, paddleOrganizationField),
		ProviderSubscriptionID: pointerString(transaction.SubscriptionID),
		PlanID:                 offer.PlanID, BillingPeriod: offer.BillingPeriod,
		Currency:    string(transaction.CurrencyCode),
		AmountMinor: amounts[0] - amounts[1], TaxMinor: amounts[1], FeeMinor: amounts[2],
		PaidAt: firstPaddleTime(pointerString(transaction.BilledAt), occurredAt, transaction.UpdatedAt),
	})
}

// processAdjustmentEvent puts money that went back into the books, and ends the
// plan it had paid for. Paddle may look at a refund first; it counts once it is
// approved. A chargeback is money that went back too. Credit toward later bills
// moves no money.
func (s *Service) processAdjustmentEvent(ctx context.Context, event paddleEvent) error {
	var adjustment paddle.Adjustment
	if err := json.Unmarshal(event.Data, &adjustment); err != nil {
		return fmt.Errorf("invalid Paddle adjustment: %w", err)
	}
	if adjustment.Action != paddle.AdjustmentActionRefund && adjustment.Action != paddle.AdjustmentActionChargeback {
		return nil
	}
	if adjustment.Status == paddle.AdjustmentStatusRejected {
		log.Printf("ERROR billing: Paddle rejected the refund %s of payment %s; the customer was not paid back.", adjustment.ID, adjustment.TransactionID)
		return s.returnTurnedDown(ctx, pointerString(adjustment.SubscriptionID), adjustment.TransactionID)
	}
	if adjustment.Status != paddle.AdjustmentStatusApproved {
		return nil
	}
	amounts, err := paddleAmounts(adjustment.Totals.Total, adjustment.Totals.Tax, adjustment.Totals.Fee)
	if err != nil {
		return err
	}
	err = s.recordPayment(ctx, models.BillingPayment{
		ID: adjustment.ID, Kind: models.BillingPaymentRefunded,
		ProviderPaymentID: adjustment.TransactionID, ProviderSubscriptionID: pointerString(adjustment.SubscriptionID),
		Currency:    string(adjustment.CurrencyCode),
		AmountMinor: amounts[1] - amounts[0], TaxMinor: -amounts[1], FeeMinor: -amounts[2],
		PaidAt: firstPaddleTime(event.OccurredAt),
	})
	if err != nil {
		return err
	}
	if adjustment.Type != paddle.AdjustmentTypeFull {
		return nil
	}
	return s.endRefundedPlan(ctx, adjustment.TransactionID)
}

func paddleAmounts(values ...string) ([]int64, error) {
	amounts := make([]int64, len(values))
	for index, value := range values {
		amount, err := paddleAmount("total", value)
		if err != nil {
			return nil, err
		}
		amounts[index] = amount
	}
	return amounts, nil
}

func firstPaddleTime(values ...string) time.Time {
	for _, value := range values {
		if parsed := parsePaddleTime(value); !parsed.IsZero() {
			return parsed
		}
	}
	return time.Time{}
}

func eventEntityID(data json.RawMessage) string {
	var entity struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(data, &entity) != nil {
		return ""
	}
	return strings.TrimSpace(entity.ID)
}

func (s *Service) paddleCustomer(ctx context.Context, customerID string) (*paddle.Customer, error) {
	customer, err := s.api.GetCustomer(ctx, &paddle.GetCustomerRequest{CustomerID: customerID})
	if err != nil {
		return nil, fmt.Errorf("fetching current Paddle customer: %w", err)
	}
	state, err := paddleCustomerState(customer)
	if err != nil {
		return nil, err
	}
	return customer, s.storeCustomer(ctx, state)
}
