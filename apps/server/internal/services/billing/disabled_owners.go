package billing

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/disabledaccounts"
	"github.com/openpost/backend/internal/services/notifications"
	"github.com/uptrace/bun"
)

// The back office turns an account off by writing one column. Whoever cannot
// sign in cannot cancel either, so the server looks every minute: a plan whose
// owners are all disabled stops renewing, and renews again when one of them is
// back before it ended. Nothing is paid back. The person gets one letter, once
// it is true that nothing more is charged.

const (
	// disabledPlanRetryLongest is how long the payment provider is left alone
	// at most after it did not do what was asked.
	disabledPlanRetryLongest = 10 * time.Minute
	disabledPlanErrorLength  = 300
)

// AccountLetterWriter writes to a person whose account was disabled.
type AccountLetterWriter interface {
	TellAccountDisabled(ctx context.Context, tx bun.Tx, userID string, facts notifications.AccountDisabledFacts) error
}

// FollowDisabledAccounts does what is due. One failure holds up nothing else.
func (s *Service) FollowDisabledAccounts(ctx context.Context, writer AccountLetterWriter) error {
	if s.db == nil {
		return nil
	}
	return errors.Join(s.stopPlansOfDisabledOwners(ctx), s.renewPlansOfReturnedOwners(ctx), s.writeToDisabledPeople(ctx, writer))
}

// stopPlansOfDisabledOwners cancels for the end of the period. An unpaid bill
// is still being collected, whether or not the customer canceled, so such a
// plan ends now (CancelPlan).
func (s *Service) stopPlansOfDisabledOwners(ctx context.Context) error {
	var plans []models.DisabledAccountPlan
	err := s.chargingPlans(s.db.NewSelect().Model(&plans).
		ModelTableExpr("billing_subscriptions AS subscription").
		ColumnExpr("subscription.organization_id, subscription.provider_subscription_id, COALESCE(plan.attempts, 0) AS attempts, plan.asked_at").
		Join("LEFT JOIN disabled_account_plans AS plan ON plan.organization_id = subscription.organization_id AND plan.provider_subscription_id = subscription.provider_subscription_id")).
		Where("?", disabledaccounts.EveryOwner("subscription.organization_id")).
		Where("plan.retry_at IS NULL OR plan.retry_at <= ?", s.now().UTC()).
		OrderExpr("plan.retry_at ASC NULLS FIRST, subscription.organization_id ASC").Limit(planBatch).Scan(ctx)
	if err != nil {
		return fmt.Errorf("%w: looking for plans of disabled accounts: %w", errStorage, err)
	}
	var failed error
	for _, plan := range plans {
		failed = errors.Join(failed, s.stopPlan(ctx, plan))
	}
	return failed
}

// chargingPlans keeps the plans of this provider that would still cost something.
func (s *Service) chargingPlans(query *bun.SelectQuery) *bun.SelectQuery {
	return query.Where("subscription.provider = ?", s.provider.name).
		Where("LOWER(subscription.status) = ? OR (LOWER(subscription.status) IN (?) AND NOT subscription.cancel_at_period_end)",
			subscriptionPastDue, bun.List([]string{subscriptionActive, subscriptionTrialing}))
}

func (s *Service) stopPlan(ctx context.Context, plan models.DisabledAccountPlan) error {
	err := s.refreshPlan(ctx, plan.ProviderSubscriptionID)
	if err != nil {
		return s.tryDisabledPlanLater(ctx, plan, "stop", err)
	}
	subscription, err := s.paidSubscription(ctx, plan.OrganizationID)
	ending := planIsOver(err) || (err == nil && subscription.CancelAtPeriodEnd && !strings.EqualFold(subscription.Status, subscriptionPastDue))
	if ending && plan.AskedAt.IsZero() {
		// The customer canceled, and the news had not arrived.
		return s.forgetDisabledPlan(ctx, plan)
	}
	if !ending {
		if err != nil {
			return s.tryDisabledPlanLater(ctx, plan, "stop", err)
		}
		plan.AskedAt = s.now().UTC()
		if err := s.noteDisabledPlan(ctx, plan); err != nil {
			return err
		}
		if _, err := s.CancelPlan(ctx, plan.OrganizationID, false); err != nil {
			return s.tryDisabledPlanLater(ctx, plan, "stop", err)
		}
	}
	plan.StoppedAt, plan.Attempts, plan.LastError, plan.RetryAt = s.now().UTC(), 0, "", time.Time{}
	return s.noteDisabledPlan(ctx, plan)
}

// renewPlansOfReturnedOwners takes back what stopPlan did. A plan that ended
// meanwhile stays ended, and the owner chooses a new one.
func (s *Service) renewPlansOfReturnedOwners(ctx context.Context) error {
	var plans []models.DisabledAccountPlan
	err := s.db.NewSelect().Model(&plans).
		Where("NOT ?", disabledaccounts.EveryOwner("disabled_account_plan.organization_id")).
		Where("retry_at IS NULL OR retry_at <= ?", s.now().UTC()).
		OrderExpr("retry_at ASC NULLS FIRST, organization_id ASC").Limit(planBatch).Scan(ctx)
	if err != nil {
		return fmt.Errorf("%w: looking for plans of accounts that are back: %w", errStorage, err)
	}
	var failed error
	for _, plan := range plans {
		if err := s.renewPlan(ctx, plan); err != nil && !planIsOver(err) {
			failed = errors.Join(failed, s.tryDisabledPlanLater(ctx, plan, "renew", err))
			continue
		}
		failed = errors.Join(failed, s.forgetDisabledPlan(ctx, plan))
	}
	return failed
}

func (s *Service) renewPlan(ctx context.Context, plan models.DisabledAccountPlan) error {
	if plan.AskedAt.IsZero() {
		return nil
	}
	subscription, err := s.paidSubscription(ctx, plan.OrganizationID)
	if err != nil || subscription.ProviderSubscriptionID != plan.ProviderSubscriptionID {
		return err
	}
	if err := s.refreshPlan(ctx, plan.ProviderSubscriptionID); err != nil {
		return err
	}
	return s.KeepPlan(ctx, plan.OrganizationID)
}

// refreshPlan asks the provider where the plan stands: an answer may have been
// lost, or its news not have arrived yet.
func (s *Service) refreshPlan(ctx context.Context, subscriptionID string) error {
	provider, err := s.payments()
	if err != nil {
		return err
	}
	state, err := provider.Subscription(ctx, subscriptionID)
	if err != nil {
		return err
	}
	return s.applySubscription(ctx, state)
}

// planIsOver reports a refusal that leaves nothing to stop or to renew. Any
// other one may pass.
func planIsOver(err error) bool {
	var refused *PlanChangeError
	if !errors.As(err, &refused) {
		return false
	}
	switch refused.Problem {
	case PlanChangeNoSubscription, PlanChangeNotActive, PlanChangeGifted, PlanChangeBoughtInApp:
		return true
	default:
		return false
	}
}

func (s *Service) tryDisabledPlanLater(ctx context.Context, plan models.DisabledAccountPlan, doing string, cause error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	log.Printf("billing: could not %s the plan of organization %s, whose owner was disabled; it is tried again (attempt %d): %v", doing, plan.OrganizationID, plan.Attempts+1, cause)
	wait := min(time.Minute<<min(plan.Attempts, 4), disabledPlanRetryLongest)
	reason := []rune(strings.ToValidUTF8(cause.Error(), ""))
	plan.Attempts++
	plan.LastError = doing + ": " + string(reason[:min(len(reason), disabledPlanErrorLength)])
	plan.RetryAt = s.now().UTC().Add(wait)
	return s.noteDisabledPlan(ctx, plan)
}

func (s *Service) noteDisabledPlan(ctx context.Context, plan models.DisabledAccountPlan) error {
	if plan.CreatedAt.IsZero() {
		plan.CreatedAt = s.now().UTC()
	}
	if _, err := s.db.NewInsert().Model(&plan).
		On("CONFLICT (organization_id) DO UPDATE").
		Set("provider_subscription_id = EXCLUDED.provider_subscription_id, asked_at = EXCLUDED.asked_at, stopped_at = EXCLUDED.stopped_at").
		Set("attempts = EXCLUDED.attempts, last_error = EXCLUDED.last_error, retry_at = EXCLUDED.retry_at").
		Exec(ctx); err != nil {
		return fmt.Errorf("%w: noting the plan of a disabled account: %w", errStorage, err)
	}
	return nil
}

func (s *Service) forgetDisabledPlan(ctx context.Context, plan models.DisabledAccountPlan) error {
	if _, err := s.db.NewDelete().Model(&plan).WherePK().Exec(ctx); err != nil {
		return fmt.Errorf("%w: forgetting the plan of a disabled account: %w", errStorage, err)
	}
	return nil
}

// writeToDisabledPeople sends the letter, except to somebody whose plan is
// still being stopped: it says that nothing more is charged.
func (s *Service) writeToDisabledPeople(ctx context.Context, writer AccountLetterWriter) error {
	if writer == nil {
		return nil
	}
	var people []models.User
	if err := s.db.NewSelect().Model(&people).Column("id", "disabled_at", "disabled_reason").
		Where("disabled_at IS NOT NULL AND disabled_told_at IS DISTINCT FROM disabled_at").
		Where("NOT EXISTS (?)", s.chargingPlans(s.ownedPlans().ColumnExpr("1").Where("member.user_id = ?", bun.Ident("user.id")))).
		OrderExpr("disabled_at ASC, id ASC").Limit(planBatch).Scan(ctx); err != nil {
		return fmt.Errorf("%w: looking for disabled accounts to write to: %w", errStorage, err)
	}
	var failed error
	for _, person := range people {
		if err := s.writeToDisabledPerson(ctx, writer, person); err != nil {
			failed = errors.Join(failed, fmt.Errorf("writing to the disabled account %s: %w", person.ID, err))
		}
	}
	return failed
}

// ownedPlans are the plans that stop with the accounts of their owners.
func (s *Service) ownedPlans() *bun.SelectQuery {
	return s.db.NewSelect().TableExpr("billing_subscriptions AS subscription").
		Join("JOIN organization_members AS member ON member.organization_id = subscription.organization_id AND member.role = ?", models.OrganizationRoleOwner).
		Where("?", disabledaccounts.EveryOwner("subscription.organization_id"))
}

func (s *Service) writeToDisabledPerson(ctx context.Context, writer AccountLetterWriter, person models.User) error {
	var providers []string
	if err := s.ownedPlans().ColumnExpr("DISTINCT subscription.provider").
		Where("member.user_id = ?", person.ID).
		Where("? OR EXISTS (SELECT 1 FROM disabled_account_plans AS plan WHERE plan.organization_id = subscription.organization_id)",
			StillCollected("subscription")).
		Scan(ctx, &providers); err != nil {
		return fmt.Errorf("%w: loading what the account pays for: %w", errStorage, err)
	}
	held, err := s.db.NewSelect().Model((*models.OrganizationMember)(nil)).
		Where("user_id = ? AND role = ?", person.ID, models.OrganizationRoleOwner).
		Where("?", disabledaccounts.EveryOwner("organization_member.organization_id")).Exists(ctx)
	if err != nil {
		return fmt.Errorf("%w: loading what the account owns: %w", errStorage, err)
	}
	facts := notifications.AccountDisabledFacts{Reason: person.DisabledReason, Held: held}
	for _, provider := range providers {
		switch provider {
		case s.provider.name:
			facts.PlanStopped = true
		case models.BillingProviderAppStore:
			facts.BoughtInAppStore = true
		case models.BillingProviderGooglePlay:
			facts.BoughtInGooglePlay = true
		}
	}
	return s.db.RunInTx(ctx, &sql.TxOptions{}, func(ctx context.Context, tx bun.Tx) error {
		// Turned on again, or off once more, in the meantime: the next minute
		// has its own answer.
		told, err := tx.NewUpdate().Model((*models.User)(nil)).Set("disabled_told_at = disabled_at").
			Where("id = ? AND disabled_at = ? AND disabled_told_at IS DISTINCT FROM disabled_at", person.ID, person.DisabledAt).Exec(ctx)
		if err != nil {
			return fmt.Errorf("%w: noting the letter to a disabled account: %w", errStorage, err)
		}
		if rows, err := told.RowsAffected(); err != nil || rows == 0 {
			return err
		}
		return writer.TellAccountDisabled(ctx, tx, person.ID, facts)
	})
}
