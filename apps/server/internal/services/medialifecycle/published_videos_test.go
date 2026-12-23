package medialifecycle

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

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

func TestPublishedVideoFilesGoToTheTrashOnceTheirLastPostIsOldEnough(t *testing.T) {
	db := newVideoProjectLifecycleTestDB(t)
	now := time.Date(2026, time.December, 18, 10, 0, 0, 0, time.UTC)
	old := now.Add(-45 * 24 * time.Hour)
	recent := now.Add(-10 * 24 * time.Hour)
	video := func(id string) models.MediaAttachment {
		return models.MediaAttachment{ID: id, WorkspaceID: "workspace", FilePath: id + ".mp4", MimeType: "video/mp4", FileHash: id, CreatedAt: old, LastUsedAt: old}
	}
	kept := video("kept-favorite")
	kept.IsFavorite = true
	restored := video("restored-lately")
	restored.LastUsedAt = recent
	picture := video("picture")
	picture.MimeType = "image/png"
	media := []models.MediaAttachment{
		video("published-long-ago"), video("published-again-lately"), video("in-a-draft"), video("never-published"),
		kept, restored, picture,
	}
	_, err := db.NewInsert().Model(&media).Exec(t.Context())
	require.NoError(t, err)
	seedLifecyclePost(t, db, "old-post", models.PublicationStatusPublished, old,
		"published-long-ago", "published-again-lately", "in-a-draft", "kept-favorite", "restored-lately", "picture")
	seedLifecyclePost(t, db, "recent-post", models.PublicationStatusPublished, recent, "published-again-lately")
	seedLifecyclePost(t, db, "draft-post", models.PublicationStatusDraft, recent, "in-a-draft", "never-published")

	service := NewService(db, nil)
	require.NoError(t, service.TrashPublishedVideos(t.Context(), "workspace", now, 30*24*time.Hour))

	trashed := map[string]bool{}
	var rows []models.MediaAttachment
	require.NoError(t, db.NewSelect().Model(&rows).Scan(t.Context()))
	require.Len(t, rows, len(media))
	for _, row := range rows {
		trashed[row.ID] = !row.TrashedAt.IsZero()
	}
	require.Equal(t, map[string]bool{
		"published-long-ago":     true,
		"published-again-lately": false, // a post from ten days ago still counts
		"in-a-draft":             false, // a post being written needs it
		"never-published":        false, // the rule is about published video
		"kept-favorite":          false, // marked to keep
		"restored-lately":        false, // taken back out of the trash ten days ago
		"picture":                false, // images are small and stay
	}, trashed)

	var gone models.MediaAttachment
	require.NoError(t, db.NewSelect().Model(&gone).Where("id = ?", "published-long-ago").Scan(t.Context()))
	require.Equal(t, TrashReasonPublished, gone.TrashReason)
	require.True(t, gone.PurgeAfter.Equal(now.Add(TrashRetentionAge)), "the trash keeps it for its usual week")
	// The post it was published in is untouched.
	require.True(t, rowExists(t, db, (*models.Publication)(nil), "id = ? AND status = ?", "old-post", models.PublicationStatusPublished))

	// A plan without the limit asks for no period, and nothing more is trashed.
	_, err = db.NewUpdate().Model((*models.MediaAttachment)(nil)).Set("last_used_at = ?", old).Where("id = ?", "restored-lately").Exec(t.Context())
	require.NoError(t, err)
	require.NoError(t, service.TrashPublishedVideos(t.Context(), "workspace", now, 0))
	require.True(t, rowExists(t, db, (*models.MediaAttachment)(nil), "id = ? AND trashed_at IS NULL", "restored-lately"))
}
