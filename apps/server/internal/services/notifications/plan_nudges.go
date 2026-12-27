package notifications

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/organizationguard"
	"github.com/openpost/backend/internal/services/publishingrhythm"
	"github.com/openpost/backend/internal/services/usage"
	"github.com/uptrace/bun"
)

// Two reminders that come from where a Workspace stands, not from an event:
// the month's posts running out on a plan that counts them, and a week with
// nothing planned. The hourly sweep finds them; each is told once per month
// or week through the ordinary notification policy, so preferences and mutes
// apply.
const (
	TypeAllowanceLow  = "allowance_low"
	TypeWeekUnplanned = "week_unplanned"

	// The week's nudge waits for the morning of the week's third day, in the
	// Workspace's time zone.
	weekNudgeDay  = 2
	weekNudgeHour = 10
	// recentPostWindow is how far back a sent post still shows a publishing
	// habit worth a nudge. A Workspace quiet for longer is left alone.
	recentPostWindow = 28 * 24 * time.Hour
)

// SetPlans gives the sweep the plan each Workspace is on. Without it no
// allowance reminder is sent.
func (s *Service) SetPlans(service entitlements.Service) {
	if describer, ok := service.(entitlements.PlanDescriber); ok {
		s.plans = describer
	}
}

// AllowanceLevel says how close a month's posts are to running out.
type AllowanceLevel string

const (
	AllowanceFine   AllowanceLevel = ""
	AllowanceLow    AllowanceLevel = "low"
	AllowanceUsedUp AllowanceLevel = "used_up"
)

// AllowanceLevelFor places what is left of a monthly limit. Low is the last
// fifth of the limit, and at least the last post.
func AllowanceLevelFor(limit, left int64) AllowanceLevel {
	switch {
	case limit <= 0 || left <= 0:
		return AllowanceUsedUp
	case left <= max(1, limit/5):
		return AllowanceLow
	default:
		return AllowanceFine
	}
}

type AllowanceLowFacts struct {
	RecipientUserID string
	WorkspaceID     string
	// Month is the month the count belongs to, as 2006-01.
	Month string
	Left  int64
	Limit int64
}

// NewAllowanceLowOutcome reports that a month's posts are running out or used
// up. One Workspace hears each of the two once a month.
func NewAllowanceLowOutcome(facts AllowanceLowFacts) (Outcome, error) {
	level := AllowanceLevelFor(facts.Limit, facts.Left)
	if level == AllowanceFine {
		return nil, ErrInvalidOutcome
	}
	return newOutcome(semanticOutcome{
		recipientID: facts.RecipientUserID, workspaceID: facts.WorkspaceID, topic: TypeAllowanceLow,
		eventID: facts.WorkspaceID + ":" + facts.Month + ":" + string(level),
		payload: map[string]any{
			"level": string(level),
			"left":  strconv.FormatInt(max(facts.Left, 0), 10),
			"limit": strconv.FormatInt(facts.Limit, 10),
		},
	})
}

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

func materializeAllowanceLowOutcome(value semanticOutcome) (createInput, error) {
	input := baseOutcomeInput(value)
	left, _ := value.payload["left"].(string)
	limit, _ := value.payload["limit"].(string)
	if level, _ := value.payload["level"].(string); level == string(AllowanceUsedUp) {
		input.Title = "This month's posts are used up"
		input.Body = fmt.Sprintf("All %s posts of this month are published or scheduled. The count starts again next month.", limit)
	} else {
		input.Title = "This month's posts are running low"
		input.Body = fmt.Sprintf("%s of %s posts are left this month.", left, limit)
	}
	input.Href = "/home"
	input.Actions = []models.NotificationAction{{Label: "See this month", Href: input.Href, Kind: "primary"}}
	return input, nil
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

// RunPlanNudgeSweep tells the people who publish in a Workspace when its
// month is running out and when its week has nothing planned.
func (s *Service) RunPlanNudgeSweep(ctx context.Context) error {
	now := s.now().UTC()
	if err := s.sweepAllowance(ctx, now); err != nil {
		return err
	}
	return s.sweepUnplannedWeeks(ctx, now)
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

func (s *Service) sweepAllowance(ctx context.Context, now time.Time) error {
	if s.plans == nil {
		return nil
	}
	month := usage.MonthStart(now)
	// Only a Workspace that used or queued a post this month can be near its limit.
	var workspaceIDs []string
	err := s.db.NewRaw(`
		SELECT workspace_id FROM usage_counters
		WHERE metric = ? AND period_start = ? AND value > 0
		UNION
		SELECT workspace_id FROM publications
		WHERE status IN (?) AND actual_run_at >= ? AND actual_run_at < ?
		ORDER BY workspace_id`,
		string(entitlements.LimitPublicationsMonthly), month,
		bun.List([]string{models.PublicationStatusScheduled, models.PublicationStatusPublishing}), month, month.AddDate(0, 1, 0),
	).Scan(ctx, &workspaceIDs)
	if err != nil {
		return err
	}
	for _, workspaceID := range workspaceIDs {
		plan, err := s.plans.DescribePlan(ctx, entitlements.Request{WorkspaceID: workspaceID})
		if err != nil {
			return err
		}
		limit, limited := plan.Limits[entitlements.LimitPublicationsMonthly]
		if !limited || plan.SubscriptionRequired {
			continue
		}
		allowance, err := usage.MonthlyPublicationAllowance(ctx, s.db, workspaceID, now, "")
		if err != nil {
			return err
		}
		left := limit - allowance.Used - allowance.Queued
		level := AllowanceLevelFor(limit, left)
		if level == AllowanceFine {
			continue
		}
		period := month.Format("2006-01")
		err = s.tellOnce(ctx, workspaceID, TypeAllowanceLow+":"+string(level), period, func(userID string) (Outcome, error) {
			return NewAllowanceLowOutcome(AllowanceLowFacts{
				RecipientUserID: userID, WorkspaceID: workspaceID, Month: period, Left: left, Limit: limit,
			})
		})
		if err != nil {
			return err
		}
	}
	return nil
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
