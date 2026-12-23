package handlers

import (
	"context"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
)

// applyDestinationSchedulesTx replaces the per-account times of a post's
// destinations that have not gone out yet. An account whose time equals the
// post's scheduled_at needs no time of its own and is stored without one.
func applyDestinationSchedulesTx(
	ctx context.Context,
	tx bun.Tx,
	publication *models.Publication,
	input PublicationUpdateBody,
	now time.Time,
) error {
	if input.DestinationSchedules == nil {
		return nil
	}
	if input.Renditions != nil || input.ClearSchedule {
		return huma.Error400BadRequest("destination_schedules cannot be combined with renditions or clear_schedule.")
	}
	if publication.ScheduledAt.IsZero() {
		return huma.Error400BadRequest("Set scheduled_at together with destination_schedules.")
	}
	var renditions []models.Rendition
	if err := tx.NewSelect().Model(&renditions).
		Column("id", "social_account_id", "status").
		Where("publication_id = ?", publication.ID).
		Scan(ctx); err != nil {
		return err
	}
	pending := map[string]string{}
	for _, rendition := range renditions {
		if rendition.Status != models.RenditionStatusPublished {
			pending[rendition.SocialAccountID] = rendition.ID
		}
	}
	times, err := destinationScheduleTimes(*input.DestinationSchedules, pending, now)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(pending))
	for _, id := range pending {
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	if _, err := tx.NewUpdate().Model((*models.Rendition)(nil)).
		Set("schedule_override = NULL").
		Set("updated_at = ?", now).
		Where("id IN (?)", bun.List(ids)).
		Exec(ctx); err != nil {
		return err
	}
	for renditionID, at := range times {
		if at.Equal(publication.ScheduledAt.UTC()) {
			continue
		}
		if _, err := tx.NewUpdate().Model((*models.Rendition)(nil)).
			Set("schedule_override = ?", at).
			Where("id = ?", renditionID).
			Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

// destinationScheduleTimes checks each requested time and keys it by the
// rendition of its account.
func destinationScheduleTimes(schedules []PublicationDestinationSchedule, pending map[string]string, now time.Time) (map[string]time.Time, error) {
	times := map[string]time.Time{}
	for _, schedule := range schedules {
		renditionID, ok := pending[schedule.SocialAccountID]
		if !ok {
			return nil, huma.Error400BadRequest("Every account in destination_schedules must be a destination of this post that has not been published.")
		}
		if _, repeated := times[renditionID]; repeated {
			return nil, huma.Error400BadRequest("List each account once in destination_schedules.")
		}
		if err := validateFuturePublicationSchedule(schedule.ScheduledAt, now); err != nil {
			return nil, err
		}
		times[renditionID] = schedule.ScheduledAt.UTC()
	}
	return times, nil
}
