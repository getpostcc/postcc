package models

import (
	"time"

	"github.com/uptrace/bun"
)

// PushDevice is a phone that gets a person's notifications as pushes (PostCC).
// It lasts as long as the session it signed in with.
type PushDevice struct {
	bun.BaseModel `bun:"table:push_devices"`

	ID             string    `bun:",pk"`
	UserID         string    `bun:"user_id,notnull"`
	SessionID      string    `bun:"session_id,notnull"`
	DeviceID       string    `bun:"device_id,notnull"`
	Platform       string    `bun:",notnull"`
	TokenEncrypted []byte    `bun:"token_encrypted,notnull"`
	TokenHash      string    `bun:"token_hash,notnull"`
	AppVersion     string    `bun:"app_version,notnull"`
	Language       string    `bun:",notnull"`
	Timezone       string    `bun:",notnull"`
	CreatedAt      time.Time `bun:",nullzero,notnull,default:current_timestamp"`
	UpdatedAt      time.Time `bun:",nullzero,notnull,default:current_timestamp"`
}

// PushEngagement is a comment, mention or review that waits to be told in one
// push together with the others of its workspace (PostCC).
type PushEngagement struct {
	bun.BaseModel `bun:"table:push_engagement"`

	UserID        string    `bun:"user_id,pk"`
	EventID       string    `bun:"event_id,pk"`
	WorkspaceID   string    `bun:"workspace_id,notnull"`
	EngagementID  string    `bun:"engagement_id,notnull"`
	PublicationID string    `bun:"publication_id,notnull"`
	ActivityKind  string    `bun:"activity_kind,notnull"`
	Provider      string    `bun:",notnull"`
	CreatedAt     time.Time `bun:",nullzero,notnull,default:current_timestamp"`
	SentAt        time.Time `bun:"sent_at,nullzero"`
}
