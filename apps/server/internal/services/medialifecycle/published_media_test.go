package medialifecycle

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

func lifecycleMedia(t *testing.T, db *bun.DB, id string) models.MediaAttachment {
	t.Helper()
	var media models.MediaAttachment
	require.NoError(t, db.NewSelect().Model(&media).Where("id = ?", id).Scan(t.Context()))
	return media
}

func seedLifecyclePost(t *testing.T, db *bun.DB, id, status string, ranAt time.Time, mediaIDs ...string) {
	t.Helper()
	_, err := db.NewInsert().Model(&models.Publication{
		ID: id, WorkspaceID: "workspace", CreatedByID: "user", Title: id, SourceText: id, SourceContent: id,
		ContentProfile: models.ContentProfileShortText, Status: status, Revision: 1, MetadataJSON: "{}", ReleasePlanJSON: "{}",
		ActualRunAt: ranAt, UpdatedAt: ranAt,
	}).Exec(t.Context())
	require.NoError(t, err)
	for _, mediaID := range mediaIDs {
		_, err = db.NewInsert().Model(&models.PublicationAsset{PublicationID: id, MediaID: mediaID}).Exec(t.Context())
		require.NoError(t, err)
	}
}

func TestPublishedPostKeepsItsFiles(t *testing.T) {
	db := newVideoProjectLifecycleTestDB(t)
	published := time.Date(2026, time.December, 1, 10, 0, 0, 0, time.UTC)
	file := func(id, source string) models.MediaAttachment {
		return models.MediaAttachment{
			ID: id, WorkspaceID: "workspace", FilePath: id, MimeType: "image/jpeg", FileHash: id, Source: source,
			RetentionClass: RetentionTemporary, CreatedAt: published, LastUsedAt: published,
		}
	}
	media := []models.MediaAttachment{
		file("photo", "upload"), file("photo-cropped", "image_fit"), file("cover", "upload"),
		file("draft-photo", "upload"), file("left-over", "upload"),
	}
	_, err := db.NewInsert().Model(&media).Exec(t.Context())
	require.NoError(t, err)
	seedLifecyclePost(t, db, "post", models.PublicationStatusPublished, published, "photo", "photo-cropped")
	seedLifecyclePost(t, db, "draft", models.PublicationStatusDraft, published, "draft-photo")
	_, err = db.NewInsert().Model(&models.PublicationSegment{
		ID: "segment", PublicationID: "post", Body: "post", SettingsJSON: `{"cover_media_id":"cover"}`,
	}).Exec(t.Context())
	require.NoError(t, err)

	service := NewService(db, nil)
	require.NoError(t, service.KeepForPublication(t.Context(), "post"))
	require.NoError(t, service.KeepForPublication(t.Context(), "draft"))
	require.Equal(t, RetentionLibrary, lifecycleMedia(t, db, "photo").RetentionClass, "people find it in the library")
	require.Equal(t, RetentionTemporary, lifecycleMedia(t, db, "photo-cropped").RetentionClass, "a copy made for one platform is no library item")
	require.Equal(t, RetentionTemporary, lifecycleMedia(t, db, "draft-photo").RetentionClass, "the draft has not gone out")

	// Long after, only the file that no post uses is gone.
	later := published.Add(3 * TemporaryIdleAge)
	require.NoError(t, service.Sweep(t.Context(), "workspace", later))
	for id, trashed := range map[string]bool{"photo": false, "photo-cropped": false, "cover": false, "draft-photo": false, "left-over": true} {
		require.Equal(t, trashed, !lifecycleMedia(t, db, id).TrashedAt.IsZero(), id)
	}

	// Deleting the post lets go of the copy and the cover. The library keeps its file.
	_, err = db.NewDelete().Model((*models.Publication)(nil)).Where("id = ?", "post").Exec(t.Context())
	require.NoError(t, err)
	require.NoError(t, service.Sweep(t.Context(), "workspace", later))
	for id, trashed := range map[string]bool{"photo": false, "photo-cropped": true, "cover": true} {
		require.Equal(t, trashed, !lifecycleMedia(t, db, id).TrashedAt.IsZero(), id)
	}
}

func TestMediaUsedAgainLeavesTheTrash(t *testing.T) {
	db := newVideoProjectLifecycleTestDB(t)
	old := time.Date(2026, time.December, 1, 10, 0, 0, 0, time.UTC)
	trashed := func(id string) models.MediaAttachment {
		return models.MediaAttachment{
			ID: id, WorkspaceID: "workspace", FilePath: id, MimeType: "video/mp4", FileHash: id, RetentionClass: RetentionTemporary,
			CreatedAt: old, LastUsedAt: old, TrashedAt: old, PurgeAfter: old.Add(TrashRetentionAge), TrashReason: TrashReasonPublished,
		}
	}
	media := []models.MediaAttachment{trashed("in-a-new-post"), trashed("uploaded-again"), trashed("uploaded-to-library")}
	_, err := db.NewInsert().Model(&media).Exec(t.Context())
	require.NoError(t, err)

	now := time.Now().UTC().Truncate(time.Second)
	require.NoError(t, TouchWithDB(t.Context(), db, []string{"in-a-new-post"}, now))
	for id, retention := range map[string]string{"uploaded-again": RetentionTemporary, "uploaded-to-library": RetentionLibrary} {
		stored := models.MediaAttachment{ID: id, WorkspaceID: "workspace"}
		reused, err := Reuse(t.Context(), db, &stored, retention)
		require.NoError(t, err)
		require.True(t, reused)
		require.Equal(t, retention, stored.RetentionClass)
		require.True(t, stored.TrashedAt.IsZero(), "the caller sees the media as it is now")
	}
	for _, id := range []string{"in-a-new-post", "uploaded-again", "uploaded-to-library"} {
		stored := lifecycleMedia(t, db, id)
		require.True(t, stored.TrashedAt.IsZero() && stored.PurgeAfter.IsZero(), id)
		require.Empty(t, stored.TrashReason, id)
		require.False(t, stored.LastUsedAt.Before(now), id)
	}

	reused, err := Reuse(t.Context(), db, &models.MediaAttachment{ID: "purged", WorkspaceID: "workspace"}, RetentionLibrary)
	require.NoError(t, err)
	require.False(t, reused, "a purged file has to be uploaded again")
}
