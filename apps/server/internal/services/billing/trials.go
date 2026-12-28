package billing

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
)

// The free trial is given once to an organization and once to a mailbox. It is
// refused as well while the organization has an account connected that another
// organization had a trial with. That is no wall: somebody with a new address
// who pays before connecting the account, or who deleted the first
// organization, gets another trial. A trial asks for a payment method, which is
// hurdle enough, so no trace of the accounts themselves is kept.

// trialMailboxKey is the SQL for a person's key in plan_trials: a keyed one-way
// hash of the mailbox their address delivers to. It takes the secret and the
// user ID; the address never leaves the database.
const trialMailboxKey = `(SELECT encode(sha256(convert_to(? || ':' || email_identity(u.email), 'UTF8')), 'hex') FROM users u WHERE u.id = ?)`

// trialKept is how long a used trial is remembered after its organization is
// gone. The website's privacy policy states this period.
const trialKept = 365 * 24 * time.Hour

// trialDaysFor returns the days of trial a first plan of the organization
// starts with, and zero when the trial was used before.
func (s *Service) trialDaysFor(ctx context.Context, db bun.IDB, organizationID, userID string) (int, error) {
	used, err := s.trialUsed(ctx, db, organizationID, userID)
	if err != nil {
		return 0, err
	}
	if used {
		return 0, nil
	}
	return PlanCatalogTrialDays, nil
}

func (s *Service) trialUsed(ctx context.Context, db bun.IDB, organizationID, userID string) (bool, error) {
	var used bool
	err := db.NewRaw(`
		SELECT EXISTS (
			SELECT 1 FROM plan_trials
			WHERE organization_id = ? OR mailbox_key = `+trialMailboxKey+`
		) OR EXISTS (
			SELECT 1
			FROM social_accounts mine
			JOIN workspaces my_workspace ON my_workspace.id = mine.workspace_id
			JOIN social_accounts theirs
				ON theirs.platform = mine.platform AND theirs.account_id = mine.account_id
				AND COALESCE(theirs.instance_url, '') = COALESCE(mine.instance_url, '')
			JOIN workspaces their_workspace ON their_workspace.id = theirs.workspace_id
			JOIN plan_trials trial ON trial.organization_id = their_workspace.organization_id
			WHERE my_workspace.organization_id = ? AND their_workspace.organization_id <> ?
				AND mine.account_id <> ''
		)`, organizationID, s.trialSecret, userID, organizationID, organizationID,
	).Scan(ctx, &used)
	if err != nil {
		return false, fmt.Errorf("%w: checking whether the trial was used: %w", errStorage, err)
	}
	return used, nil
}

// claimTrial refuses a trial that the checkout did not offer, or that was used
// since the checkout was opened. The mailbox stays locked until the caller's
// transaction ends, so two organizations of one person cannot both have it.
func (s *Service) claimTrial(ctx context.Context, tx bun.Tx, attempt models.BillingCheckoutAttempt) error {
	if _, err := tx.NewRaw(`SELECT pg_advisory_xact_lock(hashtextextended('openpost:plan-trial:' || `+trialMailboxKey+`, 0))`,
		s.trialSecret, attempt.UserID).Exec(ctx); err != nil {
		return fmt.Errorf("%w: locking the trial: %w", errStorage, err)
	}
	used, err := s.trialUsed(ctx, tx, attempt.OrganizationID, attempt.UserID)
	if err != nil {
		return err
	}
	if used || attempt.TrialDays == 0 {
		return refusedTrialUsed
	}
	return nil
}

// rememberTrial records that a trial started. Several notices about the same
// trial change nothing.
func (s *Service) rememberTrial(ctx context.Context, db bun.IDB, organizationID, userID string, startedAt time.Time) error {
	_, err := db.NewRaw(`
		INSERT INTO plan_trials (organization_id, mailbox_key, started_at)
		VALUES (?, COALESCE(`+trialMailboxKey+`, 'unknown'), ?)
		ON CONFLICT (organization_id, mailbox_key) DO NOTHING`,
		organizationID, s.trialSecret, userID, startedAt.UTC(),
	).Exec(ctx)
	if err != nil {
		return fmt.Errorf("%w: recording the trial: %w", errStorage, err)
	}
	return nil
}

// ForgetOldTrials removes what is remembered about organizations that are gone
// for longer than the privacy policy allows.
func (s *Service) ForgetOldTrials(ctx context.Context) error {
	_, err := s.db.NewDelete().Model((*models.PlanTrial)(nil)).
		Where("started_at < ?", s.now().UTC().Add(-trialKept)).
		Where("NOT EXISTS (SELECT 1 FROM organizations organization WHERE organization.id = plan_trial.organization_id)").
		Exec(ctx)
	return err
}

func trialSecret(secret string) string {
	return "departed mailbox:" + strings.TrimSpace(secret)
}

// PlanOffer is what an organization without a plan is offered.
type PlanOffer struct {
	// TrialDays is zero when the trial was used before.
	TrialDays int
	// FirstChargeAt is when the first payment would be due, started now.
	FirstChargeAt time.Time
}

// Offer describes the plan an organization could start now.
func (s *Service) Offer(ctx context.Context, organizationID, userID string) (PlanOffer, error) {
	days, err := s.trialDaysFor(ctx, s.db, organizationID, userID)
	if err != nil {
		return PlanOffer{}, err
	}
	return PlanOffer{TrialDays: days, FirstChargeAt: s.now().UTC().AddDate(0, 0, days)}, nil
}
