package handlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/services/collections"
	"github.com/openpost/backend/internal/services/workspaceaccess"
	"github.com/uptrace/bun"
)

type CollectionListInput struct {
	WorkspaceID string `path:"workspace_id"`
}
type CollectionListOutput struct {
	Body struct {
		Collections []collections.Collection `json:"collections" nullable:"false" doc:"Collections by name"`
		CanEdit     bool                     `json:"can_edit" doc:"Whether the caller can change collections and their items"`
	}
}
type collectionFields struct {
	Name        string `json:"name" minLength:"1" maxLength:"80" doc:"Name, unique in the Workspace without regard to case"`
	Description string `json:"description,omitempty" maxLength:"500"`
	Color       string `json:"color,omitempty" pattern:"^(#[0-9a-fA-F]{6})?$" doc:"Label color as #rrggbb, or empty for the default"`
}
type CollectionCreateInput struct {
	WorkspaceID string `path:"workspace_id"`
	Body        collectionFields
}
type CollectionUpdateInput struct {
	WorkspaceID string `path:"workspace_id"`
	ID          string `path:"id"`
	Body        collectionFields
}
type CollectionDeleteInput struct {
	WorkspaceID string `path:"workspace_id"`
	ID          string `path:"id"`
}
type CollectionOutput struct{ Body collections.Collection }
type CollectionItemsInput struct {
	WorkspaceID string `path:"workspace_id"`
	ID          string `path:"id"`
	Body        struct {
		AddMediaIDs          []string `json:"add_media_ids,omitempty" maxItems:"500"`
		RemoveMediaIDs       []string `json:"remove_media_ids,omitempty" maxItems:"500"`
		AddPublicationIDs    []string `json:"add_publication_ids,omitempty" maxItems:"500"`
		RemovePublicationIDs []string `json:"remove_publication_ids,omitempty" maxItems:"500"`
	}
}
type MediaCollectionsInput struct {
	WorkspaceID string `path:"workspace_id"`
	MediaID     string `path:"media_id"`
	Body        struct {
		CollectionIDs []string `json:"collection_ids" maxItems:"50" nullable:"false"`
	}
}
type MediaCollectionsOutput struct {
	Body struct {
		CollectionIDs []string `json:"collection_ids" nullable:"false"`
	}
}
type PublicationCollectionsInput struct {
	WorkspaceID   string `path:"workspace_id"`
	PublicationID string `path:"publication_id"`
	Body          struct {
		CollectionIDs []string `json:"collection_ids" maxItems:"50" nullable:"false" doc:"Collections to add the post to directly"`
	}
}
type PublicationCollectionsGetInput struct {
	WorkspaceID   string `path:"workspace_id"`
	PublicationID string `path:"publication_id"`
}
type PublicationCollectionsOutput struct {
	Body struct {
		CollectionIDs          []string `json:"collection_ids" nullable:"false" doc:"Every collection the post belongs to"`
		InheritedCollectionIDs []string `json:"inherited_collection_ids" nullable:"false" doc:"Collections the post belongs to through its media"`
	}
}

type collectionHandler struct {
	db      *bun.DB
	service *collections.Service
}

// RegisterCollectionRoutes registers the collections that group a Workspace's
// media and posts.
func RegisterCollectionRoutes(api huma.API, db *bun.DB, auth middleware.Authenticator) {
	h := collectionHandler{db: db, service: collections.NewService(db)}
	path := "/workspaces/{workspace_id}/collections"
	middlewares := huma.Middlewares{middleware.AuthMiddleware(api, auth)}
	tags := []string{tagWorkspaces}
	huma.Register(api, huma.Operation{OperationID: "list-collections", Method: http.MethodGet, Path: path, Summary: "List collections", Description: "Collections group media and posts under one name, such as a product, a client or a campaign.", Tags: tags, Middlewares: middlewares, Errors: []int{403, 500}}, h.list)
	huma.Register(api, huma.Operation{OperationID: "create-collection", Method: http.MethodPost, Path: path, Summary: "Create a collection", Tags: tags, Middlewares: middlewares, DefaultStatus: http.StatusCreated, MaxBodyBytes: 16 * 1024, Errors: []int{400, 403, 409, 500}}, h.create)
	huma.Register(api, huma.Operation{OperationID: "update-collection", Method: http.MethodPatch, Path: path + "/{id}", Summary: "Update a collection", Description: "Replaces the name, description and color.", Tags: tags, Middlewares: middlewares, MaxBodyBytes: 16 * 1024, Errors: []int{400, 403, 404, 409, 500}}, h.update)
	huma.Register(api, huma.Operation{OperationID: "delete-collection", Method: http.MethodDelete, Path: path + "/{id}", Summary: "Delete a collection and keep its media and posts", Tags: tags, Middlewares: middlewares, DefaultStatus: http.StatusNoContent, Errors: []int{403, 404, 500}}, h.delete)
	huma.Register(api, huma.Operation{OperationID: "change-collection-items", Method: http.MethodPost, Path: path + "/{id}/items", Summary: "Add or remove media and posts in a collection", Tags: tags, Middlewares: middlewares, MaxBodyBytes: 128 * 1024, Errors: []int{400, 403, 404, 500}}, h.changeItems)
	huma.Register(api, huma.Operation{OperationID: "set-media-collections", Method: http.MethodPut, Path: "/workspaces/{workspace_id}/media/{media_id}/collections", Summary: "Replace the collections of a media file", Tags: tags, Middlewares: middlewares, MaxBodyBytes: 16 * 1024, Errors: []int{400, 403, 500}}, h.setMedia)
	huma.Register(api, huma.Operation{OperationID: "get-publication-collections", Method: http.MethodGet, Path: "/workspaces/{workspace_id}/publications/{publication_id}/collections", Summary: "List the collections of a post", Tags: tags, Middlewares: middlewares, Errors: []int{400, 403, 500}}, h.getPublication)
	huma.Register(api, huma.Operation{OperationID: "set-publication-collections", Method: http.MethodPut, Path: "/workspaces/{workspace_id}/publications/{publication_id}/collections", Summary: "Replace the collections a post was added to", Description: "A post also belongs to every collection that holds one of its media files. Those are returned as inherited and change only with the media.", Tags: tags, Middlewares: middlewares, MaxBodyBytes: 16 * 1024, Errors: []int{400, 403, 500}}, h.setPublication)
}

func (h collectionHandler) access(ctx context.Context, workspaceID string, level workspaceaccess.Level) error {
	return requireWorkspaceLevel(ctx, h.db, workspaceID, middleware.GetUserID(ctx), level)
}

func collectionError(err error, fallback string) error {
	switch {
	case errors.Is(err, collections.ErrInvalid):
		return huma.Error400BadRequest(err.Error())
	case errors.Is(err, collections.ErrNotFound):
		return huma.Error404NotFound("Collection not found.")
	case errors.Is(err, collections.ErrConflict):
		return huma.Error409Conflict("A collection with this name already exists.")
	case errors.Is(err, collections.ErrLimit):
		return huma.Error400BadRequest("This Workspace has reached its collection limit. Delete one to add another.")
	default:
		return huma.Error500InternalServerError(fallback)
	}
}

func (h collectionHandler) list(ctx context.Context, input *CollectionListInput) (*CollectionListOutput, error) {
	if err := h.access(ctx, input.WorkspaceID, workspaceaccess.LevelRead); err != nil {
		return nil, err
	}
	canEdit, err := workspaceEditAllowed(ctx, h.db, input.WorkspaceID, middleware.GetUserID(ctx))
	if err != nil {
		return nil, huma.Error500InternalServerError(errValidateWorkspaceAccess)
	}
	items, err := h.service.List(ctx, input.WorkspaceID)
	if err != nil {
		return nil, collectionError(err, "could not load collections")
	}
	out := &CollectionListOutput{}
	out.Body.Collections = items
	out.Body.CanEdit = canEdit
	return out, nil
}

func (h collectionHandler) create(ctx context.Context, input *CollectionCreateInput) (*CollectionOutput, error) {
	if err := h.access(ctx, input.WorkspaceID, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}
	item, err := h.service.Create(ctx, input.WorkspaceID, middleware.GetUserID(ctx), collections.Input{
		Name: input.Body.Name, Description: input.Body.Description, Color: input.Body.Color,
	})
	if err != nil {
		return nil, collectionError(err, "could not create the collection")
	}
	return &CollectionOutput{Body: item}, nil
}

func (h collectionHandler) update(ctx context.Context, input *CollectionUpdateInput) (*CollectionOutput, error) {
	if err := h.access(ctx, input.WorkspaceID, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}
	item, err := h.service.Update(ctx, input.WorkspaceID, input.ID, collections.Input{
		Name: input.Body.Name, Description: input.Body.Description, Color: input.Body.Color,
	})
	if err != nil {
		return nil, collectionError(err, "could not update the collection")
	}
	return &CollectionOutput{Body: item}, nil
}

func (h collectionHandler) delete(ctx context.Context, input *CollectionDeleteInput) (*struct{}, error) {
	if err := h.access(ctx, input.WorkspaceID, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}
	if err := h.service.Delete(ctx, input.WorkspaceID, input.ID); err != nil {
		return nil, collectionError(err, "could not delete the collection")
	}
	return nil, nil
}

func (h collectionHandler) changeItems(ctx context.Context, input *CollectionItemsInput) (*CollectionOutput, error) {
	if err := h.access(ctx, input.WorkspaceID, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}
	item, err := h.service.ChangeItems(ctx, input.WorkspaceID, input.ID, collections.ItemChange{
		AddMediaIDs:          input.Body.AddMediaIDs,
		RemoveMediaIDs:       input.Body.RemoveMediaIDs,
		AddPublicationIDs:    input.Body.AddPublicationIDs,
		RemovePublicationIDs: input.Body.RemovePublicationIDs,
	})
	if err != nil {
		return nil, collectionError(err, "could not update the collection")
	}
	return &CollectionOutput{Body: item}, nil
}

func (h collectionHandler) setMedia(ctx context.Context, input *MediaCollectionsInput) (*MediaCollectionsOutput, error) {
	if err := h.access(ctx, input.WorkspaceID, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}
	ids, err := h.service.SetMediaCollections(ctx, input.WorkspaceID, input.MediaID, input.Body.CollectionIDs)
	if err != nil {
		return nil, collectionError(err, "could not update the file's collections")
	}
	out := &MediaCollectionsOutput{}
	out.Body.CollectionIDs = ids
	return out, nil
}

func (h collectionHandler) getPublication(ctx context.Context, input *PublicationCollectionsGetInput) (*PublicationCollectionsOutput, error) {
	if err := h.access(ctx, input.WorkspaceID, workspaceaccess.LevelRead); err != nil {
		return nil, err
	}
	membership, err := h.service.PublicationCollections(ctx, input.WorkspaceID, input.PublicationID)
	if err != nil {
		return nil, collectionError(err, "could not load the post's collections")
	}
	return membershipOutput(membership), nil
}

func membershipOutput(membership collections.Membership) *PublicationCollectionsOutput {
	out := &PublicationCollectionsOutput{}
	out.Body.CollectionIDs = membership.All()
	out.Body.InheritedCollectionIDs = nonNilStrings(membership.Inherited)
	return out
}

func (h collectionHandler) setPublication(ctx context.Context, input *PublicationCollectionsInput) (*PublicationCollectionsOutput, error) {
	if err := h.access(ctx, input.WorkspaceID, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}
	membership, err := h.service.SetPublicationCollections(ctx, input.WorkspaceID, input.PublicationID, input.Body.CollectionIDs)
	if err != nil {
		return nil, collectionError(err, "could not update the post's collections")
	}
	return membershipOutput(membership), nil
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

// withCollectionMemberships fills in the collections of each loaded post with
// one query for the whole page.
func withCollectionMemberships(ctx context.Context, db bun.IDB, posts []PublicationResponse) ([]PublicationResponse, error) {
	ids := make([]string, 0, len(posts))
	for index := range posts {
		ids = append(ids, posts[index].ID)
	}
	memberships, err := collections.PublicationMemberships(ctx, db, ids)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to load publication collections")
	}
	for index := range posts {
		membership := memberships[posts[index].ID]
		posts[index].CollectionIDs = membership.All()
		posts[index].InheritedCollectionIDs = membership.Inherited
	}
	return posts, nil
}
