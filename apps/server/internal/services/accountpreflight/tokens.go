package accountpreflight

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/providerreadiness"
	"github.com/uptrace/bun"
)

// validateCadence keeps the checks of a platform.AccessTokenValidator within
// the hour its network asks for. The job runs every 15 minutes, so an account
// is checked at the third run after its last good check, and a run that comes
// late or finds the network down still leaves time for another.
const validateCadence = 40 * time.Minute

// validateTokens checks the accounts of networks that want every stored token
// asked about once an hour, whether or not a post is planned.
func (s *Service) validateTokens(ctx context.Context, now time.Time) error {
	candidates, err := s.tokensToValidate(ctx, now)
	if err != nil {
		return err
	}
	down := map[string]bool{}
	var failed error
	for _, candidate := range candidates {
		if down[candidate.Platform] {
			continue
		}
		// A network that is down would hold the worker for one timeout per
		// account. The next run starts with the accounts this one left out.
		var err error
		down[candidate.Platform], err = s.checkAccount(ctx, []upcomingCandidate{candidate}, now)
		failed = errors.Join(failed, err)
	}
	return failed
}

// tokensToValidate lists every account that is due, without a limit: one that
// is left out breaks the rule of its network. An account that already has to
// be reconnected is not asked about, because its token is no longer used.
func (s *Service) tokensToValidate(ctx context.Context, now time.Time) ([]upcomingCandidate, error) {
	platforms := s.validatedPlatforms()
	if len(platforms) == 0 {
		return nil, nil
	}
	var candidates []upcomingCandidate
	if err := s.db.NewSelect().TableExpr("social_accounts AS account").
		ColumnExpr("account.id AS social_account_id, account.workspace_id, account.platform").
		ColumnExpr("account.account_id AS provider_account_id, account.account_username, account.instance_url").
		ColumnExpr("account.capability_state_json AS capability_state, account.preflight_checked_at, account.is_active").
		Where("account.platform IN (?)", bun.List(platforms)).
		Where("account.is_active = ?", true).
		Where("account.publishing_connection_id IS NULL").
		Where("COALESCE(account.preflight_failure, '') NOT IN (?)", bun.List(providerreadiness.CredentialRejections)).
		Where("(account.preflight_success_at IS NULL OR account.preflight_success_at <= ?)", now.Add(-validateCadence)).
		// Not again what this same run has just checked for a planned post.
		Where("(account.preflight_checked_at IS NULL OR account.preflight_checked_at < ?)", now).
		OrderExpr("account.preflight_checked_at ASC NULLS FIRST, account.id ASC").
		Scan(ctx, &candidates); err != nil {
		return nil, fmt.Errorf("list accounts whose token is due for validation: %w", err)
	}
	return candidates, nil
}

func (s *Service) validatedPlatforms() []string {
	s.providersMu.RLock()
	defer s.providersMu.RUnlock()
	var names []string
	for name, adapter := range s.providers {
		if _, ok := adapter.(platform.AccessTokenValidator); ok {
			names = append(names, name)
		}
	}
	return names
}

// validateToken asks the network about a token and renews one it refuses. The
// error is the refusal itself when the renewal is refused as well, which ends
// in a reconnection. Any other error says nothing about the account.
func (s *Service) validateToken(ctx context.Context, validator platform.AccessTokenValidator, accountID, token string) error {
	checkCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	refusal := validator.ValidateAccessToken(checkCtx, token)
	var answer *platform.HTTPError
	if !errors.As(refusal, &answer) || answer.StatusCode != http.StatusUnauthorized {
		return refusal
	}
	_, err := s.tokens.ForceRefreshAccessToken(ctx, accountID)
	if errors.As(err, &answer) && !unreachable(err) {
		return refusal
	}
	return err
}

// unreachable reports that the provider itself did not work, so that asking it
// about another account would end the same way.
func unreachable(err error) bool {
	var transport *platform.TransportError
	if errors.As(err, &transport) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	var answer *platform.HTTPError
	return errors.As(err, &answer) && (answer.StatusCode == http.StatusTooManyRequests || answer.StatusCode >= http.StatusInternalServerError)
}
