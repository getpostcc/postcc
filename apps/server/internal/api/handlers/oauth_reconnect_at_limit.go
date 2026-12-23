package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/models"
	account_saver "github.com/openpost/backend/internal/services/account_saver"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/workspaceaccess"
)

// ensureCanStartPlatformConnection is ensureCanStartAccountConnection for a
// connection whose platform is known.
//
// PostCC: a Workspace at its account limit must still be able to reconnect an
// account that stopped working. Reconnecting starts the same way as adding,
// and only the provider's answer says which account it is, so a start is let
// through when the Workspace already has an account on that platform. Saving
// counts only accounts that are new, so a second account on the platform is
// still refused there.
func (h *OAuthHandler) ensureCanStartPlatformConnection(ctx context.Context, workspaceID, userID, platformName string) error {
	if err := requireWorkspaceLevel(ctx, h.db, workspaceID, userID, workspaceaccess.LevelConnect); err != nil {
		return err
	}
	if strings.EqualFold(platformName, "x") && h.entitlement != nil {
		onPlan, err := entitlements.CheckWithDB(ctx, h.entitlement, h.db, entitlements.Request{
			WorkspaceID: workspaceID, UserID: userID, Limit: entitlements.LimitPlatformX, Amount: 1,
		})
		if err != nil {
			return huma.Error500InternalServerError("failed to check the plan")
		}
		// A missing subscription is reported by the account check below.
		if !onPlan.Unlimited && !onPlan.Allowed && !strings.EqualFold(onPlan.Reason, "active subscription required") {
			return huma.NewError(http.StatusPaymentRequired, "X is not part of this plan. Upgrade the plan to connect an X account.")
		}
	}
	err := h.accountSaver.CheckSocialAccountQuota(ctx, userID, workspaceID)
	if err == nil {
		return nil
	}
	var limit account_saver.SocialAccountLimitError
	if errors.As(err, &limit) && !strings.EqualFold(string(limit), "active subscription required") {
		connected, lookupErr := h.db.NewSelect().Model((*models.SocialAccount)(nil)).
			Where("workspace_id = ? AND platform = ? AND is_active", workspaceID, platformName).
			Exists(ctx)
		if lookupErr == nil && connected {
			return nil
		}
	}
	return huma.Error403Forbidden(accountConnectionErrorMessage(err))
}
