package waitlist

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"
)

// pendingAccountAge is how long a sign-up that has not confirmed its address
// holds a place. An abandoned sign-up frees its place after that.
const pendingAccountAge = 24 * time.Hour

// Admission decides whether a newcomer signs up or joins the waitlist. The
// deployment sets it, and the row in signup_settings replaces it: see Current.
type Admission struct {
	// Always keeps sign-up closed to everyone: the launch waitlist.
	Always bool
	// Limit closes sign-up once the instance holds that many accounts. Zero
	// sets no limit.
	Limit int
}

// Current is the admission that holds now: the operator's row in
// signup_settings, or a itself when there is none. It is read each time, so a
// change needs no restart.
func (a Admission) Current(ctx context.Context, db bun.IDB) (Admission, error) {
	var set Admission
	err := db.NewRaw("SELECT waitlist_only, account_limit FROM signup_settings").Scan(ctx, &set.Always, &set.Limit)
	if errors.Is(err, sql.ErrNoRows) {
		return a, nil
	}
	if err != nil {
		return a, fmt.Errorf("reading who can sign up: %w", err)
	}
	return set, nil
}

// Closed reports whether newcomers join the waitlist. A caller that goes on
// to create the account passes its transaction and holds the first-user lock,
// so two sign-ups cannot both take the last place.
func (a Admission) Closed(ctx context.Context, db bun.IDB, now time.Time) (bool, error) {
	a, err := a.Current(ctx, db)
	if err != nil {
		return false, err
	}
	if a.Always || a.Limit <= 0 {
		return a.Always, nil
	}
	var held int
	err = db.NewRaw(
		"SELECT count(*) FROM users WHERE email_verified_at IS NOT NULL OR created_at > ?",
		now.Add(-pendingAccountAge),
	).Scan(ctx, &held)
	return held >= a.Limit, err
}

// Full reports whether confirmed accounts alone have reached the limit. It
// stops a sign-up that lost its place by waiting from confirming its address
// into a full instance.
func (a Admission) Full(ctx context.Context, db bun.IDB, confirmedAccounts int) (bool, error) {
	a, err := a.Current(ctx, db)
	return a.Limit > 0 && confirmedAccounts >= a.Limit, err
}
