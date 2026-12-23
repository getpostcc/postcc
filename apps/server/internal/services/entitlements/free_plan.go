package entitlements

import (
	"context"
	"fmt"
	"maps"
	"time"

	"github.com/openpost/backend/internal/models"
)

// WithFreePlan returns a service under which an organization without a usable
// subscription runs on plan plus its allowance grants, instead of being
// refused. A limit the plan leaves out stays unlimited.
func (s *SubscriptionService) WithFreePlan(plan PlanSnapshot) *SubscriptionService {
	bound := *s
	bound.free = &PlanSnapshot{PlanID: plan.PlanID, Limits: maps.Clone(plan.Limits)}
	return &bound
}

// HasFreePlan reports whether an organization can use the service without a
// subscription.
func (s *SubscriptionService) HasFreePlan() bool {
	return s.free != nil
}

// UnlimitedGrant is the amount of a grant that lifts its limit entirely, as a
// trial of a plan without that limit does.
const UnlimitedGrant int64 = 1 << 50

// freePlan is the free plan as it applies to one organization now: its own
// limits raised by every grant that has not expired.
func (s *SubscriptionService) freePlan(ctx context.Context, organizationID string) (Plan, error) {
	plan := Plan{
		ID: s.free.PlanID, Limits: maps.Clone(s.free.Limits), Granted: map[LimitKey]int64{}, Lifted: map[LimitKey]bool{},
		Free: true,
	}
	if organizationID == "" {
		return plan, nil
	}
	var grants []struct {
		LimitKey string `bun:"limit_key"`
		Amount   int64  `bun:"amount"`
	}
	err := s.db.NewSelect().
		Model((*models.AllowanceGrant)(nil)).
		ColumnExpr("limit_key").
		ColumnExpr("SUM(amount) AS amount").
		Where("organization_id = ?", organizationID).
		Where("expires_at IS NULL OR expires_at > ?", time.Now().UTC()).
		GroupExpr("limit_key").
		Scan(ctx, &grants)
	if err != nil {
		return Plan{}, fmt.Errorf("loading allowance grants: %w", err)
	}
	for _, grant := range grants {
		key := LimitKey(grant.LimitKey)
		// A grant cannot put a ceiling on something the plan does not limit.
		base, limited := plan.Limits[key]
		switch {
		case !limited:
		case grant.Amount >= UnlimitedGrant:
			delete(plan.Limits, key)
			plan.Lifted[key] = true
		default:
			plan.Limits[key] = base + grant.Amount
			plan.Granted[key] = grant.Amount
		}
	}
	return plan, nil
}
