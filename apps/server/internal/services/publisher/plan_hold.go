package publisher

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/uptrace/bun"
)

// A scheduled post whose time comes while no plan is running is not a failure
// and is not lost. It is held: it stays scheduled, nothing of it is sent, and
// held_at says since when. Once a plan runs again it does not go out by
// surprise at a time nobody chose; somebody gives it a new one. Posts whose time
// is still ahead keep it and go out by themselves.

// holdWithoutPlan holds the post a job is about, when no plan is running and
// nothing of what the job sends has begun. It reports whether it did.
func (s *Service) holdWithoutPlan(ctx context.Context, payload publishJobPayload) (bool, error) {
	if payload.PublicationID == "" || payload.Action == "reply" {
		return false, nil
	}
	var publication models.Publication
	err := s.db.NewSelect().Model(&publication).Column("id", "workspace_id", "status").
		Where("id = ?", payload.PublicationID).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && publication.Status != models.PublicationStatusScheduled) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("loading the post to publish: %w", err)
	}
	err = entitlements.MayPublish(ctx, s.db, publication.WorkspaceID)
	if err == nil {
		return false, nil
	}
	if !entitlements.IsPlanRequired(err) {
		return false, err
	}
	if waits, err := s.stillWaits(ctx, payload); err != nil || waits {
		return false, err
	}
	begun := s.db.NewSelect().Model((*models.Rendition)(nil)).
		Where("publication_id = ?", publication.ID).
		Where("status IN (?)", bun.List([]string{models.RenditionStatusPublishing, models.RenditionStatusFailed}))
	if renditionID := strings.TrimSpace(payload.RenditionID); renditionID != "" {
		begun = begun.Where("id = ?", renditionID)
	}
	if started, err := begun.Exists(ctx); err != nil || started {
		// The write itself is refused then, and the destination says why.
		return false, err
	}
	if _, err := s.db.NewUpdate().Model((*models.Publication)(nil)).
		Set("held_at = COALESCE(held_at, ?)", time.Now().UTC()).
		Where("id = ? AND status = ?", publication.ID, models.PublicationStatusScheduled).
		Exec(ctx); err != nil {
		return false, fmt.Errorf("holding a post without a plan: %w", err)
	}
	log.Printf("[Publisher] Publication %s waits: no plan is running", publication.ID)
	return true, nil
}

// stillWaits reports a job that only ends the wait of a destination for its
// account or its author (heldBack). It sends nothing, so it needs no plan, and
// a held post would forget that the seven days are over.
func (s *Service) stillWaits(ctx context.Context, payload publishJobPayload) (bool, error) {
	if payload.WaitingSince == "" {
		return false, nil
	}
	var rendition models.Rendition
	err := s.db.NewSelect().Model(&rendition).Column("reconnect_wait_at", "reconnect_ask_at").
		Where("id = ?", payload.RenditionID).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return heldBack(&rendition) != nil, err
}
