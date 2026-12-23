package entitlements

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
)

// A plan belongs to an organization, and what it holds at one time (accounts,
// people, stored media) is counted across every Workspace of that
// organization: a plan with twenty accounts has twenty in all, wherever they
// are connected. What is counted by month stays with each Workspace.

// PlanWorkspaces returns the Workspaces whose usage counts together with
// workspaceID's: every Workspace of its organization, and always workspaceID
// itself.
func PlanWorkspaces(ctx context.Context, db bun.IDB, workspaceID string) ([]string, error) {
	ids := []string{}
	err := db.NewSelect().
		TableExpr("workspaces AS own").
		ColumnExpr("peer.id").
		Join("JOIN workspaces AS peer ON peer.organization_id = own.organization_id").
		Where("own.id = ?", workspaceID).
		OrderExpr("peer.id ASC").
		Scan(ctx, &ids)
	if err != nil {
		return nil, fmt.Errorf("loading the workspaces that share a plan: %w", err)
	}
	if !slices.Contains(ids, workspaceID) {
		ids = append(ids, workspaceID)
	}
	return ids, nil
}

// LockPlanUsage makes the transaction the only one counting the organization's
// usage until it ends, so two Workspaces cannot both take the plan's last
// place. Take it after the Workspace's own lock. Outside a transaction there
// is nothing to hold and it does nothing.
func LockPlanUsage(ctx context.Context, db bun.IDB, workspaceID string) error {
	switch db.(type) {
	case bun.Tx, *bun.Tx:
	default:
		return nil
	}
	var organizationID sql.NullString
	err := db.NewSelect().Model((*models.Workspace)(nil)).Column("organization_id").
		Where("id = ?", workspaceID).Scan(ctx, &organizationID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && organizationID.String == "") {
		return nil
	}
	if err != nil {
		return fmt.Errorf("loading the workspace's organization: %w", err)
	}
	_, err = db.NewRaw("SELECT pg_advisory_xact_lock(hashtextextended('openpost:plan-usage:' || ?, 0))", organizationID.String).Exec(ctx)
	if err != nil {
		return fmt.Errorf("locking the organization's usage: %w", err)
	}
	return nil
}

// AccountsInUse counts the active accounts that count against the plan of
// workspaceID: those of every Workspace of its organization.
func AccountsInUse(ctx context.Context, db bun.IDB, workspaceID string) (int64, error) {
	workspaces, err := PlanWorkspaces(ctx, db, workspaceID)
	if err != nil {
		return 0, err
	}
	return db.NewSelect().Model((*models.SocialAccount)(nil)).
		Where("workspace_id IN (?) AND is_active = ?", bun.List(workspaces), true).
		Count(ctx)
}
