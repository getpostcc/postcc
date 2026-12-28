package handlers

import (
	"context"
	"database/sql"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/providerreadiness"
	"github.com/openpost/backend/internal/services/publicationauth"
	"github.com/openpost/backend/internal/services/reconnectwait"
	renditionservice "github.com/openpost/backend/internal/services/renditions"
	"github.com/uptrace/bun"
)

// sendLate sends a destination whose author decided that it should still go out
// although its account came back more than a day late. It is planned anew, the
// way a destination is that failed before anything was sent.
func (commands publicationApplication) sendLate(ctx context.Context, publication *models.Publication, rendition models.Rendition) (string, error) {
	jobID, batchID, now := commands.newID(), commands.newID(), commands.now().UTC()
	err := commands.handler.db.RunInTx(ctx, &sql.TxOptions{}, func(ctx context.Context, tx bun.Tx) error {
		if err := lockOrganizationForPublicationMutationTx(ctx, tx, publication.ID); err != nil {
			return err
		}
		if err := requirePlanToSend(ctx, tx, publication.WorkspaceID); err != nil {
			return err
		}
		if err := lockPublicationMutationTx(ctx, tx, publication.ID); err != nil {
			return err
		}
		if err := commands.handler.lockActivePrimaryPublicationJobsTx(ctx, tx, publication.ID); err != nil {
			return err
		}
		if err := commands.handler.rejectProcessingPrimaryPublicationJobTx(ctx, tx, publication.ID); err != nil {
			return err
		}
		if err := requirePlanToSend(ctx, tx, publication.WorkspaceID); err != nil {
			return err
		}
		runAt, err := reconnectwait.FreeTime(ctx, tx, rendition.SocialAccountID, now)
		if err != nil {
			return err
		}
		asked, err := reconnectwait.SendAsked(ctx, tx, publication.ID, rendition.ID, runAt)
		if err != nil {
			return err
		}
		if !asked {
			return errPublicationAlreadyProcessing
		}
		return commands.queueRetryTx(ctx, tx, publication, rendition.ID, jobID, batchID, now, runAt)
	})
	return jobID, err
}

// keepPlannedJobsTx keeps when a post goes out after an edit that left its time
// alone although that time has passed: the post waits for an account or for its
// author, or it is in line after a reconnection. It cannot be planned again for
// a time in the past, and every edit needs new jobs, because a job sends only
// the exact post it was confirmed for. A destination that failed stays as it is,
// for its author to send again. It reports false when the post is planned as
// usual.
func (h *PublicationHandler) keepPlannedJobsTx(
	ctx context.Context,
	tx bun.Tx,
	publication *models.Publication,
	planned []reconnectwait.Planned,
	now time.Time,
) (bool, error) {
	if !keepsPlannedJobs(publication, planned, now) {
		return false, nil
	}
	if err := h.deletePendingPrimaryPublicationJobsTx(ctx, tx, publication.ID); err != nil {
		return false, err
	}
	before := make(map[renditionservice.TargetIdentity]reconnectwait.Planned, len(planned))
	for _, plan := range planned {
		before[renditionservice.NewTargetIdentity(plan.AccountID, plan.TargetKey)] = plan
	}
	var renditions []models.Rendition
	if err := tx.NewSelect().Model(&renditions).
		Where("publication_id = ? AND status NOT IN (?)", publication.ID, bun.List([]string{models.RenditionStatusPublished, models.RenditionStatusFailed})).
		Order("position ASC", "id ASC").Scan(ctx); err != nil {
		return false, err
	}
	actor := publicationAuthorizationActor(ctx, publication.CreatedByID)
	intent := string(providerreadiness.ExecutionIntentProduction)
	for _, rendition := range renditions {
		plan, known := before[renditionservice.NewTargetIdentity(rendition.SocialAccountID, rendition.TargetKey)]
		wait := reconnectwait.Wait{
			PublicationID: publication.ID, RenditionID: rendition.ID, Actor: actor, ExecutionIntent: intent,
			PlannedAt: plan.PlannedAt, Since: plan.Since.Time, Asked: plan.Asked, RunAt: plan.RunAt, PolicyMode: plan.PolicyMode,
		}
		var err error
		switch {
		case rendition.ScheduleOverride.After(now):
			// Another destination of the post with a time of its own.
			err = reconnectwait.Queue(ctx, tx, reconnectwait.Wait{
				PublicationID: publication.ID, RenditionID: rendition.ID, Actor: actor,
				ExecutionIntent: intent, PolicyMode: publicationauth.PolicyScheduled, PlannedAt: rendition.ScheduleOverride,
				RunAt: rendition.ScheduleOverride,
			}, now)
		case !known:
			err = errPublicationScheduleFuture
		case plan.Waits:
			err = reconnectwait.Start(ctx, tx, wait, now)
		default:
			err = reconnectwait.Queue(ctx, tx, wait, now)
		}
		if err != nil {
			return false, err
		}
	}
	return true, nil
}

// replacePlanTx plans an edited post again. A job is only good for the revision
// it was made for: left alone, it would fail the post when its time comes.
func (h *PublicationHandler) replacePlanTx(
	ctx context.Context,
	tx bun.Tx,
	publication *models.Publication,
	planned []reconnectwait.Planned,
	newTime bool,
	now time.Time,
) error {
	kept, err := h.keepPlannedJobsTx(ctx, tx, publication, planned, now)
	if err != nil || kept {
		return err
	}
	if newTime {
		if err := planFailedDestinationsTx(ctx, tx, publication.ID, now); err != nil {
			return err
		}
	}
	runAt, effectiveDelay, err := h.resolveScheduledPublicationRunAtTx(ctx, tx, publication, now)
	if err != nil {
		return err
	}
	publication.ActualRunAt, publication.RandomDelayMinutes = runAt, effectiveDelay
	if _, err := tx.NewUpdate().Model((*models.Publication)(nil)).
		Set("actual_run_at = ?", runAt).
		Set("random_delay_minutes = ?", effectiveDelay).
		Where("id = ?", publication.ID).Exec(ctx); err != nil {
		return err
	}
	_, err = h.replacePublicationJobTx(ctx, tx, publication.ID, runAt)
	return err
}

// keepsPlannedJobs reports whether a post is past its time and still has
// destinations to send.
func keepsPlannedJobs(publication *models.Publication, planned []reconnectwait.Planned, now time.Time) bool {
	return len(planned) > 0 && !publication.ScheduledAt.IsZero() && !publication.ScheduledAt.After(now)
}
