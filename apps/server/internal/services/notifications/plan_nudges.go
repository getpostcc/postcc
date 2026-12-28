package notifications

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/organizationguard"
	"github.com/openpost/backend/internal/services/publishingrhythm"
	"github.com/uptrace/bun"
)

// A reminder that comes from where a Workspace stands, not from an event: a
// week with nothing planned. The hourly sweep finds it, and it is told once
// per week through the ordinary notification policy, so preferences and mutes
// apply.
const (
	TypeWeekUnplanned = "week_unplanned"

	// The week's nudge waits for the morning of the week's third day, in the
	// Workspace's time zone.
	weekNudgeDay  = 2
	weekNudgeHour = 10
	// recentPostWindow is how far back a sent post still shows a publishing
	// habit worth a nudge. A Workspace quiet for longer is left alone.
	recentPostWindow = 28 * 24 * time.Hour
)

type WeekUnplannedFacts struct {
	RecipientUserID string
	WorkspaceID     string
	// WeekStart is the first day of the week, as 2006-01-02.
	WeekStart string
	// StreakWeeks is the run of weeks with a post that this week would continue.
	StreakWeeks int
}

// NewWeekUnplannedOutcome reports a week with nothing published or scheduled.
func NewWeekUnplannedOutcome(facts WeekUnplannedFacts) (Outcome, error) {
	return newOutcome(semanticOutcome{
		recipientID: facts.RecipientUserID, workspaceID: facts.WorkspaceID, topic: TypeWeekUnplanned,
		eventID: facts.WorkspaceID + ":" + facts.WeekStart,
		payload: map[string]any{"streak_weeks": strconv.Itoa(max(facts.StreakWeeks, 0))},
	})
}

func materializeWeekUnplannedOutcome(value semanticOutcome) (createInput, error) {
	input := baseOutcomeInput(value)
	input.Title = "Nothing is planned for this week yet"
	weeks, _ := value.payload["streak_weeks"].(string)
	if count, err := strconv.Atoi(weeks); err == nil && count >= 2 {
		input.Body = fmt.Sprintf("Schedule a post to keep your %d-week streak going.", count)
	} else {
		input.Body = "Schedule a post to keep a steady rhythm."
	}
	input.Href = "/home"
	input.Actions = []models.NotificationAction{{Label: "Plan this week", Href: input.Href, Kind: "primary"}}
	return input, nil
}

// RunPlanNudgeSweep tells the people who publish in a Workspace when its week
// has nothing planned.
func (s *Service) RunPlanNudgeSweep(ctx context.Context) error {
	return s.sweepUnplannedWeeks(ctx, s.now().UTC())
}

// tellOnce sends one reminder of a kind to a Workspace's publishers for a
// period. The marker row is written first, in the same transaction, so a
// later sweep that finds the same state sends nothing.
func (s *Service) tellOnce(ctx context.Context, workspaceID, kind, period string, outcomeFor func(userID string) (Outcome, error)) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		// The notifications take the Organization's lock, so it comes before the
		// marker, as everywhere else.
		if err := organizationguard.LockWorkspace(ctx, tx, workspaceID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		marker := models.WorkspaceNudge{WorkspaceID: workspaceID, Kind: kind, Period: period, CreatedAt: s.now().UTC()}
		result, err := tx.NewInsert().Model(&marker).On("CONFLICT DO NOTHING").Exec(ctx)
		if err != nil {
			return err
		}
		if inserted, err := result.RowsAffected(); err != nil || inserted == 0 {
			return err
		}
		recipients, err := publishers(ctx, tx, workspaceID)
		if err != nil {
			return err
		}
		for _, userID := range recipients {
			outcome, err := outcomeFor(userID)
			if err != nil {
				return err
			}
			if err := s.RecordWithDB(ctx, tx, outcome); err != nil {
				return err
			}
		}
		return nil
	})
}

// publishers are the people who can publish in a Workspace.
func publishers(ctx context.Context, db bun.IDB, workspaceID string) ([]string, error) {
	var userIDs []string
	err := db.NewSelect().Model((*models.WorkspaceMember)(nil)).Column("user_id").
		Where("workspace_id = ? AND status = ?", workspaceID, models.WorkspaceMemberStatusActive).
		Where("role IN (?)", bun.List([]string{models.WorkspaceRoleAdmin, models.WorkspaceRoleEditor})).
		Order("user_id ASC").Scan(ctx, &userIDs)
	return userIDs, err
}

func (s *Service) sweepUnplannedWeeks(ctx context.Context, now time.Time) error {
	// A Workspace that sent a post lately has a rhythm to keep; one that never
	// started, or stopped long ago, is not chased.
	var workspaces []models.Workspace
	err := s.db.NewSelect().Model(&workspaces).
		Where(`EXISTS (
			SELECT 1 FROM publications p
			WHERE p.workspace_id = workspace.id
				AND COALESCE(p.actual_run_at, p.scheduled_at, p.updated_at, p.created_at) >= ?
				AND EXISTS (SELECT 1 FROM renditions r WHERE r.publication_id = p.id AND r.status = 'published')
		)`, now.Add(-recentPostWindow)).
		Order("id ASC").Scan(ctx)
	if err != nil {
		return err
	}
	for _, workspace := range workspaces {
		rhythm, err := publishingrhythm.Load(ctx, s.db, workspace, now)
		if err != nil {
			return err
		}
		// WeekStart is a calendar day; the nudge hour is on the Workspace's clock.
		year, month, day := rhythm.WeekStart.Date()
		nudgeAt := time.Date(year, month, day+weekNudgeDay, weekNudgeHour, 0, 0, 0, publishingrhythm.Location(workspace))
		if rhythm.State != publishingrhythm.StateNone || now.Before(nudgeAt) {
			continue
		}
		period := rhythm.WeekStart.Format("2006-01-02")
		err = s.tellOnce(ctx, workspace.ID, TypeWeekUnplanned, period, func(userID string) (Outcome, error) {
			return NewWeekUnplannedOutcome(WeekUnplannedFacts{
				RecipientUserID: userID, WorkspaceID: workspace.ID, WeekStart: period, StreakWeeks: rhythm.StreakWeeks,
			})
		})
		if err != nil {
			return err
		}
	}
	return nil
}
