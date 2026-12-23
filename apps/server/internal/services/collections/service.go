// Package collections owns the workspace collections that group media and
// posts under one name, such as a product, a client or a campaign.
//
// Media and posts are added to a collection directly. A post also belongs to
// every collection that holds one of its media files, so filing a video under
// a collection files the posts that distribute it. That inherited membership
// is always read from the post's current media; it is never stored.
package collections

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
)

const (
	MaxNameLength        = 80
	MaxDescriptionLength = 500
	// MaxPerWorkspace bounds the list every picker and filter loads in one read.
	MaxPerWorkspace = 500
	// MaxItemsPerRequest bounds one membership change.
	MaxItemsPerRequest = 500
	// MaxPerItem bounds how many collections one media file or post is filed under.
	MaxPerItem = 50
)

var (
	ErrInvalid  = errors.New("invalid collection")
	ErrNotFound = errors.New("collection not found")
	ErrConflict = errors.New("a collection with this name already exists")
	ErrLimit    = errors.New("collection limit reached")
)

var colorPattern = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// Collection is one collection with its current item counts.
type Collection struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspace_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Color       string `json:"color" doc:"Label color as #rrggbb, or empty for the default"`
	MediaCount  int    `json:"media_count" doc:"Media files in this collection"`
	// PostCount includes posts that belong through their media.
	PostCount int    `json:"post_count" doc:"Posts in this collection, added directly or through their media"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// Input holds the editable fields of a collection.
type Input struct {
	Name        string
	Description string
	Color       string
}

// Membership lists the collections of one post.
type Membership struct {
	// Direct are collections the post was added to.
	Direct []string
	// Inherited are collections that hold one of the post's media files.
	Inherited []string
}

// All returns every collection the post belongs to, direct first.
func (m Membership) All() []string {
	out := make([]string, 0, len(m.Direct)+len(m.Inherited))
	seen := make(map[string]bool, len(m.Direct)+len(m.Inherited))
	for _, id := range append(append([]string{}, m.Direct...), m.Inherited...) {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

type Service struct {
	db *bun.DB
}

func NewService(db *bun.DB) *Service {
	return &Service{db: db}
}

func normalize(input Input) (Input, error) {
	input.Name = strings.Join(strings.Fields(input.Name), " ")
	input.Description = strings.TrimSpace(input.Description)
	input.Color = strings.ToLower(strings.TrimSpace(input.Color))
	switch {
	case input.Name == "":
		return input, invalid("Enter a collection name.")
	case utf8.RuneCountInString(input.Name) > MaxNameLength:
		return input, invalid("Keep the collection name to 80 characters or fewer.")
	case utf8.RuneCountInString(input.Description) > MaxDescriptionLength:
		return input, invalid("Keep the description to 500 characters or fewer.")
	case input.Color != "" && !colorPattern.MatchString(input.Color):
		return input, invalid("Choose a color in #rrggbb form.")
	}
	return input, nil
}

type invalidError struct{ message string }

func (e invalidError) Error() string { return e.message }
func (e invalidError) Is(target error) bool {
	return target == ErrInvalid
}

func invalid(message string) error { return invalidError{message: message} }

const countColumns = `(SELECT COUNT(*) FROM content_collection_media AS item
		JOIN media_attachments AS media ON media.id = item.media_id
		WHERE item.collection_id = collection.id AND media.trashed_at IS NULL) AS media_count,
	(SELECT COUNT(*) FROM publications AS publication
		WHERE publication.workspace_id = collection.workspace_id
		AND ` + publicationInCollectionSQL + `) AS post_count`

// publicationInCollectionSQL matches a publication row aliased "publication"
// against a collection row aliased "collection".
const publicationInCollectionSQL = `(
		EXISTS (SELECT 1 FROM content_collection_publications AS direct
			WHERE direct.collection_id = collection.id AND direct.publication_id = publication.id)
		OR EXISTS (SELECT 1 FROM content_collection_media AS filed
			JOIN publication_segment_media AS segment_media ON segment_media.media_id = filed.media_id
			JOIN publication_segments AS segment ON segment.id = segment_media.segment_id
			WHERE filed.collection_id = collection.id AND segment.publication_id = publication.id)
		OR EXISTS (SELECT 1 FROM content_collection_media AS filed
			JOIN rendition_segment_media AS output_media ON output_media.media_id = filed.media_id
			JOIN rendition_segments AS output_segment ON output_segment.id = output_media.rendition_segment_id
			JOIN renditions AS output ON output.id = output_segment.rendition_id
			WHERE filed.collection_id = collection.id AND output.publication_id = publication.id)
	)`

type collectionRow struct {
	models.ContentCollection
	MediaCount int `bun:"media_count"`
	PostCount  int `bun:"post_count"`
}

func present(row collectionRow) Collection {
	return Collection{
		ID:          row.ID,
		WorkspaceID: row.WorkspaceID,
		Name:        row.Name,
		Description: row.Description,
		Color:       row.Color,
		MediaCount:  row.MediaCount,
		PostCount:   row.PostCount,
		CreatedAt:   row.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:   row.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

// List returns a workspace's collections by name.
func (s *Service) List(ctx context.Context, workspaceID string) ([]Collection, error) {
	var rows []collectionRow
	if err := s.db.NewSelect().
		TableExpr("content_collections AS collection").
		ColumnExpr("collection.*").
		ColumnExpr(countColumns).
		Where("collection.workspace_id = ?", workspaceID).
		OrderExpr("lower(collection.name) ASC, collection.id ASC").
		Limit(MaxPerWorkspace).
		Scan(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]Collection, 0, len(rows))
	for _, row := range rows {
		out = append(out, present(row))
	}
	return out, nil
}

// Get returns one collection of the workspace.
func (s *Service) Get(ctx context.Context, workspaceID, id string) (Collection, error) {
	var row collectionRow
	err := s.db.NewSelect().
		TableExpr("content_collections AS collection").
		ColumnExpr("collection.*").
		ColumnExpr(countColumns).
		Where("collection.workspace_id = ?", workspaceID).
		Where("collection.id = ?", id).
		Scan(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return Collection{}, ErrNotFound
	}
	if err != nil {
		return Collection{}, err
	}
	return present(row), nil
}

// Create adds a collection to the workspace.
func (s *Service) Create(ctx context.Context, workspaceID, userID string, input Input) (Collection, error) {
	input, err := normalize(input)
	if err != nil {
		return Collection{}, err
	}
	now := time.Now().UTC()
	row := &models.ContentCollection{
		ID:          uuid.NewString(),
		WorkspaceID: workspaceID,
		Name:        input.Name,
		Description: input.Description,
		Color:       input.Color,
		CreatedByID: userID,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	err = s.db.RunInTx(ctx, &sql.TxOptions{}, func(txCtx context.Context, tx bun.Tx) error {
		// Serialize creates per workspace so the count and name checks hold.
		if _, err := tx.NewRaw("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", "content_collections:"+workspaceID).Exec(txCtx); err != nil {
			return err
		}
		count, err := tx.NewSelect().Model((*models.ContentCollection)(nil)).Where("workspace_id = ?", workspaceID).Count(txCtx)
		if err != nil {
			return err
		}
		if count >= MaxPerWorkspace {
			return ErrLimit
		}
		taken, err := nameTaken(txCtx, tx, workspaceID, input.Name, "")
		if err != nil {
			return err
		}
		if taken {
			return ErrConflict
		}
		_, err = tx.NewInsert().Model(row).Exec(txCtx)
		return err
	})
	if err != nil {
		return Collection{}, err
	}
	return present(collectionRow{ContentCollection: *row}), nil
}

func nameTaken(ctx context.Context, db bun.IDB, workspaceID, name, exceptID string) (bool, error) {
	query := db.NewSelect().Model((*models.ContentCollection)(nil)).
		Where("workspace_id = ?", workspaceID).
		Where("lower(name) = lower(?)", name)
	if exceptID != "" {
		query = query.Where("id <> ?", exceptID)
	}
	return query.Exists(ctx)
}

// Update replaces a collection's name, description and color.
func (s *Service) Update(ctx context.Context, workspaceID, id string, input Input) (Collection, error) {
	input, err := normalize(input)
	if err != nil {
		return Collection{}, err
	}
	err = s.db.RunInTx(ctx, &sql.TxOptions{}, func(txCtx context.Context, tx bun.Tx) error {
		if _, err := tx.NewRaw("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", "content_collections:"+workspaceID).Exec(txCtx); err != nil {
			return err
		}
		taken, err := nameTaken(txCtx, tx, workspaceID, input.Name, id)
		if err != nil {
			return err
		}
		if taken {
			return ErrConflict
		}
		result, err := tx.NewUpdate().Model((*models.ContentCollection)(nil)).
			Set("name = ?", input.Name).
			Set("description = ?", input.Description).
			Set("color = ?", input.Color).
			Set("updated_at = ?", time.Now().UTC()).
			Where("workspace_id = ?", workspaceID).
			Where("id = ?", id).
			Exec(txCtx)
		if err != nil {
			return err
		}
		if affected, _ := result.RowsAffected(); affected == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return Collection{}, err
	}
	return s.Get(ctx, workspaceID, id)
}

// Delete removes a collection. Its media and posts are kept.
func (s *Service) Delete(ctx context.Context, workspaceID, id string) error {
	result, err := s.db.NewDelete().Model((*models.ContentCollection)(nil)).
		Where("workspace_id = ?", workspaceID).
		Where("id = ?", id).
		Exec(ctx)
	if err != nil {
		return err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	return nil
}

// ItemChange adds and removes media and posts in one collection.
type ItemChange struct {
	AddMediaIDs          []string
	RemoveMediaIDs       []string
	AddPublicationIDs    []string
	RemovePublicationIDs []string
}

// A membership row files one item under one collection. The two row models
// share these operations; itemColumn names the row's item ID column.

func mediaRows(collectionIDs, mediaIDs []string) []models.ContentCollectionMedia {
	now := time.Now().UTC()
	rows := make([]models.ContentCollectionMedia, 0, len(collectionIDs)*len(mediaIDs))
	for _, collectionID := range collectionIDs {
		for _, mediaID := range mediaIDs {
			rows = append(rows, models.ContentCollectionMedia{CollectionID: collectionID, MediaID: mediaID, CreatedAt: now})
		}
	}
	return rows
}

func publicationRows(collectionIDs, publicationIDs []string) []models.ContentCollectionPublication {
	now := time.Now().UTC()
	rows := make([]models.ContentCollectionPublication, 0, len(collectionIDs)*len(publicationIDs))
	for _, collectionID := range collectionIDs {
		for _, publicationID := range publicationIDs {
			rows = append(rows, models.ContentCollectionPublication{CollectionID: collectionID, PublicationID: publicationID, CreatedAt: now})
		}
	}
	return rows
}

// file inserts membership rows. Rows that already exist stay as they are.
func file[Row any](ctx context.Context, db bun.IDB, rows []Row) error {
	if len(rows) == 0 {
		return nil
	}
	_, err := db.NewInsert().Model(&rows).On("CONFLICT DO NOTHING").Exec(ctx)
	return err
}

// unfile removes items from one collection.
func unfile[Row any](ctx context.Context, db bun.IDB, itemColumn, collectionID string, itemIDs []string) error {
	if len(itemIDs) == 0 {
		return nil
	}
	_, err := db.NewDelete().Model((*Row)(nil)).
		Where("collection_id = ?", collectionID).
		Where("? IN (?)", bun.Ident(itemColumn), bun.List(itemIDs)).
		Exec(ctx)
	return err
}

// replace makes rows the only memberships of one item.
func replace[Row any](ctx context.Context, db bun.IDB, itemColumn, itemID string, rows []Row) error {
	if _, err := db.NewDelete().Model((*Row)(nil)).Where("? = ?", bun.Ident(itemColumn), itemID).Exec(ctx); err != nil {
		return err
	}
	return file(ctx, db, rows)
}

// ChangeItems applies one membership change. Every added item must belong to
// the collection's workspace.
func (s *Service) ChangeItems(ctx context.Context, workspaceID, id string, change ItemChange) (Collection, error) {
	change.AddMediaIDs = unique(change.AddMediaIDs)
	change.RemoveMediaIDs = unique(change.RemoveMediaIDs)
	change.AddPublicationIDs = unique(change.AddPublicationIDs)
	change.RemovePublicationIDs = unique(change.RemovePublicationIDs)
	if len(change.AddMediaIDs)+len(change.RemoveMediaIDs)+len(change.AddPublicationIDs)+len(change.RemovePublicationIDs) > MaxItemsPerRequest {
		return Collection{}, invalid("Change 500 items or fewer at a time.")
	}
	err := s.db.RunInTx(ctx, &sql.TxOptions{}, func(txCtx context.Context, tx bun.Tx) error {
		exists, err := tx.NewSelect().Model((*models.ContentCollection)(nil)).
			Where("workspace_id = ?", workspaceID).Where("id = ?", id).For("UPDATE").Exists(txCtx)
		if err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
		if err := requireWorkspaceMedia(txCtx, tx, workspaceID, change.AddMediaIDs); err != nil {
			return err
		}
		if err := requireWorkspacePublications(txCtx, tx, workspaceID, change.AddPublicationIDs); err != nil {
			return err
		}
		if err := unfile[models.ContentCollectionMedia](txCtx, tx, "media_id", id, change.RemoveMediaIDs); err != nil {
			return err
		}
		if err := unfile[models.ContentCollectionPublication](txCtx, tx, "publication_id", id, change.RemovePublicationIDs); err != nil {
			return err
		}
		if err := file(txCtx, tx, mediaRows([]string{id}, change.AddMediaIDs)); err != nil {
			return err
		}
		return file(txCtx, tx, publicationRows([]string{id}, change.AddPublicationIDs))
	})
	if err != nil {
		return Collection{}, err
	}
	return s.Get(ctx, workspaceID, id)
}

// SetMediaCollections replaces the collections one media file is filed under.
func (s *Service) SetMediaCollections(ctx context.Context, workspaceID, mediaID string, collectionIDs []string) ([]string, error) {
	collectionIDs = unique(collectionIDs)
	if len(collectionIDs) > MaxPerItem {
		return nil, invalid("Use 50 collections or fewer for one file.")
	}
	err := s.db.RunInTx(ctx, &sql.TxOptions{}, func(txCtx context.Context, tx bun.Tx) error {
		if err := requireWorkspaceMedia(txCtx, tx, workspaceID, []string{mediaID}); err != nil {
			return err
		}
		if err := requireWorkspaceCollections(txCtx, tx, workspaceID, collectionIDs); err != nil {
			return err
		}
		return replace(txCtx, tx, "media_id", mediaID, mediaRows(collectionIDs, []string{mediaID}))
	})
	if err != nil {
		return nil, err
	}
	return collectionIDs, nil
}

// SetPublicationCollections replaces the collections a post was added to
// directly. Collections it belongs to through its media are unaffected.
// PublicationCollections returns the collections of one post in the Workspace.
func (s *Service) PublicationCollections(ctx context.Context, workspaceID, publicationID string) (Membership, error) {
	if err := requireWorkspacePublications(ctx, s.db, workspaceID, []string{publicationID}); err != nil {
		return Membership{}, err
	}
	memberships, err := PublicationMemberships(ctx, s.db, []string{publicationID})
	if err != nil {
		return Membership{}, err
	}
	return memberships[publicationID], nil
}

func (s *Service) SetPublicationCollections(ctx context.Context, workspaceID, publicationID string, collectionIDs []string) (Membership, error) {
	collectionIDs = unique(collectionIDs)
	if len(collectionIDs) > MaxPerItem {
		return Membership{}, invalid("Use 50 collections or fewer for one post.")
	}
	err := s.db.RunInTx(ctx, &sql.TxOptions{}, func(txCtx context.Context, tx bun.Tx) error {
		if err := requireWorkspacePublications(txCtx, tx, workspaceID, []string{publicationID}); err != nil {
			return err
		}
		if err := requireWorkspaceCollections(txCtx, tx, workspaceID, collectionIDs); err != nil {
			return err
		}
		return replace(txCtx, tx, "publication_id", publicationID, publicationRows(collectionIDs, []string{publicationID}))
	})
	if err != nil {
		return Membership{}, err
	}
	memberships, err := PublicationMemberships(ctx, s.db, []string{publicationID})
	if err != nil {
		return Membership{}, err
	}
	return memberships[publicationID], nil
}

func requireWorkspaceMedia(ctx context.Context, db bun.IDB, workspaceID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	count, err := db.NewSelect().Model((*models.MediaAttachment)(nil)).
		Where("workspace_id = ?", workspaceID).Where("id IN (?)", bun.List(ids)).Count(ctx)
	if err != nil {
		return err
	}
	if int(count) != len(ids) {
		return invalid("Some media files are not in this workspace.")
	}
	return nil
}

func requireWorkspacePublications(ctx context.Context, db bun.IDB, workspaceID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	count, err := db.NewSelect().Model((*models.Publication)(nil)).
		Where("workspace_id = ?", workspaceID).Where("id IN (?)", bun.List(ids)).Count(ctx)
	if err != nil {
		return err
	}
	if int(count) != len(ids) {
		return invalid("Some posts are not in this workspace.")
	}
	return nil
}

func requireWorkspaceCollections(ctx context.Context, db bun.IDB, workspaceID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	count, err := db.NewSelect().Model((*models.ContentCollection)(nil)).
		Where("workspace_id = ?", workspaceID).Where("id IN (?)", bun.List(ids)).Count(ctx)
	if err != nil {
		return err
	}
	if int(count) != len(ids) {
		return invalid("Some collections are not in this workspace.")
	}
	return nil
}

// MediaCollections returns the collection IDs of each media file, by name.
func MediaCollections(ctx context.Context, db bun.IDB, mediaIDs []string) (map[string][]string, error) {
	out := make(map[string][]string, len(mediaIDs))
	for _, id := range mediaIDs {
		out[id] = []string{}
	}
	if len(mediaIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		MediaID      string `bun:"media_id"`
		CollectionID string `bun:"collection_id"`
	}
	if err := db.NewSelect().
		TableExpr("content_collection_media AS item").
		ColumnExpr("item.media_id, item.collection_id").
		Join("JOIN content_collections AS collection ON collection.id = item.collection_id").
		Where("item.media_id IN (?)", bun.List(mediaIDs)).
		OrderExpr("lower(collection.name) ASC, collection.id ASC").
		Scan(ctx, &rows); err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.MediaID] = append(out[row.MediaID], row.CollectionID)
	}
	return out, nil
}

// PublicationMemberships returns each post's direct and inherited collections.
func PublicationMemberships(ctx context.Context, db bun.IDB, publicationIDs []string) (map[string]Membership, error) {
	out := make(map[string]Membership, len(publicationIDs))
	if len(publicationIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		PublicationID string `bun:"publication_id"`
		CollectionID  string `bun:"collection_id"`
		Direct        bool   `bun:"direct"`
	}
	ids := bun.List(publicationIDs)
	if err := db.NewRaw(`
		SELECT membership.publication_id, membership.collection_id, bool_or(membership.direct) AS direct
		FROM (
			SELECT direct.publication_id, direct.collection_id, true AS direct
			FROM content_collection_publications AS direct
			WHERE direct.publication_id IN (?)
			UNION ALL
			SELECT segment.publication_id, filed.collection_id, false AS direct
			FROM content_collection_media AS filed
			JOIN publication_segment_media AS segment_media ON segment_media.media_id = filed.media_id
			JOIN publication_segments AS segment ON segment.id = segment_media.segment_id
			WHERE segment.publication_id IN (?)
			UNION ALL
			SELECT output.publication_id, filed.collection_id, false AS direct
			FROM content_collection_media AS filed
			JOIN rendition_segment_media AS output_media ON output_media.media_id = filed.media_id
			JOIN rendition_segments AS output_segment ON output_segment.id = output_media.rendition_segment_id
			JOIN renditions AS output ON output.id = output_segment.rendition_id
			WHERE output.publication_id IN (?)
		) AS membership
		JOIN content_collections AS collection ON collection.id = membership.collection_id
		GROUP BY membership.publication_id, membership.collection_id, collection.name
		ORDER BY lower(collection.name) ASC, membership.collection_id ASC`, ids, ids, ids).Scan(ctx, &rows); err != nil {
		return nil, err
	}
	for _, row := range rows {
		membership := out[row.PublicationID]
		if row.Direct {
			membership.Direct = append(membership.Direct, row.CollectionID)
		} else {
			membership.Inherited = append(membership.Inherited, row.CollectionID)
		}
		out[row.PublicationID] = membership
	}
	return out, nil
}

// FilterPublications narrows a publication query, whose table is aliased
// "publication", to posts in the collection, direct or inherited.
func FilterPublications(query *bun.SelectQuery, collectionID string) *bun.SelectQuery {
	return query.Where(`EXISTS (SELECT 1 FROM content_collections AS collection
		WHERE collection.id = ? AND collection.workspace_id = publication.workspace_id AND `+publicationInCollectionSQL+`)`, collectionID)
}

// FilterMedia narrows a media query, whose id column is mediaIDColumn, to
// files in the collection.
func FilterMedia(query *bun.SelectQuery, mediaIDColumn, collectionID string) *bun.SelectQuery {
	return query.Where("? IN (SELECT media_id FROM content_collection_media WHERE collection_id = ?)", bun.Ident(mediaIDColumn), collectionID)
}

func unique(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}
