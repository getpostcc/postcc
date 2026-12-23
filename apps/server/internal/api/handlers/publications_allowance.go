package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	publicationservice "github.com/openpost/backend/internal/services/publications"
	"github.com/openpost/backend/internal/services/usage"
	"github.com/uptrace/bun"
)

// requireMonthlyPostAllowance refuses to queue a post that the plan's monthly
// post limit would stop when it runs: posts that went out in that month, posts
// already waiting for it, and this one must fit. The publisher charges the
// unit at the first provider write and is the authority; this check only
// spares the person a failure at publish time.
func (h *PublicationHandler) requireMonthlyPostAllowance(ctx context.Context, db bun.IDB, publication *models.Publication, runAt time.Time) error {
	if h.entitlement == nil {
		return nil
	}
	decision, err := entitlements.CheckWithDB(ctx, h.entitlement, db, entitlements.Request{
		WorkspaceID: publication.WorkspaceID, Limit: entitlements.LimitPublicationsMonthly, Amount: 1,
	})
	if err != nil {
		return publicationservice.NewError(publicationservice.ErrorTemporaryUnavailable, errors.New("failed to check the monthly post limit"))
	}
	if decision.Unlimited {
		return nil
	}
	charged, err := usage.PublicationCharged(ctx, db, publication.ID)
	if err != nil {
		return publicationservice.NewError(publicationservice.ErrorTemporaryUnavailable, errors.New("failed to load monthly post usage"))
	}
	if charged {
		return nil
	}
	allowance, err := usage.MonthlyPublicationAllowance(ctx, db, publication.WorkspaceID, runAt, publication.ID)
	if err != nil {
		return publicationservice.NewError(publicationservice.ErrorTemporaryUnavailable, errors.New("failed to load monthly post usage"))
	}
	if allowance.Used+allowance.Queued+1 > decision.Limit {
		return monthlyPostLimitError(decision.Limit, runAt)
	}
	return nil
}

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

// monthlyPostLimitError says when the count starts again: the first day, in UTC,
// of the month after the one the post was meant for.
func monthlyPostLimitError(limit int64, runAt time.Time) error {
	month := runAt.UTC()
	renews := time.Date(month.Year(), month.Month()+1, 1, 0, 0, 0, 0, time.UTC)
	return huma.NewError(http.StatusPaymentRequired, fmt.Sprintf("Monthly post limit reached: this plan publishes %d posts a month, and this month's are used up or already scheduled. The count starts again on %s.", limit, renews.Format("January 2")))
}
