package handlers

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
)

// adminAllowanceSourceKey is the one adjustment an administrator keeps per limit.
const adminAllowanceSourceKey = "adjustment"

// adjustableAllowanceLimits are the limits of the free plan an administrator can raise.
var adjustableAllowanceLimits = map[string]bool{
	string(entitlements.LimitPublicationsMonthly):       true,
	string(entitlements.LimitSocialAccounts):            true,
	string(entitlements.LimitTeamMembers):               true,
	string(entitlements.LimitMediaBytesStored):          true,
	string(entitlements.LimitMediaBytesUploadedMonthly): true,
	string(entitlements.LimitWorkspaces):                true,
}

type AllowanceGrantResponse struct {
	LimitKey  string     `json:"limit_key" doc:"The limit this grant raises"`
	Amount    int64      `json:"amount" doc:"How much it adds"`
	Source    string     `json:"source" enum:"task,admin" doc:"A completed starter task or an administrator adjustment"`
	SourceKey string     `json:"source_key" doc:"The task, or adjustment for an administrator's grant"`
	Note      string     `json:"note,omitempty" doc:"The administrator's reason"`
	ExpiresAt *time.Time `json:"expires_at,omitempty" doc:"When the grant stops counting; absent when it is permanent"`
	CreatedAt time.Time  `json:"created_at"`
}

type ListUserAllowanceGrantsInput struct {
	UserID string `path:"user_id" doc:"Target user ID"`
}

type ListUserAllowanceGrantsOutput struct {
	Body struct {
		OrganizationID string                   `json:"organization_id" doc:"The user's personal organization"`
		Grants         []AllowanceGrantResponse `json:"grants" doc:"Every grant on record, including expired ones"`
	}
}

type SetUserAllowanceGrantInput struct {
	UserID string `path:"user_id" doc:"Target user ID"`
	// The handler checks the key after the caller, so a refused caller never learns which keys exist.
	LimitKey string `path:"limit_key" doc:"The limit to raise: publications_monthly, social_accounts, team_members, media_bytes_stored, media_bytes_uploaded_monthly or workspaces"`
	Body     struct {
		Amount    int64      `json:"amount" minimum:"0" doc:"How much to add on top of the free plan. Zero removes the adjustment."`
		Note      string     `json:"note,omitempty" maxLength:"500" doc:"Why, for the record"`
		ExpiresAt *time.Time `json:"expires_at,omitempty" doc:"When the adjustment ends. Omit for a permanent one."`
	}
}

type SetUserAllowanceGrantOutput struct {
	Body struct {
		OrganizationID string `json:"organization_id"`
		LimitKey       string `json:"limit_key"`
		Amount         int64  `json:"amount" doc:"The adjustment now in force; zero when removed"`
	}
}

func (h *InstanceAdminHandler) registerAllowanceRoutes(api huma.API, authMiddleware func(huma.Context, func(huma.Context))) {
	huma.Register(api, huma.Operation{
		OperationID: "list-user-allowance-grants",
		Method:      http.MethodGet,
		Path:        "/admin/users/{user_id}/allowance-grants",
		Summary:     "List a user's allowance grants",
		Description: "Lists what raises the free plan's limits for the user's personal organization: rewards for completed starter tasks and administrator adjustments.",
		Tags:        []string{"Admin"},
		Middlewares: huma.Middlewares{authMiddleware},
		Errors:      []int{401, 403, 404},
	}, h.listUserAllowanceGrants)

	huma.Register(api, huma.Operation{
		OperationID: "set-user-allowance-grant",
		Method:      http.MethodPut,
		Path:        "/admin/users/{user_id}/allowance-grants/{limit_key}",
		Summary:     "Set an administrator allowance adjustment",
		Description: "Sets how much an administrator adds to one limit of the free plan for the user's personal organization. One adjustment exists per limit: a new amount replaces it and zero removes it. It does not change a paid plan's limits.",
		Tags:        []string{"Admin"},
		Middlewares: huma.Middlewares{authMiddleware},
		Errors:      []int{400, 401, 403, 404},
	}, h.setUserAllowanceGrant)
}

func (h *InstanceAdminHandler) listUserAllowanceGrants(ctx context.Context, input *ListUserAllowanceGrantsInput) (*ListUserAllowanceGrantsOutput, error) {
	if err := requireBrowserSessionInstanceAdmin(ctx, h.db); err != nil {
		return nil, err
	}
	organizationID, err := h.allowanceOrganization(ctx, input.UserID)
	if err != nil {
		return nil, err
	}
	var grants []models.AllowanceGrant
	if err := h.db.NewSelect().Model(&grants).
		Where("organization_id = ?", organizationID).
		Order("created_at ASC", "id ASC").Scan(ctx); err != nil {
		return nil, huma.Error500InternalServerError("failed to load allowance grants")
	}
	out := &ListUserAllowanceGrantsOutput{}
	out.Body.OrganizationID = organizationID
	out.Body.Grants = make([]AllowanceGrantResponse, 0, len(grants))
	for _, grant := range grants {
		response := AllowanceGrantResponse{
			LimitKey: grant.LimitKey, Amount: grant.Amount, Source: grant.Source, SourceKey: grant.SourceKey,
			Note: grant.Note, CreatedAt: grant.CreatedAt,
		}
		if !grant.ExpiresAt.IsZero() {
			expiresAt := grant.ExpiresAt
			response.ExpiresAt = &expiresAt
		}
		out.Body.Grants = append(out.Body.Grants, response)
	}
	return out, nil
}

func (h *InstanceAdminHandler) setUserAllowanceGrant(ctx context.Context, input *SetUserAllowanceGrantInput) (*SetUserAllowanceGrantOutput, error) {
	if err := requireBrowserSessionInstanceAdmin(ctx, h.db); err != nil {
		return nil, err
	}
	limitKey := strings.TrimSpace(input.LimitKey)
	if !adjustableAllowanceLimits[limitKey] {
		return nil, huma.Error400BadRequest("this limit cannot be adjusted")
	}
	now := h.now()
	if input.Body.ExpiresAt != nil && !input.Body.ExpiresAt.After(now) {
		return nil, huma.Error400BadRequest("expires_at must be in the future")
	}
	organizationID, err := h.allowanceOrganization(ctx, input.UserID)
	if err != nil {
		return nil, err
	}
	out := &SetUserAllowanceGrantOutput{}
	out.Body.OrganizationID, out.Body.LimitKey, out.Body.Amount = organizationID, limitKey, input.Body.Amount

	if input.Body.Amount == 0 {
		_, err := h.db.NewDelete().Model((*models.AllowanceGrant)(nil)).
			Where("organization_id = ? AND source = ? AND source_key = ? AND limit_key = ?",
				organizationID, models.AllowanceGrantSourceAdmin, adminAllowanceSourceKey, limitKey).
			Exec(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to remove the allowance adjustment")
		}
		return out, nil
	}

	grant := &models.AllowanceGrant{
		ID: uuid.NewString(), OrganizationID: organizationID, LimitKey: limitKey, Amount: input.Body.Amount,
		Source: models.AllowanceGrantSourceAdmin, SourceKey: adminAllowanceSourceKey,
		Note: strings.TrimSpace(input.Body.Note), CreatedBy: middleware.GetUserID(ctx), CreatedAt: now,
	}
	if input.Body.ExpiresAt != nil {
		grant.ExpiresAt = input.Body.ExpiresAt.UTC()
	}
	_, err = h.db.NewInsert().Model(grant).
		On("CONFLICT (organization_id, source, source_key, limit_key) DO UPDATE").
		Set("amount = EXCLUDED.amount").
		Set("note = EXCLUDED.note").
		Set("created_by = EXCLUDED.created_by").
		Set("expires_at = EXCLUDED.expires_at").
		Exec(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to save the allowance adjustment")
	}
	return out, nil
}

// allowanceOrganization resolves the organization whose limits follow the user.
func (h *InstanceAdminHandler) allowanceOrganization(ctx context.Context, userID string) (string, error) {
	userID = strings.TrimSpace(userID)
	exists, err := h.db.NewSelect().Model((*models.User)(nil)).Where("id = ?", userID).Exists(ctx)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", huma.Error500InternalServerError("failed to load user")
	}
	if !exists {
		return "", huma.Error404NotFound("user not found")
	}
	return h.resolvePersonalOrganizationID(ctx, userID)
}
