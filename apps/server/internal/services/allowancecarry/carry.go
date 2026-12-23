// Package allowancecarry makes what a person earned and used on the free plan
// follow the person. Limits and rewards belong to an organization; deleting
// one and creating another would otherwise pay every starter reward again and
// start the month's allowance from zero.
//
// Keep runs when an organization is deleted and Restore when one is created.
// Between the two the numbers wait under the user, in tables that hold no
// content and are removed with the user's account.
//
// Deleting the account would shed them the same way, so on an instance that
// remembers departed mailboxes KeepDeparted files them under a keyed hash of
// the mailbox, and Restore finds them when that mailbox has an account and an
// organization again.
package allowancecarry

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/usage"
	"github.com/uptrace/bun"
)

// people selects who an organization's allowance follows: the person who
// created it and its current Owner, so handing an organization to someone
// else before deleting it does not shed what its creator used.
const people = `
	SELECT u.id AS user_id FROM users u
	WHERE u.id IN (
		SELECT created_by FROM organizations WHERE id = ?
		UNION
		SELECT user_id FROM organization_members WHERE organization_id = ? AND role = ?
	)`

// Keep records the organization's grants and this month's usage under its
// people. It has to run before the organization's Workspaces are deleted,
// because their usage counters go with them.
func Keep(ctx context.Context, tx bun.Tx, organizationID string, now time.Time) error {
	if _, err := tx.NewRaw(`
		INSERT INTO carried_allowance_grants
			(user_id, limit_key, amount, source, source_key, note, created_by, expires_at, created_at)
		SELECT person.user_id, g.limit_key, g.amount, g.source, g.source_key, g.note, g.created_by, g.expires_at, g.created_at
		FROM allowance_grants g
		CROSS JOIN (`+people+`) person
		WHERE g.organization_id = ?
		ON CONFLICT (user_id, source, source_key, limit_key) DO NOTHING`,
		organizationID, organizationID, models.OrganizationRoleOwner, organizationID,
	).Exec(ctx); err != nil {
		return err
	}
	_, err := tx.NewRaw(`
		INSERT INTO carried_usage (user_id, metric, period_start, value)
		SELECT person.user_id, counter.metric, counter.period_start, SUM(counter.value)
		FROM usage_counters counter
		JOIN workspaces w ON w.id = counter.workspace_id
		CROSS JOIN (`+people+`) person
		WHERE w.organization_id = ? AND counter.period_start = ? AND counter.value > 0
		GROUP BY person.user_id, counter.metric, counter.period_start
		ON CONFLICT (user_id, metric, period_start) DO UPDATE SET value = carried_usage.value + EXCLUDED.value`,
		organizationID, organizationID, models.OrganizationRoleOwner, organizationID, usage.MonthStart(now),
	).Exec(ctx)
	return err
}

// departedRetention is how long a deleted account's grants wait for the same
// mailbox to come back. The website's privacy policy states this period.
const departedRetention = 365 * 24 * time.Hour

// mailboxSecret keys the hash departed rows are filed under. Empty means the
// instance does not remember departed mailboxes.
var mailboxSecret atomic.Pointer[string]

// RememberDepartedMailboxes turns on keeping a deleted account's allowance for
// its mailbox. Call it once at startup, on an instance with a free plan, with
// a secret that stays the same across restarts.
func RememberDepartedMailboxes(secret string) {
	mailboxSecret.Store(&secret)
}

// mailboxKey is the SQL for a user's key: the address never leaves the
// database and only its keyed hash is stored. It takes the secret and the
// user id.
const mailboxKey = `(SELECT encode(sha256(convert_to(? || ':' || email_identity(u.email), 'UTF8')), 'hex') FROM users u WHERE u.id = ?)`

func departedSecret() (string, bool) {
	secret := mailboxSecret.Load()
	if secret == nil || *secret == "" {
		return "", false
	}
	return *secret, true
}

func forgetExpiredDepartures(ctx context.Context, db bun.IDB, now time.Time) error {
	if _, err := db.NewRaw(`DELETE FROM departed_allowance_grants WHERE kept_at < ?`, now.Add(-departedRetention)).Exec(ctx); err != nil {
		return err
	}
	_, err := db.NewRaw(`DELETE FROM departed_usage WHERE period_start < ?`, usage.MonthStart(now)).Exec(ctx)
	return err
}

// KeepDeparted files what a user carries under their mailbox, before the
// user's row is deleted. It runs after the user's organizations are deleted,
// so Keep has already put their numbers under the user.
func KeepDeparted(ctx context.Context, tx bun.Tx, userID string, now time.Time) error {
	secret, remembered := departedSecret()
	if !remembered {
		return nil
	}
	if err := forgetExpiredDepartures(ctx, tx, now); err != nil {
		return err
	}
	if _, err := tx.NewRaw(`
		INSERT INTO departed_allowance_grants
			(mailbox_key, limit_key, amount, source, source_key, note, created_by, expires_at, created_at, kept_at)
		SELECT `+mailboxKey+`, limit_key, amount, source, source_key, note, created_by, expires_at, created_at, ?
		FROM carried_allowance_grants WHERE user_id = ?
		ON CONFLICT (mailbox_key, source, source_key, limit_key) DO NOTHING`,
		secret, userID, now, userID,
	).Exec(ctx); err != nil {
		return err
	}
	_, err := tx.NewRaw(`
		INSERT INTO departed_usage (mailbox_key, metric, period_start, value)
		SELECT `+mailboxKey+`, metric, period_start, value
		FROM carried_usage WHERE user_id = ? AND period_start = ?
		ON CONFLICT (mailbox_key, metric, period_start) DO UPDATE SET value = departed_usage.value + EXCLUDED.value`,
		secret, userID, userID, usage.MonthStart(now),
	).Exec(ctx)
	return err
}

// claimDeparted moves what an earlier account of the same mailbox left behind
// under the user, where Restore picks it up.
func claimDeparted(ctx context.Context, db bun.IDB, userID string, now time.Time) error {
	secret, remembered := departedSecret()
	if !remembered {
		return nil
	}
	if err := forgetExpiredDepartures(ctx, db, now); err != nil {
		return err
	}
	if _, err := db.NewRaw(`
		INSERT INTO carried_allowance_grants
			(user_id, limit_key, amount, source, source_key, note, created_by, expires_at, created_at)
		SELECT ?, limit_key, amount, source, source_key, note, created_by, expires_at, created_at
		FROM departed_allowance_grants WHERE mailbox_key = `+mailboxKey+`
		ON CONFLICT (user_id, source, source_key, limit_key) DO NOTHING`,
		userID, secret, userID,
	).Exec(ctx); err != nil {
		return err
	}
	if _, err := db.NewRaw(`DELETE FROM departed_allowance_grants WHERE mailbox_key = `+mailboxKey, secret, userID).Exec(ctx); err != nil {
		return err
	}
	if _, err := db.NewRaw(`
		INSERT INTO carried_usage (user_id, metric, period_start, value)
		SELECT ?, metric, period_start, value
		FROM departed_usage WHERE mailbox_key = `+mailboxKey+`
		ON CONFLICT (user_id, metric, period_start) DO UPDATE SET value = carried_usage.value + EXCLUDED.value`,
		userID, secret, userID,
	).Exec(ctx); err != nil {
		return err
	}
	_, err := db.NewRaw(`DELETE FROM departed_usage WHERE mailbox_key = `+mailboxKey, secret, userID).Exec(ctx)
	return err
}

// Restore gives a new organization what its creator carried from one deleted
// before, in this account or in a deleted one of the same mailbox: the grants,
// expired ones included so a trial is not earned twice, and this month's
// usage, counted against the new organization's first Workspace. What was
// carried is used up by this.
func Restore(ctx context.Context, db bun.IDB, userID, organizationID, workspaceID string, now time.Time) error {
	if err := claimDeparted(ctx, db, userID, now); err != nil {
		return err
	}
	if _, err := db.NewRaw(`
		INSERT INTO allowance_grants
			(id, organization_id, limit_key, amount, source, source_key, note, created_by, expires_at, created_at)
		SELECT gen_random_uuid()::text, ?, limit_key, amount, source, source_key, note, created_by, expires_at, created_at
		FROM carried_allowance_grants WHERE user_id = ?
		ON CONFLICT DO NOTHING`, organizationID, userID).Exec(ctx); err != nil {
		return err
	}
	if _, err := db.NewRaw(`DELETE FROM carried_allowance_grants WHERE user_id = ?`, userID).Exec(ctx); err != nil {
		return err
	}
	if _, err := db.NewRaw(`
		INSERT INTO usage_counters (workspace_id, metric, period_start, value, created_at, updated_at)
		SELECT ?, metric, period_start, value, ?, ?
		FROM carried_usage WHERE user_id = ? AND period_start = ?
		ON CONFLICT (workspace_id, metric, period_start) DO UPDATE
			SET value = usage_counters.value + EXCLUDED.value, updated_at = EXCLUDED.updated_at`,
		workspaceID, now, now, userID, usage.MonthStart(now)).Exec(ctx); err != nil {
		return err
	}
	_, err := db.NewRaw(`DELETE FROM carried_usage WHERE user_id = ?`, userID).Exec(ctx)
	return err
}
