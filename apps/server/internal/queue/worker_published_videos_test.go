package queue

import (
	"context"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

type fixedPlan struct{ plan entitlements.Plan }

func (p fixedPlan) DescribePlan(context.Context, entitlements.Request) (entitlements.Plan, error) {
	return p.plan, nil
}

// The daily media cleanup keeps a published video's file for as long as the
// Workspace's plan says, and for good when the plan names no period.
func TestMediaCleanupAppliesThePlansPublishedVideoPeriod(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		plan    entitlements.Plan
		trashed bool
	}{
		"a plan with a 30-day period": {
			plan:    entitlements.Plan{Limits: map[entitlements.LimitKey]int64{entitlements.LimitPublishedVideoDays: 30}},
			trashed: true,
		},
		"a plan without one": {
			plan: entitlements.Plan{Limits: map[entitlements.LimitKey]int64{entitlements.LimitSocialAccounts: 5}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			db := testdb.New(t)
			published := time.Now().UTC().Add(-45 * 24 * time.Hour)
			_, err := db.NewInsert().Model(&models.User{ID: "user", Email: "user@example.test"}).Exec(ctx)
			require.NoError(t, err)
			_, err = db.NewInsert().Model(&models.Workspace{ID: "workspace", Name: "Workspace"}).Exec(ctx)
			require.NoError(t, err)
			_, err = db.NewInsert().Model(&models.MediaAttachment{
				ID: "video", WorkspaceID: "workspace", FilePath: "video.mp4", MimeType: "video/mp4", FileHash: "video",
				CreatedAt: published, LastUsedAt: published,
			}).Exec(ctx)
			require.NoError(t, err)
			_, err = db.NewInsert().Model(&models.Publication{
				ID: "post", WorkspaceID: "workspace", CreatedByID: "user", Title: "Post", SourceText: "Post", SourceContent: "Post",
				ContentProfile: models.ContentProfileShortText, Status: models.PublicationStatusPublished, Revision: 1,
				MetadataJSON: "{}", ReleasePlanJSON: "{}", ActualRunAt: published, UpdatedAt: published,
			}).Exec(ctx)
			require.NoError(t, err)
			_, err = db.NewInsert().Model(&models.PublicationAsset{PublicationID: "post", MediaID: "video"}).Exec(ctx)
			require.NoError(t, err)

			worker := NewWorker(db, "cleanup-test", time.Second, Services{Plans: fixedPlan{test.plan}})
			require.NoError(t, worker.handleMediaCleanup(ctx, `{"workspace_id":"workspace"}`))

			var video models.MediaAttachment
			require.NoError(t, db.NewSelect().Model(&video).Where("id = ?", "video").Scan(ctx))
			require.Equal(t, test.trashed, !video.TrashedAt.IsZero())
		})
	}
}
