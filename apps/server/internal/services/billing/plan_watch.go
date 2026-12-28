package billing

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/PaddleHQ/paddle-go-sdk/v5"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/disabledaccounts"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/notifications"
	"github.com/uptrace/bun"
)

// The server looks after plans by itself: it writes to people before a trial
// costs money, when a payment fails and when a plan has ended, and asks the
// payment provider about a plan whose period is over without a word, so a lost
// webhook costs nobody their plan and gives nobody one for free.

const (
	// trialNotice is how long before the first payment people hear of it.
	// Paddle writes once more itself, a week before.
	trialNotice = 3 * 24 * time.Hour
	// endedNoticeWindow keeps an upgrade of the server from writing about plans
	// that ended long ago.
	endedNoticeWindow = 7 * 24 * time.Hour
	// overdueGrace is how long the provider may take to report a renewal.
	overdueGrace = time.Hour
	// storeAskedAgain is how long the word of a phone store holds. Nobody can
	// ask it for the news that got lost, as of a refund in the middle of a year.
	storeAskedAgain = 24 * time.Hour
	planBatch       = 100
)

// PlanNotifier tells the people who manage an organization about its plan.
type PlanNotifier interface {
	TellAboutPlan(context.Context, notifications.PlanNoticeFacts) error
}

// TellAboutPlans sends every notice that is due. One that fails holds up no
// other, and is tried again the next time.
func (s *Service) TellAboutPlans(ctx context.Context, notifier PlanNotifier) error {
	if s.db == nil || notifier == nil {
		return nil
	}
	now := s.now().UTC()
	due := []struct {
		kind   notifications.PlanNoticeKind
		period string
		where  func(*bun.SelectQuery) *bun.SelectQuery
		facts  func(context.Context, models.BillingSubscription) (notifications.PlanNoticeFacts, error)
	}{
		{notifications.PlanNoticeTrialEnding, "current_period_end", func(query *bun.SelectQuery) *bun.SelectQuery {
			return query.Where("LOWER(status) = ? AND provider <> ? AND NOT cancel_at_period_end", subscriptionTrialing, models.BillingProviderAdmin).
				Where("current_period_end > ? AND current_period_end <= ?", now, now.Add(trialNotice))
		}, s.trialEndingFacts},
		// A renewal that failed is told at once, and once more when the grace is
		// over and posts begin to wait. Without grace only the second is true.
		{notifications.PlanNoticeRenewalFailed, "past_due_since", func(query *bun.SelectQuery) *bun.SelectQuery {
			return query.Where("LOWER(status) = ? AND past_due_since IS NOT NULL", subscriptionPastDue).
				Where("?", entitlements.RunningPlan("billing_subscription", now))
		}, s.graceFacts},
		{notifications.PlanNoticePaymentFailed, "past_due_since", func(query *bun.SelectQuery) *bun.SelectQuery {
			return query.Where("LOWER(status) = ? AND past_due_since IS NOT NULL", subscriptionPastDue).
				Where("NOT ?", entitlements.RunningPlan("billing_subscription", now))
		}, s.waitingFacts},
		{notifications.PlanNoticeEnded, "ended_at", func(query *bun.SelectQuery) *bun.SelectQuery {
			return query.Where("LOWER(status) = ? AND ended_at > ?", subscriptionCanceled, now.Add(-endedNoticeWindow))
		}, s.waitingFacts},
	}
	var failed error
	for _, notice := range due {
		// The occasion is the subscription and the moment it is about.
		const occasion = "provider_subscription_id || ':' || EXTRACT(EPOCH FROM ?)::bigint::text"
		var rows []struct {
			models.BillingSubscription
			Period string `bun:"notice_period"`
		}
		query := s.db.NewSelect().Model(&rows).
			ModelTableExpr("billing_subscriptions AS billing_subscription").
			ColumnExpr("billing_subscription.*").
			ColumnExpr(occasion+" AS notice_period", bun.Ident(notice.period)).
			Where("NOT EXISTS (SELECT 1 FROM plan_notices told WHERE told.organization_id = billing_subscription.organization_id AND told.kind = ? AND told.period = "+occasion+")",
				string(notice.kind), bun.Ident(notice.period)).
			// They cannot sign in. What still holds is told when they are back.
			Where("NOT ?", disabledaccounts.EveryOwner("billing_subscription.organization_id")).
			OrderExpr("organization_id ASC").Limit(planBatch)
		if err := notice.where(query).Scan(ctx); err != nil {
			failed = errors.Join(failed, fmt.Errorf("%w: looking for plans to write about: %w", errStorage, err))
			continue
		}
		for _, row := range rows {
			facts, err := notice.facts(ctx, row.BillingSubscription)
			if err == nil && facts.OrganizationID != "" {
				facts.Kind, facts.Period = notice.kind, row.Period
				err = notifier.TellAboutPlan(ctx, facts)
			}
			if err != nil {
				failed = errors.Join(failed, fmt.Errorf("writing to organization %s about its plan: %w", row.OrganizationID, err))
			}
		}
	}
	return failed
}

// trialEndingFacts asks the provider for the exact first payment. It returns
// nothing to say when the provider has another date by now: that date is stored
// with the next news, and its own day comes.
func (s *Service) trialEndingFacts(ctx context.Context, subscription models.BillingSubscription) (notifications.PlanNoticeFacts, error) {
	charge, err := s.nextCharge(ctx, subscription)
	if err != nil {
		return notifications.PlanNoticeFacts{}, err
	}
	if !charge.At.Truncate(time.Second).Equal(subscription.CurrentPeriodEnd.UTC().Truncate(time.Second)) {
		return notifications.PlanNoticeFacts{}, nil
	}
	return notifications.PlanNoticeFacts{
		OrganizationID: subscription.OrganizationID,
		PlanName:       canonicalPlanCatalog[subscription.PlanID].Name,
		Amount:         formatPaddleAmount(strconv.FormatInt(charge.Amount, 10), paddle.CurrencyCode(charge.Currency)),
		ChargeAt:       charge.At, Yearly: subscription.BillingPeriod == periodAnnual,
	}, nil
}

func (s *Service) graceFacts(ctx context.Context, subscription models.BillingSubscription) (notifications.PlanNoticeFacts, error) {
	standing, err := StandingOf(ctx, s.db, subscription.OrganizationID, s.now())
	if err != nil || standing.GraceEndsAt.IsZero() {
		return notifications.PlanNoticeFacts{}, err
	}
	return notifications.PlanNoticeFacts{OrganizationID: subscription.OrganizationID, GraceEndsAt: standing.GraceEndsAt}, nil
}

func (s *Service) nextCharge(ctx context.Context, subscription models.BillingSubscription) (Charge, error) {
	if subscription.InPhoneStore() {
		store, err := s.store(subscription.Provider)
		if err != nil {
			return Charge{}, err
		}
		state, err := store.Subscription(ctx, subscription.ProviderSubscriptionID, subscription.Sandbox)
		return state.Next, err
	}
	provider, err := s.payments()
	if err != nil {
		return Charge{}, err
	}
	return provider.NextCharge(ctx, subscription.ProviderSubscriptionID)
}

func (s *Service) waitingFacts(ctx context.Context, subscription models.BillingSubscription) (notifications.PlanNoticeFacts, error) {
	waiting, err := WaitingForPlan(ctx, s.db, subscription.OrganizationID, s.now())
	return notifications.PlanNoticeFacts{OrganizationID: subscription.OrganizationID, WaitingPosts: waiting.Posts}, err
}

// RefreshOverduePlans asks whoever collects for a plan about every one whose
// period is over although nothing was heard of a renewal or an end, and the
// phone stores once a day about the others as well.
func (s *Service) RefreshOverduePlans(ctx context.Context) error {
	if s.db == nil {
		return nil
	}
	var failed error
	if s.CheckoutAvailable() {
		failed = s.refreshPlansOf(ctx, s.provider.name)
	}
	for name := range s.stores {
		failed = errors.Join(failed, s.refreshPlansOf(ctx, name))
	}
	return failed
}

func (s *Service) refreshPlansOf(ctx context.Context, collector string) error {
	now := s.now().UTC()
	overdue := now.Add(-overdueGrace)
	query := s.db.NewSelect().
		Where("provider = ?", collector).Where("?", StillCollected("billing_subscription")).
		OrderExpr("(current_period_end < ?) DESC, updated_at ASC", overdue).Limit(planBatch)
	if models.SoldInPhoneStore(collector) {
		query.Where("current_period_end < ? OR provider_updated_at < ?", overdue, now.Add(-storeAskedAgain))
	} else {
		query.Where("current_period_end < ?", overdue)
	}
	var plans []models.BillingSubscription
	if err := query.Model(&plans).Scan(ctx); err != nil {
		return fmt.Errorf("%w: looking for overdue plans: %w", errStorage, err)
	}
	var failed error
	for _, plan := range plans {
		if plan.InPhoneStore() {
			failed = errors.Join(failed, s.refreshStorePlan(ctx, plan))
			continue
		}
		failed = errors.Join(failed, s.refreshPlan(ctx, plan.ProviderSubscriptionID))
	}
	return failed
}

// refreshStorePlan asks a phone store about a plan. One the store does not know
// ends like one whose renewal failed: some days after its period, because a
// wrong setting on this server gets the same answer.
func (s *Service) refreshStorePlan(ctx context.Context, plan models.BillingSubscription) error {
	err := s.refreshStoreSubscription(ctx, plan.Provider, StoreNews{SubscriptionID: plan.ProviderSubscriptionID, Sandbox: plan.Sandbox})
	now := s.now()
	if !errors.Is(err, ErrStoreSubscriptionGone) || plan.CurrentPeriodEnd.AddDate(0, 0, entitlements.RenewalGraceDays).After(now) {
		return err
	}
	log.Printf("billing: %s does not know the subscription of organization %s; its plan ends with its period", plan.Provider, plan.OrganizationID)
	return endStorePlan(ctx, s.db, plan, plan.ProviderSubscriptionID, now)
}

// Waiting counts scheduled posts while no plan runs.
type Waiting struct {
	// Posts are all of them, Missed the ones whose time has passed.
	Posts  int64 `bun:"posts"`
	Missed int64 `bun:"missed"`
}

// WaitingForPlan counts what waits for a plan in an organization.
func WaitingForPlan(ctx context.Context, db bun.IDB, organizationID string, now time.Time) (Waiting, error) {
	return countWaiting(ctx, db, now, func(query *bun.SelectQuery) *bun.SelectQuery {
		return query.Join("JOIN workspaces AS workspace ON workspace.id = publication.workspace_id").
			Where("workspace.organization_id = ?", organizationID)
	})
}

// WaitingInWorkspace counts what waits for a plan in one Workspace.
func WaitingInWorkspace(ctx context.Context, db bun.IDB, workspaceID string, now time.Time) (Waiting, error) {
	return countWaiting(ctx, db, now, func(query *bun.SelectQuery) *bun.SelectQuery {
		return query.Where("publication.workspace_id = ?", workspaceID)
	})
}

// countWaiting counts a post whose time passed a moment ago as missed although
// its job has not held it yet. One that waits for its account to be reconnected
// did not miss its time for want of a plan.
func countWaiting(ctx context.Context, db bun.IDB, now time.Time, where func(*bun.SelectQuery) *bun.SelectQuery) (Waiting, error) {
	var waiting Waiting
	err := where(db.NewSelect().Model((*models.Publication)(nil)).
		ColumnExpr("COUNT(*) AS posts").
		ColumnExpr(`COUNT(*) FILTER (WHERE publication.held_at IS NOT NULL OR (publication.actual_run_at < ? AND NOT EXISTS (
			SELECT 1 FROM renditions AS waits WHERE waits.publication_id = publication.id
			AND (waits.reconnect_wait_at IS NOT NULL OR waits.reconnect_ask_at IS NOT NULL)))) AS missed`, now.UTC()).
		Where("publication.status = ?", models.PublicationStatusScheduled)).
		Scan(ctx, &waiting)
	if err != nil {
		return Waiting{}, fmt.Errorf("%w: counting the posts that wait for a plan: %w", errStorage, err)
	}
	return waiting, nil
}
