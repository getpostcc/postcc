package reconnectwait

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/notifications"
	"github.com/uptrace/bun"
)

// Recorder stores a notice. The notification service ignores one it has seen.
type Recorder interface {
	RecordWithDB(context.Context, bun.IDB, notifications.Outcome) error
}

// remindAfter is how long the oldest post of an account has waited when its
// people hear about it again.
var remindAfter = []struct {
	stage string
	after time.Duration
}{
	{notifications.WaitLastDay, Limit - 24*time.Hour},
	{notifications.WaitStill, 3 * 24 * time.Hour},
	{notifications.WaitStarted, 0},
}

// Remind asks people to reconnect the accounts posts wait for: when the wait
// starts, after three days and a day before it ends. Each is said once for a
// break, however many posts wait.
// It also asks the authors of late posts whether those should still go out.
func Remind(ctx context.Context, db *bun.DB, recorder Recorder, now time.Time) error {
	return errors.Join(remindOfAccounts(ctx, db, recorder, now), askAuthors(ctx, db, recorder))
}

func remindOfAccounts(ctx context.Context, db *bun.DB, recorder Recorder, now time.Time) error {
	var rows []struct {
		AccountID string    `bun:"account_id"`
		AuthorID  string    `bun:"author_id"`
		Since     time.Time `bun:"since"`
	}
	if err := waiting(db).
		ColumnExpr("account.id AS account_id, publication.created_by AS author_id, MIN(rendition.reconnect_wait_at) AS since").
		GroupExpr("account.id, publication.created_by").OrderExpr("since ASC, account_id ASC, author_id ASC").
		Scan(ctx, &rows); err != nil {
		return fmt.Errorf("loading the accounts posts wait for: %w", err)
	}
	var failed error
	since, authors := map[string]time.Time{}, map[string][]string{}
	order := make([]string, 0, len(rows))
	for _, row := range rows {
		if _, seen := since[row.AccountID]; !seen {
			since[row.AccountID] = row.Since
			order = append(order, row.AccountID)
		}
		authors[row.AccountID] = append(authors[row.AccountID], row.AuthorID)
	}
	for _, accountID := range order {
		if err := remind(ctx, db, recorder, accountID, authors[accountID], since[accountID], now); err != nil {
			failed = errors.Join(failed, fmt.Errorf("account %s: %w", accountID, err))
		}
	}
	return failed
}

func remind(ctx context.Context, db *bun.DB, recorder Recorder, accountID string, authors []string, since, now time.Time) error {
	var account models.SocialAccount
	if err := db.NewSelect().Model(&account).Where("id = ?", accountID).Scan(ctx); err != nil {
		return err
	}
	people, err := notifications.AccountCredentialFailureRecipients(ctx, db, &account)
	if err != nil {
		return err
	}
	stage := ""
	for _, step := range remindAfter {
		if !now.Before(since.Add(step.after)) {
			stage = step.stage
			break
		}
	}
	if stage == "" {
		return nil
	}
	// Those who can reconnect the account got an email about the break itself
	// moments before the first post waits.
	emailed := len(people)
	for _, author := range authors {
		if author != "" && !slices.Contains(people, author) {
			people = append(people, author)
		}
	}
	return db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		for index, person := range people {
			outcome, err := notifications.NewReconnectWaitOutcome(notifications.ReconnectWaitFacts{
				RecipientUserID: person, WorkspaceID: account.WorkspaceID, AccountID: account.ID,
				AccountLabel: notifications.AccountLabel(account), Provider: account.Platform, Generation: account.CredentialFailureGeneration,
				Stage: stage, Until: Until(since), InAppOnly: stage == notifications.WaitStarted && index < emailed,
			})
			if err != nil {
				return err
			}
			if err := recorder.RecordWithDB(ctx, tx, outcome); err != nil {
				return err
			}
		}
		return nil
	})
}

// askAuthors asks each author once about all the posts one reconnection was too
// late for.
func askAuthors(ctx context.Context, db *bun.DB, recorder Recorder) error {
	var rows []struct {
		AccountID     string    `bun:"account_id"`
		AuthorID      string    `bun:"author_id"`
		AskedAt       time.Time `bun:"asked_at"`
		Posts         int       `bun:"posts"`
		PublicationID string    `bun:"publication_id"`
	}
	if err := destinations(db).
		ColumnExpr("account.id AS account_id, publication.created_by AS author_id, rendition.reconnect_ask_at AS asked_at").
		ColumnExpr("COUNT(DISTINCT publication.id) AS posts, MIN(publication.id) AS publication_id").
		Where("rendition.reconnect_ask_at IS NOT NULL AND COALESCE(publication.created_by, '') <> ''").
		GroupExpr("account.id, publication.created_by, rendition.reconnect_ask_at").
		OrderExpr("asked_at ASC, account_id ASC, author_id ASC").
		Scan(ctx, &rows); err != nil {
		return fmt.Errorf("loading the posts authors are asked about: %w", err)
	}
	var failed error
	for _, row := range rows {
		var account models.SocialAccount
		if err := db.NewSelect().Model(&account).Where("id = ?", row.AccountID).Scan(ctx); err != nil {
			failed = errors.Join(failed, fmt.Errorf("account %s: %w", row.AccountID, err))
			continue
		}
		outcome, err := notifications.NewLatePostsOutcome(notifications.LatePostsFacts{
			RecipientUserID: row.AuthorID, WorkspaceID: account.WorkspaceID, AccountID: account.ID,
			AccountLabel: notifications.AccountLabel(account), Provider: account.Platform,
			PublicationID: row.PublicationID, Posts: row.Posts, AskedAt: row.AskedAt, Until: Until(row.AskedAt),
		})
		if err == nil {
			err = db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error { return recorder.RecordWithDB(ctx, tx, outcome) })
		}
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("author of post %s: %w", row.PublicationID, err))
		}
	}
	return failed
}
