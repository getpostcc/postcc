package handlers

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
)

type GetInstanceUserSummaryInput struct {
	UserID string `path:"user_id" doc:"Target user ID"`
}

type InstanceUserWorkspace struct {
	ID   string `json:"id" doc:"Workspace ID"`
	Name string `json:"name" doc:"Workspace name"`
	Role string `json:"role" doc:"The user's role in the Workspace"`
}

type InstanceUserSummaryResponse struct {
	Workspaces []InstanceUserWorkspace `json:"workspaces" doc:"Workspaces the user belongs to, oldest first"`
	// Usage reads the plan and limits of the user's own organization through its
	// first Workspace, the same read the person sees on their plan page.
	UsageWorkspaceID string                      `json:"usage_workspace_id,omitempty" doc:"The Workspace the usage was read from"`
	Usage            *WorkspaceAllowanceResponse `json:"usage,omitempty" doc:"Plan, limits and usage; absent when the user owns no Workspace"`
	SignUp           *InstanceUserSignUp         `json:"sign_up,omitempty" doc:"Where the account came from; absent for accounts made before this was recorded and for those an administrator made"`
}

// InstanceUserSignUp is what was recorded once when the account was made.
type InstanceUserSignUp struct {
	Surface     string  `json:"surface" enum:"web,ios,android"`
	Method      string  `json:"method" doc:"email, sso, or the provider the person signed in with"`
	Source      *string `json:"source,omitempty" doc:"What brought the person. Empty when they came directly, absent when it was not recorded"`
	Medium      string  `json:"medium,omitempty"`
	Campaign    string  `json:"campaign,omitempty"`
	Referrer    string  `json:"referrer,omitempty" doc:"Host of the site the person came from"`
	LandingPage string  `json:"landing_page,omitempty" doc:"Path of the first page they opened"`
	Country     string  `json:"country,omitempty" doc:"Two-letter country code"`
}

type GetInstanceUserSummaryOutput struct {
	Body InstanceUserSummaryResponse
}

// SetEntitlement lets the user summary read plans and limits the way the
// Workspace allowance does.
func (h *InstanceAdminHandler) SetEntitlement(service entitlements.Service) {
	h.entitlement = service
}

func (h *InstanceAdminHandler) registerUserSummaryRoute(api huma.API, authMiddleware func(huma.Context, func(huma.Context))) {
	huma.Register(api, huma.Operation{
		OperationID: "get-instance-user-summary",
		Method:      http.MethodGet,
		Path:        "/admin/users/{user_id}/summary",
		Summary:     "Get a user's workspaces and plan usage",
		Description: "Lists the user's Workspaces and reads the plan, limits and usage of the organization they created. Requires an instance-admin browser session.",
		Tags:        []string{"Admin"},
		Middlewares: huma.Middlewares{authMiddleware},
		Errors:      []int{401, 403, 404},
	}, h.getUserSummary)
}

func (h *InstanceAdminHandler) getUserSummary(ctx context.Context, input *GetInstanceUserSummaryInput) (*GetInstanceUserSummaryOutput, error) {
	if err := requireBrowserSessionInstanceAdmin(ctx, h.db); err != nil {
		return nil, err
	}
	exists, err := h.db.NewSelect().Model((*models.User)(nil)).Where("id = ?", input.UserID).Exists(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to load user")
	}
	if !exists {
		return nil, huma.Error404NotFound("user not found")
	}
	out := &GetInstanceUserSummaryOutput{}
	out.Body.Workspaces = []InstanceUserWorkspace{}
	if err := h.db.NewSelect().
		TableExpr("workspace_members AS member").
		Join("JOIN workspaces AS workspace ON workspace.id = member.workspace_id").
		ColumnExpr("workspace.id AS id, workspace.name AS name, member.role AS role").
		Where("member.user_id = ?", input.UserID).
		OrderExpr("workspace.created_at ASC, workspace.id ASC").
		Scan(ctx, &out.Body.Workspaces); err != nil {
		return nil, huma.Error500InternalServerError("failed to load the user's workspaces")
	}

	var signUp models.UserSignUp
	if err := h.db.NewSelect().Model(&signUp).Where("user_id = ?", input.UserID).Scan(ctx); err == nil {
		out.Body.SignUp = &InstanceUserSignUp{
			Surface: signUp.Surface, Method: signUp.Method, Source: signUp.Source, Medium: signUp.Medium, Campaign: signUp.Campaign,
			Referrer: signUp.Referrer, LandingPage: signUp.LandingPage, Country: signUp.Country,
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, huma.Error500InternalServerError("failed to load where the user came from")
	}

	var workspaceID string
	err = h.db.NewSelect().
		TableExpr("workspaces AS workspace").
		Join("JOIN organizations AS organization ON organization.id = workspace.organization_id").
		Column("workspace.id").
		Where("organization.created_by = ?", input.UserID).
		OrderExpr("organization.created_at ASC, workspace.created_at ASC").
		Limit(1).
		Scan(ctx, &workspaceID)
	if err != nil || workspaceID == "" {
		// Someone who only joined other people's teams has no plan of their own.
		return out, nil //nolint:nilerr // A missing own Workspace leaves usage out.
	}
	usage, err := NewWorkspaceHandler(h.db, nil, h.entitlement).workspaceAllowance(ctx, workspaceID, h.now())
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to load the user's usage")
	}
	out.Body.UsageWorkspaceID = workspaceID
	out.Body.Usage = &usage
	return out, nil
}
