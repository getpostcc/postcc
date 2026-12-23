package publishingrhythm

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
)

// ErrPauseTooLong reports a pause that would leave the streak waiting for
// more than MaxPauseWeeks in a row.
var ErrPauseTooLong = errors.New("a streak can stay paused for 4 weeks at most")

// Rhythm is a Workspace's weekly goal, this week's progress and its streak.
type Rhythm struct {
	// Goal is the number of posts meant to go out each week; zero when unset.
	Goal int
	// WeekStart and WeekEnd are the first and last day of the current week.
	WeekStart time.Time
	WeekEnd   time.Time
	// Published counts posts that reached at least one destination this week.
	Published int
	// Scheduled counts posts still waiting to go out this week.
	Scheduled int
	// StreakWeeks is the unbroken run of weeks with a post sent.
	StreakWeeks int
	State       State
	// PausedUntil is the last day of the pause in force: one that covers this
	// week, or begins next week when this week already has a post. Else zero.
	PausedUntil time.Time
}

// sentAt is when a post went out, the same recorded time published views use.
const sentAt = "COALESCE(p.actual_run_at, p.scheduled_at, p.updated_at, p.created_at)"

// sent holds for a post that reached at least one destination, whatever
// happened to the others and however many tries it took.
const sent = "EXISTS (SELECT 1 FROM renditions r WHERE r.publication_id = p.id AND r.status = 'published')"

// Location returns the Workspace's time zone, or UTC when it is unset or unknown.
func Location(workspace models.Workspace) *time.Location {
	if workspace.Timezone == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(workspace.Timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

type weekRecord struct {
	current   time.Time
	published Weeks
	paused    Weeks
}

func loadWeeks(ctx context.Context, db bun.IDB, workspace models.Workspace, now time.Time) (weekRecord, error) {
	loc := Location(workspace)
	current := WeekOf(Day(now, loc), workspace.WeekStart)
	since := current.AddDate(0, 0, -7*streakLookbackWeeks)

	var sentDays []string
	err := db.NewRaw(`
		SELECT DISTINCT to_char(`+sentAt+` AT TIME ZONE ?, 'YYYY-MM-DD')
		FROM publications p
		WHERE p.workspace_id = ? AND `+sentAt+` >= ? AND `+sent,
		loc.String(), workspace.ID, since,
	).Scan(ctx, &sentDays)
	if err != nil {
		return weekRecord{}, err
	}
	days := make([]time.Time, 0, len(sentDays))
	for _, value := range sentDays {
		day, parseErr := time.Parse(time.DateOnly, value)
		if parseErr != nil {
			return weekRecord{}, parseErr
		}
		days = append(days, day)
	}

	var pauses []models.WorkspaceStreakPause
	if err := db.NewSelect().Model(&pauses).Where("workspace_id = ? AND week_start >= ?", workspace.ID, since).Scan(ctx); err != nil {
		return weekRecord{}, err
	}
	pausedDays := make([]time.Time, 0, len(pauses))
	for _, pause := range pauses {
		pausedDays = append(pausedDays, Day(pause.WeekStart, time.UTC))
	}
	return weekRecord{
		current:   current,
		published: WeeksOf(days, workspace.WeekStart),
		paused:    WeeksOf(pausedDays, workspace.WeekStart),
	}, nil
}

// Load reads the Workspace's rhythm as it stands at now.
func Load(ctx context.Context, db bun.IDB, workspace models.Workspace, now time.Time) (Rhythm, error) {
	record, err := loadWeeks(ctx, db, workspace, now)
	if err != nil {
		return Rhythm{}, err
	}
	loc := Location(workspace)
	year, month, day := record.current.Date()
	from := time.Date(year, month, day, 0, 0, 0, 0, loc)
	to := time.Date(year, month, day+7, 0, 0, 0, 0, loc)

	var published, scheduled int
	err = db.NewRaw(`
		SELECT
			(SELECT count(*) FROM publications p
				WHERE p.workspace_id = ? AND `+sent+` AND `+sentAt+` >= ? AND `+sentAt+` < ?),
			(SELECT count(*) FROM publications p
				WHERE p.workspace_id = ? AND p.status IN (?) AND NOT `+sent+`
				AND p.scheduled_at >= ? AND p.scheduled_at < ?)`,
		workspace.ID, from, to,
		workspace.ID, bun.List([]string{models.PublicationStatusScheduled, models.PublicationStatusPublishing}), from, to,
	).Scan(ctx, &published, &scheduled)
	if err != nil {
		return Rhythm{}, err
	}

	var goal models.WorkspaceWeeklyGoal
	err = db.NewSelect().Model(&goal).Where("workspace_id = ?", workspace.ID).Scan(ctx)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Rhythm{}, err
	}

	state := CurrentState(record.current, record.published, record.paused, scheduled)
	return Rhythm{
		Goal:        goal.Posts,
		WeekStart:   record.current,
		WeekEnd:     record.current.AddDate(0, 0, 6),
		Published:   published,
		Scheduled:   scheduled,
		StreakWeeks: Streak(record.current, record.published, record.paused),
		State:       state,
		PausedUntil: PausedUntil(PauseStart(record.current, record.published), record.paused),
	}, nil
}

// SetGoal stores the number of posts the Workspace means to send each week.
// Zero removes the goal.
func SetGoal(ctx context.Context, db bun.IDB, workspaceID, userID string, posts int, now time.Time) error {
	if posts == 0 {
		_, err := db.NewDelete().Model((*models.WorkspaceWeeklyGoal)(nil)).Where("workspace_id = ?", workspaceID).Exec(ctx)
		return err
	}
	goal := models.WorkspaceWeeklyGoal{WorkspaceID: workspaceID, Posts: posts, UpdatedBy: userID, CreatedAt: now, UpdatedAt: now}
	_, err := db.NewInsert().Model(&goal).
		On("CONFLICT (workspace_id) DO UPDATE").
		Set("posts = EXCLUDED.posts").
		Set("updated_by = EXCLUDED.updated_by").
		Set("updated_at = EXCLUDED.updated_at").
		Exec(ctx)
	return err
}

// HasBusyWeek reports whether the organization ever sent the given number of
// posts within seven days, across all of its Workspaces.
func HasBusyWeek(ctx context.Context, db bun.IDB, organizationID string, posts int) (bool, error) {
	var busy bool
	err := db.NewRaw(`
		SELECT EXISTS (
			SELECT 1 FROM (
				SELECT `+sentAt+` AS at, lag(`+sentAt+`, ?) OVER (ORDER BY `+sentAt+`) AS earlier
				FROM publications p
				JOIN workspaces w ON w.id = p.workspace_id
				WHERE w.organization_id = ? AND `+sent+`
			) run
			WHERE run.at - run.earlier <= interval '7 days'
		)`, posts-1, organizationID,
	).Scan(ctx, &busy)
	return busy, err
}

// Pause makes the streak wait for the given number of weeks, starting with
// the current one, or the next when the current week already has a post. It
// replaces any pause still ahead; zero resumes at once. Weeks already paused
// without a post count toward MaxPauseWeeks.
func Pause(ctx context.Context, db *bun.DB, workspace models.Workspace, weeks int, now time.Time) error {
	return db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		// Serializes pauses of one Workspace so two requests cannot both fit under the limit.
		if _, err := tx.NewSelect().Model((*models.Workspace)(nil)).Column("id").Where("id = ?", workspace.ID).For("UPDATE").Exec(ctx); err != nil {
			return err
		}
		record, err := loadWeeks(ctx, tx, workspace, now)
		if err != nil {
			return err
		}
		if _, err := tx.NewDelete().Model((*models.WorkspaceStreakPause)(nil)).
			Where("workspace_id = ? AND week_start >= ?", workspace.ID, record.current).Exec(ctx); err != nil {
			return err
		}
		if weeks == 0 {
			return nil
		}
		start := PauseStart(record.current, record.published)
		if PausedBefore(start, record.published, record.paused)+weeks > MaxPauseWeeks {
			return ErrPauseTooLong
		}
		pauses := make([]models.WorkspaceStreakPause, 0, weeks)
		for i := range weeks {
			pauses = append(pauses, models.WorkspaceStreakPause{
				WorkspaceID: workspace.ID, WeekStart: start.AddDate(0, 0, 7*i), CreatedAt: now,
			})
		}
		_, err = tx.NewInsert().Model(&pauses).Exec(ctx)
		return err
	})
}
