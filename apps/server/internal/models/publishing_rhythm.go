package models

import (
	"time"

	"github.com/uptrace/bun"
)

// WorkspaceWeeklyGoal is how many posts a Workspace means to send each week.
type WorkspaceWeeklyGoal struct {
	bun.BaseModel `bun:"table:workspace_weekly_goals"`

	WorkspaceID string    `bun:"workspace_id,pk"`
	Posts       int       `bun:"posts,notnull"`
	UpdatedBy   string    `bun:"updated_by,notnull"`
	CreatedAt   time.Time `bun:"created_at,nullzero,notnull,default:current_timestamp"`
	UpdatedAt   time.Time `bun:"updated_at,nullzero,notnull,default:current_timestamp"`
}

// WorkspaceStreakPause marks one week in which the publishing streak waits.
// WeekStart is a calendar day inside that week, in the Workspace's time zone.
type WorkspaceStreakPause struct {
	bun.BaseModel `bun:"table:workspace_streak_pauses"`

	WorkspaceID string    `bun:"workspace_id,pk"`
	WeekStart   time.Time `bun:"week_start,pk,type:date"`
	CreatedAt   time.Time `bun:"created_at,nullzero,notnull,default:current_timestamp"`
}
