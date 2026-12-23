package postingplans

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
)

const (
	// MaxPlacements bounds how many posts one request places.
	MaxPlacements = 20
	// HorizonDays bounds how far ahead a free time is looked for.
	HorizonDays = 92
	// MaxAccounts bounds the accounts of one post.
	MaxAccounts = 100
)

// ErrNoFreeTime means no free time was found within HorizonDays.
var ErrNoFreeTime = errors.New("no free time in this plan within the next three months")

// customaryTimes stand in when the default plan has no times yet, so a first
// post can still be queued: every day at 08:00, 12:00 and 18:00.
var customaryTimes = [][2]int{{8, 0}, {12, 0}, {18, 0}}

// PlaceInput asks for the next free times of a plan for the accounts of a
// post, or of Count posts in a row.
type PlaceInput struct {
	WorkspaceID string
	PlanID      string
	AccountIDs  []string
	Count       int
	// After is the earliest moment a time may start, normally now.
	After    time.Time
	Location *time.Location
	// DelayMinutes is the Workspace's random publishing delay (±N minutes).
	// A time is free only when it cannot run before After or overlap
	// another post's delay window.
	DelayMinutes int
	// ExcludePublicationID leaves the post being placed out of the busy
	// times, so placing it again can keep its current time.
	ExcludePublicationID string
}

// DestinationTime is the time of one account.
type DestinationTime struct {
	AccountID string    `json:"account_id"`
	At        time.Time `json:"at"`
}

// Placement is the time of one post: At for the post, and one time per
// account. Accounts that share At need no time of their own.
type Placement struct {
	At           time.Time         `json:"at"`
	Destinations []DestinationTime `json:"destinations"`
}

// SameTime reports whether every account posts at At.
func (p Placement) SameTime() bool {
	for _, destination := range p.Destinations {
		if !destination.At.Equal(p.At) {
			return false
		}
	}
	return true
}

// PlaceResult holds the placements in order, earliest first. Customary is
// set when the default plan had no times and customaryTimes were used.
type PlaceResult struct {
	Placements []Placement
	Customary  bool
}

type busyTime struct {
	at    time.Time
	delay int
}

// Place finds the next free times without changing anything. A post goes
// out at the same moment on all its accounts when they share the plan's
// times; accounts with times of their own get their own next free time.
// Each account's posts already scheduled, and the earlier placements of
// this request, make a time busy for that account only.
func Place(ctx context.Context, db bun.IDB, input PlaceInput) (PlaceResult, error) {
	if err := validatePlaceInput(input); err != nil {
		return PlaceResult{}, err
	}
	plan, err := Get(ctx, db, input.WorkspaceID, input.PlanID)
	if err != nil {
		return PlaceResult{}, err
	}
	if err := requireAccounts(ctx, db, input.WorkspaceID, input.AccountIDs); err != nil {
		return PlaceResult{}, err
	}
	busy, err := loadBusyTimes(ctx, db, input)
	if err != nil {
		return PlaceResult{}, err
	}
	times, together, customary, err := effectiveTimes(plan, input.AccountIDs)
	if err != nil {
		return PlaceResult{}, err
	}
	placer := placer{input: input, busy: busy, times: times, together: together}
	result := PlaceResult{Customary: customary}
	for range input.Count {
		placement, err := placer.next()
		if err != nil {
			return PlaceResult{}, err
		}
		result.Placements = append(result.Placements, placement)
	}
	return result, nil
}

func validatePlaceInput(input PlaceInput) error {
	if input.Count < 1 || input.Count > MaxPlacements {
		return invalid("place between 1 and %d posts at a time", MaxPlacements)
	}
	if len(input.AccountIDs) == 0 {
		return invalid("choose at least one account")
	}
	if len(input.AccountIDs) > MaxAccounts {
		return invalid("a post can go to up to %d accounts", MaxAccounts)
	}
	seen := map[string]bool{}
	for _, id := range input.AccountIDs {
		if id == "" || seen[id] {
			return invalid("list each account once")
		}
		seen[id] = true
	}
	if input.Location == nil {
		return invalid("the workspace needs a time zone")
	}
	return nil
}

func requireAccounts(ctx context.Context, db bun.IDB, workspaceID string, accountIDs []string) error {
	count, err := db.NewSelect().Model((*models.SocialAccount)(nil)).
		Where("workspace_id = ? AND id IN (?)", workspaceID, bun.List(accountIDs)).
		Count(ctx)
	if err != nil {
		return err
	}
	if count != int64(len(accountIDs)) {
		return invalid("every account must be connected to this workspace")
	}
	return nil
}

// effectiveTimes gives each account its own active times when it has any,
// otherwise the plan's shared ones. together is set when every account uses
// the shared times, so a post can go out on all of them at once.
func effectiveTimes(plan Plan, accountIDs []string) (times map[string][]Time, together, customary bool, err error) {
	shared := []Time{}
	own := map[string][]Time{}
	for _, slot := range plan.Times {
		if !slot.Active {
			continue
		}
		if slot.AccountID == "" {
			shared = append(shared, slot)
		} else {
			own[slot.AccountID] = append(own[slot.AccountID], slot)
		}
	}
	if plan.Default && len(plan.Times) == 0 {
		customary = true
		for day := range 7 {
			for _, at := range customaryTimes {
				shared = append(shared, Time{Day: day, Hour: at[0], Minute: at[1], Active: true})
			}
		}
	}
	times = map[string][]Time{}
	together = true
	for _, id := range accountIDs {
		times[id] = own[id]
		if len(times[id]) == 0 {
			times[id] = shared
		} else {
			together = false
		}
		if len(times[id]) == 0 {
			return nil, false, false, invalid("this plan has no posting times for one of the accounts; add times that apply to every account, or to that account")
		}
	}
	return times, together, customary, nil
}

func loadBusyTimes(ctx context.Context, db bun.IDB, input PlaceInput) (map[string][]busyTime, error) {
	var rows []struct {
		AccountID string    `bun:"social_account_id"`
		At        time.Time `bun:"at"`
		Delay     int       `bun:"delay"`
		Explicit  bool      `bun:"explicit"`
	}
	from := input.After.Add(-time.Duration(2*max(input.DelayMinutes, 0)+60) * time.Minute)
	err := db.NewSelect().
		TableExpr("renditions AS r").
		Join("JOIN publications AS p ON p.id = r.publication_id").
		ColumnExpr("r.social_account_id").
		ColumnExpr("COALESCE(r.schedule_override, p.scheduled_at) AS at").
		ColumnExpr("p.random_delay_minutes AS delay").
		ColumnExpr("p.random_delay_explicit AS explicit").
		Where("p.workspace_id = ?", input.WorkspaceID).
		Where("p.status = ?", models.PublicationStatusScheduled).
		Where("r.status = ?", models.RenditionStatusScheduled).
		Where("r.social_account_id IN (?)", bun.List(input.AccountIDs)).
		Where("p.id <> ?", input.ExcludePublicationID).
		Where("COALESCE(r.schedule_override, p.scheduled_at) >= ?", from.UTC()).
		Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	busy := map[string][]busyTime{}
	for _, row := range rows {
		delay := input.DelayMinutes
		if row.Explicit {
			delay = row.Delay
		}
		busy[row.AccountID] = append(busy[row.AccountID], busyTime{at: row.At, delay: delay})
	}
	return busy, nil
}

type placer struct {
	input    PlaceInput
	busy     map[string][]busyTime
	times    map[string][]Time
	together bool
}

func (p *placer) next() (Placement, error) {
	accounts := p.input.AccountIDs
	if p.together {
		at, ok := p.firstFree(p.times[accounts[0]], accounts)
		if !ok {
			return Placement{}, ErrNoFreeTime
		}
		return p.reserve(map[string]time.Time{}, at), nil
	}
	own := map[string]time.Time{}
	for _, account := range accounts {
		at, ok := p.firstFree(p.times[account], []string{account})
		if !ok {
			return Placement{}, ErrNoFreeTime
		}
		own[account] = at
	}
	return p.reserve(own, time.Time{}), nil
}

// reserve records the times as busy and returns the placement. A zero
// common time means each account has its own entry in own.
func (p *placer) reserve(own map[string]time.Time, common time.Time) Placement {
	placement := Placement{}
	for _, account := range p.input.AccountIDs {
		at := common
		if at.IsZero() {
			at = own[account]
		}
		p.busy[account] = append(p.busy[account], busyTime{at: at, delay: p.input.DelayMinutes})
		placement.Destinations = append(placement.Destinations, DestinationTime{AccountID: account, At: at.UTC()})
		if placement.At.IsZero() || at.Before(placement.At) {
			placement.At = at.UTC()
		}
	}
	return placement
}

// firstFree walks the weekly times day by day and returns the first one
// free for every given account.
func (p *placer) firstFree(times []Time, accounts []string) (time.Time, bool) {
	loc := p.input.Location
	after := p.input.After.In(loc)
	lead := time.Duration(max(p.input.DelayMinutes, 0)) * time.Minute
	for offset := range HorizonDays {
		day := time.Date(after.Year(), after.Month(), after.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, offset)
		candidates := []time.Time{}
		for _, slot := range times {
			if slot.Day != int(day.Weekday()) {
				continue
			}
			at := time.Date(day.Year(), day.Month(), day.Day(), slot.Hour, slot.Minute, 0, 0, loc)
			if at.Add(-lead).After(after) {
				candidates = append(candidates, at)
			}
		}
		sort.Slice(candidates, func(i, j int) bool { return candidates[i].Before(candidates[j]) })
		for _, at := range candidates {
			if p.freeFor(at, accounts) {
				return at, true
			}
		}
	}
	return time.Time{}, false
}

func (p *placer) freeFor(at time.Time, accounts []string) bool {
	for _, account := range accounts {
		for _, taken := range p.busy[account] {
			if taken.at.UTC().Truncate(time.Minute).Equal(at.UTC().Truncate(time.Minute)) {
				return false
			}
			window := time.Duration(max(taken.delay, 0)+max(p.input.DelayMinutes, 0)) * time.Minute
			gap := taken.at.Sub(at)
			if gap < 0 {
				gap = -gap
			}
			if window > 0 && gap < window {
				return false
			}
		}
	}
	return true
}
