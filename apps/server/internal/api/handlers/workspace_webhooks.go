package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/externalwebhooks"
	"github.com/openpost/backend/internal/services/workspaceaccess"
	"github.com/uptrace/bun"
)

// WorkspaceWebhookHandler serves the webhooks a Workspace owns: an admin adds
// an address and picks events, with no external application between.
type WorkspaceWebhookHandler struct {
	service *externalwebhooks.Service
	db      *bun.DB
	auth    middleware.Authenticator
}

func NewWorkspaceWebhookHandler(service *externalwebhooks.Service, db *bun.DB, auth middleware.Authenticator) *WorkspaceWebhookHandler {
	return &WorkspaceWebhookHandler{service: service, db: db, auth: auth}
}

type WorkspaceWebhookResponse struct {
	ID         string   `json:"id"`
	URL        string   `json:"url"`
	EventTypes []string `json:"event_types"`
	CreatedAt  string   `json:"created_at"`
}

type WorkspaceWebhookDeliveryResponse struct {
	ID             string `json:"id"`
	WebhookID      string `json:"webhook_id"`
	EventType      string `json:"event_type"`
	Status         string `json:"status" enum:"pending,delivered,failed,cancelled"`
	ResponseStatus int    `json:"response_status" doc:"The HTTP status the address answered with. Zero when it could not be reached."`
	Attempts       int    `json:"attempts"`
	CreatedAt      string `json:"created_at"`
	DeliveredAt    string `json:"delivered_at,omitempty"`
}

type WorkspaceWebhookListInput struct {
	WorkspaceID string `path:"workspace_id"`
}
type WorkspaceWebhookListOutput struct {
	Body struct {
		Webhooks []WorkspaceWebhookResponse `json:"webhooks"`
		// EventTypes and Limit let a client build the form without knowing the list.
		EventTypes []string `json:"event_types" doc:"The events a webhook can ask for."`
		Limit      int      `json:"limit" doc:"How many webhooks a Workspace can keep."`
	}
}
type WorkspaceWebhookCreateInput struct {
	WorkspaceID string `path:"workspace_id"`
	Body        struct {
		URL        string   `json:"url" maxLength:"2000" doc:"A public https address that receives the requests."`
		EventTypes []string `json:"event_types" minItems:"1" maxItems:"8" doc:"The events to send: post.published, post.failed, post.scheduled, post.cancelled."`
	}
}
type WorkspaceWebhookCreateOutput struct {
	Body struct {
		Webhook       WorkspaceWebhookResponse `json:"webhook"`
		SigningSecret string                   `json:"signing_secret" doc:"The secret each request is signed with. Returned once."`
	}
}
type WorkspaceWebhookPathInput struct {
	WorkspaceID string `path:"workspace_id"`
	ID          string `path:"id"`
}
type WorkspaceWebhookTestOutput struct {
	Body struct {
		DeliveryID string `json:"delivery_id"`
	}
}
type WorkspaceWebhookDeliveriesInput struct {
	WorkspaceID string `path:"workspace_id"`
	Limit       int    `query:"limit" default:"20" minimum:"1" maximum:"100"`
}
type WorkspaceWebhookDeliveriesOutput struct {
	Body []WorkspaceWebhookDeliveryResponse
}

func (h *WorkspaceWebhookHandler) RegisterRoutes(api huma.API) {
	auth := huma.Middlewares{middleware.AuthMiddleware(api, h.auth)}
	path := "/workspaces/{workspace_id}/webhooks"
	huma.Register(api, huma.Operation{OperationID: "list-workspace-webhooks", Method: http.MethodGet, Path: path, Summary: "List the Workspace's webhooks", Tags: []string{tagWorkspaces}, Middlewares: auth, Errors: []int{403, 500}}, h.list)
	huma.Register(api, huma.Operation{OperationID: "create-workspace-webhook", Method: http.MethodPost, Path: path, Summary: "Add a webhook that hears about the Workspace's posts", Tags: []string{tagWorkspaces}, Middlewares: auth, MaxBodyBytes: 16 * 1024, DefaultStatus: http.StatusCreated, Errors: []int{400, 403, 409, 500}}, h.create)
	huma.Register(api, huma.Operation{OperationID: "list-workspace-webhook-deliveries", Method: http.MethodGet, Path: path + "/deliveries", Summary: "List the latest requests sent to the Workspace's webhooks", Tags: []string{tagWorkspaces}, Middlewares: auth, Errors: []int{403, 500}}, h.deliveries)
	huma.Register(api, huma.Operation{OperationID: "test-workspace-webhook", Method: http.MethodPost, Path: path + "/{id}/test", Summary: "Send a test request to a webhook", Tags: []string{tagWorkspaces}, Middlewares: auth, DefaultStatus: http.StatusAccepted, Errors: []int{403, 404, 500}}, h.test)
	huma.Register(api, huma.Operation{OperationID: "delete-workspace-webhook", Method: http.MethodDelete, Path: path + "/{id}", Summary: "Delete a webhook", Tags: []string{tagWorkspaces}, Middlewares: auth, Errors: []int{403, 404, 500}}, h.delete)
}

// A webhook sends what happens in the Workspace to an outside address, so
// only its admins manage them.
func (h *WorkspaceWebhookHandler) admin(ctx context.Context, workspaceID string) error {
	return requireWorkspaceLevel(ctx, h.db, workspaceID, middleware.GetUserID(ctx), workspaceaccess.LevelAdminister)
}

func (h *WorkspaceWebhookHandler) list(ctx context.Context, input *WorkspaceWebhookListInput) (*WorkspaceWebhookListOutput, error) {
	if err := h.admin(ctx, input.WorkspaceID); err != nil {
		return nil, err
	}
	rows, err := h.service.ListForWorkspace(ctx, input.WorkspaceID)
	if err != nil {
		return nil, huma.Error500InternalServerError("could not load webhooks")
	}
	out := &WorkspaceWebhookListOutput{}
	out.Body.Webhooks = make([]WorkspaceWebhookResponse, 0, len(rows))
	for _, row := range rows {
		out.Body.Webhooks = append(out.Body.Webhooks, workspaceWebhookResponse(row))
	}
	out.Body.EventTypes = externalwebhooks.WorkspaceEventTypes()
	out.Body.Limit = externalwebhooks.WorkspaceSubscriptionLimit
	return out, nil
}

func (h *WorkspaceWebhookHandler) create(ctx context.Context, input *WorkspaceWebhookCreateInput) (*WorkspaceWebhookCreateOutput, error) {
	if err := h.admin(ctx, input.WorkspaceID); err != nil {
		return nil, err
	}
	created, err := h.service.CreateForWorkspace(ctx, externalwebhooks.CreateWorkspaceInput{
		WorkspaceID: input.WorkspaceID, UserID: middleware.GetUserID(ctx), URL: input.Body.URL, EventTypes: input.Body.EventTypes,
	})
	switch {
	case errors.Is(err, externalwebhooks.ErrInvalidURL):
		return nil, huma.Error400BadRequest("Use a public address that starts with https://")
	case errors.Is(err, externalwebhooks.ErrInvalidEvents):
		return nil, huma.Error400BadRequest("Choose at least one event to send")
	case errors.Is(err, externalwebhooks.ErrSubscriptionLimit):
		return nil, huma.Error409Conflict("This Workspace already has 5 webhooks. Delete one to add another.")
	case err != nil:
		return nil, huma.Error500InternalServerError("could not add the webhook")
	}
	out := &WorkspaceWebhookCreateOutput{}
	out.Body.Webhook = workspaceWebhookResponse(created.Subscription)
	out.Body.SigningSecret = created.Secret
	return out, nil
}

func (h *WorkspaceWebhookHandler) deliveries(ctx context.Context, input *WorkspaceWebhookDeliveriesInput) (*WorkspaceWebhookDeliveriesOutput, error) {
	if err := h.admin(ctx, input.WorkspaceID); err != nil {
		return nil, err
	}
	rows, err := h.service.ListWorkspaceDeliveries(ctx, input.WorkspaceID, input.Limit)
	if err != nil {
		return nil, huma.Error500InternalServerError("could not load webhook deliveries")
	}
	out := &WorkspaceWebhookDeliveriesOutput{Body: make([]WorkspaceWebhookDeliveryResponse, 0, len(rows))}
	for _, row := range rows {
		delivery := WorkspaceWebhookDeliveryResponse{
			ID: row.ID, WebhookID: row.SubscriptionID, EventType: row.EventType, Status: row.Status,
			ResponseStatus: row.ResponseStatus, Attempts: row.AttemptCount, CreatedAt: row.CreatedAt.UTC().Format(time.RFC3339),
		}
		if !row.DeliveredAt.IsZero() {
			delivery.DeliveredAt = row.DeliveredAt.UTC().Format(time.RFC3339)
		}
		out.Body = append(out.Body, delivery)
	}
	return out, nil
}

func (h *WorkspaceWebhookHandler) test(ctx context.Context, input *WorkspaceWebhookPathInput) (*WorkspaceWebhookTestOutput, error) {
	if err := h.admin(ctx, input.WorkspaceID); err != nil {
		return nil, err
	}
	delivery, err := h.service.SendTest(ctx, input.WorkspaceID, input.ID)
	if errors.Is(err, externalwebhooks.ErrInvalidSubscription) {
		return nil, huma.Error404NotFound("webhook not found")
	}
	if err != nil || delivery == nil {
		return nil, huma.Error500InternalServerError("could not send the test request")
	}
	out := &WorkspaceWebhookTestOutput{}
	out.Body.DeliveryID = delivery.ID
	return out, nil
}

func (h *WorkspaceWebhookHandler) delete(ctx context.Context, input *WorkspaceWebhookPathInput) (*struct{}, error) {
	if err := h.admin(ctx, input.WorkspaceID); err != nil {
		return nil, err
	}
	err := h.service.RevokeForWorkspace(ctx, input.WorkspaceID, input.ID)
	if errors.Is(err, externalwebhooks.ErrInvalidSubscription) {
		return nil, huma.Error404NotFound("webhook not found")
	}
	if err != nil {
		return nil, huma.Error500InternalServerError("could not delete the webhook")
	}
	return &struct{}{}, nil
}

func workspaceWebhookResponse(row models.ExternalWebhookSubscription) WorkspaceWebhookResponse {
	return WorkspaceWebhookResponse{ID: row.ID, URL: row.URL, EventTypes: strings.Fields(row.EventTypes), CreatedAt: row.CreatedAt.UTC().Format(time.RFC3339)}
}
