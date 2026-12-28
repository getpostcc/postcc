package billing

import (
	"sync"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/stretchr/testify/require"
)

const (
	appStore   = models.BillingProviderAppStore
	googlePlay = models.BillingProviderGooglePlay
)

// second is a colleague in org-1; other is a team of the same person.
var (
	second = StoreCustomer{OrganizationID: "org-1", UserID: "user-1"}
	other  = StoreCustomer{OrganizationID: "org-2", UserID: "owner"}
)

func (m *mall) otherTeam() {
	m.t.Helper()
	insert(m.t, m.db,
		&models.Organization{ID: "org-2", Name: "Second", CreatedByID: "owner", CreatedAt: m.clock, UpdatedAt: m.clock},
		&models.Workspace{ID: "ws-2", OrganizationID: "org-2", Name: "Second"},
	)
}

func (m *mall) secondTeam() Standing {
	m.t.Helper()
	standing, err := StandingOf(m.t.Context(), m.db, "org-2", m.clock)
	require.NoError(m.t, err)
	return standing
}

// Google lets a customer pause. The subscription goes on and charges again by
// itself, so nothing else is sold in the meantime.
func TestAPausedPlanIsStillPaidFor(t *testing.T) {
	m := newMall(t)
	m.sells(m.google, "token-1", proMonthly, StoreActive, m.opened(googlePlay).ID)
	require.NoError(t, m.hands(googlePlay, "token-1"))
	m.clock = m.clock.AddDate(0, 0, 14)
	paused := m.google.sold["token-1"]
	paused.Status, paused.UpdatedAt = StorePaused, m.clock
	m.google.sold["token-1"] = paused
	require.NoError(t, m.news(googlePlay, "token-1"))
	require.False(t, m.standing().CanPublish)

	require.Equal(t, CheckoutBoughtInApp, m.checkoutRefused(CreateCheckoutInput{
		OrganizationID: "org-1", UserID: "owner", CustomerEmail: "owner@example.com", PlanID: "team", BillingPeriod: "monthly",
	}))
	for _, store := range []string{appStore, googlePlay} {
		_, err := m.OpenStorePurchase(t.Context(), store, proMonthly, owner)
		require.Equal(t, CheckoutBoughtInApp, m.refused(err), "it is resumed where it was paused")
	}
	m.sells(m.apple, "1000", proMonthly, StoreActive, "")
	require.Equal(t, CheckoutAlreadySubscribed, m.refused(m.hands(appStore, "1000")))

	// It goes on by itself, and the news of it is lost.
	m.clock = m.clock.AddDate(0, 1, 0)
	resumed := m.google.sold["token-1"]
	resumed.Status, resumed.UpdatedAt, resumed.PeriodEnd = StoreActive, m.clock, m.clock.AddDate(0, 1, 0)
	m.google.sold["token-1"] = resumed
	require.NoError(t, m.RefreshOverduePlans(t.Context()))
	require.True(t, m.standing().CanPublish)
}

// The store knows its own customer only, so a colleague's phone would pay for a
// second subscription.
func TestAPlanOfAStoreIsChangedByWhoBoughtIt(t *testing.T) {
	m := newMall(t)
	m.sells(m.apple, "1000", proMonthly, StoreActive, m.opened(appStore).ID)
	require.NoError(t, m.hands(appStore, "1000"))
	_, err := m.OpenStorePurchase(t.Context(), appStore, teamMonthly, second)
	require.Equal(t, CheckoutBoughtByAnother, m.refused(err))
	_, err = m.OpenStorePurchase(t.Context(), appStore, teamMonthly, owner)
	require.NoError(t, err)

	// Once it is over anybody may start the next one.
	m.clock = m.clock.AddDate(0, 0, 15)
	m.sells(m.apple, "1000", proMonthly, StoreEnded, "")
	require.NoError(t, m.news(appStore, "1000"))
	_, err = m.OpenStorePurchase(t.Context(), appStore, teamMonthly, second)
	require.NoError(t, err)
}

// Apple keeps the ID of a subscription when its customer comes back after the
// end, also when they buy for another team then.
func TestOneAppleIDPaysForOneTeamAfterAnother(t *testing.T) {
	// ended is a mall where the plan of org-1 was bought with an Apple ID and is
	// over; told says whether anybody told us.
	ended := func(t *testing.T, told bool) *mall {
		m := newMall(t)
		m.otherTeam()
		m.sells(m.apple, "1000", proMonthly, StoreActive, m.opened(appStore).ID)
		require.NoError(t, m.hands(appStore, "1000"))
		m.clock = m.clock.AddDate(0, 0, 15)
		if told {
			over := m.apple.sold["1000"]
			over.Status, over.EndedAt, over.UpdatedAt = StoreEnded, over.PeriodEnd, m.clock
			m.apple.sold["1000"] = over
			require.NoError(t, m.news(appStore, "1000"))
		}
		m.clock = m.clock.Add(time.Hour)
		return m
	}
	buys := func(m *mall, customer StoreCustomer, product, payment string) {
		m.t.Helper()
		opened, err := m.OpenStorePurchase(m.t.Context(), appStore, product, customer)
		require.NoError(m.t, err)
		m.clock = m.clock.Add(time.Minute)
		m.sells(m.apple, "1000", product, StoreActive, opened.ID)
		bought := m.apple.sold["1000"]
		bought.Payments[0].ID = payment
		m.apple.sold["1000"] = bought
	}
	for name, test := range map[string]struct {
		told bool
		hear func(*mall) error
	}{
		"the phone hands it in":                {true, func(m *mall) error { return m.handsFor(other) }},
		"the phone is offline":                 {true, func(m *mall) error { return m.news(appStore, "1000") }},
		"nobody told that the first was over":  {false, func(m *mall) error { return m.handsFor(other) }},
		"the server asks before anybody tells": {false, func(m *mall) error { return m.RefreshOverduePlans(m.t.Context()) }},
	} {
		t.Run(name, func(t *testing.T) {
			m := ended(t, test.told)
			buys(m, other, teamMonthly, "pay_second")
			require.NoError(t, test.hear(m))
			require.Equal(t, PlanStateActive, m.secondTeam().State)
			require.Equal(t, "agency", m.secondTeam().PlanID)
			require.Equal(t, PlanStateEnded, m.standing().State)
			require.False(t, m.standing().EndedAt.IsZero())

			// It stays there: news, the first team's old phone, the next renewal.
			require.NoError(t, m.news(appStore, "1000"))
			require.Equal(t, CheckoutOfAnotherTeam, m.refused(m.hands(appStore, "1000")))
			require.True(t, m.secondTeam().CanPublish)

			// Money of the first plan that goes back is still the first team's.
			back := models.BillingPayment{
				ID: "pay_1000_refund", Kind: models.BillingPaymentRefunded, ProviderPaymentID: "pay_1000",
				Currency: "USD", AmountMinor: -3900, PaidAt: m.clock,
			}
			m.apple.news = StoreNews{SubscriptionID: "1000", Payments: []models.BillingPayment{back}}
			require.NoError(t, m.AcceptStoreNews(t.Context(), appStore, nil, ""))
			var payments []models.BillingPayment
			require.NoError(t, m.db.NewSelect().Model(&payments).OrderExpr("id").Scan(t.Context()))
			require.Len(t, payments, 3)
			whose := map[string]string{}
			for _, payment := range payments {
				whose[payment.ID] = payment.OrganizationID
			}
			require.Equal(t, map[string]string{"pay_1000": "org-1", "pay_1000_refund": "org-1", "pay_second": "org-2"}, whose)

			// And back again, after that one is over as well.
			m.clock = m.clock.AddDate(0, 0, 15)
			buys(m, owner, proMonthly, "pay_third")
			require.NoError(t, m.hands(appStore, "1000"))
			require.Equal(t, PlanStateActive, m.standing().State)
			require.Equal(t, PlanStateEnded, m.secondTeam().State)
		})
	}

	t.Run("not while the first team uses it", func(t *testing.T) {
		m := newMall(t)
		m.otherTeam()
		m.sells(m.apple, "1000", proMonthly, StoreActive, m.opened(appStore).ID)
		require.NoError(t, m.hands(appStore, "1000"))
		for _, wait := range []time.Duration{time.Hour, 14*24*time.Hour - 2*time.Hour} {
			// Also not a moment before the end, to pay after it.
			m.clock = m.clock.Add(wait)
			_, err := m.OpenStorePurchase(t.Context(), appStore, teamMonthly, other)
			require.Equal(t, CheckoutPaysForAnotherTeam, m.refused(err), "before the store takes any money")
		}
		require.Equal(t, 1, m.count((*models.StorePurchase)(nil)))
		m.clock = m.clock.Add(time.Hour)
		buys(m, other, teamMonthly, "pay_second")
		require.NoError(t, m.handsFor(other))
		require.Equal(t, PlanStateActive, m.secondTeam().State)
	})

	t.Run("not in the days a failed payment has", func(t *testing.T) {
		m := ended(t, false)
		failed := m.apple.sold["1000"]
		failed.Status, failed.FailedAt, failed.UpdatedAt = StorePastDue, failed.PeriodEnd, m.clock
		m.apple.sold["1000"] = failed
		require.NoError(t, m.news(appStore, "1000"))
		require.True(t, m.standing().CanPublish)
		_, err := m.OpenStorePurchase(t.Context(), appStore, teamMonthly, other)
		require.Equal(t, CheckoutPaysForAnotherTeam, m.refused(err))
		m.clock = m.clock.AddDate(0, 0, 3)
		buys(m, other, teamMonthly, "pay_second")
		require.NoError(t, m.handsFor(other))
	})

	t.Run("not when it was renewed and nobody told", func(t *testing.T) {
		m := ended(t, false)
		renewed := m.apple.sold["1000"]
		renewed.UpdatedAt, renewed.PeriodEnd = m.clock, m.clock.AddDate(0, 0, 14)
		m.apple.sold["1000"] = renewed
		_, err := m.OpenStorePurchase(t.Context(), appStore, teamMonthly, other)
		require.Equal(t, CheckoutPaysForAnotherTeam, m.refused(err))
		m.apple.err = StoreProviderError("the App Store could not be reached")
		_, err = m.OpenStorePurchase(t.Context(), appStore, teamMonthly, other)
		require.True(t, IsProviderError(err), "nobody pays while we do not know")
		m.apple.err = ErrStoreSubscriptionGone
		_, err = m.OpenStorePurchase(t.Context(), appStore, teamMonthly, other)
		require.NoError(t, err)
	})

	// Both pages were open before anybody paid.
	t.Run("not with an ID from before", func(t *testing.T) {
		m := newMall(t)
		m.otherTeam()
		first, err := m.OpenStorePurchase(t.Context(), appStore, proMonthly, owner)
		require.NoError(t, err)
		late, err := m.OpenStorePurchase(t.Context(), appStore, teamMonthly, other)
		require.NoError(t, err)
		m.sells(m.apple, "1000", proMonthly, StoreActive, first.ID)
		require.NoError(t, m.hands(appStore, "1000"))
		m.clock = m.clock.Add(time.Hour)
		m.sells(m.apple, "1000", teamMonthly, StoreActive, late.ID)
		require.Equal(t, CheckoutOfAnotherTeam, m.refused(m.handsFor(other)))
		require.NoError(t, m.news(appStore, "1000"))
		require.Equal(t, "agency", m.standing().PlanID, "it is one subscription, and it is the first team's")

		// Its renewals carry the second team's ID from now on.
		m.clock = m.clock.AddDate(0, 0, 14).Add(time.Minute)
		renewed := m.apple.sold["1000"]
		renewed.UpdatedAt, renewed.PeriodEnd = m.clock, m.clock.AddDate(0, 0, 14)
		m.apple.sold["1000"] = renewed
		require.NoError(t, m.news(appStore, "1000"))
		require.True(t, m.standing().CanPublish)
		require.Equal(t, PlanStateNone, m.secondTeam().State)
	})
}

// Two accounts here can be one customer of the store. Apple says so in what it
// signs, and the app says who is about to pay.
func TestTwoAccountsWithOneAppleID(t *testing.T) {
	m := newMall(t)
	m.otherTeam()
	m.sells(m.apple, "1000", proMonthly, StoreActive, m.opened(appStore).ID)
	bought := m.apple.sold["1000"]
	bought.Customer = "apple-id-1"
	m.apple.sold["1000"] = bought
	require.NoError(t, m.hands(appStore, "1000"))
	opens := func(appleID string) error {
		_, err := m.OpenStorePurchase(t.Context(), appStore, teamMonthly,
			StoreCustomer{OrganizationID: "org-2", UserID: "user-1", AppTransactionID: appleID})
		return err
	}
	require.Equal(t, CheckoutPaysForAnotherTeam, m.refused(opens("apple-id-1")))
	require.NoError(t, opens("apple-id-2"))
	require.NoError(t, opens(""), "an app that does not say who pays")
	m.clock = m.clock.AddDate(0, 0, 15)
	require.NoError(t, opens("apple-id-1"), "the first plan is over")
}

// Only a phone store resumes a paused subscription by itself here. For Paddle
// nothing changes.
func TestAPlanPausedAtPaddleIsNotPaidFor(t *testing.T) {
	m := newMall(t)
	m.subscribe("founder")
	m.set("status", subscriptionPaused)
	m.clock = m.clock.AddDate(0, 2, 0)
	plan, err := liveSubscription(t.Context(), m.db, "org-1")
	require.NoError(t, err)
	require.Nil(t, plan)
	require.False(t, paidFor(models.BillingSubscription{Provider: models.BillingProviderPaddle, Status: subscriptionPaused}))
	require.True(t, paidFor(models.BillingSubscription{Provider: googlePlay, Status: subscriptionPaused}))
	_, err = m.OpenStorePurchase(t.Context(), appStore, proMonthly, owner)
	require.NoError(t, err)
}

func (m *mall) handsFor(customer StoreCustomer) error {
	_, err := m.RedeemStorePurchase(m.t.Context(), appStore, "1000", customer)
	return err
}

func TestTheSamePurchaseHandedInAtOnce(t *testing.T) {
	const rounds, phones = 12, 6
	m := newMall(t)
	for round := range rounds {
		id := "token-" + string(rune('a'+round))
		opened := StorePurchaseOpened{}
		if round%2 == 0 {
			opened = m.opened(googlePlay)
		}
		m.sells(m.google, id, proMonthly, StoreActive, opened.ID)
		var wait sync.WaitGroup
		failed := make(chan error, phones)
		start := make(chan struct{})
		for range phones {
			wait.Go(func() {
				<-start
				_, err := m.RedeemStorePurchase(t.Context(), googlePlay, id, owner)
				failed <- err
			})
		}
		close(start)
		wait.Wait()
		close(failed)
		for err := range failed {
			require.NoError(t, err)
		}
		bound, err := m.db.NewSelect().Model((*models.StorePurchase)(nil)).Where("subscription_id = ?", id).Count(t.Context())
		require.NoError(t, err)
		require.EqualValues(t, 1, bound)
		// The next round starts without a plan.
		_, err = m.db.NewDelete().Model((*models.BillingSubscription)(nil)).Where("TRUE").Exec(t.Context())
		require.NoError(t, err)
	}
}

// What Google says about the money can fail alone. The customer has paid, and
// Google takes a purchase back that nobody accepts, so the plan does not wait.
func TestAPlanIsGivenAlthoughItsAmountIsNotKnown(t *testing.T) {
	m := newMall(t)
	m.sells(m.google, "token-1", proMonthly, StoreActive, m.opened(googlePlay).ID)
	known := m.google.sold["token-1"]
	unpriced := known
	unpriced.Payments, unpriced.Unpriced = nil, StoreProviderError("Google Play answered 403")
	m.google.sold["token-1"] = unpriced

	require.NoError(t, m.hands(googlePlay, "token-1"), "the customer has the plan, and nothing to do")
	require.True(t, m.standing().CanPublish)
	require.Equal(t, []string{"token-1"}, m.google.accepted)
	require.Zero(t, m.count((*models.BillingPayment)(nil)))
	require.True(t, IsProviderError(m.news(googlePlay, "token-1")), "so Google tells it again")

	m.clock = m.clock.AddDate(0, 0, 1).Add(time.Minute)
	known.UpdatedAt = m.clock
	m.google.sold["token-1"] = known
	require.NoError(t, m.RefreshOverduePlans(t.Context()))
	require.Equal(t, 1, m.count((*models.BillingPayment)(nil)), "and it is written down later")
}

// The trial is one for a person, wherever they had it.
func TestTheTrialOfTheWebsiteIsNotGivenAgainInAStore(t *testing.T) {
	m := newMall(t)
	customer := owner
	customer.AppTransactionID = "app-transaction"
	fresh, err := m.OpenStorePurchase(t.Context(), appStore, proMonthly, customer)
	require.NoError(t, err)
	require.Equal(t, TrialDays, fresh.TrialDays)
	require.Empty(t, fresh.WithoutTrial)

	m.trialUsed()
	again, err := m.OpenStorePurchase(t.Context(), appStore, proMonthly, customer)
	require.NoError(t, err)
	require.Zero(t, again.TrialDays)
	require.Equal(t, "no trial of "+proMonthly+" for app-transaction", again.WithoutTrial)
	play, err := m.OpenStorePurchase(t.Context(), googlePlay, proMonthly, customer)
	require.NoError(t, err)
	require.Zero(t, play.TrialDays)
}

func TestARefundNobodyHeardOfEndsThePlan(t *testing.T) {
	m := newMall(t)
	m.sells(m.apple, "1000", proMonthly, StoreActive, m.opened(appStore).ID)
	sold := m.apple.sold["1000"]
	sold.PeriodEnd = m.clock.AddDate(1, 0, 0)
	m.apple.sold["1000"] = sold
	require.NoError(t, m.hands(appStore, "1000"))
	refresh := func(after time.Duration) int {
		t.Helper()
		m.clock = m.clock.Add(after)
		before := m.apple.asked
		if sold := m.apple.sold["1000"]; sold.Status == StoreActive {
			sold.UpdatedAt = m.clock
			m.apple.sold["1000"] = sold
		}
		require.NoError(t, m.RefreshOverduePlans(t.Context()))
		return m.apple.asked - before
	}
	require.Zero(t, refresh(time.Hour), "a plan that is not over is asked about once a day")
	require.Equal(t, 1, refresh(24*time.Hour))
	require.Zero(t, refresh(time.Hour))
	require.True(t, m.standing().CanPublish)

	back := m.apple.sold["1000"]
	back.Status, back.EndedAt, back.UpdatedAt = StoreEnded, m.clock.Add(time.Hour), m.clock.Add(24*time.Hour)
	m.apple.sold["1000"] = back
	require.Equal(t, 1, refresh(24*time.Hour))
	require.Equal(t, PlanStateEnded, m.standing().State)
}

func TestAPlanItsStoreDoesNotKnowEnds(t *testing.T) {
	m := newMall(t)
	m.sells(m.google, "token-1", proMonthly, StoreActive, m.opened(googlePlay).ID)
	require.NoError(t, m.hands(googlePlay, "token-1"))
	end := m.standing().PeriodEnd
	delete(m.google.sold, "token-1")

	// A wrong setting here gets the same answer, so it ends nothing that is paid
	// for, nor in the days a failed renewal has.
	m.clock = m.clock.AddDate(0, 0, 2)
	require.ErrorIs(t, m.RefreshOverduePlans(t.Context()), ErrStoreSubscriptionGone)
	require.True(t, m.standing().CanPublish)
	m.clock = end.AddDate(0, 0, 2)
	require.ErrorIs(t, m.RefreshOverduePlans(t.Context()), ErrStoreSubscriptionGone)
	require.True(t, m.standing().CanPublish)

	m.clock = end.AddDate(0, 0, 3).Add(time.Hour)
	require.NoError(t, m.RefreshOverduePlans(t.Context()))
	require.Equal(t, PlanStateEnded, m.standing().State)
	require.False(t, m.standing().CanPublish)
	require.True(t, end.Equal(m.standing().EndedAt))
	_, err := m.OpenStorePurchase(t.Context(), appStore, proMonthly, owner)
	require.NoError(t, err)
}

// Apple gives nothing back by itself, and only the customer can cancel there,
// so somebody has to write to them.
func TestTheOperatorsHearOfAPlanPaidForTwice(t *testing.T) {
	for _, store := range []string{appStore, googlePlay} {
		t.Run(store, func(t *testing.T) {
			m := newMall(t)
			opened := m.opened(store)
			m.subscribe("founder")
			phone := map[string]*fakeStore{appStore: m.apple, googlePlay: m.google}[store]
			m.sells(phone, "bought-twice", proMonthly, StoreActive, opened.ID)
			for range 2 {
				require.Equal(t, CheckoutAlreadySubscribed, m.refused(m.hands(store, "bought-twice")))
				require.Equal(t, CheckoutAlreadySubscribed, m.refused(m.news(store, "bought-twice")))
			}
			told := &operators{}
			for range 3 {
				m.clock = m.clock.Add(time.Hour)
				require.NoError(t, m.SettleReturns(t.Context(), told))
			}
			require.Len(t, told.told, 1)
			require.Contains(t, told.told[0].Body, "org-1")
			require.Contains(t, told.told[0].Body, opened.ID)
			require.NotContains(t, told.told[0].Body, "Paddle")
			require.NotContains(t, told.told[0].Body+told.told[0].ID, "bought-twice", "a purchase is nobody's business")
			require.LessOrEqual(t, len(told.told[0].Body), 500)
		})
	}

	// A server that sells in the phone stores only, and nobody pays in a test.
	m := newMall(t)
	m.sells(m.apple, "1000", proMonthly, StoreActive, m.opened(appStore).ID)
	require.NoError(t, m.hands(appStore, "1000"))
	m.provider.Provider = nil
	m.sells(m.google, "tested", proMonthly, StoreActive, "")
	tested := m.google.sold["tested"]
	tested.Sandbox = true
	m.google.sold["tested"] = tested
	require.Error(t, m.hands(googlePlay, "tested"))
	told := &operators{}
	require.NoError(t, m.SettleReturns(t.Context(), told))
	require.Empty(t, told.told)
	m.sells(m.google, "paid", proMonthly, StoreActive, "")
	require.Error(t, m.hands(googlePlay, "paid"))
	require.NoError(t, m.SettleReturns(t.Context(), told))
	require.Len(t, told.told, 1)
}
