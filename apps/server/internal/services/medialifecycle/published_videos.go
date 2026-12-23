package medialifecycle

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
)

// PostCC: a plan can keep a video's file only for a number of days after its
// post went out. Video is what fills storage, and a published video already
// lives on the platform. The file goes to the trash, where it can be restored
// for TrashRetentionAge like any other; the post and its results stay.
//
// A video stays when someone marked it a favorite or filed it, when a draft or
// a scheduled post still uses it, or when it was used or restored within the
// period.

// TrashPublishedVideos moves to the trash the Workspace's videos whose last
// post went out at least keep ago.
func (s *Service) TrashPublishedVideos(ctx context.Context, workspaceID string, now time.Time, keep time.Duration) error {
	workspaceID = strings.TrimSpace(workspaceID)
	if workspaceID == "" {
		return fmt.Errorf("workspace_id is required for published video cleanup")
	}
	if keep <= 0 {
		return nil
	}
	now = now.UTC()
	cutoff := now.Add(-keep)
	cursor := ""
	for {
		var scanned int
		err := s.runSerializable(ctx, func(txCtx context.Context, tx bun.Tx) error {
			ids, err := publishedVideoCandidates(txCtx, tx, workspaceID, cutoff, cursor)
			if err != nil {
				return err
			}
			scanned = len(ids)
			if scanned == 0 {
				return nil
			}
			cursor = ids[scanned-1]
			return trashUnprotectedMedia(txCtx, tx, workspaceID, ids, now)
		})
		if err != nil {
			return fmt.Errorf("trash published videos: %w", err)
		}
		if scanned < lifecycleBatchSize {
			return nil
		}
	}
}

// publishedVideoCandidates lists videos every one of whose published posts
// went out at or before cutoff, in id order after cursor.
func publishedVideoCandidates(ctx context.Context, tx bun.Tx, workspaceID string, cutoff time.Time, cursor string) ([]string, error) {
	var ids []string
	err := tx.NewRaw(`
		WITH uses AS (
			SELECT asset.media_id, asset.publication_id FROM publication_assets AS asset
			UNION
			SELECT psm.media_id, ps.publication_id FROM publication_segment_media AS psm
			JOIN publication_segments AS ps ON ps.id = psm.segment_id
			UNION
			SELECT rm.media_id, r.publication_id FROM rendition_media AS rm
			JOIN renditions AS r ON r.id = rm.rendition_id
			UNION
			SELECT rsm.media_id, r.publication_id FROM rendition_segment_media AS rsm
			JOIN rendition_segments AS rs ON rs.id = rsm.rendition_segment_id
			JOIN renditions AS r ON r.id = rs.rendition_id
		), published AS (
			SELECT uses.media_id, max(COALESCE(p.actual_run_at, p.scheduled_at, p.updated_at)) AS last_published
			FROM uses JOIN publications AS p ON p.id = uses.publication_id
			WHERE p.workspace_id = ? AND p.status = ?
			GROUP BY uses.media_id
		)
		SELECT media.id FROM media_attachments AS media
		JOIN published ON published.media_id = media.id
		WHERE media.workspace_id = ? AND media.id > ? AND media.mime_type LIKE 'video/%'
			AND media.trashed_at IS NULL AND NOT media.is_favorite
			AND COALESCE(media.last_used_at, media.created_at) <= ?
			AND published.last_published <= ?
		ORDER BY media.id LIMIT ?`,
		workspaceID, models.PublicationStatusPublished, workspaceID, cursor, cutoff, cutoff, lifecycleBatchSize,
	).Scan(ctx, &ids)
	return ids, err
}

// trashUnprotectedMedia trashes the listed media that nothing still needs,
// whatever their retention class.
func trashUnprotectedMedia(ctx context.Context, tx bun.Tx, workspaceID string, ids []string, now time.Time) error {
	media, err := loadMediaForUpdate(ctx, tx, workspaceID, ids)
	if err != nil || len(media) == 0 {
		return err
	}
	loaded := make([]string, 0, len(media))
	for _, item := range media {
		loaded = append(loaded, item.ID)
	}
	snapshot, err := loadProtectionSnapshot(ctx, tx, workspaceID, loaded)
	if err != nil {
		return err
	}
	eligible := make([]string, 0, len(media))
	for _, item := range media {
		if item.IsFavorite || !item.TrashedAt.IsZero() || snapshot.isOrganized(item.ID) || snapshot.isReferenced(item.ID) {
			continue
		}
		eligible = append(eligible, item.ID)
	}
	_, err = markTrashed(ctx, tx, eligible, TrashReasonPublished, now)
	return err
}
