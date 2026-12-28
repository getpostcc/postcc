package billing

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/notifications"
	"github.com/openpost/backend/internal/textutil"
	"github.com/uptrace/bun"
)

// Somebody can pay for a subscription that must not become a plan: in a second
// tab, with an old order, for an organization that is gone. Such a subscription
// is ended at the payment provider and everything it charged goes back, without
// anybody asking for it. billing_returns holds each one until both are done, so
// a provider that does not answer only delays it.

// A refusal says why a paid subscription does not become the plan. These are
// the values of billing_returns.reason.
type refusal string

const (
	refusedSecondPlan    refusal = "second_plan"
	refusedTrialUsed     refusal = "trial_used"
	refusedSecondPayment refusal = "second_payment"
	refusedCanceled      refusal = "checkout_canceled"
)

func (r refusal) Error() string {
	return "the subscription does not become the plan: " + string(r)
}

const (
	// returnAttemptsAlone is how often the server tries by itself before it
	// tells the operators: for about half an hour. It goes on trying.
	returnAttemptsAlone = 5
	returnLongestWait   = 6 * time.Hour
	returnRefundReason  = "The payment did not start a plan"
)

var errPaymentNotReady = errors.New("the payment cannot be refunded yet")

// isReturned reports whether a subscription is one that is or was given back.
func (s *Service) isReturned(ctx context.Context, subscriptionID string) (bool, error) {
	returned, err := s.db.NewSelect().Model((*models.BillingReturn)(nil)).
		Where("provider_subscription_id = ?", subscriptionID).Exists(ctx)
	if err != nil {
		return false, fmt.Errorf("%w: looking for a return: %w", errStorage, err)
	}
	return returned, nil
}

// giveBack notes that a subscription has to be ended and paid back, and tries
// at once. Once it is noted it will happen, so a first try that fails is no
// error for the caller.
func (s *Service) giveBack(ctx context.Context, attempt models.BillingCheckoutAttempt, state SubscriptionState, reason refusal) error {
	now := s.now().UTC()
	owed := models.BillingReturn{
		ProviderSubscriptionID: state.ID, Provider: s.provider.name,
		OrganizationID: attempt.OrganizationID, CheckoutAttemptID: attempt.CheckoutAttemptID,
		Reason: string(reason), Charged: state.Status != subscriptionTrialing,
		CreatedAt: now, NextAttemptAt: now,
	}
	noted := false
	err := s.db.RunInTx(ctx, &sql.TxOptions{}, func(txCtx context.Context, tx bun.Tx) error {
		result, err := tx.NewInsert().Model(&owed).On("CONFLICT (provider_subscription_id) DO NOTHING").Exec(txCtx)
		if err != nil {
			return err
		}
		if rows, err := result.RowsAffected(); err != nil || rows == 0 {
			return err
		}
		noted = true
		if reason == refusedSecondPayment {
			// The checkout itself belongs to the subscription that is the plan.
			return nil
		}
		if _, err := tx.NewInsert().Model(&models.BillingCheckoutCancellation{
			CheckoutAttemptID: attempt.CheckoutAttemptID, OrganizationID: attempt.OrganizationID,
			Provider: s.provider.name, CanceledAt: now,
		}).On("CONFLICT (checkout_attempt_id) DO NOTHING").Exec(txCtx); err != nil {
			return err
		}
		_, err = tx.NewUpdate().Model((*models.BillingCheckoutAttempt)(nil)).
			Set("status = ?", subscriptionCanceled).Set("updated_at = ?", now).
			Where("checkout_attempt_id = ?", attempt.CheckoutAttemptID).Exec(txCtx)
		return err
	})
	if err != nil {
		return fmt.Errorf("%w: noting that subscription %s goes back: %w", errStorage, state.ID, err)
	}
	if !noted {
		return nil
	}
	log.Printf("billing: subscription %s of organization %s does not become its plan (%s); it is ended and paid back", state.ID, attempt.OrganizationID, reason)
	if err := s.tryReturn(ctx, owed); err != nil {
		log.Printf("billing: giving back subscription %s: %v", state.ID, err)
	}
	return nil
}

// SettleReturns tries again what could not be ended or paid back so far, and
// tells the operators about what still cannot after several times.
func (s *Service) SettleReturns(ctx context.Context, operators OperatorNotifier) error {
	if s.db == nil {
		return nil
	}
	return errors.Join(s.tryReturns(ctx), s.tellAboutReturns(ctx, operators))
}

func (s *Service) tryReturns(ctx context.Context) error {
	if s.provider.Provider == nil {
		return nil
	}
	var due []models.BillingReturn
	if err := s.db.NewSelect().Model(&due).
		Where("provider = ? AND settled_at IS NULL AND next_attempt_at <= ?", s.provider.name, s.now().UTC()).
		OrderExpr("next_attempt_at ASC").Limit(planBatch).Scan(ctx); err != nil {
		return fmt.Errorf("%w: looking for subscriptions to give back: %w", errStorage, err)
	}
	var failed error
	for _, owed := range due {
		if err := s.tryReturn(ctx, owed); err != nil {
			failed = errors.Join(failed, fmt.Errorf("giving back subscription %s: %w", owed.ProviderSubscriptionID, err))
		}
	}
	return failed
}

// tryReturn makes one attempt and notes how it went. Of several servers one
// makes it: the attempt is counted, and the next one set, before it begins.
func (s *Service) tryReturn(ctx context.Context, owed models.BillingReturn) error {
	now := s.now().UTC()
	wait := min(time.Minute<<min(owed.Attempts, 10), returnLongestWait)
	claimed, err := s.db.NewUpdate().Model((*models.BillingReturn)(nil)).
		Set("attempts = attempts + 1").Set("next_attempt_at = ?", now.Add(wait)).
		Where("provider_subscription_id = ? AND settled_at IS NULL AND attempts = ?", owed.ProviderSubscriptionID, owed.Attempts).
		Exec(ctx)
	if err != nil {
		return fmt.Errorf("%w: beginning a return: %w", errStorage, err)
	}
	if rows, err := claimed.RowsAffected(); err != nil || rows == 0 {
		return err
	}
	outcome := s.settle(ctx, owed)
	update := s.db.NewUpdate().Model((*models.BillingReturn)(nil)).
		Where("provider_subscription_id = ?", owed.ProviderSubscriptionID)
	if outcome != nil {
		update.Set("last_error = ?", textutil.TruncateRunes(strings.Join(strings.Fields(outcome.Error()), " "), 200))
	} else {
		update.Set("settled_at = ?", s.now().UTC()).Set("last_error = ''")
	}
	// The provider has acted by now; its answer is kept although the caller left.
	if _, err := update.Exec(context.WithoutCancel(ctx)); err != nil {
		outcome = errors.Join(outcome, fmt.Errorf("%w: noting a return: %w", errStorage, err))
	}
	return outcome
}

// settle ends a subscription and gives back everything it charged. It can be
// repeated: what is done already is left alone.
func (s *Service) settle(ctx context.Context, owed models.BillingReturn) error {
	provider, err := s.payments()
	if err != nil {
		return err
	}
	state, err := provider.Subscription(ctx, owed.ProviderSubscriptionID)
	if err != nil {
		return err
	}
	if state.Status != subscriptionCanceled {
		if _, err := provider.Cancel(ctx, owed.ProviderSubscriptionID, true); err != nil {
			return err
		}
	}
	payments, err := provider.Payments(ctx, owed.ProviderSubscriptionID)
	if err != nil {
		return err
	}
	seen := false
	var failed error
	for _, payment := range payments {
		seen = seen || payment.Amount > 0
		switch {
		case payment.Amount <= 0 || payment.GivenBack:
		case !payment.Refundable:
			failed = errors.Join(failed, fmt.Errorf("%w: %s", errPaymentNotReady, payment.ID))
		default:
			failed = errors.Join(failed, provider.Refund(ctx, payment.ID, returnRefundReason))
		}
	}
	if owed.Charged && !seen {
		// The provider lists a payment only a moment after it was made.
		return fmt.Errorf("%w: none is listed", errPaymentNotReady)
	}
	return failed
}

// returnTurnedDown opens a return again whose refund the provider turned down.
// Asking again by itself would only be turned down again, so the operators hear
// of it now and the next attempt is far off.
func (s *Service) returnTurnedDown(ctx context.Context, subscriptionID, paymentID string) error {
	_, err := s.db.NewUpdate().Model((*models.BillingReturn)(nil)).
		Set("settled_at = NULL").Set("operators_told_at = NULL").
		Set("attempts = GREATEST(attempts, ?)", returnAttemptsAlone).
		Set("next_attempt_at = ?", s.now().UTC().AddDate(1, 0, 0)).
		Set("last_error = ?", "The refund of "+paymentID+" was turned down.").
		Where("provider = ? AND provider_subscription_id = ?", s.provider.name, subscriptionID).Exec(ctx)
	if err != nil {
		return fmt.Errorf("%w: opening a return again: %w", errStorage, err)
	}
	return nil
}

// refusedCheckout says why a checkout did not become a plan, and whether money
// goes back for it. Both are empty for one that was only given up.
func (s *Service) refusedCheckout(ctx context.Context, attemptID string) (string, bool, error) {
	var owed models.BillingReturn
	err := s.db.NewSelect().Model(&owed).Where("checkout_attempt_id = ?", attemptID).
		OrderExpr("created_at DESC").Limit(1).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("%w: loading a return: %w", errStorage, err)
	}
	return owed.Reason, owed.Charged, nil
}

// OperatorNotifier tells the people who run this server.
type OperatorNotifier interface {
	TellOperators(context.Context, notifications.OperatorNotice) error
}

// tellAboutReturns tells the operators once about each subscription that could
// not be given back. In a phone store the server can give nothing back, so they
// hear of that at once.
func (s *Service) tellAboutReturns(ctx context.Context, operators OperatorNotifier) error {
	if operators == nil {
		return nil
	}
	var stuck []models.BillingReturn
	if err := s.db.NewSelect().Model(&stuck).
		Where("settled_at IS NULL AND operators_told_at IS NULL").
		Where("attempts >= ? OR provider IN (?)", returnAttemptsAlone,
			bun.List(models.PhoneStores)).
		OrderExpr("created_at ASC").Limit(planBatch).Scan(ctx); err != nil {
		return fmt.Errorf("%w: looking for returns that are stuck: %w", errStorage, err)
	}
	var failed error
	for _, owed := range stuck {
		err := operators.TellOperators(ctx, returnNotice(owed))
		if err == nil {
			_, err = s.db.NewUpdate().Model((*models.BillingReturn)(nil)).Set("operators_told_at = ?", s.now().UTC()).
				Where("provider_subscription_id = ?", owed.ProviderSubscriptionID).Exec(ctx)
		}
		failed = errors.Join(failed, err)
	}
	return failed
}

func returnNotice(owed models.BillingReturn) notifications.OperatorNotice {
	if !models.SoldInPhoneStore(owed.Provider) {
		return notifications.OperatorNotice{
			ID:    fmt.Sprintf("billing-return:%s:%d", owed.ProviderSubscriptionID, owed.Attempts),
			Title: "A customer's money could not be given back",
			Body: fmt.Sprintf("Look at subscription %s in Paddle: it started no plan (%s), and ending it and paying it back failed %d times. The server goes on trying. %s",
				owed.ProviderSubscriptionID, owed.Reason, owed.Attempts, owed.LastError),
		}
	}
	bought, next := "on Google Play", "Google pays it back by itself within three days, because the server did not accept it. Look in the Play Console whether it did."
	if owed.Provider == models.BillingProviderAppStore {
		bought = "in the App Store"
		next = "Apple gives nothing back by itself and goes on charging. Write to the customer: they cancel it in the App Store and ask for the money at reportaproblem.apple.com."
	}
	purchase := ""
	if owed.CheckoutAttemptID != "" {
		purchase = " (purchase " + owed.CheckoutAttemptID + ")"
	}
	return notifications.OperatorNotice{
		// What the store calls it stays out of the notice: at Google it is the
		// key to the purchase.
		ID:    "paid-twice:" + uuid.NewSHA1(uuid.NameSpaceOID, []byte(owed.Provider+":"+owed.ProviderSubscriptionID)).String(),
		Title: "A customer pays for two plans",
		Body: fmt.Sprintf("Organization %s bought a plan %s%s although it already pays for one. The second plan was not given. %s",
			owed.OrganizationID, bought, purchase, next),
	}
}
