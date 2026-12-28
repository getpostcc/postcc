// Package milestones notes the first time a person reaches each step from
// signing up to a published post, and with which client (PostCC). The operator
// sees weekly totals. The phone apps carry no analytics of their own, because
// the server knows all five steps.
//
// Call it after the step is committed. It never fails or holds up what the
// person was doing: a step that cannot be noted is logged and left out.
package milestones

import (
	"context"
	"log"
	"time"

	"github.com/openpost/backend/internal/appclient"
	"github.com/uptrace/bun"
)

// Step is one of the steps that are noted.
type Step string

const (
	SignedUp         Step = "signed_up"
	ConnectedAccount Step = "connected_account"
	WrotePost        Step = "wrote_post"
	StartedTrial     Step = "started_trial"
	Published        Step = "published"
)

const writeTimeout = 5 * time.Second

// Reach notes that a person reached a step now. Only the first time counts. The
// client is the one Expect noted, or else the one that sent the request.
func Reach(ctx context.Context, db bun.IDB, userID string, step Step) {
	note(ctx, db, userID, step, time.Now().UTC(), "reached_at = EXCLUDED.reached_at")
}

// Expect notes the client with which a person asked for a step that a job or a
// payment provider finishes later.
func Expect(ctx context.Context, db bun.IDB, userID string, step Step) {
	note(ctx, db, userID, step, time.Time{}, "client = EXCLUDED.client, app_version = EXCLUDED.app_version")
}

func note(ctx context.Context, db bun.IDB, userID string, step Step, reachedAt time.Time, update string) {
	if db == nil || userID == "" {
		return
	}
	// The step is done, whether or not the client still waits for the answer.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	defer cancel()
	client := appclient.FromContext(ctx)
	if _, err := db.NewRaw(`
		INSERT INTO user_milestones (user_id, step, client, app_version, reached_at)
		SELECT id, ?, ?, ?, ? FROM users WHERE id = ?
		ON CONFLICT (user_id, step) DO UPDATE SET ? WHERE user_milestones.reached_at IS NULL`,
		string(step), client.Platform, client.Version, bun.NullTime{Time: reachedAt}, userID, bun.Safe(update),
	).Exec(ctx); err != nil {
		log.Printf("Failed to note the step %s: %v", step, err)
	}
}

// Cohort is the people who signed up in one week with one client, and how many
// of them reached each later step since. Deleted accounts are not in it.
type Cohort struct {
	Week             time.Time `bun:"week"`
	Client           string    `bun:"client"`
	SignedUp         int       `bun:"signed_up"`
	ConnectedAccount int       `bun:"connected_account"`
	WrotePost        int       `bun:"wrote_post"`
	StartedTrial     int       `bun:"started_trial"`
	Published        int       `bun:"published"`
}

// Weekly returns the cohorts of the given number of weeks, newest first. A week
// starts on Monday, UTC, and the running one counts as a week.
func Weekly(ctx context.Context, db bun.IDB, weeks int, now time.Time) ([]Cohort, error) {
	today := now.UTC().Truncate(24 * time.Hour)
	since := today.AddDate(0, 0, -(int(today.Weekday())+6)%7-7*(weeks-1))
	cohorts := []Cohort{}
	err := db.NewRaw(`
		SELECT date_trunc('week', start.reached_at, 'UTC') AS week,
			start.client,
			count(DISTINCT start.user_id) AS signed_up,
			count(*) FILTER (WHERE later.step = ?) AS connected_account,
			count(*) FILTER (WHERE later.step = ?) AS wrote_post,
			count(*) FILTER (WHERE later.step = ?) AS started_trial,
			count(*) FILTER (WHERE later.step = ?) AS published
		FROM user_milestones start
		LEFT JOIN user_milestones later ON later.user_id = start.user_id AND later.reached_at IS NOT NULL
		WHERE start.step = ? AND start.reached_at >= ?
		GROUP BY 1, 2
		ORDER BY 1 DESC, 2`,
		string(ConnectedAccount), string(WrotePost), string(StartedTrial), string(Published), string(SignedUp), since,
	).Scan(ctx, &cohorts)
	return cohorts, err
}
