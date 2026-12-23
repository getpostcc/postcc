package handlers

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/collections"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

func seedCollectionContent(t *testing.T, db *bun.DB) {
	t.Helper()
	now := time.Date(2026, time.December, 1, 9, 0, 0, 0, time.UTC)
	otherWorkspace := &models.Workspace{ID: "workspace-2", OrganizationID: "org-1", Name: "Other", CreatedAt: now}
	rows := []any{
		otherWorkspace,
		&models.MediaAttachment{ID: "media-trailer", WorkspaceID: "workspace-1", FilePath: "trailer.mp4", FileHash: "hash-trailer", MimeType: "video/mp4", CreatedAt: now},
		&models.MediaAttachment{ID: "media-teaser", WorkspaceID: "workspace-1", FilePath: "teaser.mp4", FileHash: "hash-teaser", MimeType: "video/mp4", CreatedAt: now},
		&models.MediaAttachment{ID: "media-foreign", WorkspaceID: "workspace-2", FilePath: "foreign.mp4", FileHash: "hash-foreign", MimeType: "video/mp4", CreatedAt: now},
		&models.Publication{ID: "post-trailer", WorkspaceID: "workspace-1", CreatedByID: "user-1", Title: "Trailer", SourceContent: "", CreatedAt: now, UpdatedAt: now},
		&models.Publication{ID: "post-text", WorkspaceID: "workspace-1", CreatedByID: "user-1", Title: "Announcement", SourceContent: "", CreatedAt: now, UpdatedAt: now},
		&models.Publication{ID: "post-foreign", WorkspaceID: "workspace-2", CreatedByID: "user-1", Title: "Foreign", SourceContent: "", CreatedAt: now, UpdatedAt: now},
		&models.PublicationSegment{ID: "segment-trailer", PublicationID: "post-trailer", CreatedAt: now, UpdatedAt: now},
		&models.PublicationSegmentMedia{SegmentID: "segment-trailer", MediaID: "media-trailer"},
	}
	for _, row := range rows {
		_, err := db.NewInsert().Model(row).Exec(t.Context())
		require.NoError(t, err)
	}
}

func decodeCollection(t *testing.T, body []byte) collections.Collection {
	t.Helper()
	var item collections.Collection
	require.NoError(t, json.Unmarshal(body, &item))
	return item
}

func TestCollectionsHTTPGroupMediaAndPostsWithinOneWorkspace(t *testing.T) {
	t.Parallel()
	e, db, api := newThemeTestServer(t)
	RegisterCollectionRoutes(api, db, themeTestAuthenticator{})
	seedCollectionContent(t, db)
	root := "/api/v1/workspaces/workspace-1/collections"

	// Viewers read; only editors change. Another workspace is closed.
	create := map[string]any{"name": "  Candy   House ", "color": "#FF8800", "description": "Match-3 launch"}
	require.Equal(t, http.StatusForbidden, themeRequestAs(t, e, "viewer-token", http.MethodPost, root, create).Code)
	require.Equal(t, http.StatusForbidden, themeRequest(t, e, http.MethodPost, "/api/v1/workspaces/other/collections", create).Code)
	response := themeRequest(t, e, http.MethodPost, root, create)
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	game := decodeCollection(t, response.Body.Bytes())
	require.Equal(t, "Candy House", game.Name)
	require.Equal(t, "#ff8800", game.Color)

	// Names are unique without regard to case.
	require.Equal(t, http.StatusConflict, themeRequest(t, e, http.MethodPost, root, map[string]any{"name": "candy house"}).Code)
	response = themeRequest(t, e, http.MethodPost, root, map[string]any{"name": "Winter event"})
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	event := decodeCollection(t, response.Body.Bytes())
	require.Equal(t, http.StatusConflict, themeRequest(t, e, http.MethodPatch, root+"/"+event.ID, map[string]any{"name": "CANDY HOUSE"}).Code)
	require.Equal(t, http.StatusNotFound, themeRequest(t, e, http.MethodPatch, root+"/missing", map[string]any{"name": "Renamed"}).Code)

	// Filing the trailer files the post that carries it.
	items := map[string]any{"add_media_ids": []string{"media-trailer", "media-teaser"}}
	require.Equal(t, http.StatusForbidden, themeRequestAs(t, e, "viewer-token", http.MethodPost, root+"/"+game.ID+"/items", items).Code)
	response = themeRequest(t, e, http.MethodPost, root+"/"+game.ID+"/items", items)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	game = decodeCollection(t, response.Body.Bytes())
	require.Equal(t, 2, game.MediaCount)
	require.Equal(t, 1, game.PostCount, "the trailer's post belongs through its media")

	// Items from another workspace are refused and nothing is added.
	for _, foreign := range []map[string]any{
		{"add_media_ids": []string{"media-foreign"}},
		{"add_publication_ids": []string{"post-foreign"}},
	} {
		response = themeRequest(t, e, http.MethodPost, root+"/"+game.ID+"/items", foreign)
		require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
	}

	// A post without media is added directly, to more than one collection.
	var membership struct {
		CollectionIDs          []string `json:"collection_ids"`
		InheritedCollectionIDs []string `json:"inherited_collection_ids"`
	}
	response = themeRequest(t, e, http.MethodPut, "/api/v1/workspaces/workspace-1/publications/post-text/collections", map[string]any{"collection_ids": []string{game.ID, event.ID}})
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &membership))
	require.ElementsMatch(t, []string{game.ID, event.ID}, membership.CollectionIDs)
	require.Empty(t, membership.InheritedCollectionIDs)

	// Clearing a post's own collections keeps the one inherited from its media.
	response = themeRequest(t, e, http.MethodPut, "/api/v1/workspaces/workspace-1/publications/post-trailer/collections", map[string]any{"collection_ids": []string{}})
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &membership))
	require.Equal(t, []string{game.ID}, membership.CollectionIDs)
	require.Equal(t, []string{game.ID}, membership.InheritedCollectionIDs)

	// Reading a post's collections returns the same split.
	response = themeRequest(t, e, http.MethodGet, "/api/v1/workspaces/workspace-1/publications/post-text/collections", nil)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &membership))
	require.ElementsMatch(t, []string{game.ID, event.ID}, membership.CollectionIDs)
	require.Empty(t, membership.InheritedCollectionIDs)
	require.Equal(t, http.StatusBadRequest, themeRequest(t, e, http.MethodGet, "/api/v1/workspaces/workspace-1/publications/post-foreign/collections", nil).Code)

	require.Equal(t, http.StatusBadRequest, themeRequest(t, e, http.MethodPut, "/api/v1/workspaces/workspace-1/publications/post-foreign/collections", map[string]any{"collection_ids": []string{game.ID}}).Code)
	require.Equal(t, http.StatusBadRequest, themeRequest(t, e, http.MethodPut, "/api/v1/workspaces/workspace-1/publications/post-text/collections", map[string]any{"collection_ids": []string{"missing"}}).Code)

	// Replacing a file's collections moves it.
	response = themeRequest(t, e, http.MethodPut, "/api/v1/workspaces/workspace-1/media/media-teaser/collections", map[string]any{"collection_ids": []string{event.ID}})
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Equal(t, http.StatusBadRequest, themeRequest(t, e, http.MethodPut, "/api/v1/workspaces/workspace-1/media/media-foreign/collections", map[string]any{"collection_ids": []string{event.ID}}).Code)

	var listed struct {
		Collections []collections.Collection `json:"collections"`
		CanEdit     bool                     `json:"can_edit"`
	}
	response = themeRequestAs(t, e, "viewer-token", http.MethodGet, root, nil)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &listed))
	require.False(t, listed.CanEdit)
	require.Len(t, listed.Collections, 2)
	require.Equal(t, "Candy House", listed.Collections[0].Name)
	require.Equal(t, 1, listed.Collections[0].MediaCount)
	require.Equal(t, 2, listed.Collections[0].PostCount)
	require.Equal(t, "Winter event", listed.Collections[1].Name)
	require.Equal(t, 1, listed.Collections[1].MediaCount)
	require.Equal(t, 1, listed.Collections[1].PostCount)

	// The same membership drives the post and media filters.
	posts := func(collectionID string) []string {
		var ids []string
		query := db.NewSelect().TableExpr("publications AS publication").ColumnExpr("publication.id").
			Where("publication.workspace_id = ?", "workspace-1").OrderExpr("publication.id ASC")
		require.NoError(t, collections.FilterPublications(query, collectionID).Scan(t.Context(), &ids))
		return ids
	}
	require.Equal(t, []string{"post-text", "post-trailer"}, posts(game.ID))
	require.Equal(t, []string{"post-text"}, posts(event.ID))
	var mediaIDs []string
	mediaQuery := db.NewSelect().Model((*models.MediaAttachment)(nil)).Column("id").Where("workspace_id = ?", "workspace-1").Order("id ASC")
	require.NoError(t, collections.FilterMedia(mediaQuery, "id", event.ID).Scan(t.Context(), &mediaIDs))
	require.Equal(t, []string{"media-teaser"}, mediaIDs)

	byMedia, err := collections.MediaCollections(t.Context(), db, []string{"media-trailer", "media-teaser", "media-foreign"})
	require.NoError(t, err)
	require.Equal(t, map[string][]string{"media-trailer": {game.ID}, "media-teaser": {event.ID}, "media-foreign": {}}, byMedia)

	// Deleting a collection keeps its media and posts.
	require.Equal(t, http.StatusForbidden, themeRequestAs(t, e, "viewer-token", http.MethodDelete, root+"/"+game.ID, nil).Code)
	require.Equal(t, http.StatusNoContent, themeRequest(t, e, http.MethodDelete, root+"/"+game.ID, nil).Code)
	require.Equal(t, http.StatusNotFound, themeRequest(t, e, http.MethodDelete, root+"/"+game.ID, nil).Code)
	count, err := db.NewSelect().Model((*models.MediaAttachment)(nil)).Where("id IN (?)", bun.List([]string{"media-trailer", "media-teaser"})).Count(t.Context())
	require.NoError(t, err)
	require.EqualValues(t, 2, count)
	require.Empty(t, posts(game.ID))
}

func TestCollectionsRejectUnusableNamesAndColors(t *testing.T) {
	t.Parallel()
	e, db, api := newThemeTestServer(t)
	RegisterCollectionRoutes(api, db, themeTestAuthenticator{})
	root := "/api/v1/workspaces/workspace-1/collections"
	for name, body := range map[string]map[string]any{
		"blank name": {"name": "   "},
		"bad color":  {"name": "Launch", "color": "orange"},
	} {
		t.Run(name, func(t *testing.T) {
			response := themeRequest(t, e, http.MethodPost, root, body)
			require.Contains(t, []int{http.StatusBadRequest, http.StatusUnprocessableEntity}, response.Code, response.Body.String())
		})
	}
}
