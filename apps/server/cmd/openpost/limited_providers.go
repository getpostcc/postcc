package main

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/config"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/providerreadiness"
	"github.com/uptrace/bun"
)

// validateLimitedProviders stops start-up on a mistyped provider, which would
// otherwise be open to every member.
func validateLimitedProviders(cfg *config.Config) error {
	if err := providerreadiness.ValidateLimitedProviders(cfg.LimitedProviders); err != nil {
		return fmt.Errorf("OPENPOST_LIMITED_PROVIDERS: %w", err)
	}
	return nil
}

// validatePersonOnlyProviders stops start-up on a mistyped provider, which
// would otherwise stay open to assistants.
func validatePersonOnlyProviders(cfg *config.Config) error {
	if err := providerreadiness.ValidateLimitedProviders(cfg.PersonOnlyProviders); err != nil {
		return fmt.Errorf("OPENPOST_PERSON_ONLY_PROVIDERS: %w", err)
	}
	return nil
}

// mayConnectLimitedProviders tells whether the member behind a request is one
// of accounts. The address must be verified: an unverified one is only a claim.
func mayConnectLimitedProviders(db *bun.DB, accounts []string) func(context.Context) bool {
	return func(ctx context.Context) bool {
		userID := middleware.GetUserID(ctx)
		if userID == "" || len(accounts) == 0 {
			return false
		}
		var user models.User
		if err := db.NewSelect().Model(&user).Column("email", "email_verified_at").Where("id = ?", userID).Scan(ctx); err != nil {
			log.Printf("Limited provider stays closed: read member: %v", err)
			return false
		}
		return !user.EmailVerifiedAt.IsZero() && slices.Contains(accounts, strings.ToLower(strings.TrimSpace(user.Email)))
	}
}
