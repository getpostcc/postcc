package billing

import (
	"database/sql"
	"testing"
	"time"

	paddle "github.com/PaddleHQ/paddle-go-sdk/v5"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/billing/paddletest"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/stretchr/testify/require"
)

// trialUsed records that the shop's organization and its owner had their trial.
func (s *shop) trialUsed() {
	s.t.Helper()
	require.NoError(s.t, s.rememberTrial(s.t.Context(), s.db, "org-1", "owner", s.clock))
}

func (s *shop) checkoutRefused(input CreateCheckoutInput) CheckoutProblem {
	s.t.Helper()
	if input.CustomerEmail == "" {
		input.CustomerEmail = "owner@example.com"
	}
	_, err := s.CreateCheckout(s.t.Context(), input)
	var refusal *CheckoutError
	require.ErrorAs(s.t, err, &refusal)
	return refusal.Problem
}

// The whole way of a new customer: the order is opened by the server with the
// price that starts with the trial, and the plan runs once the browser asks
// after the payment, before any webhook has arrived.
func TestAFirstPlanStartsWithATrialWithoutWaitingForAWebhook(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	order := s.checkout("founder", "monthly")
	require.Equal(t, 14, order.TrialDays)
	require.Zero(t, order.DueTodayUSD)
	require.Equal(t, 19, order.ListPriceUSD)
	require.Equal(t, s.clock.AddDate(0, 0, 14), order.FirstChargeAt)
	transaction := s.paddle.Transactions[order.TransactionID]
	require.Equal(t, "pri_founder:monthly:trial", transaction.Items[0].Price.ID)
	require.Equal(t, paddle.CustomData{"checkout_id": order.ID, "organization_id": "org-1"}, transaction.CustomData)

	waiting, err := s.ConfirmCheckout(t.Context(), order.ID, "owner")
	require.NoError(t, err)
	require.Equal(t, "pending", waiting.Status)

	subscription := s.paddle.Pay(order.TransactionID)
	_, err = s.ConfirmCheckout(t.Context(), order.ID, "user-1")
	require.ErrorIs(t, err, sql.ErrNoRows, "a checkout answers only the person who opened it")
	first, err := s.ConfirmCheckout(t.Context(), order.ID, "owner")
	require.NoError(t, err)
	require.Equal(t, CheckoutReturnResult{
		Status: "success", ReturnPath: "/compose?draft=launch", PlanID: "founder", BillingPeriod: "monthly",
		Consumed: true, NewlyConsumed: true,
	}, first)
	second, err := s.ConfirmCheckout(t.Context(), order.ID, "owner")
	require.NoError(t, err)
	require.Equal(t, CheckoutReturnResult{Status: "success", PlanID: "founder", BillingPeriod: "monthly", Consumed: true}, second)

	stored := s.stored()
	require.Equal(t, subscription.ID, stored.ProviderSubscriptionID)
	require.Equal(t, "paddle", stored.Provider)
	require.Equal(t, "trialing", stored.Status)
	require.Equal(t, "founder", stored.PlanID)
	require.Equal(t, "monthly", stored.BillingPeriod)
	require.True(t, s.clock.AddDate(0, 0, 14).Equal(stored.CurrentPeriodEnd))
	decision, err := entitlements.NewSubscriptionService(s.db, entitlements.NewCloudBootstrapService()).
		Check(t.Context(), entitlements.Request{WorkspaceID: "ws-1", Limit: entitlements.LimitSocialAccounts, Current: 4, Amount: 1})
	require.NoError(t, err)
	require.True(t, decision.Allowed)

	// The webhook brings the same news afterwards.
	require.NoError(t, s.event("subscription.created", `{"id":"`+subscription.ID+`"}`))
	require.Equal(t, stored, s.stored())
}

func TestAnOrganizationWithAPlanCannotBuyASecond(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	open := s.checkout("team", "monthly")
	s.subscribe("founder")
	input := CreateCheckoutInput{OrganizationID: "org-1", UserID: "owner", PlanID: "team", BillingPeriod: "monthly"}
	require.Equal(t, CheckoutAlreadySubscribed, s.checkoutRefused(input))
	_, err := s.ResumeCheckout(t.Context(), open.ID, "owner", "owner@example.com")
	var refusal *CheckoutError
	require.ErrorAs(t, err, &refusal)
	require.Equal(t, CheckoutAlreadySubscribed, refusal.Problem)

	for provider, want := range map[string]CheckoutProblem{
		models.BillingProviderAdmin: CheckoutGifted, models.BillingProviderAppStore: CheckoutBoughtInApp,
		models.BillingProviderGooglePlay: CheckoutBoughtInApp,
	} {
		_, err := s.db.NewUpdate().Model((*models.BillingSubscription)(nil)).Set("provider = ?", provider).Where("TRUE").Exec(t.Context())
		require.NoError(t, err)
		require.Equal(t, want, s.checkoutRefused(input), provider)
	}
	_, err = s.db.NewUpdate().Model((*models.BillingSubscription)(nil)).Set("provider = 'paddle'").Set("status = 'past_due'").Where("TRUE").Exec(t.Context())
	require.NoError(t, err)
	require.Equal(t, CheckoutPastDue, s.checkoutRefused(input))
}

func TestTheTrialIsGivenOnceToAnOrganizationAPersonAndAChannel(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	now := s.clock
	insert(t, s.db,
		&models.Organization{ID: "org-2", Name: "Second", CreatedByID: "owner", CreatedAt: now, UpdatedAt: now},
		&models.Organization{ID: "org-3", Name: "Friend", CreatedByID: "user-1", CreatedAt: now, UpdatedAt: now},
		&models.Workspace{ID: "ws-3", OrganizationID: "org-3", Name: "Friend"},
		&models.User{ID: "alias", Email: "Own.er+again@example.com", PasswordHash: "hash"},
		&models.User{ID: "owner-alias", Email: "owner+again@example.com", PasswordHash: "hash"},
	)
	days := func(organizationID, userID string) int {
		t.Helper()
		offer, err := s.Offer(t.Context(), organizationID, userID)
		require.NoError(t, err)
		require.Equal(t, now.AddDate(0, 0, offer.TrialDays), offer.FirstChargeAt)
		return offer.TrialDays
	}
	require.Equal(t, 14, days("org-1", "owner"))
	s.subscribe("founder")

	require.Zero(t, days("org-1", "user-1"), "the organization had it")
	require.Zero(t, days("org-2", "owner"), "the person had it")
	require.Zero(t, days("org-2", "owner-alias"), "another spelling of the same mailbox")
	require.Equal(t, 14, days("org-2", "alias"), "another mailbox")
	require.Equal(t, 14, days("org-3", "user-1"))

	account := func(id, workspaceID string) *models.SocialAccount {
		return &models.SocialAccount{ID: id, WorkspaceID: workspaceID, Slug: id, Platform: "youtube", AccountID: "UC_same", AccessTokenEnc: []byte("x"), IsActive: true}
	}
	insert(t, s.db, account("acc-1", "ws-1"), account("acc-3", "ws-3"))
	require.Zero(t, days("org-3", "user-1"), "the channel had it")

	// Without a trial the first payment is due today.
	order, err := s.CreateCheckout(t.Context(), CreateCheckoutInput{
		OrganizationID: "org-3", UserID: "user-1", CustomerEmail: "user-1@example.com", PlanID: "team", BillingPeriod: "annual",
	})
	require.NoError(t, err)
	require.Zero(t, order.TrialDays)
	require.Equal(t, 390, order.DueTodayUSD)
	require.Equal(t, "pri_team:annual", s.paddle.Transactions[order.TransactionID].Items[0].Price.ID)
}

// Somebody who opens the price with the trial by hand gets no second one.
func TestATrialThatWasNotOfferedIsEndedAtOnce(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.trialUsed()
	order := s.checkout("team", "monthly")
	s.paddle.Transactions[order.TransactionID].Items[0].Price = *s.paddle.Price("pri_team:monthly:trial")
	s.paddle.Pay(order.TransactionID)
	confirmed, err := s.ConfirmCheckout(t.Context(), order.ID, "owner")
	require.NoError(t, err)
	require.Equal(t, "failed", confirmed.Status)
	require.Equal(t, "trial_used", confirmed.Refused)
	require.False(t, confirmed.PaidBack, "a trial takes no money")
	require.Len(t, s.paddle.Canceled, 1)
	exists, err := s.db.NewSelect().Model((*models.BillingSubscription)(nil)).Exists(t.Context())
	require.NoError(t, err)
	require.False(t, exists)
}

func TestAnOpenCheckoutFollowsTheOfferOfToday(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	order := s.checkout("team", "monthly")
	again, err := s.ResumeCheckout(t.Context(), order.ID, "owner", "owner@example.com")
	require.NoError(t, err)
	require.Equal(t, order.TransactionID, again.TransactionID, "the same order is opened again")

	s.trialUsed()
	again, err = s.ResumeCheckout(t.Context(), order.ID, "owner", "owner@example.com")
	require.NoError(t, err)
	require.NotEqual(t, order.TransactionID, again.TransactionID)
	require.Equal(t, paddle.TransactionStatusCanceled, s.paddle.Transactions[order.TransactionID].Status, "only one of them can be paid")
	require.Equal(t, "pri_team:monthly", s.paddle.Transactions[again.TransactionID].Items[0].Price.ID)
	require.Equal(t, 39, again.DueTodayUSD)

	s.paddle.Pay(again.TransactionID)
	_, err = s.ConfirmCheckout(t.Context(), order.ID, "owner")
	require.NoError(t, err)
	_, err = s.ResumeCheckout(t.Context(), order.ID, "owner", "owner@example.com")
	var refusal *CheckoutError
	require.ErrorAs(t, err, &refusal)
	require.Equal(t, CheckoutClosed, refusal.Problem)
}

// Starter was left open and Pro bought instead, which took Starter's order back.
// When Pro has ended, the old link opens an order that can be paid.
func TestAnOrderThatWasTakenBackIsNotOpenedAgain(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.trialUsed()
	left := s.checkout("founder", "monthly")
	plan := s.paddle.Pay(s.checkout("team", "monthly").TransactionID)
	require.NoError(t, s.reload(plan.ID))
	require.Equal(t, paddle.TransactionStatusCanceled, s.paddle.Transactions[left.TransactionID].Status)
	s.clock = s.clock.AddDate(0, 3, 0)
	_, err := s.provider.Cancel(t.Context(), plan.ID, true)
	require.NoError(t, err)
	require.NoError(t, s.reload(plan.ID))
	require.Equal(t, "canceled", s.stored().Status)

	again, err := s.ResumeCheckout(t.Context(), left.ID, "owner", "owner@example.com")
	require.NoError(t, err)
	require.NotEqual(t, left.TransactionID, again.TransactionID)
	require.Equal(t, paddle.TransactionStatusDraft, s.paddle.Transactions[again.TransactionID].Status)
}

// What Paddle would charge is compared with the catalogue before anybody pays.
func TestAPriceThatDiffersFromTheCatalogueIsNeverSold(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*paddletest.Paddle, *paddle.Price){
		"amount":       func(_ *paddletest.Paddle, price *paddle.Price) { price.UnitPrice.Amount = "2900" },
		"currency":     func(_ *paddletest.Paddle, price *paddle.Price) { price.UnitPrice.CurrencyCode = paddle.CurrencyCodeEUR },
		"period":       func(_ *paddletest.Paddle, price *paddle.Price) { price.BillingCycle.Interval = paddle.IntervalYear },
		"trial length": func(_ *paddletest.Paddle, price *paddle.Price) { price.TrialPeriod.Frequency = 7 },
		"trial card":   func(_ *paddletest.Paddle, price *paddle.Price) { price.TrialPeriod.RequiresPaymentMethod = false },
		"no trial":     func(_ *paddletest.Paddle, price *paddle.Price) { price.TrialPeriod = nil },
		"missing":      func(_ *paddletest.Paddle, price *paddle.Price) { price.CustomData = nil },
		"twice": func(fake *paddletest.Paddle, price *paddle.Price) {
			twin := *price
			twin.ID = "pri_twin"
			fake.Prices = append(fake.Prices, &twin)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := newFakePaddle(time.Now)
			provider := &paddleProvider{api: fake, now: time.Now}
			offer := Offer{PlanID: "founder", BillingPeriod: "monthly", Trial: true}
			change(fake, fake.Price("pri_founder:monthly:trial"))
			_, err := provider.PriceID(t.Context(), offer)
			require.True(t, IsConfigurationError(err), "%v", err)
			require.Empty(t, fake.Transactions)
		})
	}
}

func TestPaddlesPricesAreAskedForOnceAnHour(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.checkout("founder", "monthly")
	s.checkout("team", "annual")
	require.Equal(t, 1, s.paddle.Listed)
	s.clock = s.clock.Add(time.Hour + time.Second)
	s.checkout("founder", "monthly")
	require.Equal(t, 2, s.paddle.Listed)
}
