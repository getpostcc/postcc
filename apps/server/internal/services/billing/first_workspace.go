package billing

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/workspaceprovisioning"
	"github.com/uptrace/bun"
)

type ConfirmFirstWorkspaceInput struct {
	UserID, CustomerEmail, WorkspaceName, ReturnPath, ConfirmationKey string
	Choice                                                            PurchaseChoice
}

type FirstWorkspaceConfirmation struct {
	Checkout       CheckoutResult
	Workspace      models.Workspace
	OrganizationID string
	Created        bool
}

func (s *Service) ConfirmFirstWorkspace(ctx context.Context, input ConfirmFirstWorkspaceInput) (FirstWorkspaceConfirmation, error) {
	var confirmation FirstWorkspaceConfirmation
	var attempt models.BillingCheckoutAttempt
	err := s.db.RunInTx(ctx, &sql.TxOptions{}, func(txCtx context.Context, tx bun.Tx) error {
		var txErr error
		confirmation, attempt, txErr = s.confirmFirstWorkspaceTx(txCtx, tx, input)
		return txErr
	})
	if err != nil {
		return FirstWorkspaceConfirmation{}, err
	}
	confirmation.Checkout, err = s.openCheckout(ctx, &attempt, input.CustomerEmail)
	return confirmation, err
}

func (s *Service) confirmFirstWorkspaceTx(ctx context.Context, tx bun.Tx, input ConfirmFirstWorkspaceInput) (FirstWorkspaceConfirmation, models.BillingCheckoutAttempt, error) {
	// Different confirmation keys still compete for one user's first Workspace.
	if _, err := tx.ExecContext(
		ctx,
		"SELECT pg_advisory_xact_lock(hashtextextended('openpost:first-workspace:' || ?, 0))",
		input.UserID,
	); err != nil {
		return FirstWorkspaceConfirmation{}, models.BillingCheckoutAttempt{}, fmt.Errorf("locking first Workspace confirmation: %w", err)
	}
	var existing models.BillingCheckoutAttempt
	err := tx.NewSelect().Model(&existing).Where("user_id = ?", input.UserID).Where("confirmation_key = ?", input.ConfirmationKey).Scan(ctx)
	if err == nil {
		confirmation, err := resumeFirstWorkspace(ctx, tx, input, existing)
		return confirmation, existing, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return FirstWorkspaceConfirmation{}, models.BillingCheckoutAttempt{}, err
	}
	if err := ensureFirstWorkspaceEligibility(ctx, tx, input.UserID); err != nil {
		return FirstWorkspaceConfirmation{}, models.BillingCheckoutAttempt{}, err
	}
	return s.createFirstWorkspace(ctx, tx, input)
}

func resumeFirstWorkspace(ctx context.Context, tx bun.Tx, input ConfirmFirstWorkspaceInput, existing models.BillingCheckoutAttempt) (FirstWorkspaceConfirmation, error) {
	var workspace models.Workspace
	if err := tx.NewSelect().Model(&workspace).Where("id = ?", existing.WorkspaceID).Scan(ctx); err != nil {
		return FirstWorkspaceConfirmation{}, err
	}
	if workspace.Name != input.WorkspaceName || existing.PlanID != input.Choice.PlanID || existing.BillingPeriod != input.Choice.BillingPeriod || existing.ReturnPath != strings.TrimSpace(input.ReturnPath) {
		return FirstWorkspaceConfirmation{}, ErrWelcomeConfirmationReplay
	}
	return FirstWorkspaceConfirmation{Workspace: workspace, OrganizationID: existing.OrganizationID}, nil
}

func ensureFirstWorkspaceEligibility(ctx context.Context, tx bun.Tx, userID string) error {
	for _, membership := range []struct {
		table string
		err   error
	}{{"workspace_members", ErrFirstWorkspaceExists}, {"organization_members", ErrOrganizationMemberExists}} {
		var count int
		if err := tx.NewSelect().ColumnExpr("COUNT(*)").TableExpr(membership.table).Where("user_id = ?", userID).Scan(ctx, &count); err != nil {
			return err
		}
		if count != 0 {
			return membership.err
		}
	}
	return nil
}

func (s *Service) createFirstWorkspace(ctx context.Context, tx bun.Tx, input ConfirmFirstWorkspaceInput) (FirstWorkspaceConfirmation, models.BillingCheckoutAttempt, error) {
	now := s.now().UTC()
	organizationID := uuid.NewString()
	workspace := models.Workspace{ID: uuid.NewString(), OrganizationID: organizationID, Name: input.WorkspaceName, Color: models.DefaultWorkspaceColor, WeekStart: 1, CreatedAt: now}
	if err := workspaceprovisioning.Create(ctx, tx, workspaceprovisioning.Boundary{
		Organization:       &models.Organization{ID: organizationID, Name: input.WorkspaceName, CreatedByID: input.UserID, CreatedAt: now, UpdatedAt: now},
		OrganizationMember: &models.OrganizationMember{OrganizationID: organizationID, UserID: input.UserID, Role: models.OrganizationRoleOwner, CreatedAt: now},
		Workspace:          &workspace,
		WorkspaceMember:    &models.WorkspaceMember{WorkspaceID: workspace.ID, UserID: input.UserID, Role: models.WorkspaceRoleAdmin, Status: models.WorkspaceMemberStatusActive, CreatedAt: now, UpdatedAt: now},
	}); err != nil {
		return FirstWorkspaceConfirmation{}, models.BillingCheckoutAttempt{}, err
	}
	attempt, err := s.recordCheckout(ctx, tx, CreateCheckoutInput{
		OrganizationID: organizationID, WorkspaceID: workspace.ID, UserID: input.UserID,
		CustomerEmail: input.CustomerEmail, PlanID: input.Choice.PlanID, BillingPeriod: input.Choice.BillingPeriod,
		ReturnPath: input.ReturnPath, ConfirmationKey: input.ConfirmationKey,
	})
	return FirstWorkspaceConfirmation{Workspace: workspace, OrganizationID: organizationID, Created: err == nil}, attempt, err
}
