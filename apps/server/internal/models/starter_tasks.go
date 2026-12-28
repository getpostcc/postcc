package models

import (
	"time"

	"github.com/uptrace/bun"
)

// StarterTaskSkip records a starter task an organization chose to skip.
type StarterTaskSkip struct {
	bun.BaseModel `bun:"table:starter_task_skips"`

	OrganizationID string    `bun:"organization_id,pk"`
	TaskKey        string    `bun:"task_key,pk"`
	CreatedAt      time.Time `bun:"created_at,nullzero,notnull,default:current_timestamp"`
}

// StarterProfile is what a new organization said about itself after signing
// up. A row with empty answers means the questions were skipped.
type StarterProfile struct {
	bun.BaseModel `bun:"table:starter_profiles"`

	OrganizationID string    `bun:"organization_id,pk"`
	ContentKind    string    `bun:"content_kind,notnull"`
	TeamUse        string    `bun:"team_use,notnull"`
	AnsweredBy     string    `bun:"answered_by,notnull"`
	CreatedAt      time.Time `bun:"created_at,nullzero,notnull,default:current_timestamp"`
	UpdatedAt      time.Time `bun:"updated_at,nullzero,notnull,default:current_timestamp"`
}

// WorkspaceNudge records a reminder a Workspace was sent for a period, so the
// sweep that finds it again does not send it twice.
type WorkspaceNudge struct {
	bun.BaseModel `bun:"table:workspace_nudges"`

	WorkspaceID string    `bun:"workspace_id,pk"`
	Kind        string    `bun:"kind,pk"`
	Period      string    `bun:"period,pk"`
	CreatedAt   time.Time `bun:"created_at,nullzero,notnull,default:current_timestamp"`
}

// AccountDataRemoval records that a Workspace removed an account, so the data
// read from that account is deleted. PurgedAt is the last completed purge.
type AccountDataRemoval struct {
	bun.BaseModel `bun:"table:account_data_removals"`

	SocialAccountID string    `bun:",pk"`
	WorkspaceID     string    `bun:",notnull"`
	RequestedAt     time.Time `bun:",notnull"`
	PurgedAt        time.Time `bun:",nullzero"`
}
