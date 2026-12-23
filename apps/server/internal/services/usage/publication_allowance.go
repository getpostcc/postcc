package usage

import (
	"context"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/uptrace/bun"
)

// PublicationReceiptKey is the usage receipt every destination and thread
// entry of one post shares, so the post is charged once.
func PublicationReceiptKey(publicationID string) string {
	return "publication:" + publicationID
}

// PublicationAllowance is how much of one month's post allowance is spoken for.
type PublicationAllowance struct {
	// Used counts posts that went out, or whose outcome is still unknown.
	Used int64
	// Queued counts posts waiting to run in the month that have not been charged.
	Queued int64
}

// MonthlyPublicationAllowance reads a Workspace's post allowance for the month
// of at. exceptPublicationID leaves one post out of Queued, for asking whether
// that post itself still fits.
func MonthlyPublicationAllowance(ctx context.Context, db bun.IDB, workspaceID string, at time.Time, exceptPublicationID string) (PublicationAllowance, error) {
	start := MonthStart(at)
	var allowance PublicationAllowance
	err := db.NewSelect().Model((*models.UsageCounter)(nil)).
		ColumnExpr("COALESCE(SUM(value), 0)").
		Where("workspace_id = ? AND metric = ? AND period_start = ?", workspaceID, string(entitlements.LimitPublicationsMonthly), start).
		Scan(ctx, &allowance.Used)
	if err != nil {
		return PublicationAllowance{}, err
	}
	queued, err := db.NewSelect().Model((*models.Publication)(nil)).
		Where("workspace_id = ?", workspaceID).
		Where("status IN (?)", bun.List([]string{models.PublicationStatusScheduled, models.PublicationStatusPublishing})).
		Where("actual_run_at >= ? AND actual_run_at < ?", start, start.AddDate(0, 1, 0)).
		Where("id <> ?", exceptPublicationID).
		Where("NOT EXISTS (SELECT 1 FROM monthly_usage_reservations AS receipt WHERE receipt.operation_key = 'publication:' || publication.id AND receipt.state <> 'released')").
		Count(ctx)
	if err != nil {
		return PublicationAllowance{}, err
	}
	allowance.Queued = queued
	return allowance, nil
}

// PublicationCharged reports whether a post already holds its monthly unit.
func PublicationCharged(ctx context.Context, db bun.IDB, publicationID string) (bool, error) {
	return db.NewSelect().Model((*models.MonthlyUsageReservation)(nil)).
		Where("operation_key = ? AND state <> ?", PublicationReceiptKey(publicationID), "released").
		Exists(ctx)
}
