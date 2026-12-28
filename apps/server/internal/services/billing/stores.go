package billing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/organizationguard"
	"github.com/uptrace/bun"
)

// The phone apps sell the same plans through the App Store and Google Play. The
// store takes the money, renews and pays back, and its customer cancels and
// changes the plan there; here the plan is a subscription like one of Paddle.
//
// A purchase goes three steps: the server opens it (OpenStorePurchase), the app
// hands its ID to the store with the payment, and the app hands the store's
// proof to the server (RedeemStorePurchase). The store tells the server the same
// on its own (StoreNews), so a phone that is offline after paying loses nothing.
// Whichever comes first, the server asks the store for the subscription as it is
// now and stores that; nothing is believed on the word of a phone.

// A Store is a phone store that sells the plans.
type Store interface {
	// Redeem reads the proof a phone got for a purchase and asks the store for
	// the subscription. It fails with ErrStoreProof when the proof is not one.
	Redeem(ctx context.Context, proof string) (StoreSubscription, error)
	// Subscription asks the store for a subscription.
	Subscription(ctx context.Context, subscriptionID string, sandbox bool) (StoreSubscription, error)
	// Accept tells the store that the plan was given, where it wants to know.
	Accept(ctx context.Context, subscription StoreSubscription) error
	// WithoutTrial is what the app hands to the store to buy a product without
	// its free trial. It is empty where the app itself chooses, or where the
	// customer (StoreCustomer.AppTransactionID) is not known.
	WithoutTrial(productID, customer string) (string, error)
	// ReadNews checks that a notification is the store's and says what it is
	// about. It fails with ErrStoreProof when it is somebody else's.
	ReadNews(ctx context.Context, body []byte, authorization string) (StoreNews, error)
}

// StoreSubscription is a subscription as its phone store has it now.
type StoreSubscription struct {
	SubscriptionState
	// PurchaseID is the ID the app handed to the store. It is empty for a
	// purchase that was started in the store itself.
	PurchaseID string
	// Customer is what the store calls who pays, in a store that says so: one ID
	// for an Apple Account, whoever is signed in here.
	Customer string
	// Replaces is the subscription this one took the place of, in a store that
	// starts a new one for a change of plan.
	Replaces string
	// Pending says that the customer still has to pay, in cash for example.
	Pending bool
	// Sandbox says that this is a test purchase and nobody pays.
	Sandbox bool
	// Unaccepted says that the store waits to hear that the plan was given.
	Unaccepted bool
	// Next is the next payment, tax included. It is zero when there is none.
	Next Charge
	// FailedAt is when the payment of the period that is due failed first. The
	// moment the store was asked stands in for a store that does not say.
	FailedAt time.Time
	// Payments are the payment and the refund the store told about.
	Payments []models.BillingPayment
	// Unpriced is why the store could not say what was paid. The plan is given
	// all the same, and the store is asked again for the amounts.
	Unpriced error
}

// StoreNews is what a notification of a store is about.
type StoreNews struct {
	// SubscriptionID is empty when there is nothing to do.
	SubscriptionID string
	Sandbox        bool
	Payments       []models.BillingPayment
	// Unpriced is why the store could not say what the news is worth.
	Unpriced error
}

// The states a store can report a subscription in.
const (
	StoreActive   = subscriptionActive
	StoreTrialing = subscriptionTrialing
	// StorePastDue: a payment failed and the store tries again, whether or not
	// the store itself still asks the app to go on. How long the plan goes on is
	// the same for everybody (entitlements.RunningPlan).
	StorePastDue = subscriptionPastDue
	StorePaused  = subscriptionPaused
	StoreEnded   = subscriptionCanceled
)

var (
	// ErrStoreProof refuses a proof or a notification that is not the store's.
	ErrStoreProof = errors.New("this is no purchase of the app")
	// ErrStoreProduct refuses a product that sells none of the plans.
	ErrStoreProduct = errors.New("this product is none of the plans")
	// ErrStoreSubscriptionGone: the store does not know the subscription.
	ErrStoreSubscriptionGone = errors.New("the store does not know this subscription")
)

// StoreProviderError marks a failure of a store that is worth another try.
func StoreProviderError(format string, args ...any) error {
	return fmt.Errorf("%w: %w", errProvider, fmt.Errorf(format, args...))
}

// StoreOffer is what a product of the phone stores sells.
func StoreOffer(productID string) (Offer, bool) {
	offer, known := canonicalStoreProducts[productID]
	return offer, known
}

// UseStore lets a phone store sell the plans. The name is the provider's in
// billing_subscriptions.
func (s *Service) UseStore(name string, store Store) {
	if s.stores == nil {
		s.stores = map[string]Store{}
	}
	s.stores[name] = store
}

func (s *Service) store(name string) (Store, error) {
	store := s.stores[name]
	if store == nil {
		return nil, configurationError("the store %q is not set up", name)
	}
	return store, nil
}

// StoreCustomer is who buys or restores a purchase, and for which organization.
type StoreCustomer struct {
	OrganizationID string
	UserID         string
	// AppTransactionID is what Apple calls the customer, as far as the app told
	// (StoreSubscription.Customer).
	AppTransactionID string
}

// StorePurchaseOpened is a purchase the app can take to the store.
type StorePurchaseOpened struct {
	ID string
	// TrialDays is zero when the trial was used before; the app then buys the
	// product without the store's trial.
	TrialDays int
	// WithoutTrial is what the app hands to the store in that case
	// (Store.WithoutTrial).
	WithoutTrial string
}

// OpenStorePurchase records that somebody is about to buy a product in a store.
func (s *Service) OpenStorePurchase(ctx context.Context, name, productID string, customer StoreCustomer) (StorePurchaseOpened, error) {
	var none StorePurchaseOpened
	store, err := s.store(name)
	if err != nil {
		return none, err
	}
	if _, known := StoreOffer(productID); !known {
		return none, ErrStoreProduct
	}
	plan, err := liveSubscription(ctx, s.db, customer.OrganizationID)
	if err != nil {
		return none, err
	}
	opened := StorePurchaseOpened{ID: uuid.NewString()}
	if plan == nil {
		opened.TrialDays, err = s.trialDaysFor(ctx, s.db, customer.OrganizationID, customer.UserID)
	} else {
		err = s.refuseSecondStorePlan(ctx, name, *plan, customer)
	}
	if err == nil {
		err = s.refusePayingForAnotherTeam(ctx, name, store, customer)
	}
	if err != nil {
		return none, err
	}
	if opened.TrialDays == 0 {
		// Apple counts trials for an Apple ID and knows nothing of the website's.
		if opened.WithoutTrial, err = store.WithoutTrial(productID, customer.AppTransactionID); err != nil {
			return none, err
		}
	}
	purchase := &models.StorePurchase{
		ID: opened.ID, OrganizationID: customer.OrganizationID, UserID: customer.UserID,
		Store: name, ProductID: productID, CreatedAt: s.now().UTC(),
	}
	if _, err := s.db.NewInsert().Model(purchase).Exec(ctx); err != nil {
		return none, fmt.Errorf("%w: recording the purchase: %w", errStorage, err)
	}
	return opened, nil
}

// refuseSecondStorePlan lets a plan of the same store be changed there by who
// bought it. The store knows its own customer only: it would charge anybody
// else for a second subscription, and Apple would not give that back.
func (s *Service) refuseSecondStorePlan(ctx context.Context, name string, plan models.BillingSubscription, customer StoreCustomer) error {
	if plan.Provider != name || strings.EqualFold(plan.Status, subscriptionPaused) {
		return secondPlanRefused(plan)
	}
	bought, err := s.storePurchase(ctx, s.db, name, "subscription_id", plan.ProviderSubscriptionID)
	if err != nil {
		return err
	}
	if bought != nil && bought.UserID != customer.UserID {
		return &CheckoutError{Problem: CheckoutBoughtByAnother}
	}
	return nil
}

// refusePayingForAnotherTeam stops whoever pays for a running plan of another
// organization in the same store. Apple has one subscription of a customer, and
// the app lets Google change the one there is: the store would take the money
// and change that plan. The customer is who is signed in here, or the same
// Apple Account under another name.
func (s *Service) refusePayingForAnotherTeam(ctx context.Context, name string, store Store, customer StoreCustomer) error {
	var plans []models.BillingSubscription
	if err := s.db.NewSelect().Model(&plans).
		Join("JOIN store_purchases AS purchase ON purchase.store = billing_subscription.provider AND purchase.subscription_id = billing_subscription.provider_subscription_id").
		Where("billing_subscription.provider = ? AND billing_subscription.organization_id <> ?", name, customer.OrganizationID).
		Where("purchase.user_id = ? OR (purchase.store_customer <> '' AND purchase.store_customer = ?)", customer.UserID, customer.AppTransactionID).
		Scan(ctx); err != nil {
		return fmt.Errorf("%w: looking for the plans somebody pays for: %w", errStorage, err)
	}
	for _, plan := range plans {
		over, err := s.isStorePlanOver(ctx, name, store, plan)
		if err != nil {
			return err
		}
		if !over {
			return &CheckoutError{Problem: CheckoutPaysForAnotherTeam}
		}
	}
	return nil
}

// isStorePlanOver asks the store about a plan that should have ended or gone on
// by now, as the news of a renewal can be late.
func (s *Service) isStorePlanOver(ctx context.Context, name string, store Store, plan models.BillingSubscription) (bool, error) {
	now := s.now()
	if storePlanOver(plan).After(now) {
		return false, nil
	}
	if !paidFor(plan) {
		return true, nil
	}
	current, err := store.Subscription(ctx, plan.ProviderSubscriptionID, plan.Sandbox)
	if errors.Is(err, ErrStoreSubscriptionGone) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return !storePlanOver(*s.storeSubscriptionRecord(name, current, models.StorePurchase{})).After(now), nil
}

// RedeemStorePurchase gives an organization the plan a phone bought. Handing in
// the same proof again, or an earlier purchase after a new phone, changes
// nothing that is not true at the store. Pending is true while the customer
// still has to pay. An amount the store could not name is no error here: the
// customer has the plan, and the store's news and the daily question bring the
// amount later.
func (s *Service) RedeemStorePurchase(ctx context.Context, name, proof string, customer StoreCustomer) (pending bool, err error) {
	store, err := s.store(name)
	if err != nil {
		return false, err
	}
	subscription, err := store.Redeem(ctx, proof)
	if err != nil {
		return false, err
	}
	if subscription.Unpriced != nil {
		log.Printf("ERROR billing: %s does not say what was paid; the plan is given and the amount asked for again: %v", name, subscription.Unpriced)
	}
	return subscription.Pending, s.applyStoreSubscription(ctx, name, subscription, &customer)
}

// AcceptStoreNews takes a notification of a store. An error is worth sending it
// again, also when only the amounts are missing.
func (s *Service) AcceptStoreNews(ctx context.Context, name string, body []byte, authorization string) error {
	store, err := s.store(name)
	if err != nil {
		return err
	}
	news, err := store.ReadNews(ctx, body, authorization)
	if err != nil || news.SubscriptionID == "" {
		return err
	}
	return s.refreshStoreSubscription(ctx, name, news)
}

func (s *Service) refreshStoreSubscription(ctx context.Context, name string, news StoreNews) error {
	store, err := s.store(name)
	if err != nil {
		return err
	}
	subscription, err := store.Subscription(ctx, news.SubscriptionID, news.Sandbox)
	if err != nil {
		return err
	}
	subscription.Payments = append(subscription.Payments, news.Payments...)
	return errors.Join(s.applyStoreSubscription(ctx, name, subscription, nil), subscription.Unpriced, news.Unpriced)
}

// applyStoreSubscription stores a subscription for the organization it was
// bought for. customer is who handed it in, and nil when the store did.
func (s *Service) applyStoreSubscription(ctx context.Context, name string, subscription StoreSubscription, customer *StoreCustomer) error {
	if subscription.Pending {
		return nil
	}
	if !subscription.OfferKnown {
		return fmt.Errorf("%w: %q", ErrStoreProduct, subscription.ProductID)
	}
	var owner *models.StorePurchase
	started := false
	err := s.db.RunInTx(ctx, &sql.TxOptions{}, func(txCtx context.Context, tx bun.Tx) error {
		var err error
		owner, err = s.lockStorePurchase(txCtx, tx, name, subscription, customer)
		if err != nil || owner == nil {
			return err
		}
		started, err = s.storeStoreSubscription(txCtx, tx, name, subscription, *owner)
		return err
	})
	var refused *CheckoutError
	if errors.As(err, &refused) && refused.Problem == CheckoutAlreadySubscribed {
		s.notePaidTwice(ctx, name, subscription, *owner)
	}
	if err != nil {
		return err
	}
	if owner == nil {
		// It was started in the store itself, so nobody knows whose it is until
		// the app hands it in.
		log.Printf("billing: %s tells about a subscription that no organization has yet", name)
		return nil
	}
	s.noteTrial(ctx, subscription.Status, owner.UserID)
	if started {
		// An order that is still open at Paddle must not start a second plan.
		s.closeOpenOrders(ctx, owner.OrganizationID)
	}
	return s.settleStoreSubscription(ctx, name, subscription, owner.OrganizationID)
}

// notePaidTwice keeps a subscription that was bought beside a plan that is paid
// for, so that the operators hear of it (tellAboutReturns). Google gives the
// money back for a purchase nobody accepts within three days. Apple does not,
// and only the customer can cancel there. Nobody pays for a test purchase.
func (s *Service) notePaidTwice(ctx context.Context, name string, subscription StoreSubscription, owner models.StorePurchase) {
	log.Printf("ERROR billing: organization %s bought a plan in %s although it already pays for one. The plan was not given.", owner.OrganizationID, name)
	if subscription.Sandbox {
		return
	}
	now := s.now().UTC()
	if _, err := s.db.NewInsert().Model(&models.BillingReturn{
		ProviderSubscriptionID: subscription.ID, Provider: name, OrganizationID: owner.OrganizationID,
		CheckoutAttemptID: owner.ID, Reason: string(refusedSecondPlan), Charged: subscription.Status != subscriptionTrialing,
		CreatedAt: now, NextAttemptAt: now,
	}).On("CONFLICT (provider_subscription_id) DO NOTHING").Exec(ctx); err != nil {
		log.Printf("ERROR billing: noting that organization %s paid twice: %v", owner.OrganizationID, err)
	}
}

// settleStoreSubscription records what was paid for a subscription that is
// stored, and tells the store that the plan was given.
func (s *Service) settleStoreSubscription(ctx context.Context, name string, subscription StoreSubscription, organizationID string) error {
	if !subscription.Sandbox {
		for _, payment := range subscription.Payments {
			payment.Provider, payment.OrganizationID, payment.ProviderSubscriptionID = name, organizationID, subscription.ID
			if err := s.recordPayment(ctx, payment); err != nil {
				return err
			}
		}
	}
	if !subscription.Unaccepted {
		return nil
	}
	store, err := s.store(name)
	if err != nil {
		return err
	}
	return store.Accept(ctx, subscription)
}

// storePurchase finds a purchase by one of its IDs, and nil when there is none.
func (s *Service) storePurchase(ctx context.Context, db bun.IDB, name, column, id string) (*models.StorePurchase, error) {
	if id == "" {
		return nil, nil
	}
	var purchase models.StorePurchase
	err := db.NewSelect().Model(&purchase).Where("store = ? AND ? = ?", name, bun.Ident(column), id).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: finding whose purchase this is: %w", errStorage, err)
	}
	return &purchase, nil
}

// findStorePurchase says whose a subscription is: the organization's that has
// it already, that opened the purchase, whose plan it changed, or the
// customer's who hands it in. owner is nil when nobody knows. opened is the
// purchase the app opened for the last payment, as far as it is known.
func (s *Service) findStorePurchase(ctx context.Context, tx bun.Tx, name string, subscription StoreSubscription, customer *StoreCustomer) (owner, opened *models.StorePurchase, err error) {
	if id, parsed := uuid.Parse(subscription.PurchaseID); parsed == nil {
		if opened, err = s.storePurchase(ctx, tx, name, "id", id.String()); err != nil {
			return nil, nil, err
		}
	}
	owner, err = s.storePurchase(ctx, tx, name, "subscription_id", subscription.ID)
	if err != nil || owner != nil {
		return owner, opened, err
	}
	if opened != nil {
		return opened, opened, nil
	}
	owner, err = s.storePurchase(ctx, tx, name, "subscription_id", subscription.Replaces)
	if err == nil && owner == nil && customer != nil {
		owner = &models.StorePurchase{OrganizationID: customer.OrganizationID, UserID: customer.UserID}
	}
	return owner, nil, err
}

// lockStorePurchase finds whose a subscription is and locks that organization.
// It returns nil when nobody knows. Whoever has news of the same subscription
// waits here, so it is bound once.
func (s *Service) lockStorePurchase(ctx context.Context, tx bun.Tx, name string, subscription StoreSubscription, customer *StoreCustomer) (*models.StorePurchase, error) {
	if _, err := tx.NewRaw("SELECT pg_advisory_xact_lock(hashtextextended('openpost:store-subscription:' || ? || ':' || ?, 0))",
		name, subscription.ID).Exec(ctx); err != nil {
		return nil, fmt.Errorf("%w: locking the subscription: %w", errStorage, err)
	}
	owner, opened, err := s.findStorePurchase(ctx, tx, name, subscription, customer)
	if err != nil || owner == nil {
		return nil, err
	}
	organizations := []string{owner.OrganizationID}
	moves := opened != nil && opened.OrganizationID != owner.OrganizationID && runs(subscription.Status)
	if moves {
		organizations = append(organizations, opened.OrganizationID)
	}
	if err := lockOrganizations(ctx, tx, organizations); err != nil {
		return nil, err
	}
	if opened != nil {
		// Another subscription may have taken this purchase before the lock.
		if err := tx.NewSelect().Model(opened).WherePK().Scan(ctx); err != nil {
			return nil, fmt.Errorf("%w: loading a purchase: %w", errStorage, err)
		}
	}
	if moves {
		if owner, err = s.moveStorePurchase(ctx, tx, owner, opened); err != nil {
			return nil, err
		}
	}
	if customer != nil && customer.OrganizationID != owner.OrganizationID {
		return nil, &CheckoutError{Problem: CheckoutOfAnotherTeam}
	}
	return owner, nil
}

// lockOrganizations takes the locks in one order, so that two of these never
// wait for each other.
func lockOrganizations(ctx context.Context, tx bun.Tx, organizations []string) error {
	slices.Sort(organizations)
	for _, organizationID := range organizations {
		if err := organizationguard.LockOrganization(ctx, tx, organizationID); err != nil {
			return fmt.Errorf("locking Organization for its subscription: %w", err)
		}
	}
	return nil
}

// moveStorePurchase returns the purchase a subscription belongs to when its
// customer opened a new one for another organization: the new one, if the plan
// of the first organization was over by then.
func (s *Service) moveStorePurchase(ctx context.Context, tx bun.Tx, bound, opened *models.StorePurchase) (*models.StorePurchase, error) {
	if opened.SubscriptionID != "" {
		return bound, nil
	}
	released, err := s.releaseStorePurchase(ctx, tx, *bound, opened.CreatedAt)
	if err != nil || !released {
		return bound, err
	}
	return opened, nil
}

// releaseStorePurchase takes a subscription from an organization whose plan was
// over before its customer opened a purchase for another one. Apple keeps the
// ID of a subscription when somebody comes back after the end. A renewal of a
// plan that never stopped carries the ID of the last purchase too, so what
// counts is when that purchase was opened. The caller holds the organization's
// lock.
func (s *Service) releaseStorePurchase(ctx context.Context, tx bun.Tx, bound models.StorePurchase, reopened time.Time) (bool, error) {
	var plan models.BillingSubscription
	err := tx.NewSelect().Model(&plan).
		Where("organization_id = ? AND provider_subscription_id = ?", bound.OrganizationID, bound.SubscriptionID).Scan(ctx)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// The organization has had another plan since.
	case err != nil:
		return false, fmt.Errorf("%w: loading billing subscription: %w", errStorage, err)
	case storePlanOver(plan).After(reopened):
		return false, nil
	default:
		if err := endStorePlan(ctx, tx, plan, bound.ID, s.now()); err != nil {
			return false, err
		}
	}
	if _, err := tx.NewUpdate().Model((*models.StorePurchase)(nil)).
		Set("subscription_id = ''").Where("id = ?", bound.ID).Exec(ctx); err != nil {
		return false, fmt.Errorf("%w: releasing a purchase: %w", errStorage, err)
	}
	return true, nil
}

// storePlanOver is when a plan of a phone store stops running if nothing new is
// heard of it.
func storePlanOver(plan models.BillingSubscription) time.Time {
	switch {
	case strings.EqualFold(plan.Status, subscriptionCanceled) && !plan.EndedAt.IsZero():
		return plan.EndedAt
	case strings.EqualFold(plan.Status, subscriptionPastDue):
		return plan.CurrentPeriodEnd.AddDate(0, 0, entitlements.RenewalGraceDays)
	}
	return plan.CurrentPeriodEnd
}

// endStorePlan ends a plan that its store no longer has for the organization.
// id is what the row calls the subscription from now on: the store's own ID can
// be the plan of one organization only.
func endStorePlan(ctx context.Context, db bun.IDB, plan models.BillingSubscription, id string, now time.Time) error {
	ended := plan.EndedAt
	if ended.IsZero() {
		ended = plan.CurrentPeriodEnd
	}
	_, err := db.NewUpdate().Model((*models.BillingSubscription)(nil)).
		Set("provider_subscription_id = ?", id).
		Set("status = ?", subscriptionCanceled).Set("ended_at = ?", ended).
		Set("cancel_at_period_end = FALSE").Set("past_due_since = NULL").
		Set("entitlement_snapshot = ?", entitlementSnapshot(plan.Provider, subscriptionCanceled, plan.PlanID)).
		Set("updated_at = ?", now.UTC()).
		// Whoever had news of it in the meantime knows better.
		Where("organization_id = ? AND provider_subscription_id = ? AND provider_updated_at = ?",
			plan.OrganizationID, plan.ProviderSubscriptionID, plan.ProviderUpdatedAt).Exec(ctx)
	if err != nil {
		return fmt.Errorf("%w: ending a plan of a phone store: %w", errStorage, err)
	}
	return nil
}

// storeStoreSubscription writes a store's subscription as the organization's
// plan and reports whether the plan starts with it. The caller holds the
// organization's lock.
func (s *Service) storeStoreSubscription(ctx context.Context, tx bun.Tx, name string, subscription StoreSubscription, owner models.StorePurchase) (bool, error) {
	if err := s.bindStorePurchase(ctx, tx, name, subscription, owner); err != nil {
		return false, err
	}
	var plan models.BillingSubscription
	err := tx.NewSelect().Model(&plan).Where("organization_id = ?", owner.OrganizationID).Scan(ctx)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("%w: loading billing subscription: %w", errStorage, err)
	}
	if err == nil && plan.ProviderSubscriptionID != subscription.ID {
		switch {
		case !runs(subscription.Status):
			// News of a plan that was replaced since.
			return false, nil
		case paidFor(plan) && plan.ProviderSubscriptionID != subscription.Replaces:
			return false, &CheckoutError{Problem: CheckoutAlreadySubscribed}
		}
	}
	record := s.storeSubscriptionRecord(name, subscription, owner)
	applied, err := upsertSubscription(ctx, tx, record)
	if err != nil || !applied {
		return false, err
	}
	if subscription.Status == subscriptionTrialing {
		if err := s.rememberTrial(ctx, tx, owner.OrganizationID, owner.UserID, record.UpdatedAt); err != nil {
			return false, err
		}
	}
	return runs(subscription.Status) && plan.ProviderSubscriptionID != subscription.ID, nil
}

func runs(status string) bool {
	return status == subscriptionActive || status == subscriptionTrialing
}

// bindStorePurchase notes what the store calls the subscription. The caller
// holds the locks of lockStorePurchase.
func (s *Service) bindStorePurchase(ctx context.Context, tx bun.Tx, name string, subscription StoreSubscription, owner models.StorePurchase) error {
	if owner.SubscriptionID == subscription.ID {
		return nil
	}
	var err error
	if owner.ID != "" && owner.SubscriptionID == "" {
		_, err = tx.NewUpdate().Model((*models.StorePurchase)(nil)).
			Set("subscription_id = ?", subscription.ID).Set("product_id = ?", subscription.ProductID).
			Set("store_customer = ?", subscription.Customer).
			Where("id = ?", owner.ID).Exec(ctx)
	} else {
		_, err = tx.NewInsert().Model(&models.StorePurchase{
			ID: uuid.NewString(), OrganizationID: owner.OrganizationID, UserID: owner.UserID, Store: name,
			ProductID: subscription.ProductID, SubscriptionID: subscription.ID, StoreCustomer: subscription.Customer, CreatedAt: s.now().UTC(),
		}).Exec(ctx)
	}
	if err != nil {
		return fmt.Errorf("%w: noting whose subscription this is: %w", errStorage, err)
	}
	return nil
}

func (s *Service) storeSubscriptionRecord(name string, subscription StoreSubscription, owner models.StorePurchase) *models.BillingSubscription {
	now := s.now().UTC()
	record := &models.BillingSubscription{
		OrganizationID: owner.OrganizationID, Provider: name,
		ProviderSubscriptionID: subscription.ID, ProviderProductID: subscription.ProductID,
		Status: subscription.Status, PlanID: subscription.Offer.PlanID, BillingPeriod: subscription.Offer.BillingPeriod,
		EntitlementSnapshot: entitlementSnapshot(name, subscription.Status, subscription.Offer.PlanID),
		CurrentPeriodEnd:    subscription.PeriodEnd, CancelAtPeriodEnd: subscription.CancelAtPeriodEnd,
		ProviderUpdatedAt: subscription.UpdatedAt, EndedAt: subscription.EndedAt, Sandbox: subscription.Sandbox,
		RawPayload: subscription.Raw, CreatedAt: now, UpdatedAt: now,
	}
	if record.RawPayload == "" || !json.Valid([]byte(record.RawPayload)) {
		record.RawPayload = "{}"
	}
	if subscription.Status == subscriptionPastDue {
		record.PastDueSince = subscription.FailedAt
		if record.PastDueSince.IsZero() {
			record.PastDueSince = subscription.UpdatedAt
		}
	}
	return record
}

// noDecimals are the currencies without a smaller unit. Paddle, Apple and
// Google agree on them.
var noDecimals = map[string]bool{
	"BIF": true, "CLP": true, "DJF": true, "GNF": true, "ISK": true, "JPY": true, "KMF": true, "KRW": true,
	"PYG": true, "RWF": true, "UGX": true, "VND": true, "VUV": true, "XAF": true, "XOF": true, "XPF": true,
}

// MinorUnits turns thousandths of a currency's unit into its smallest unit, the
// way billing_payments counts money.
func MinorUnits(thousandths int64, currency string) int64 {
	if noDecimals[strings.ToUpper(currency)] {
		return thousandths / 1000
	}
	return thousandths / 10
}
