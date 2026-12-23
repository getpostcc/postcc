package models

import (
	"time"

	"github.com/uptrace/bun"
)

const (
	// AllowanceGrantSourceTask is a reward for a completed starter task.
	AllowanceGrantSourceTask = "task"
	// AllowanceGrantSourceAdmin is an adjustment made by an instance administrator.
	AllowanceGrantSourceAdmin = "admin"
	// AllowanceGrantSourceTrial is a sign-up trial; its source key is the
	// plan whose limits it lends.
	AllowanceGrantSourceTrial = "trial"
)

// AllowanceGrant raises one limit of an organization on the free plan. Each
// source gives at most one grant per limit, so a reward cannot be collected
// twice. An expired grant stops counting and remains as a record.
type AllowanceGrant struct {
	bun.BaseModel `bun:"table:allowance_grants"`

	ID             string    `bun:",pk" json:"id"`
	OrganizationID string    `bun:"organization_id,notnull" json:"organization_id"`
	LimitKey       string    `bun:"limit_key,notnull" json:"limit_key"`
	Amount         int64     `bun:",notnull" json:"amount"`
	Source         string    `bun:",notnull" json:"source"`
	SourceKey      string    `bun:"source_key,notnull" json:"source_key"`
	Note           string    `bun:",notnull,default:''" json:"note,omitempty"`
	CreatedBy      string    `bun:"created_by,notnull,default:''" json:"created_by,omitempty"`
	ExpiresAt      time.Time `bun:"expires_at,nullzero" json:"expires_at,omitempty"`
	CreatedAt      time.Time `bun:"created_at,notnull" json:"created_at"`
}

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
