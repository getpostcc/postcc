package entitlements

import (
	"context"
	"fmt"

	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
)

// PauseReason says why a plan does not cover an account.
type PauseReason string

const (
	// PausedOverLimit means more accounts are connected than the plan includes.
	PausedOverLimit PauseReason = "account_limit"
	// PausedPlatform means the account's platform is not part of the plan.
	PausedPlatform PauseReason = "platform"
)

// accountsOutsideThePlan returns the Workspace's active accounts on a platform
// that the plan leaves out.
func accountsOutsideThePlan(ctx context.Context, service Service, db bun.IDB, workspaceID string) (map[string]PauseReason, error) {
	paused := map[string]PauseReason{}
	platform, err := CheckWithDB(ctx, service, db, Request{WorkspaceID: workspaceID, Limit: LimitPlatformX, Amount: 1})
	if err != nil {
		return nil, fmt.Errorf("checking the plan's platforms: %w", err)
	}
	if platform.Unlimited || platform.Allowed {
		return paused, nil
	}
	var ids []string
	err = db.NewSelect().Model((*models.SocialAccount)(nil)).
		Column("id").
		Where("workspace_id = ? AND is_active = ? AND platform = ?", workspaceID, true, "x").
		Scan(ctx, &ids)
	if err != nil {
		return nil, fmt.Errorf("loading the accounts on a platform outside the plan: %w", err)
	}
	for _, id := range ids {
		paused[id] = PausedPlatform
	}
	return paused, nil
}

// PausedAccounts returns the active accounts of a Workspace that its plan does
// not cover, with the reason, and the number of accounts the plan includes. A
// Workspace can hold accounts its plan does not cover after a change to a
// smaller plan. Of too many accounts in the organization, those connected
// first stay in use, whichever Workspace holds them, and the later ones are
// paused until one is removed or the plan grows. An
// account on a platform the plan leaves out is paused until the plan has it.
// Nothing is disconnected or deleted. The set is empty when the plan covers
// every account, and when no plan runs: then nothing goes out anywhere, which
// MayPublish says, and singling out some accounts would only mislead.
func PausedAccounts(ctx context.Context, service Service, db bun.IDB, workspaceID string) (map[string]PauseReason, int64, error) {
	if service == nil || workspaceID == "" {
		return nil, 0, nil
	}
	plan, err := DescribeWithDB(ctx, service, db, workspaceID)
	if err != nil {
		return nil, 0, fmt.Errorf("reading the plan: %w", err)
	}
	if plan.None {
		return nil, 0, nil
	}
	paused, err := accountsOutsideThePlan(ctx, service, db, workspaceID)
	if err != nil {
		return nil, 0, err
	}
	decision, err := CheckWithDB(ctx, service, db, Request{WorkspaceID: workspaceID, Limit: LimitSocialAccounts, Amount: 1})
	if err != nil {
		return nil, 0, fmt.Errorf("checking the account limit: %w", err)
	}
	if decision.Unlimited {
		return paused, 0, nil
	}
	workspaces, err := PlanWorkspaces(ctx, db, workspaceID)
	if err != nil {
		return nil, 0, err
	}
	// The plan's accounts are the organization's: the order runs across its
	// Workspaces, and this Workspace's share of what falls outside is paused.
	var beyond []struct {
		ID          string `bun:"id"`
		WorkspaceID string `bun:"workspace_id"`
	}
	err = db.NewSelect().Model((*models.SocialAccount)(nil)).
		Column("id", "workspace_id").
		Where("workspace_id IN (?) AND is_active = ?", bun.List(workspaces), true).
		OrderExpr("created_at ASC, id ASC").
		Offset(max(decision.Limit, 0)).
		Scan(ctx, &beyond)
	if err != nil {
		return nil, 0, fmt.Errorf("loading the accounts beyond the plan: %w", err)
	}
	for _, account := range beyond {
		if account.WorkspaceID != workspaceID {
			continue
		}
		if _, already := paused[account.ID]; !already {
			paused[account.ID] = PausedOverLimit
		}
	}
	return paused, decision.Limit, nil
}
