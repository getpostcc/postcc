package billing

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/uptrace/bun"
)

// PlanState is where an organization stands with its plan, in the words the
// plan page is written in.
type PlanState string

const (
	// PlanStateNone: there never was a plan.
	PlanStateNone PlanState = "none"
	// PlanStateTrialing: the free trial runs.
	PlanStateTrialing PlanState = "trialing"
	PlanStateActive   PlanState = "active"
	// PlanStatePastDue: a payment failed. Publishing goes on until GraceEndsAt
	// when that is set; otherwise nothing goes out until the payment is made.
	PlanStatePastDue PlanState = "past_due"
	// PlanStateEnded: a plan ran and is over.
	PlanStateEnded PlanState = "ended"
	// PlanStateGift: the plan is a gift; nothing is ever charged.
	PlanStateGift PlanState = "gift"
)

// Standing is an organization's plan as people see it.
type Standing struct {
	State         PlanState
	PlanID        string
	BillingPeriod string
	Provider      string
	// PeriodEnd is when the trial or the paid period ends: the day of the next
	// payment, or the last day when the plan was canceled.
	PeriodEnd         time.Time
	CancelAtPeriodEnd bool
	PastDueSince      time.Time
	GraceEndsAt       time.Time
	EndedAt           time.Time
	// CanPublish says the plan lets things go out, by the same rule as the door
	// itself: entitlements.RunningPlan.
	CanPublish bool
}

// StandingOf reads where an organization stands at a time.
func StandingOf(ctx context.Context, db bun.IDB, organizationID string, at time.Time) (Standing, error) {
	plan, err := entitlements.LoadPlan(ctx, db, organizationID, at)
	if err != nil {
		return Standing{}, fmt.Errorf("%w: loading billing subscription: %w", errStorage, err)
	}
	if plan == nil {
		return Standing{State: PlanStateNone}, nil
	}
	return standingFrom(*plan), nil
}

func standingFrom(plan entitlements.StoredPlan) Standing {
	subscription := plan.BillingSubscription
	standing := Standing{
		CanPublish: plan.Runs, GraceEndsAt: plan.GraceEndsAt(),
		PlanID: subscription.PlanID, BillingPeriod: subscription.BillingPeriod, Provider: subscription.Provider,
		PeriodEnd: subscription.CurrentPeriodEnd, CancelAtPeriodEnd: subscription.CancelAtPeriodEnd,
		PastDueSince: subscription.PastDueSince, EndedAt: subscription.EndedAt,
	}
	switch status := strings.ToLower(subscription.Status); {
	case status == subscriptionPastDue:
		standing.State = PlanStatePastDue
	case status != subscriptionActive && status != subscriptionTrialing:
		standing.State = PlanStateEnded
	case subscription.Provider == models.BillingProviderAdmin:
		// Nobody is billed, so there is no day anything happens on.
		standing.State, standing.PeriodEnd = PlanStateGift, time.Time{}
	case status == subscriptionTrialing:
		standing.State = PlanStateTrialing
	default:
		standing.State = PlanStateActive
	}
	return standing
}
