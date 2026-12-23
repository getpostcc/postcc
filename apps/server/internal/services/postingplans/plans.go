// Package postingplans owns posting plans: named weekly posting times that a
// post is queued into, so its time does not have to be picked by hand.
//
// A Workspace always has a default plan: its own posting schedule, stored as
// posting_schedules rows without a plan_id, which the older
// /posting-schedules endpoints still read and write. Further plans are
// posting_plans rows whose times carry their ID. A time either applies to
// every account the post goes to, or to one account; an account with times
// of its own in a plan uses only those.
package postingplans

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
)

const (
	// DefaultPlanID names the Workspace's own posting schedule.
	DefaultPlanID = "default"
	// MaxPlans bounds the named plans of one Workspace.
	MaxPlans = 20
	// MaxTimes bounds the weekly times of one plan, per-account times included.
	MaxTimes = 500
	// MaxNameLength bounds a plan name, in characters.
	MaxNameLength = 80
)

var (
	// ErrNotFound means the plan does not exist in this Workspace.
	ErrNotFound = errors.New("posting plan not found")
	// ErrInvalid wraps every rejected input; its message says what to change.
	ErrInvalid = errors.New("invalid posting plan")
)

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Time is one weekly posting time of a plan, in the Workspace's time zone.
type Time struct {
	ID        string `json:"id"`
	Day       int    `json:"day" doc:"Day of week, 0=Sunday to 6=Saturday"`
	Hour      int    `json:"hour"`
	Minute    int    `json:"minute"`
	AccountID string `json:"account_id,omitempty" doc:"Set when the time applies to this account only"`
	Label     string `json:"label,omitempty"`
	Active    bool   `json:"active"`
}

// Plan is a posting plan with its weekly times, ordered by day and time.
type Plan struct {
	ID       string `json:"id"`
	Name     string `json:"name" doc:"Empty for the default plan, which clients name in their own language"`
	Default  bool   `json:"default"`
	Position int    `json:"position"`
	Times    []Time `json:"times"`
}

// TimeInput is one weekly time on the given days.
type TimeInput struct {
	Days      []int  `json:"days" minItems:"1" maxItems:"7" doc:"Days of week, 0=Sunday to 6=Saturday"`
	Hour      int    `json:"hour" minimum:"0" maximum:"23"`
	Minute    int    `json:"minute" minimum:"0" maximum:"59"`
	AccountID string `json:"account_id,omitempty" doc:"Limit the time to one connected account of the Workspace"`
	Label     string `json:"label,omitempty" maxLength:"40"`
}

// SaveInput creates a plan (empty PlanID) or changes one. Nil fields stay
// as they are; Times replaces every time of the plan.
type SaveInput struct {
	PlanID string
	Name   *string
	Times  *[]TimeInput
}

// List returns the default plan first, then the named plans in order.
func List(ctx context.Context, db bun.IDB, workspaceID string) ([]Plan, error) {
	var named []models.PostingPlan
	if err := db.NewSelect().Model(&named).
		Where("workspace_id = ?", workspaceID).
		Order("position ASC", "created_at ASC", "id ASC").
		Scan(ctx); err != nil {
		return nil, err
	}
	var rows []models.PostingSchedule
	if err := db.NewSelect().Model(&rows).
		Where("workspace_id = ?", workspaceID).
		Scan(ctx); err != nil {
		return nil, err
	}
	byPlan := map[string][]Time{}
	for _, row := range rows {
		byPlan[row.PlanID] = append(byPlan[row.PlanID], timeFromRow(row))
	}
	plans := make([]Plan, 0, len(named)+1)
	plans = append(plans, Plan{ID: DefaultPlanID, Default: true, Times: sortTimes(byPlan[""])})
	for _, plan := range named {
		plans = append(plans, Plan{ID: plan.ID, Name: plan.Name, Position: plan.Position, Times: sortTimes(byPlan[plan.ID])})
	}
	return plans, nil
}

// Get returns one plan of the Workspace.
func Get(ctx context.Context, db bun.IDB, workspaceID, planID string) (Plan, error) {
	plans, err := List(ctx, db, workspaceID)
	if err != nil {
		return Plan{}, err
	}
	for _, plan := range plans {
		if plan.ID == planID {
			return plan, nil
		}
	}
	return Plan{}, ErrNotFound
}

// Save creates or changes a plan in one transaction and returns it.
func Save(ctx context.Context, db *bun.DB, workspaceID string, input SaveInput) (Plan, error) {
	name, err := normalizeName(input)
	if err != nil {
		return Plan{}, err
	}
	planID := input.PlanID
	err = db.RunInTx(ctx, &sql.TxOptions{}, func(ctx context.Context, tx bun.Tx) error {
		// One writer per Workspace at a time keeps the plan count and the
		// name check honest.
		if _, err := tx.ExecContext(ctx, "SELECT 1 FROM workspaces WHERE id = ? FOR UPDATE", workspaceID); err != nil {
			return err
		}
		switch {
		case planID == "":
			planID, err = createPlan(ctx, tx, workspaceID, name)
		case planID != DefaultPlanID:
			err = renamePlan(ctx, tx, workspaceID, planID, name)
		case name != "":
			err = invalid("the default plan keeps its name")
		}
		if err != nil {
			return err
		}
		if input.Times == nil {
			return nil
		}
		return replaceTimes(ctx, tx, workspaceID, planID, *input.Times)
	})
	if err != nil {
		return Plan{}, err
	}
	return Get(ctx, db, workspaceID, planID)
}

// Delete removes a named plan and its times. Posts already scheduled from it
// keep their times.
func Delete(ctx context.Context, db bun.IDB, workspaceID, planID string) error {
	if planID == DefaultPlanID {
		return invalid("the default plan cannot be deleted; save it with no times to empty it")
	}
	result, err := db.NewDelete().Model((*models.PostingPlan)(nil)).
		Where("workspace_id = ? AND id = ?", workspaceID, planID).
		Exec(ctx)
	if err != nil {
		return err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	return nil
}

func normalizeName(input SaveInput) (string, error) {
	if input.Name == nil {
		if input.PlanID == "" {
			return "", invalid("give the plan a name")
		}
		return "", nil
	}
	name := strings.Join(strings.Fields(*input.Name), " ")
	if name == "" && input.PlanID != DefaultPlanID {
		return "", invalid("give the plan a name")
	}
	if utf8.RuneCountInString(name) > MaxNameLength {
		return "", invalid("keep the plan name within %d characters", MaxNameLength)
	}
	return name, nil
}

func createPlan(ctx context.Context, tx bun.Tx, workspaceID, name string) (string, error) {
	count, err := tx.NewSelect().Model((*models.PostingPlan)(nil)).Where("workspace_id = ?", workspaceID).Count(ctx)
	if err != nil {
		return "", err
	}
	if count >= MaxPlans {
		return "", invalid("a workspace can have up to %d plans besides the default one", MaxPlans)
	}
	if err := requireFreeName(ctx, tx, workspaceID, "", name); err != nil {
		return "", err
	}
	now := time.Now().UTC()
	plan := models.PostingPlan{ID: uuid.NewString(), WorkspaceID: workspaceID, Name: name, Position: int(count), CreatedAt: now, UpdatedAt: now}
	if _, err := tx.NewInsert().Model(&plan).Exec(ctx); err != nil {
		return "", err
	}
	return plan.ID, nil
}

func renamePlan(ctx context.Context, tx bun.Tx, workspaceID, planID, name string) error {
	exists, err := tx.NewSelect().Model((*models.PostingPlan)(nil)).Where("workspace_id = ? AND id = ?", workspaceID, planID).Exists(ctx)
	if err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	query := tx.NewUpdate().Model((*models.PostingPlan)(nil)).Set("updated_at = ?", time.Now().UTC())
	if name != "" {
		if err := requireFreeName(ctx, tx, workspaceID, planID, name); err != nil {
			return err
		}
		query = query.Set("name = ?", name)
	}
	_, err = query.Where("id = ?", planID).Exec(ctx)
	return err
}

func requireFreeName(ctx context.Context, tx bun.Tx, workspaceID, planID, name string) error {
	taken, err := tx.NewSelect().Model((*models.PostingPlan)(nil)).
		Where("workspace_id = ? AND lower(name) = lower(?) AND id <> ?", workspaceID, name, planID).
		Exists(ctx)
	if err != nil {
		return err
	}
	if taken {
		return invalid("another plan is already called %q", name)
	}
	return nil
}

func replaceTimes(ctx context.Context, tx bun.Tx, workspaceID, planID string, inputs []TimeInput) error {
	rows, err := timeRows(workspaceID, planID, inputs)
	if err != nil {
		return err
	}
	if err := requireWorkspaceAccounts(ctx, tx, workspaceID, rows); err != nil {
		return err
	}
	remove := tx.NewDelete().Model((*models.PostingSchedule)(nil)).Where("workspace_id = ?", workspaceID)
	if planID == DefaultPlanID {
		remove = remove.Where("plan_id IS NULL")
	} else {
		remove = remove.Where("plan_id = ?", planID)
	}
	if _, err := remove.Exec(ctx); err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	_, err = tx.NewInsert().Model(&rows).Exec(ctx)
	return err
}

// timeRows expands the inputs into one row per day, dropping repeats.
func timeRows(workspaceID, planID string, inputs []TimeInput) ([]models.PostingSchedule, error) {
	storedPlan := planID
	if planID == DefaultPlanID {
		storedPlan = ""
	}
	type key struct {
		day, hour, minute int
		account           string
	}
	seen := map[key]bool{}
	now := time.Now().UTC()
	rows := []models.PostingSchedule{}
	for _, input := range inputs {
		if input.Hour < 0 || input.Hour > 23 || input.Minute < 0 || input.Minute > 59 {
			return nil, invalid("times run from 00:00 to 23:59")
		}
		if len(input.Days) == 0 {
			return nil, invalid("choose at least one day for %02d:%02d", input.Hour, input.Minute)
		}
		for _, day := range input.Days {
			if day < 0 || day > 6 {
				return nil, invalid("days run from 0 (Sunday) to 6 (Saturday)")
			}
			k := key{day, input.Hour, input.Minute, strings.TrimSpace(input.AccountID)}
			if seen[k] {
				continue
			}
			seen[k] = true
			rows = append(rows, models.PostingSchedule{
				ID: uuid.NewString(), WorkspaceID: workspaceID, PlanID: storedPlan, SocialAccountID: k.account,
				DayOfWeek: day, UTCHour: input.Hour, UTCMinute: input.Minute,
				Label: strings.TrimSpace(input.Label), IsActive: true, CreatedAt: now,
			})
		}
	}
	if len(rows) > MaxTimes {
		return nil, invalid("a plan can hold up to %d weekly times", MaxTimes)
	}
	return rows, nil
}

func requireWorkspaceAccounts(ctx context.Context, tx bun.Tx, workspaceID string, rows []models.PostingSchedule) error {
	ids := map[string]bool{}
	for _, row := range rows {
		if row.SocialAccountID != "" {
			ids[row.SocialAccountID] = true
		}
	}
	if len(ids) == 0 {
		return nil
	}
	list := make([]string, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	count, err := tx.NewSelect().Model((*models.SocialAccount)(nil)).
		Where("workspace_id = ? AND id IN (?)", workspaceID, bun.List(list)).
		Count(ctx)
	if err != nil {
		return err
	}
	if count != int64(len(list)) {
		return invalid("every account_id must be an account connected to this workspace")
	}
	return nil
}

func timeFromRow(row models.PostingSchedule) Time {
	return Time{
		ID: row.ID, Day: row.DayOfWeek, Hour: row.UTCHour, Minute: row.UTCMinute,
		AccountID: row.SocialAccountID, Label: row.Label, Active: row.IsActive,
	}
}

func sortTimes(times []Time) []Time {
	if times == nil {
		return []Time{}
	}
	sort.SliceStable(times, func(i, j int) bool {
		a, b := times[i], times[j]
		if a.Day != b.Day {
			return a.Day < b.Day
		}
		if a.Hour != b.Hour {
			return a.Hour < b.Hour
		}
		if a.Minute != b.Minute {
			return a.Minute < b.Minute
		}
		return a.AccountID < b.AccountID
	})
	return times
}
