package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	publicationservice "github.com/openpost/backend/internal/services/publications"
	"github.com/uptrace/bun"
)

// requireCoveredAccounts refuses to queue a post to an account the plan does
// not cover. The publisher stops the same write; this check tells the person
// before the post is queued and names the accounts.
func (h *PublicationHandler) requireCoveredAccounts(ctx context.Context, db bun.IDB, publication *models.Publication) error {
	if h.entitlement == nil {
		return nil
	}
	paused, limit, err := entitlements.PausedAccounts(ctx, h.entitlement, db, publication.WorkspaceID)
	if err != nil {
		return publicationservice.NewError(publicationservice.ErrorTemporaryUnavailable, errors.New("failed to check the account limit"))
	}
	if len(paused) == 0 {
		return nil
	}
	var accounts []models.SocialAccount
	err = db.NewSelect().Model(&accounts).
		ModelTableExpr("social_accounts AS sa").
		Column("sa.id", "sa.platform", "sa.account_username").
		Join("JOIN renditions AS r ON r.social_account_id = sa.id").
		Where("r.publication_id = ?", publication.ID).
		OrderExpr("r.position ASC").
		Scan(ctx)
	if err != nil {
		return publicationservice.NewError(publicationservice.ErrorTemporaryUnavailable, errors.New("failed to load the post's accounts"))
	}
	var overLimit, outside []string
	for _, account := range accounts {
		name := strings.TrimSpace(account.AccountUsername)
		if name == "" {
			name = account.Platform
		}
		switch paused[account.ID] {
		case entitlements.PausedPlatform:
			outside = append(outside, name)
		case entitlements.PausedOverLimit:
			overLimit = append(overLimit, name)
		}
	}
	if len(outside) > 0 {
		return huma.NewError(http.StatusPaymentRequired, fmt.Sprintf("Paused accounts: %s. Their platform is not part of this plan; upgrade the plan to post to them.", strings.Join(outside, ", ")))
	}
	if len(overLimit) == 0 {
		return nil
	}
	return huma.NewError(http.StatusPaymentRequired, fmt.Sprintf("Paused accounts: %s. This plan includes %d accounts; remove an account or upgrade the plan to post to them.", strings.Join(overLimit, ", "), limit))
}
