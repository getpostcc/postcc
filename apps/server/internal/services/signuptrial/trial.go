// Package signuptrial gives a new organization on the free plan a paid plan's
// limits for its first days. It is off unless the instance enables an offer.
//
// The trial is a set of allowance grants that expire together. Nothing is
// charged and nothing is switched off when it ends: the limits go back to the
// free plan's, and accounts beyond them are paused until there is room.
package signuptrial

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/uptrace/bun"
)

// Offer is the trial an instance gives: the plan whose limits it lends and
// for how many days.
type Offer struct {
	PlanID string
	Days   int
	// lifts are the amounts the trial adds to the free plan, by limit.
	lifts map[entitlements.LimitKey]int64
}

// NewOffer builds the offer from the paid plan's limits and the free plan's.
// The trial lifts connected accounts, team members, posts and platforms. It
// leaves Workspaces and storage alone, because what was created under a
// larger limit would have nowhere to go when the trial ends.
func NewOffer(planID string, days int, paid, free map[entitlements.LimitKey]int64) Offer {
	offer := Offer{PlanID: planID, Days: days, lifts: map[entitlements.LimitKey]int64{}}
	for freeKey, paidKey := range map[entitlements.LimitKey]entitlements.LimitKey{
		entitlements.LimitSocialAccounts: entitlements.LimitSocialAccounts,
		entitlements.LimitTeamMembers:    entitlements.LimitTeamMembers,
		// Paid plans count scheduled posts, if they count at all; the free plan counts posts.
		entitlements.LimitPublicationsMonthly: entitlements.LimitScheduledPostsMonthly,
		// No paid plan leaves X out.
		entitlements.LimitPlatformX: entitlements.LimitPlatformX,
	} {
		base, limited := free[freeKey]
		if !limited {
			continue
		}
		level, counted := paid[paidKey]
		switch {
		case !counted:
			offer.lifts[freeKey] = entitlements.UnlimitedGrant
		case level > base:
			offer.lifts[freeKey] = level - base
		}
	}
	return offer
}

var enabled atomic.Pointer[Offer]

// Enable turns the trial on for organizations created from now on. Call it
// once at startup.
func Enable(offer Offer) {
	if offer.Days <= 0 || len(offer.lifts) == 0 {
		return
	}
	enabled.Store(&offer)
}

// Start gives a new organization the trial. It runs in the transaction that
// creates the organization, after what its creator carried from an earlier
// one is restored, and gives nothing to a person who had a trial before or
// who already has another organization.
func Start(ctx context.Context, db bun.IDB, userID, organizationID string, now time.Time) error {
	offer := enabled.Load()
	if offer == nil || userID == "" || organizationID == "" {
		return nil
	}
	var seen bool
	err := db.NewRaw(`
		SELECT EXISTS (SELECT 1 FROM allowance_grants WHERE organization_id = ? AND source = ?)
			OR EXISTS (SELECT 1 FROM organizations WHERE created_by = ? AND id <> ?)`,
		organizationID, models.AllowanceGrantSourceTrial, userID, organizationID,
	).Scan(ctx, &seen)
	if err != nil || seen {
		return err
	}
	expires := now.AddDate(0, 0, offer.Days)
	grants := make([]models.AllowanceGrant, 0, len(offer.lifts))
	for key, amount := range offer.lifts {
		grants = append(grants, models.AllowanceGrant{
			ID: uuid.NewString(), OrganizationID: organizationID,
			LimitKey: string(key), Amount: amount,
			Source: models.AllowanceGrantSourceTrial, SourceKey: offer.PlanID,
			CreatedBy: userID, ExpiresAt: expires, CreatedAt: now,
		})
	}
	_, err = db.NewInsert().Model(&grants).Exec(ctx)
	return err
}

// Status is a trial that is running.
type Status struct {
	PlanID string
	EndsAt time.Time
}

// Current returns the organization's running trial, or nil.
func Current(ctx context.Context, db bun.IDB, organizationID string, now time.Time) (*Status, error) {
	if organizationID == "" {
		return nil, nil
	}
	var rows []struct {
		PlanID string    `bun:"source_key"`
		EndsAt time.Time `bun:"expires_at"`
	}
	err := db.NewSelect().Model((*models.AllowanceGrant)(nil)).
		Column("source_key", "expires_at").
		Where("organization_id = ? AND source = ? AND expires_at > ?", organizationID, models.AllowanceGrantSourceTrial, now).
		OrderExpr("expires_at ASC").Limit(1).
		Scan(ctx, &rows)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &Status{PlanID: rows[0].PlanID, EndsAt: rows[0].EndsAt}, nil
}
