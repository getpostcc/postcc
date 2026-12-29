package accountpreflight

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/openpost/backend/internal/services/reconnectwait"
)

// An account posts wait for is checked often at first, because people usually
// reconnect right after they hear about it, and then a few times a day. A
// reconnection inside PostCC releases the posts by itself. These checks find
// the accounts that work again for another reason, such as a restored server.
const (
	waitingCheckSoon  = 2 * time.Hour
	waitingCheckLater = 6 * time.Hour
)

// followReconnectWaits checks the accounts planned posts wait for, sends the
// posts of those that work again and reminds people of the others.
func (s *Service) followReconnectWaits(ctx context.Context, now time.Time) error {
	candidates, err := s.waitingCandidates(ctx, now)
	if err != nil {
		return err
	}
	var failed error
	for _, candidate := range candidates {
		if _, err := s.checkAccount(ctx, []upcomingCandidate{candidate}, now); err != nil {
			failed = errors.Join(failed, err)
		}
	}
	failed = errors.Join(failed, reconnectwait.Release(ctx, s.db, now))
	if s.notifications != nil {
		failed = errors.Join(failed, reconnectwait.Remind(ctx, s.db, s.notifications, now))
	}
	return failed
}

// waitingCandidates lists the accounts whose next check is due. It names no
// recipient: the reminders speak to the authors, not each check.
func (s *Service) waitingCandidates(ctx context.Context, now time.Time) ([]upcomingCandidate, error) {
	var candidates []upcomingCandidate
	if err := reconnectwait.Accounts(s.db).
		ColumnExpr("account.id AS social_account_id, account.workspace_id, account.platform").
		ColumnExpr("account.account_id AS provider_account_id, account.account_username, account.instance_url").
		ColumnExpr("account.capability_state_json AS capability_state, account.preflight_checked_at, account.is_active").
		GroupExpr("account.id").
		Having("account.preflight_checked_at IS NULL OR account.preflight_checked_at <= CASE WHEN MIN(rendition.reconnect_wait_at) > ? THEN ?::timestamptz ELSE ?::timestamptz END",
			now.Add(-waitingCheckSoon), now.Add(-checkCadence), now.Add(-waitingCheckLater)).
		OrderExpr("account.preflight_checked_at ASC NULLS FIRST, account.id ASC").
		Limit(accountsPerRun).
		Scan(ctx, &candidates); err != nil {
		return nil, fmt.Errorf("list accounts posts wait for: %w", err)
	}
	return candidates, nil
}
