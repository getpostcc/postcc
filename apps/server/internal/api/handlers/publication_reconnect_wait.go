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
		if err := lockPublicationMutationTx(ctx, tx, publication.ID); err != nil {
			return err
		}
		if err := commands.handler.lockActivePrimaryPublicationJobsTx(ctx, tx, publication.ID); err != nil {
			return err
		}
		if err := commands.handler.rejectProcessingPrimaryPublicationJobTx(ctx, tx, publication.ID); err != nil {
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
// the exact post it was confirmed for. It reports false when the post is planned
// as usual.
func (h *PublicationHandler) keepPlannedJobsTx(
	ctx context.Context,
	tx bun.Tx,
	publication *models.Publication,
	planned []reconnectwait.Planned,
	now time.Time,
) (bool, error) {
	if len(planned) == 0 || publication.ScheduledAt.IsZero() || publication.ScheduledAt.After(now) {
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
		Where("publication_id = ? AND status <> ?", publication.ID, models.RenditionStatusPublished).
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
