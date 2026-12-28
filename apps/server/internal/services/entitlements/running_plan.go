package entitlements

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/schema"
)

// Whether a plan runs is decided here and nowhere else. The door to the
// platforms, the plan page, the limits and the accounts a plan covers all ask
// this rule, at the moment they need it, so no job has to come by in time.
//
// A plan runs while it is paid for or on trial. When the payment of a renewal
// fails it goes on for RenewalGraceDays, counted from the first failure: a card
// that ran out must not stop somebody who has always paid. There is no such
// time after a trial, when nothing was ever paid, nor for a customer who has
// canceled. A refund ends the subscription, and with it the grace.

// RunningPlan is SQL that holds for a row of billing_subscriptions, under the
// given alias, whose plan runs at a time.
func RunningPlan(alias string, at time.Time) schema.QueryWithArgs {
	return bun.SafeQuery(`(LOWER(?0.status) IN ('active', 'trialing') OR (
		LOWER(?0.status) = 'past_due' AND NOT ?0.cancel_at_period_end AND ?0.past_due_since > ?1
		AND EXISTS (
			SELECT 1 FROM billing_payments AS paid
			WHERE paid.provider = ?0.provider AND paid.provider_subscription_id = ?0.provider_subscription_id
				AND paid.kind = ?2 AND paid.amount_minor > 0
		)
	))`, bun.Ident(alias), at.UTC().AddDate(0, 0, -RenewalGraceDays), models.BillingPaymentReceived)
}

// StoredPlan is an organization's subscription with the answer to whether its
// plan runs.
type StoredPlan struct {
	models.BillingSubscription `bun:",extend"`

	Runs bool `bun:"runs,scanonly"`
}

// GraceEndsAt is when publishing stops although the plan runs now, because a
// payment failed. It is zero otherwise.
func (p StoredPlan) GraceEndsAt() time.Time {
	if !p.Runs || p.PastDueSince.IsZero() {
		return time.Time{}
	}
	return p.PastDueSince.AddDate(0, 0, RenewalGraceDays)
}

// LoadPlan reads an organization's subscription and whether its plan runs at a
// time. It returns nil when there never was one.
func LoadPlan(ctx context.Context, db bun.IDB, organizationID string, at time.Time) (*StoredPlan, error) {
	return loadPlan(ctx, db, at, func(query *bun.SelectQuery) *bun.SelectQuery {
		return query.Where("billing_subscription.organization_id = ?", organizationID)
	})
}

func loadPlan(ctx context.Context, db bun.IDB, at time.Time, which func(*bun.SelectQuery) *bun.SelectQuery) (*StoredPlan, error) {
	var plan StoredPlan
	err := which(db.NewSelect().Model(&plan).
		ModelTableExpr("billing_subscriptions AS billing_subscription").
		ColumnExpr("billing_subscription.*").
		ColumnExpr("? AS runs", RunningPlan("billing_subscription", at))).
		Limit(1).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &plan, nil
}
