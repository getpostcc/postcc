// Package disabledaccounts answers whether an operator turned an account off.
// Sessions, API keys and sign-in check the account itself; this package covers
// what its organizations still do in the background. Ported from another
// version of OpenPost, named in NOTICE.md.
package disabledaccounts

import (
	"context"

	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/schema"
)

// Code names the refusal in every answer.
const Code = "account_disabled"

const (
	// SignInMessage is what a disabled person reads when they sign in.
	SignInMessage = "This account is disabled. Contact support to use it again."
	// SendMessage is what a member of their team reads.
	SendMessage = "The owner's account is disabled, so nothing can be sent. Your drafts are kept."
)

// EveryOwner is the condition that all owners of the organization named by
// column are disabled. A disabled member, or one of several owners, does not
// stop a team that someone else runs.
func EveryOwner(column string) schema.QueryWithArgs {
	const owner = `EXISTS (SELECT 1 FROM organization_members AS member JOIN users AS owner ON owner.id = member.user_id
		WHERE member.organization_id = ?0 AND member.role = ?1 AND owner.disabled_at IS `
	return bun.SafeQuery(`(`+owner+`NOT NULL) AND NOT `+owner+`NULL))`, bun.Ident(column), models.OrganizationRoleOwner)
}

// Workspace reports whether every owner of the workspace's organization is
// disabled.
func Workspace(ctx context.Context, db bun.IDB, workspaceID string) (bool, error) {
	return db.NewSelect().Model((*models.Workspace)(nil)).
		Where("workspace.id = ?", workspaceID).
		Where("?", EveryOwner("workspace.organization_id")).
		Exists(ctx)
}

// User reports whether the account is disabled.
func User(ctx context.Context, db bun.IDB, userID string) (bool, error) {
	return db.NewSelect().Model((*models.User)(nil)).Where("id = ? AND disabled_at IS NOT NULL", userID).Exists(ctx)
}
