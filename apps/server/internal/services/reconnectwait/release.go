package reconnectwait

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/openpost/backend/internal/jobregistry"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/organizationguard"
	"github.com/openpost/backend/internal/services/providerreadiness"
	"github.com/openpost/backend/internal/services/publicationauth"
	"github.com/openpost/backend/internal/services/publishrecovery"
	"github.com/uptrace/bun"
)

// waitingRow is a destination whose account works again.
type waitingRow struct {
	WorkspaceID   string    `bun:"workspace_id"`
	AccountID     string    `bun:"account_id"`
	PublicationID string    `bun:"publication_id"`
	RenditionID   string    `bun:"rendition_id"`
	JobID         string    `bun:"job_id"`
	PlannedAt     time.Time `bun:"planned_at"`
}

// Release sends what waited for accounts that work again: the posts of an
// account in their old order, at least five minutes away from each other and
// from everything else it sends. The author of a post that would go out more
// than a day late is asked instead. Without account IDs it looks at all of
// them. One post that cannot be released holds up no other.
func Release(ctx context.Context, db *bun.DB, now time.Time, accountIDs ...string) error {
	now = now.UTC()
	var rows []waitingRow
	query := withJob(waiting(db)).
		ColumnExpr("publication.workspace_id, account.id AS account_id, publication.id AS publication_id").
		ColumnExpr("rendition.id AS rendition_id, job.id AS job_id, receipt.scheduled_at AS planned_at").
		OrderExpr("receipt.scheduled_at ASC, publication.id ASC, rendition.id ASC")
	if len(accountIDs) > 0 {
		query = query.Where("account.id IN (?)", bun.List(accountIDs))
	}
	if err := query.Scan(ctx, &rows); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("loading posts whose account works again: %w", err)
	}
	var failed error
	next, works := map[string]time.Time{}, map[string]bool{}
	for _, row := range rows {
		usable, checked := works[row.AccountID]
		if !checked {
			var err error
			if usable, err = accountWorks(ctx, db, row.AccountID, now); err != nil {
				failed = errors.Join(failed, fmt.Errorf("account %s: %w", row.AccountID, err))
			}
			works[row.AccountID] = usable
		}
		if !usable {
			continue
		}
		if err := releaseNext(ctx, db, row, next, now); err != nil {
			failed = errors.Join(failed, fmt.Errorf("post %s: %w", row.PublicationID, err))
		}
	}
	return failed
}

// accountWorks asks what is asked again right before a post is sent. An account
// the platform still answers can have an authorization that ran out: its access
// token outlives a failed renewal for a while. Its posts would only be refused.
func accountWorks(ctx context.Context, db *bun.DB, accountID string, now time.Time) (bool, error) {
	var account models.SocialAccount
	if err := db.NewSelect().Model(&account).Where("id = ?", accountID).Scan(ctx); err != nil {
		return false, err
	}
	authorization, err := providerreadiness.NewRepository(db).AuthorizationForAccount(ctx, account, now)
	return authorization.State == providerreadiness.AuthorizationStateValid, err
}

// releaseNext lets go of one destination. next holds the time from which each
// account may send again.
func releaseNext(ctx context.Context, db *bun.DB, row waitingRow, next map[string]time.Time, now time.Time) error {
	from, begun := next[row.AccountID]
	if !begun {
		from = now
	}
	runAt, err := FreeTime(ctx, db, row.AccountID, from)
	if err != nil {
		return err
	}
	if runAt.Sub(row.PlannedAt) > Late {
		return ask(ctx, db, row, now)
	}
	// Taken even when another release was faster: that one planned the same.
	next[row.AccountID] = runAt.Add(spacing)
	return change(ctx, db, row, func(ctx context.Context, tx bun.Tx) error {
		released, err := takeJob(ctx, row, tx.NewUpdate().Set("run_at = ?", runAt))
		if err != nil || !released {
			return err
		}
		if _, err := tx.NewUpdate().Model((*models.Rendition)(nil)).
			Set("reconnect_wait_at = NULL").Where("id = ?", row.RenditionID).Exec(ctx); err != nil {
			return err
		}
		return showSendTime(ctx, tx, row.PublicationID, runAt)
	})
}

// ask turns the wait for the account into one for the author's answer. The job
// stays, due when the author has had seven days, and never sends the post.
func ask(ctx context.Context, db *bun.DB, row waitingRow, now time.Time) error {
	return change(ctx, db, row, func(ctx context.Context, tx bun.Tx) error {
		asked, err := takeJob(ctx, row, tx.NewUpdate().Set("run_at = ?", Until(now)).
			Set("payload = jsonb_set(payload, '{waiting_since}', to_jsonb(?::text))", now.Format(time.RFC3339Nano)))
		if err != nil || !asked {
			return err
		}
		_, err = tx.NewUpdate().Model((*models.Rendition)(nil)).
			Set("reconnect_wait_at = NULL, reconnect_ask_at = ?", now).Where("id = ?", row.RenditionID).Exec(ctx)
		return err
	})
}

// change locks the Organization of a post, the post and then its job, like
// everything that sends or plans it (see organizationguard).
func change(ctx context.Context, db *bun.DB, row waitingRow, write func(context.Context, bun.Tx) error) error {
	err := db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := organizationguard.LockWorkspace(ctx, tx, row.WorkspaceID); err != nil {
			return err
		}
		if err := publishrecovery.LockPublicationRow(ctx, tx, row.PublicationID); err != nil {
			return err
		}
		return write(ctx, tx)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil // It was deleted meanwhile.
	}
	return err
}

// takeJob changes the job of a destination that still waits. It reports false
// when the author moved or cancelled the post meanwhile, when the job started
// because the wait ended just now, or when another release came first.
func takeJob(ctx context.Context, row waitingRow, update *bun.UpdateQuery) (bool, error) {
	result, err := update.Model((*models.Job)(nil)).Set("attempts = 0").
		Where("id = ? AND status = ?", row.JobID, jobregistry.StatusPending).
		Where("EXISTS (SELECT 1 FROM renditions AS waits WHERE waits.id = ? AND waits.reconnect_wait_at IS NOT NULL)", row.RenditionID).
		Exec(ctx)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected == 1, err
}

// showSendTime makes runAt the time the post goes out, unless some of it is out
// already or still planned for later.
func showSendTime(ctx context.Context, tx bun.Tx, publicationID string, runAt time.Time) error {
	_, err := tx.NewUpdate().Model((*models.Publication)(nil)).
		Set("actual_run_at = ?", runAt).
		Where("id = ? AND actual_run_at <= ?", publicationID, runAt).
		Where(nothingPublished, models.RenditionStatusPublished).
		Exec(ctx)
	return err
}

// FreeTime is the first moment from the given one on that is at least five
// minutes away from everything else the account sends.
func FreeTime(ctx context.Context, db bun.IDB, accountID string, from time.Time) (time.Time, error) {
	var taken []time.Time
	if err := db.NewSelect().TableExpr("jobs AS job").ColumnExpr("job.run_at").
		Join("JOIN publication_authorizations AS receipt ON receipt.job_id = job.id AND receipt.action = ?", publicationauth.ActionPublish).
		Join("JOIN renditions AS rendition ON rendition.id = receipt.rendition_id AND rendition.social_account_id = ?", accountID).
		Where("rendition.reconnect_wait_at IS NULL AND rendition.reconnect_ask_at IS NULL").
		Where("job.type = ? AND job.status <> ?", jobregistry.TypePublishPublication, jobregistry.StatusFailed).
		Where("job.run_at > ? AND job.run_at < ?", from.Add(-spacing), from.Add(Late)).
		OrderExpr("job.run_at ASC").Scan(ctx, &taken); err != nil {
		return time.Time{}, fmt.Errorf("loading what the account sends: %w", err)
	}
	for _, at := range taken {
		if at.Sub(from).Abs() < spacing {
			from = at.Add(spacing)
		}
	}
	return from.UTC(), nil
}

// SendAsked ends the question about a destination because its author wants it
// to go out at the given time. The caller holds the locks of the post and its
// jobs and plans the new delivery. It reports false when nobody was asked.
func SendAsked(ctx context.Context, tx bun.Tx, publicationID, renditionID string, runAt time.Time) (bool, error) {
	result, err := tx.NewUpdate().Model((*models.Rendition)(nil)).
		Set("reconnect_ask_at = NULL").
		Where("id = ? AND publication_id = ? AND status = ?", renditionID, publicationID, models.RenditionStatusScheduled).
		Where("reconnect_ask_at IS NOT NULL").Exec(ctx)
	if err != nil {
		return false, err
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		return false, err
	}
	if _, err := tx.NewDelete().Model((*models.Job)(nil)).
		Where("type = ? AND status = ?", jobregistry.TypePublishPublication, jobregistry.StatusPending).
		Where("id IN (SELECT job_id FROM publication_authorizations WHERE rendition_id = ?)", renditionID).
		Where("payload ->> 'rendition_id' = ? AND COALESCE(payload ->> 'waiting_since', '') <> ''", renditionID).
		Exec(ctx); err != nil {
		return false, err
	}
	return true, showSendTime(ctx, tx, publicationID, runAt)
}
