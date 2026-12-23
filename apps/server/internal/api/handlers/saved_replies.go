package handlers

import (
	"context"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/database"
	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
)

// Limits of the quick-reply library. The reply box applies each platform's own
// length limit when a reply is sent; these only bound what a Workspace keeps.
const (
	savedReplyTitleLimit = 60
	savedReplyBodyLimit  = 2000
	savedReplyLimit      = 50
)

type SavedReplyResponse struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Body  string `json:"body"`
}
type SavedReplyListInput struct {
	WorkspaceID string `path:"workspace_id"`
}
type SavedReplyListOutput struct{ Body []SavedReplyResponse }
type SavedReplySaveInput struct {
	WorkspaceID string `path:"workspace_id"`
	Body        struct {
		ID    string `json:"id,omitempty" doc:"The quick reply to change. Leave out to add one."`
		Title string `json:"title" minLength:"1" maxLength:"60" doc:"The short name the reply is picked by."`
		Body  string `json:"body" minLength:"1" maxLength:"2000" doc:"The text put into the reply box."`
	}
}
type SavedReplyOutput struct{ Body SavedReplyResponse }
type SavedReplyDeleteInput struct {
	WorkspaceID string `path:"workspace_id"`
	ID          string `path:"id"`
}

func RegisterSavedReplyRoutes(api huma.API, db *bun.DB, auth middleware.Authenticator) {
	h := savedReplyHandler{db: db}

	path := "/workspaces/{workspace_id}/saved-replies"
	middlewares := huma.Middlewares{middleware.AuthMiddleware(api, auth)}
	huma.Register(api, huma.Operation{OperationID: "list-saved-replies", Method: http.MethodGet, Path: path, Summary: "List the Workspace's quick replies", Tags: []string{tagWorkspaces}, Middlewares: middlewares, Errors: []int{403, 500}}, h.list)
	huma.Register(api, huma.Operation{OperationID: "save-saved-reply", Method: http.MethodPost, Path: path, Summary: "Add or change a quick reply", Tags: []string{tagWorkspaces}, Middlewares: middlewares, MaxBodyBytes: 32 * 1024, Errors: []int{400, 403, 404, 409, 500}}, h.save)
	huma.Register(api, huma.Operation{OperationID: "delete-saved-reply", Method: http.MethodDelete, Path: path + "/{id}", Summary: "Delete a quick reply without changing replies already written", Tags: []string{tagWorkspaces}, Middlewares: middlewares, Errors: []int{403, 404, 500}}, h.delete)
}

type savedReplyHandler struct{ db *bun.DB }

func (h savedReplyHandler) access(ctx context.Context, workspace string, edit bool) error {
	return requireWorkspaceLevel(ctx, h.db, workspace, middleware.GetUserID(ctx), workspaceEditOrRead(edit))
}

func (h savedReplyHandler) list(ctx context.Context, input *SavedReplyListInput) (*SavedReplyListOutput, error) {
	if err := h.access(ctx, input.WorkspaceID, false); err != nil {
		return nil, err
	}
	var rows []models.SavedReply
	if err := h.db.NewSelect().Model(&rows).Where("workspace_id = ?", input.WorkspaceID).OrderExpr("lower(title) ASC, id ASC").Scan(ctx); err != nil {
		return nil, huma.Error500InternalServerError("could not load quick replies")
	}
	out := &SavedReplyListOutput{Body: make([]SavedReplyResponse, 0, len(rows))}
	for _, row := range rows {
		out.Body = append(out.Body, SavedReplyResponse{ID: row.ID, Title: row.Title, Body: row.Body})
	}
	return out, nil
}

func (h savedReplyHandler) save(ctx context.Context, input *SavedReplySaveInput) (*SavedReplyOutput, error) {
	if err := h.access(ctx, input.WorkspaceID, true); err != nil {
		return nil, err
	}
	title := strings.TrimSpace(input.Body.Title)
	body := strings.TrimSpace(input.Body.Body)
	if title == "" || utf8.RuneCountInString(title) > savedReplyTitleLimit {
		return nil, huma.Error400BadRequest("Give the quick reply a name of up to 60 characters")
	}
	if body == "" || utf8.RuneCountInString(body) > savedReplyBodyLimit {
		return nil, huma.Error400BadRequest("Write the quick reply in up to 2,000 characters")
	}
	now := time.Now()
	row := models.SavedReply{ID: input.Body.ID, WorkspaceID: input.WorkspaceID, Title: title, Body: body, CreatedAt: now, UpdatedAt: now}
	var err error
	if row.ID == "" {
		row.ID = uuid.NewString()
		err = h.insert(ctx, &row)
	} else {
		err = h.update(ctx, &row)
	}
	if err != nil {
		return nil, err
	}
	return &SavedReplyOutput{Body: SavedReplyResponse{ID: row.ID, Title: title, Body: body}}, nil
}

// insert adds a reply while the library has room. The Workspace row is locked
// so two people adding at once cannot pass the limit together.
func (h savedReplyHandler) insert(ctx context.Context, row *models.SavedReply) error {
	var problem error
	err := h.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.NewRaw("SELECT id FROM workspaces WHERE id = ? FOR UPDATE", row.WorkspaceID).Exec(ctx); err != nil {
			return err
		}
		count, err := tx.NewSelect().Model((*models.SavedReply)(nil)).Where("workspace_id = ?", row.WorkspaceID).Count(ctx)
		if err != nil {
			return err
		}
		if count >= savedReplyLimit {
			problem = huma.Error409Conflict("This Workspace already has 50 quick replies. Delete one to add another.")
			return nil
		}
		_, err = tx.NewInsert().Model(row).Exec(ctx)
		return err
	})
	if problem != nil {
		return problem
	}
	return savedReplyWriteError(err)
}

func (h savedReplyHandler) update(ctx context.Context, row *models.SavedReply) error {
	result, err := h.db.NewUpdate().Model(row).Column("title", "body", "updated_at").Where("id = ? AND workspace_id = ?", row.ID, row.WorkspaceID).Exec(ctx)
	if err != nil {
		return savedReplyWriteError(err)
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return huma.Error404NotFound("quick reply not found")
	}
	return nil
}

func savedReplyWriteError(err error) error {
	switch {
	case err == nil:
		return nil
	case database.IsUniqueViolation(err, "saved_replies_workspace_title_key"):
		return huma.Error409Conflict("A quick reply already uses this name")
	default:
		return huma.Error500InternalServerError("Could not save this quick reply. Refresh and try again.")
	}
}

func (h savedReplyHandler) delete(ctx context.Context, input *SavedReplyDeleteInput) (*struct{}, error) {
	if err := h.access(ctx, input.WorkspaceID, true); err != nil {
		return nil, err
	}
	result, err := h.db.NewDelete().Model((*models.SavedReply)(nil)).Where("id = ? AND workspace_id = ?", input.ID, input.WorkspaceID).Exec(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError("could not delete quick reply")
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return nil, huma.Error404NotFound("quick reply not found")
	}
	return &struct{}{}, nil
}
