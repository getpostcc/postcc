package models

import (
	"time"

	"github.com/uptrace/bun"
)

// ContentCollection groups a workspace's media and posts under one name, such
// as a product, a client or a campaign.
type ContentCollection struct {
	bun.BaseModel `bun:"table:content_collections"`

	ID          string    `bun:",pk" json:"id"`
	WorkspaceID string    `bun:"workspace_id,notnull" json:"workspace_id"`
	Name        string    `bun:",notnull" json:"name"`
	Description string    `bun:",notnull,default:''" json:"description"`
	Color       string    `bun:",notnull,default:''" json:"color"`
	CreatedByID string    `bun:"created_by,notnull,default:''" json:"created_by"`
	CreatedAt   time.Time `bun:",nullzero,notnull,default:current_timestamp" json:"created_at"`
	UpdatedAt   time.Time `bun:",nullzero,notnull,default:current_timestamp" json:"updated_at"`
}

// ContentCollectionMedia files one media file under one collection.
type ContentCollectionMedia struct {
	bun.BaseModel `bun:"table:content_collection_media"`

	CollectionID string    `bun:"collection_id,pk" json:"collection_id"`
	MediaID      string    `bun:"media_id,pk" json:"media_id"`
	CreatedAt    time.Time `bun:",nullzero,notnull,default:current_timestamp" json:"created_at"`
}

// ContentCollectionPublication adds one post to one collection directly.
type ContentCollectionPublication struct {
	bun.BaseModel `bun:"table:content_collection_publications"`

	CollectionID  string    `bun:"collection_id,pk" json:"collection_id"`
	PublicationID string    `bun:"publication_id,pk" json:"publication_id"`
	CreatedAt     time.Time `bun:",nullzero,notnull,default:current_timestamp" json:"created_at"`
}
