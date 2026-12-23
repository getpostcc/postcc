package medialifecycle

import (
	"context"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/uptrace/bun"
)

// StoredBytes uses the billable library size. Internal design and template
// previews are excluded consistently for uploads and generated publishing media.
// A plan's storage is its organization's, so the size is the sum over every
// Workspace of the organization that owns workspaceID.
func StoredBytes(ctx context.Context, db bun.IDB, workspaceID, excludeMediaID string) (int64, error) {
	workspaces, err := entitlements.PlanWorkspaces(ctx, db, workspaceID)
	if err != nil {
		return 0, err
	}
	var stored int64
	query := db.NewSelect().Model((*models.MediaAttachment)(nil)).
		ColumnExpr("COALESCE(SUM(size), 0)").Where("workspace_id IN (?)", bun.List(workspaces)).
		Where("(asset_kind NOT IN (?, ?) OR asset_kind = '' OR asset_kind IS NULL)", "design_preview", "template_preview")
	if excludeMediaID != "" {
		query = query.Where("id != ?", excludeMediaID)
	}
	err = query.Scan(ctx, &stored)
	return stored, err
}
