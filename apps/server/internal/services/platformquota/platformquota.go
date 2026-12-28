// Package platformquota counts what the whole instance uses of the daily quota
// a platform gives its app, and says when work that can wait has to.
//
// YouTube gives one app 10,000 units a day for everything except uploading
// videos and searching, which have limits of their own. Comments, results and
// adding covers, captions and playlist entries share those units. A caption
// file alone costs 400, so adding extras stops at four fifths of the day and
// goes on after YouTube's midnight.
package platformquota

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"
	_ "time/tzdata" // Pacific time must resolve on hosts without a zoneinfo database.

	"github.com/uptrace/bun"
)

const (
	youTube = "youtube"
	// DefaultYouTubeUnits is what Google gives an app that did not ask for more.
	DefaultYouTubeUnits = 10_000
	// afterReset leaves the clocks a little room.
	afterReset = 5 * time.Minute
)

var (
	// youTubeUnits is nil until somebody sets it: then the default holds.
	youTubeUnits atomic.Pointer[int64]
	pacific      = mustLoad("America/Los_Angeles")
)

func unitsADay() int64 {
	if units := youTubeUnits.Load(); units != nil {
		return max(*units, 0)
	}
	return DefaultYouTubeUnits
}

func mustLoad(name string) *time.Location {
	zone, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return zone
}

// SetYouTubeUnits says how many units a day Google gives this instance's app.
// Zero or less means that nothing has to wait. Call it once at startup.
func SetYouTubeUnits(units int) { youTubeUnits.Store(new(int64(units))) }

// CountYouTube adds what one request cost to the current day.
func CountYouTube(ctx context.Context, db bun.IDB, units int, now time.Time) error {
	return record(ctx, db, "platform_quota_days.used + EXCLUDED.used", int64(units), now)
}

// MarkYouTubeSpent notes that YouTube itself said the day's quota is used up.
func MarkYouTubeSpent(ctx context.Context, db bun.IDB, now time.Time) error {
	return record(ctx, db, "greatest(platform_quota_days.used, EXCLUDED.used)", unitsADay(), now)
}

func record(ctx context.Context, db bun.IDB, merge string, units int64, now time.Time) error {
	_, err := db.NewRaw(`INSERT INTO platform_quota_days (platform, day, used) VALUES (?, ?, ?)
		ON CONFLICT (platform, day) DO UPDATE SET used = ?`, youTube, day(now), units, bun.Safe(merge)).Exec(ctx)
	if err != nil {
		return fmt.Errorf("counting the YouTube quota: %w", err)
	}
	return nil
}

// ExtrasWaitUntil says when covers, captions and playlist entries can be added
// to published videos again. It is zero while the day has room for them.
func ExtrasWaitUntil(ctx context.Context, db bun.IDB, now time.Time) (time.Time, error) {
	units := unitsADay()
	if units == 0 {
		return time.Time{}, nil
	}
	var used int64
	if err := db.NewRaw("SELECT coalesce(max(used), 0) FROM platform_quota_days WHERE platform = ? AND day = ?", youTube, day(now)).
		Scan(ctx, &used); err != nil {
		return time.Time{}, fmt.Errorf("reading the YouTube quota: %w", err)
	}
	if used*5 < units*4 {
		return time.Time{}, nil
	}
	return ExtrasGoOn(now), nil
}

// ExtrasGoOn is when work that waits for YouTube's next day starts again.
func ExtrasGoOn(now time.Time) time.Time { return NextYouTubeDay(now).Add(afterReset) }

// NextYouTubeDay is when YouTube starts to count anew.
func NextYouTubeDay(now time.Time) time.Time {
	year, month, date := now.In(pacific).Date()
	return time.Date(year, month, date+1, 0, 0, 0, 0, pacific).UTC()
}

func day(now time.Time) string { return now.In(pacific).Format(time.DateOnly) }
