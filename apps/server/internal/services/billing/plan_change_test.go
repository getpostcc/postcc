package billing

import (
	"encoding/json"
	"testing"
	"time"

	paddle "github.com/PaddleHQ/paddle-go-sdk/v5"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/stretchr/testify/require"
)

func (s *shop) set(column string, value any) {
	s.t.Helper()
	_, err := s.db.NewUpdate().Model((*models.BillingSubscription)(nil)).Set(column+" = ?", value).
		Where("organization_id = ?", "org-1").Exec(s.t.Context())
	require.NoError(s.t, err)
}

func sent(t *testing.T, request any) string {
	t.Helper()
	body, err := json.Marshal(request)
	require.NoError(t, err)
	return string(body)
}

func TestPlanChangeIsPreviewedAndAppliedOnTheSameSubscription(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.trialUsed()
	subscription := s.subscribe("founder")
	change := PlanChangeInput{OrganizationID: "org-1", PlanID: "agency", BillingPeriod: "annual"}

	nextBill := s.clock.AddDate(1, 0, 0).Format(time.RFC3339)
	s.paddle.Preview = &paddle.SubscriptionPreview{
		CurrencyCode: paddle.CurrencyCodeUSD, NextBilledAt: &nextBill,
		RecurringTransactionDetails: paddle.TransactionDetailsPreview{Totals: paddle.TransactionTotals{Total: "99000"}},
		UpdateSummary: &paddle.SubscriptionPreviewUpdateSummary{
			Result: paddle.UpdateSummaryResult{Action: paddle.UpdateSummaryResultActionCharge, Amount: "97740", CurrencyCode: paddle.CurrencyCodeUSD},
		},
	}
	quote, err := s.PreviewPlanChange(t.Context(), change)
	require.NoError(t, err)
	require.Equal(t, PlanChangeQuote{
		PlanID: "agency", BillingPeriod: "annual", CurrentPlanID: "founder", CurrentBillingPeriod: "monthly",
		ChangePreview: ChangePreview{
			Action: "charge", Amount: 97740, Currency: "USD", RecurringAmount: 99000, NextBilledAt: s.clock.AddDate(1, 0, 0),
		},
		Limits: canonicalPlanCatalog["agency"].Limits,
	}, quote)
	const items = `[{"price_id":"pri_agency:annual","quantity":1}]`
	require.JSONEq(t, `{"items":`+items+`,"proration_billing_mode":"prorated_immediately"}`, sent(t, s.paddle.Previewed))
	require.Equal(t, "founder", s.stored().PlanID, "a preview changes nothing")

	result, err := s.ChangePlan(t.Context(), change)
	require.NoError(t, err)
	require.Equal(t, PlanChangeResult{PlanID: "agency", BillingPeriod: "annual"}, result)
	require.JSONEq(t, `{"items":`+items+`,"proration_billing_mode":"prorated_immediately","on_payment_failure":"prevent_change"}`, sent(t, s.paddle.Updated))
	stored := s.stored()
	require.Equal(t, subscription.ID, stored.ProviderSubscriptionID)
	require.Equal(t, "agency", stored.PlanID)
	require.Equal(t, "annual", stored.BillingPeriod)
	require.EqualValues(t, 100, s.limits()[entitlements.LimitSocialAccounts], "the new limits hold at once")
}

// In the trial nothing was paid: a change costs nothing, and the trial ends
// when it would have ended.
func TestAChangeInTheTrialCostsNothingAndKeepsIt(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.subscribe("founder")
	ends := s.stored().CurrentPeriodEnd
	_, err := s.ChangePlan(t.Context(), PlanChangeInput{OrganizationID: "org-1", PlanID: "team", BillingPeriod: "monthly"})
	require.NoError(t, err)
	require.JSONEq(t, `{"items":[{"price_id":"pri_team:monthly","quantity":1}],"proration_billing_mode":"do_not_bill","on_payment_failure":"prevent_change"}`, sent(t, s.paddle.Updated))
	require.Equal(t, "team", s.stored().PlanID)
	require.Equal(t, "trialing", s.stored().Status)
	require.True(t, ends.Equal(s.stored().CurrentPeriodEnd))
}

func TestPlanChangeIsRefusedWithAReasonAndChangesNothing(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.subscribe("founder")
	toPro := PlanChangeInput{OrganizationID: "org-1", PlanID: "team", BillingPeriod: "monthly"}
	refused := func(input PlanChangeInput) PlanChangeProblem {
		t.Helper()
		_, previewErr := s.PreviewPlanChange(t.Context(), input)
		_, changeErr := s.ChangePlan(t.Context(), input)
		var fromPreview, fromChange *PlanChangeError
		require.ErrorAs(t, previewErr, &fromPreview)
		require.ErrorAs(t, changeErr, &fromChange)
		require.Equal(t, fromPreview.Problem, fromChange.Problem)
		return fromChange.Problem
	}
	require.Equal(t, PlanChangeSamePlan, refused(PlanChangeInput{OrganizationID: "org-1", PlanID: "founder", BillingPeriod: "monthly"}))
	require.Equal(t, PlanChangeNoSubscription, refused(PlanChangeInput{OrganizationID: "org-none", PlanID: "team"}))
	s.set("cancel_at_period_end", true)
	require.Equal(t, PlanChangeCancellationScheduled, refused(toPro))
	s.set("cancel_at_period_end", false)
	for status, want := range map[string]PlanChangeProblem{
		"past_due": PlanChangePastDue, "paused": PlanChangeNotActive, "canceled": PlanChangeNoSubscription,
	} {
		s.set("status", status)
		require.Equal(t, want, refused(toPro), status)
	}
	s.set("status", "active")
	for provider, want := range map[string]PlanChangeProblem{
		"admin": PlanChangeGifted, "app_store": PlanChangeBoughtInApp, "google_play": PlanChangeBoughtInApp,
	} {
		s.set("provider", provider)
		require.Equal(t, want, refused(toPro), provider)
	}
	s.set("provider", "paddle")
	require.Nil(t, s.paddle.Previewed, "a refusal known here never reaches Paddle")
	require.Nil(t, s.paddle.Updated)

	// Paddle could not collect what the change costs: the plan stays.
	for err, want := range map[error]PlanChangeProblem{
		paddle.ErrSubscriptionPaymentDeclined: PlanChangePaymentDeclined,
		paddle.ErrSubscriptionLockedRenewal:   PlanChangeRenewalDue,
	} {
		s.paddle.ChangeErr = err
		require.Equal(t, want, refused(toPro))
	}
	require.NotNil(t, s.paddle.Updated)
	require.Equal(t, "founder", s.stored().PlanID)

	_, err := s.ChangePlan(t.Context(), PlanChangeInput{OrganizationID: "org-1", PlanID: "enterprise"})
	require.Error(t, err)
	var refusal *PlanChangeError
	require.NotErrorAs(t, err, &refusal, "an unknown plan is a bad request, not a refusal")
}

func TestAPlanIsCanceledForTheEndOfThePeriodAndKeptAgain(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.subscribe("founder")
	trialEnds := s.stored().CurrentPeriodEnd
	for range 2 {
		ends, err := s.CancelPlan(t.Context(), "org-1", false)
		require.NoError(t, err)
		require.True(t, trialEnds.Equal(ends))
	}
	require.Len(t, s.paddle.Canceled, 1, "asking twice cancels once")
	require.Equal(t, paddle.EffectiveFromNextBillingPeriod, *s.paddle.Canceled[0].EffectiveFrom)
	require.True(t, s.stored().CancelAtPeriodEnd)
	require.Equal(t, "trialing", s.stored().Status, "the plan runs on until then")

	require.NoError(t, s.KeepPlan(t.Context(), "org-1"))
	require.JSONEq(t, `{"scheduled_change":null}`, sent(t, s.paddle.Updated))
	require.False(t, s.stored().CancelAtPeriodEnd)
	s.paddle.Updated = nil
	require.NoError(t, s.KeepPlan(t.Context(), "org-1"))
	require.Nil(t, s.paddle.Updated)

	// Whoever wants to delete the organization today ends the plan now.
	s.clock = s.clock.Add(time.Hour)
	ended, err := s.CancelPlan(t.Context(), "org-1", true)
	require.NoError(t, err)
	require.True(t, s.clock.Equal(ended))
	require.Equal(t, "canceled", s.stored().Status)

	s.set("status", "active")
	s.set("provider", "admin")
	_, err = s.CancelPlan(t.Context(), "org-1", false)
	var refusal *PlanChangeError
	require.ErrorAs(t, err, &refusal)
	require.Equal(t, PlanChangeGifted, refusal.Problem)
}

// With an unpaid bill there is no paid time left to wait for.
func TestAPlanWithAFailedPaymentIsCanceledNow(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.subscribe("founder")
	s.set("status", "past_due")
	_, err := s.CancelPlan(t.Context(), "org-1", false)
	require.NoError(t, err)
	require.Equal(t, paddle.EffectiveFromImmediately, *s.paddle.Canceled[0].EffectiveFrom)
	require.Equal(t, "canceled", s.stored().Status)
}

func TestTheCustomersPageIsOpenedForItsPurpose(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	subscription := s.subscribe("founder")
	for purpose, want := range map[CustomerPortalPurpose]CustomerPortalResult{
		"":                      {URL: "https://pay.example/overview", Purpose: "manage"},
		"update_payment_method": {URL: "https://pay.example/card", Purpose: "update_payment_method"},
		"invoices":              {URL: "https://pay.example/overview", Purpose: "invoices", UsedGenericFallback: true},
	} {
		want.ID = "cpls_1"
		page, err := s.CreateCustomerPortalSession(t.Context(), CreateCustomerPortalInput{OrganizationID: "org-1", Purpose: purpose})
		require.NoError(t, err)
		require.Equal(t, want, page)
	}
	require.Equal(t, []string{subscription.ID}, s.paddle.Portal.SubscriptionIDs)
	_, err := s.CreateCustomerPortalSession(t.Context(), CreateCustomerPortalInput{OrganizationID: "org-1", Purpose: "steal"})
	require.Error(t, err)
	_, err = s.CreateCustomerPortalSession(t.Context(), CreateCustomerPortalInput{OrganizationID: "org-none"})
	var refusal *PlanChangeError
	require.ErrorAs(t, err, &refusal)
}
