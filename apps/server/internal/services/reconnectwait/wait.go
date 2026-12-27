// Package reconnectwait keeps planned posts whose account needs reconnecting.
// Such a post stays scheduled for up to seven days and goes out by itself once
// the account works again. Only then does it count as failed. A post that would
// go out more than a day late is not sent by itself: its author is asked, and
// has seven days to answer.
//
// A waiting destination has a publish job of its own, due when the wait ends.
// Everything that looks at the jobs of a post, such as cancelling, moving or
// deleting it, therefore finds it like any other planned post, and one job is
// all that can ever send it.
//
// The idea comes from PostMovo (see NOTICE.md).
package reconnectwait

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/openpost/backend/internal/jobregistry"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/publicationauth"
	"github.com/uptrace/bun"
)

const (
	// Limit is how long a post waits, first for its account and then for the
	// answer of its author.
	Limit = 7 * 24 * time.Hour
	// Late is how long after its planned time a post still goes out by itself.
	// An older one would surprise its author.
	Late = 24 * time.Hour
	// spacing is the least time between two posts of an account when one of
	// them waited.
	spacing = 5 * time.Minute
)

// nothingPublished holds for a post that is not out on any destination yet.
const nothingPublished = "NOT EXISTS (SELECT 1 FROM renditions AS sent WHERE sent.publication_id = publication.id AND sent.status = ?)"

// Until is when a post that waits since the given time counts as failed.
func Until(since time.Time) time.Time { return since.Add(Limit) }

// Wait is one destination that waits.
type Wait struct {
	PublicationID   string
	RenditionID     string
	Actor           publicationauth.Actor
	ExecutionIntent string
	// PlannedAt is the time the author chose. The month a post counts for
	// follows from it.
	PlannedAt time.Time
	Since     time.Time
	// Asked is true when it waits for its author's answer, not for its account.
	Asked bool
	// RunAt and PolicyMode are those of a destination that waits no more and is
	// in line to go out.
	RunAt      time.Time
	PolicyMode string
}

// Start lets a destination wait. The caller holds the locks of the publication
// and of its jobs, and has seen to it that no other job sends the destination.
func Start(ctx context.Context, tx bun.Tx, wait Wait, now time.Time) error {
	waitAt, askAt := bun.NullTime{Time: wait.Since.UTC()}, bun.NullTime{}
	if wait.Asked {
		waitAt, askAt = askAt, waitAt
	}
	result, err := tx.NewUpdate().Model((*models.Rendition)(nil)).
		Set("status = ?", models.RenditionStatusScheduled).
		Set("reconnect_wait_at = ?, reconnect_ask_at = ?", waitAt, askAt).
		// The time of its own has passed. Left here it would keep the author
		// from giving the post a new one.
		Set("schedule_override = NULL").
		Set("error_message = '', error_kind = '', error_code = '', error_action = ''").
		Set("error_http_status = 0, error_retryable = FALSE, error_retry_at = NULL").
		Set("updated_at = ?", now.UTC()).
		Where("id = ? AND publication_id = ? AND status <> ?", wait.RenditionID, wait.PublicationID, models.RenditionStatusPublished).
		Exec(ctx)
	if err != nil {
		return fmt.Errorf("keeping a post for a reconnection: %w", err)
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		return errors.Join(err, errors.New("the destination that should wait is gone"))
	}
	// What the refused try left on its parts is over as well.
	if _, err := tx.NewUpdate().Model((*models.RenditionSegment)(nil)).
		Set("status = ?", models.RenditionStatusScheduled).
		Set("error_message = '', error_kind = '', error_code = '', error_action = ''").
		Set("error_http_status = 0, error_retryable = FALSE, error_retry_at = NULL").
		Set("updated_at = ?", now.UTC()).
		Where("rendition_id = ? AND status <> ?", wait.RenditionID, models.RenditionStatusPublished).
		Exec(ctx); err != nil {
		return fmt.Errorf("keeping the parts of a post for a reconnection: %w", err)
	}
	// A release may have moved the time shown to one that did not hold.
	if _, err := tx.NewUpdate().Model((*models.Publication)(nil)).
		Set("actual_run_at = ?", wait.PlannedAt.UTC()).
		Where("id = ? AND actual_run_at > ? AND actual_run_at <= ?", wait.PublicationID, wait.PlannedAt.UTC(), now.UTC()).
		Where(nothingPublished, models.RenditionStatusPublished).
		Exec(ctx); err != nil {
		return err
	}
	wait.RunAt, wait.PolicyMode = Until(wait.Since), publicationauth.PolicyScheduled
	return Queue(ctx, tx, wait, now)
}

// Queue plans one destination for RunAt with a job of its own. Unlike the job,
// the receipt keeps the time its author chose.
func Queue(ctx context.Context, tx bun.Tx, wait Wait, now time.Time) error {
	jobID, batchID := uuid.NewString(), uuid.NewString()
	fields := map[string]string{
		"publication_id": wait.PublicationID, "rendition_id": wait.RenditionID,
		"authorization_batch_id": batchID, "authorization_scheduled_at": wait.PlannedAt.UTC().Format(time.RFC3339Nano),
		"readiness_intent": wait.ExecutionIntent,
	}
	if !wait.Since.IsZero() {
		fields["waiting_since"] = wait.Since.UTC().Format(time.RFC3339Nano)
	}
	payload, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	if _, _, err := jobregistry.Enqueue(ctx, tx, jobregistry.Spec{
		Type: jobregistry.TypePublishPublication, Payload: string(payload), RunAt: wait.RunAt, ID: jobID,
	}); err != nil {
		return err
	}
	_, _, err = publicationauth.CreateBatch(ctx, tx, publicationauth.BatchInput{
		BatchID: batchID, PublicationID: wait.PublicationID, Actor: wait.Actor,
		Action: publicationauth.ActionPublish, PolicyMode: wait.PolicyMode,
		ExecutionIntent: wait.ExecutionIntent, ConfirmedAt: now.UTC(),
		Targets: []publicationauth.JobTarget{{JobID: jobID, RenditionID: wait.RenditionID, RunAt: wait.PlannedAt}},
	})
	return err
}

// End takes note that a post has no waiting jobs any more: it was moved,
// cancelled or sent back to its author. The caller removed the jobs.
func End(ctx context.Context, tx bun.Tx, publicationID string) error {
	if _, err := tx.NewUpdate().Model((*models.Rendition)(nil)).
		Set("reconnect_wait_at = NULL, reconnect_ask_at = NULL").
		Where("publication_id = ?", publicationID).
		Where("(reconnect_wait_at IS NOT NULL OR reconnect_ask_at IS NOT NULL)").
		Exec(ctx); err != nil {
		return fmt.Errorf("ending the wait for a reconnection: %w", err)
	}
	return nil
}

// Planned is a destination of a post with a job that has not started. It names
// the account and the target instead of the rendition: an edit replaces that
// row.
type Planned struct {
	AccountID string `bun:"social_account_id"`
	TargetKey string `bun:"target_key"`
	// Waits is true while it waits for its account or, if Asked, for its author.
	Waits bool `bun:"waits"`
	Asked bool `bun:"asked"`
	// Since is when the wait began, also for one that is over.
	Since      bun.NullTime `bun:"since"`
	PlannedAt  time.Time    `bun:"planned_at"`
	RunAt      time.Time    `bun:"run_at"`
	PolicyMode string       `bun:"policy_mode"`
}

// OfPublication lists what a post has planned. "Publish now" is no plan.
func OfPublication(ctx context.Context, tx bun.Tx, publicationID string) ([]Planned, error) {
	var planned []Planned
	if err := destinations(tx).
		Join("JOIN publication_authorizations AS receipt ON receipt.rendition_id = rendition.id AND receipt.action = ?", publicationauth.ActionPublish).
		Join("JOIN jobs AS job ON job.id = receipt.job_id AND job.type = ? AND job.status = ?", jobregistry.TypePublishPublication, jobregistry.StatusPending).
		// A destination that waited has a newer job than the one it shared with
		// the others.
		DistinctOn("rendition.id").
		ColumnExpr("rendition.social_account_id, rendition.target_key, receipt.scheduled_at AS planned_at").
		ColumnExpr("(rendition.reconnect_wait_at IS NOT NULL OR rendition.reconnect_ask_at IS NOT NULL) AS waits").
		ColumnExpr("rendition.reconnect_ask_at IS NOT NULL AS asked").
		ColumnExpr("COALESCE(rendition.reconnect_ask_at, rendition.reconnect_wait_at, NULLIF(job.payload ->> 'waiting_since', '')::timestamptz) AS since").
		ColumnExpr("job.run_at, receipt.policy_mode").
		Where("publication.id = ? AND receipt.policy_mode <> ?", publicationID, publicationauth.PolicyImmediate).
		OrderExpr("rendition.id ASC, receipt.confirmed_at DESC").Scan(ctx, &planned); err != nil {
		return nil, fmt.Errorf("loading what the post has planned: %w", err)
	}
	return planned, nil
}

// Accounts selects the accounts posts wait for, one row for each destination.
// Its tables are named rendition, publication and account.
func Accounts(db bun.IDB) *bun.SelectQuery { return waiting(db) }

// waiting selects the destinations that wait for their account.
func waiting(db bun.IDB) *bun.SelectQuery {
	return destinations(db).Where("rendition.reconnect_wait_at IS NOT NULL")
}

func destinations(db bun.IDB) *bun.SelectQuery {
	return db.NewSelect().TableExpr("renditions AS rendition").
		Join("JOIN publications AS publication ON publication.id = rendition.publication_id").
		Join("JOIN social_accounts AS account ON account.id = rendition.social_account_id").
		Where("rendition.status = ?", models.RenditionStatusScheduled)
}

// withJob adds the one job that can send a destination that waits. The job it
// shared with other destinations of the post may be pending as well, for one of
// those.
func withJob(query *bun.SelectQuery) *bun.SelectQuery {
	return query.
		Join("JOIN publication_authorizations AS receipt ON receipt.rendition_id = rendition.id").
		Join("JOIN jobs AS job ON job.id = receipt.job_id AND job.type = ? AND job.status = ?", jobregistry.TypePublishPublication, jobregistry.StatusPending).
		Where("job.payload ->> 'rendition_id' = rendition.id AND COALESCE(job.payload ->> 'waiting_since', '') <> ''")
}
