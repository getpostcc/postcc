package billing

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	paddle "github.com/PaddleHQ/paddle-go-sdk/v5"
	"github.com/openpost/backend/internal/appclient"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/milestones"
	"github.com/openpost/backend/internal/services/milestones/milestonestest"
	"github.com/stretchr/testify/require"
)

const (
	proMonthly  = "com.getpostcc.app.pro.monthly"
	teamMonthly = "com.getpostcc.app.team.monthly"
)

// fakeStore is a phone store: what it sold, by the store's own IDs.
type fakeStore struct {
	mu       sync.Mutex
	sold     map[string]StoreSubscription
	accepted []string
	news     StoreNews
	// asked counts how often somebody asked for a subscription.
	asked int
	// err is what the store answers instead.
	err error
}

func (f *fakeStore) Redeem(ctx context.Context, proof string) (StoreSubscription, error) {
	subscription, err := f.Subscription(ctx, proof, false)
	if errors.Is(err, ErrStoreSubscriptionGone) {
		err = ErrStoreProof
	}
	return subscription, err
}

func (f *fakeStore) Subscription(_ context.Context, id string, _ bool) (StoreSubscription, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked++
	if f.err != nil {
		return StoreSubscription{}, f.err
	}
	subscription, sold := f.sold[id]
	if !sold {
		return StoreSubscription{}, ErrStoreSubscriptionGone
	}
	return subscription, nil
}

func (f *fakeStore) Accept(_ context.Context, subscription StoreSubscription) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accepted = append(f.accepted, subscription.ID)
	return nil
}

func (f *fakeStore) WithoutTrial(productID, customer string) (string, error) {
	return "no trial of " + productID + " for " + customer, nil
}

func (f *fakeStore) ReadNews(context.Context, []byte, string) (StoreNews, error) { return f.news, nil }

// mall is a shop whose plans two phone stores sell as well.
type mall struct {
	*shop
	apple  *fakeStore
	google *fakeStore
}

func newMall(t *testing.T) *mall {
	t.Helper()
	m := &mall{shop: newShop(t), apple: &fakeStore{sold: map[string]StoreSubscription{}}, google: &fakeStore{sold: map[string]StoreSubscription{}}}
	m.UseStore(models.BillingProviderAppStore, m.apple)
	m.UseStore(models.BillingProviderGooglePlay, m.google)
	return m
}

var owner = StoreCustomer{OrganizationID: "org-1", UserID: "owner"}

// opened starts the purchase of a month of Pro.
func (m *mall) opened(store string) StorePurchaseOpened {
	m.t.Helper()
	opened, err := m.OpenStorePurchase(m.t.Context(), store, proMonthly, owner)
	require.NoError(m.t, err)
	require.Len(m.t, opened.ID, 36, "Apple takes nothing but a UUID")
	return opened
}

// sells puts a running subscription into a store.
func (m *mall) sells(store *fakeStore, id, product, status, purchase string) {
	offer, known := StoreOffer(product)
	subscription := StoreSubscription{PurchaseID: purchase, Unaccepted: store == m.google}
	subscription.ID, subscription.ProductID, subscription.Status = id, product, status
	subscription.Offer, subscription.OfferKnown = offer, known
	subscription.PeriodEnd, subscription.UpdatedAt = m.clock.AddDate(0, 0, 14), m.clock
	if status != StoreTrialing {
		subscription.Payments = []models.BillingPayment{{
			ID: "pay_" + id, Kind: models.BillingPaymentReceived, PlanID: offer.PlanID, BillingPeriod: offer.BillingPeriod,
			Currency: "USD", AmountMinor: 3900, PaidAt: m.clock,
		}}
	}
	store.sold[id] = subscription
}

func (m *mall) hands(store, proof string) error {
	m.t.Helper()
	_, err := m.RedeemStorePurchase(m.t.Context(), store, proof, owner)
	return err
}

// news brings what a store has for a subscription now.
func (m *mall) news(name, id string) error {
	m.t.Helper()
	store := map[string]*fakeStore{models.BillingProviderAppStore: m.apple, models.BillingProviderGooglePlay: m.google}[name]
	store.news = StoreNews{SubscriptionID: id}
	return m.AcceptStoreNews(m.t.Context(), name, nil, "")
}

func (m *mall) refused(err error) CheckoutProblem {
	m.t.Helper()
	var refused *CheckoutError
	require.ErrorAs(m.t, err, &refused)
	return refused.Problem
}

func (m *mall) count(model any) int {
	m.t.Helper()
	count, err := m.db.NewSelect().Model(model).Count(m.t.Context())
	require.NoError(m.t, err)
	return int(count)
}

func TestAPhoneBuysAPlanAndHandsItInThreeTimes(t *testing.T) {
	m := newMall(t)
	opened := m.opened(models.BillingProviderGooglePlay)
	require.Equal(t, TrialDays, opened.TrialDays)
	m.sells(m.google, "token-1", proMonthly, StoreTrialing, opened.ID)
	for range 3 {
		require.NoError(t, m.hands(models.BillingProviderGooglePlay, "token-1"))
	}
	standing := m.standing()
	require.Equal(t, PlanStateTrialing, standing.State)
	require.Equal(t, "team", standing.PlanID)
	require.Equal(t, "google_play", standing.Provider)
	require.Equal(t, "monthly", standing.BillingPeriod)
	require.True(t, standing.CanPublish)
	require.NotEmpty(t, m.google.accepted, "Google pays back what nobody accepts")
	require.Equal(t, 1, m.count((*models.BillingSubscription)(nil)))
	require.Equal(t, 1, m.count((*models.StorePurchase)(nil)))

	// The first payment after the trial, told twice.
	m.clock = m.clock.AddDate(0, 0, 14)
	m.sells(m.google, "token-1", proMonthly, StoreActive, opened.ID)
	m.google.news = StoreNews{SubscriptionID: "token-1"}
	for range 2 {
		require.NoError(t, m.AcceptStoreNews(t.Context(), models.BillingProviderGooglePlay, nil, ""))
	}
	require.Equal(t, PlanStateActive, m.standing().State)
	var payment models.BillingPayment
	require.NoError(t, m.db.NewSelect().Model(&payment).Scan(t.Context()))
	require.Equal(t, "google_play", payment.Provider)
	require.Equal(t, "org-1", payment.OrganizationID)
	require.Equal(t, int64(3900), payment.AmountMinor)

	// The trial was used, wherever the next plan is bought.
	require.True(t, m.trialWasUsed())
}

func (m *mall) trialWasUsed() bool {
	days, err := m.trialDaysFor(m.t.Context(), m.db, "org-1", "owner")
	require.NoError(m.t, err)
	return days == 0
}

func TestAPhoneThatIsOfflineAfterPayingLosesNothing(t *testing.T) {
	m := newMall(t)
	opened := m.opened(models.BillingProviderAppStore)
	m.sells(m.apple, "1000", proMonthly, StoreTrialing, opened.ID)
	m.apple.news = StoreNews{SubscriptionID: "1000"}
	// Only the store tells about it; the ID says whose it is.
	require.NoError(t, m.AcceptStoreNews(t.Context(), models.BillingProviderAppStore, nil, ""))
	require.Equal(t, PlanStateTrialing, m.standing().State)
	require.NoError(t, m.hands(models.BillingProviderAppStore, "1000"))
	require.Equal(t, 1, m.count((*models.StorePurchase)(nil)))
}

func TestAPurchaseStartedInTheStoreWaitsForTheApp(t *testing.T) {
	m := newMall(t)
	m.sells(m.apple, "1000", proMonthly, StoreActive, "")
	m.apple.news = StoreNews{SubscriptionID: "1000"}
	require.NoError(t, m.AcceptStoreNews(t.Context(), models.BillingProviderAppStore, nil, ""))
	require.Equal(t, PlanStateNone, m.standing().State)
	require.NoError(t, m.hands(models.BillingProviderAppStore, "1000"))
	require.Equal(t, PlanStateActive, m.standing().State)
}

func TestOnePurchaseGivesOneOrganizationAPlan(t *testing.T) {
	m := newMall(t)
	insert(t, m.db,
		&models.Organization{ID: "org-2", Name: "Second", CreatedByID: "user-1", CreatedAt: m.clock, UpdatedAt: m.clock},
		&models.Workspace{ID: "ws-2", OrganizationID: "org-2", Name: "Second"},
	)
	m.sells(m.apple, "1000", proMonthly, StoreActive, m.opened(models.BillingProviderAppStore).ID)
	require.NoError(t, m.hands(models.BillingProviderAppStore, "1000"))
	_, err := m.RedeemStorePurchase(t.Context(), models.BillingProviderAppStore, "1000", StoreCustomer{OrganizationID: "org-2", UserID: "user-1"})
	var refused *CheckoutError
	require.ErrorAs(t, err, &refused)
	require.Equal(t, CheckoutOfAnotherTeam, refused.Problem)
	require.Equal(t, 1, m.count((*models.BillingSubscription)(nil)))
}

func TestOneOrganizationPaysForOnePlan(t *testing.T) {
	m := newMall(t)
	m.subscribe("founder")
	var refused *CheckoutError
	_, err := m.OpenStorePurchase(t.Context(), models.BillingProviderAppStore, proMonthly, owner)
	require.ErrorAs(t, err, &refused)
	require.Equal(t, CheckoutAlreadySubscribed, refused.Problem)

	// Somebody pays in the store all the same.
	m.sells(m.google, "token-1", proMonthly, StoreActive, "")
	require.ErrorAs(t, m.hands(models.BillingProviderGooglePlay, "token-1"), &refused)
	require.Equal(t, models.BillingProviderPaddle, m.stored().Provider)
	require.Empty(t, m.google.accepted, "so Google pays it back")

	// And the other way round: a plan of a store closes the website's checkout.
	other := newMall(t)
	other.sells(other.apple, "1000", proMonthly, StoreActive, other.opened(models.BillingProviderAppStore).ID)
	require.NoError(t, other.hands(models.BillingProviderAppStore, "1000"))
	require.Equal(t, CheckoutBoughtInApp, other.checkoutRefused(CreateCheckoutInput{
		OrganizationID: "org-1", UserID: "owner", CustomerEmail: "owner@example.com", PlanID: "team", BillingPeriod: "monthly",
	}))
	var unchanged *PlanChangeError
	require.ErrorAs(t, other.KeepPlan(t.Context(), "org-1"), &unchanged)
	require.Equal(t, PlanChangeBoughtInApp, unchanged.Problem)
	_, err = other.CancelPlan(t.Context(), "org-1", false)
	require.ErrorAs(t, err, &unchanged)
	require.Equal(t, PlanChangeBoughtInApp, unchanged.Problem)
}

func TestAStoreCancelsFailsAndPaysBack(t *testing.T) {
	m := newMall(t)
	m.sells(m.apple, "1000", proMonthly, StoreActive, m.opened(models.BillingProviderAppStore).ID)
	require.NoError(t, m.hands(models.BillingProviderAppStore, "1000"))
	m.apple.news = StoreNews{SubscriptionID: "1000"}
	tell := func(change func(*StoreSubscription)) Standing {
		t.Helper()
		m.clock = m.clock.Add(time.Hour)
		subscription := m.apple.sold["1000"]
		subscription.UpdatedAt = m.clock
		change(&subscription)
		m.apple.sold["1000"] = subscription
		require.NoError(t, m.AcceptStoreNews(t.Context(), models.BillingProviderAppStore, nil, ""))
		return m.standing()
	}
	canceled := tell(func(s *StoreSubscription) { s.CancelAtPeriodEnd = true })
	require.True(t, canceled.CancelAtPeriodEnd)
	require.True(t, canceled.CanPublish, "a canceled plan runs to its last day")

	failed := tell(func(s *StoreSubscription) {
		s.CancelAtPeriodEnd, s.Status, s.FailedAt = false, StorePastDue, m.clock.Add(-time.Hour)
	})
	require.Equal(t, PlanStatePastDue, failed.State)
	require.True(t, failed.CanPublish, "a failed renewal has its three days in a store as well")
	require.True(t, m.clock.Add(-time.Hour).AddDate(0, 0, 3).Equal(failed.GraceEndsAt), "from the day the store says")
	require.False(t, tell(func(s *StoreSubscription) { s.CancelAtPeriodEnd = true }).CanPublish, "not for somebody who cancels")
	tell(func(s *StoreSubscription) { s.CancelAtPeriodEnd = false })
	m.clock = failed.GraceEndsAt
	require.False(t, m.standing().CanPublish)

	require.Equal(t, PlanStateActive, tell(func(s *StoreSubscription) { s.Status = StoreActive }).State)

	refunded := tell(func(s *StoreSubscription) {
		s.Status, s.EndedAt = StoreEnded, m.clock
		back := s.Payments[0]
		back.ID, back.Kind, back.ProviderPaymentID, back.AmountMinor = back.ID+"_refund", models.BillingPaymentRefunded, back.ID, -back.AmountMinor
		s.Payments = append(s.Payments, back)
	})
	require.Equal(t, PlanStateEnded, refunded.State)
	var left int64
	require.NoError(t, m.db.NewSelect().Model((*models.BillingPayment)(nil)).ColumnExpr("SUM(amount_minor)").Scan(t.Context(), &left))
	require.Zero(t, left)

	// Late news of before cannot start it again.
	late := m.apple.sold["1000"]
	late.Status, late.EndedAt, late.UpdatedAt = StoreActive, time.Time{}, m.clock.Add(-30*time.Minute)
	m.apple.sold["1000"] = late
	require.NoError(t, m.AcceptStoreNews(t.Context(), models.BillingProviderAppStore, nil, ""))
	require.Equal(t, PlanStateEnded, m.standing().State)

	_, err := m.RefundPayment(t.Context(), "pay_1000", "asked", true)
	require.ErrorContains(t, err, "app_store")
}

// Google says that a payment failed but not when, so the first news counts, and
// the news of a later try starts nothing anew.
func TestTheGraceOfAStoreThatDoesNotSaySinceWhen(t *testing.T) {
	m := newMall(t)
	m.sells(m.google, "token-1", proMonthly, StoreTrialing, m.opened(models.BillingProviderGooglePlay).ID)
	require.NoError(t, m.hands(models.BillingProviderGooglePlay, "token-1"))
	fails := func() Standing {
		t.Helper()
		subscription := m.google.sold["token-1"]
		subscription.Status, subscription.UpdatedAt = StorePastDue, m.clock
		m.google.sold["token-1"] = subscription
		m.google.news = StoreNews{SubscriptionID: "token-1"}
		require.NoError(t, m.AcceptStoreNews(t.Context(), models.BillingProviderGooglePlay, nil, ""))
		return m.standing()
	}
	m.clock = m.clock.AddDate(0, 0, 14)
	require.False(t, fails().CanPublish, "nothing was ever paid after the trial")

	paid := newMall(t)
	paid.sells(paid.google, "token-1", proMonthly, StoreActive, paid.opened(models.BillingProviderGooglePlay).ID)
	require.NoError(t, paid.hands(models.BillingProviderGooglePlay, "token-1"))
	m = paid
	m.clock = m.clock.AddDate(0, 1, 0)
	first := m.clock
	require.True(t, fails().CanPublish)
	m.clock = first.AddDate(0, 0, 2)
	require.True(t, first.AddDate(0, 0, 3).Equal(fails().GraceEndsAt))
	m.clock = first.AddDate(0, 0, 3)
	require.False(t, fails().CanPublish)
}

// Somebody opens the website's payment page, buys in the app instead, and the
// page is still open.
func TestAPlanOfAStoreClosesTheOrdersOfTheWebsite(t *testing.T) {
	m := newMall(t)
	order := m.checkout("founder", "monthly")
	m.sells(m.apple, "1000", proMonthly, StoreTrialing, m.opened(models.BillingProviderAppStore).ID)
	fromThePhone := appclient.NewContext(t.Context(), appclient.Client{Platform: appclient.IOS})
	milestones.Expect(fromThePhone, m.db, "owner", milestones.StartedTrial)
	require.NoError(t, m.hands(models.BillingProviderAppStore, "1000"))
	require.Equal(t, paddle.TransactionStatusCanceled, m.paddle.Transactions[order.TransactionID].Status)
	require.Equal(t, "ios", milestonestest.Of(t, m.db, "owner")["started_trial"])
}

func TestGoogleStartsANewSubscriptionForAChangeOfPlan(t *testing.T) {
	m := newMall(t)
	m.sells(m.google, "token-1", proMonthly, StoreActive, m.opened(models.BillingProviderGooglePlay).ID)
	require.NoError(t, m.hands(models.BillingProviderGooglePlay, "token-1"))

	m.clock = m.clock.Add(time.Hour)
	m.sells(m.google, "token-2", teamMonthly, StoreActive, "")
	changed := m.google.sold["token-2"]
	changed.Replaces = "token-1"
	m.google.sold["token-2"] = changed
	m.google.news = StoreNews{SubscriptionID: "token-2"}
	require.NoError(t, m.AcceptStoreNews(t.Context(), models.BillingProviderGooglePlay, nil, ""))
	require.Equal(t, "agency", m.standing().PlanID)

	// The end of the one that was replaced ends nothing.
	m.clock = m.clock.Add(time.Hour)
	m.sells(m.google, "token-1", proMonthly, StoreEnded, "")
	m.google.news = StoreNews{SubscriptionID: "token-1"}
	require.NoError(t, m.AcceptStoreNews(t.Context(), models.BillingProviderGooglePlay, nil, ""))
	require.Equal(t, PlanStateActive, m.standing().State)
	require.Equal(t, "agency", m.standing().PlanID)
}

func TestATestPurchaseGivesThePlanAndIsNoIncome(t *testing.T) {
	m := newMall(t)
	m.sells(m.apple, "1000", proMonthly, StoreActive, m.opened(models.BillingProviderAppStore).ID)
	tested := m.apple.sold["1000"]
	tested.Sandbox = true
	m.apple.sold["1000"] = tested
	require.NoError(t, m.hands(models.BillingProviderAppStore, "1000"))
	require.True(t, m.standing().CanPublish, "Apple's reviewer pays in the sandbox")
	require.True(t, m.stored().Sandbox)
	require.Zero(t, m.count((*models.BillingPayment)(nil)))
}

func TestAPurchaseThatIsNotPaidYetGivesNothing(t *testing.T) {
	m := newMall(t)
	m.sells(m.google, "token-1", proMonthly, StoreActive, m.opened(models.BillingProviderGooglePlay).ID)
	waiting := m.google.sold["token-1"]
	waiting.Pending = true
	m.google.sold["token-1"] = waiting
	pending, err := m.RedeemStorePurchase(t.Context(), models.BillingProviderGooglePlay, "token-1", owner)
	require.NoError(t, err)
	require.True(t, pending)
	require.Equal(t, PlanStateNone, m.standing().State)
	require.Empty(t, m.google.accepted)
}

func TestAStoreIsAskedWhenNothingWasHeardOfARenewal(t *testing.T) {
	m := newMall(t)
	m.sells(m.apple, "1000", proMonthly, StoreActive, m.opened(models.BillingProviderAppStore).ID)
	require.NoError(t, m.hands(models.BillingProviderAppStore, "1000"))
	m.clock = m.clock.AddDate(0, 0, 16)
	m.sells(m.apple, "1000", proMonthly, StoreEnded, "")
	require.NoError(t, m.RefreshOverduePlans(t.Context()))
	require.Equal(t, PlanStateEnded, m.standing().State)
}

func TestWhatIsNoneOfTheStoresIsRefused(t *testing.T) {
	m := newMall(t)
	require.ErrorIs(t, m.hands(models.BillingProviderAppStore, "made up"), ErrStoreProof)
	_, err := m.OpenStorePurchase(t.Context(), models.BillingProviderAppStore, "com.getpostcc.app.gold.monthly", owner)
	require.ErrorIs(t, err, ErrStoreProduct)
	m.sells(m.apple, "1000", "com.somebody.else", StoreActive, "")
	require.ErrorIs(t, m.hands(models.BillingProviderAppStore, "1000"), ErrStoreProduct)
	require.Equal(t, PlanStateNone, m.standing().State)

	plain := newShop(t)
	_, err = plain.OpenStorePurchase(t.Context(), models.BillingProviderAppStore, proMonthly, owner)
	require.True(t, IsConfigurationError(err), "a server without a store sells nothing there")
}

func TestAmountsOfTheStoresAreCountedInTheSmallestUnit(t *testing.T) {
	require.Equal(t, int64(3900), MinorUnits(39_000, "USD"))
	require.Equal(t, int64(5800), MinorUnits(5_800_000, "JPY"))
}
