package handlers

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

func TestPublicationListSearchIsWorkspaceScopedAndCursorPaged(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	createdAt := time.Date(2026, time.August, 9, 12, 0, 0, 0, time.UTC)
	seedFKWorkspace(t, db, "workspace-1", "", "user-1")
	seedFKWorkspace(t, db, "workspace-2", "", "user-1")
	publications := make([]models.Publication, 0, 221)
	for index := range 220 {
		id := fmt.Sprintf("matching-%03d", index)
		publications = append(publications, models.Publication{
			ID: id, WorkspaceID: "workspace-1", CreatedByID: "user-1", Title: "Launch note " + id,
			ContentProfile: models.ContentProfileShortText, SourceText: "Release", SourceContent: "Release",
			Status: models.PublicationStatusDraft, CreatedAt: createdAt, UpdatedAt: createdAt,
		})
	}
	publications = append(publications, models.Publication{
		ID: "other-workspace", WorkspaceID: "workspace-2", CreatedByID: "user-1", Title: "Launch note hidden",
		ContentProfile: models.ContentProfileShortText, SourceText: "Release", SourceContent: "Release",
		Status: models.PublicationStatusDraft, CreatedAt: createdAt, UpdatedAt: createdAt,
	})
	_, err := db.NewInsert().Model(&publications).Exec(context.Background())
	require.NoError(t, err)
	handler := &PublicationHandler{db: db}

	seen := map[string]struct{}{}
	cursor := ""
	for {
		page, err := handler.listPublicationsPage(context.Background(), &ListPublicationsInput{
			WorkspaceID: "workspace-1", Search: "launch NOTE", Limit: 43, Cursor: cursor,
		}, "")
		require.NoError(t, err)
		for _, publication := range page.Body {
			require.NotContains(t, seen, publication.ID)
			seen[publication.ID] = struct{}{}
		}
		cursor = page.NextCursor
		if cursor == "" {
			break
		}
	}
	require.Len(t, seen, 220)
	require.NotContains(t, seen, "other-workspace")
}

func TestCalendarIncludesOnlyDatedDraftsWithinRangeAndReviewScope(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	seedFKWorkspace(t, db, "studio", "", "author")
	day := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	for id, at := range map[string]time.Time{"planned": day, "tomorrow": day.AddDate(0, 0, 1), "undated": {}} {
		_, err := db.NewInsert().Model(&models.Publication{ID: id, WorkspaceID: "studio", CreatedByID: "author", ContentProfile: models.ContentProfileShortText, Status: models.PublicationStatusDraft, ScheduledAt: at, CreatedAt: day, UpdatedAt: day}).Exec(t.Context())
		require.NoError(t, err)
	}
	h := &PublicationHandler{db: db}
	input := &ListPublicationsInput{WorkspaceID: "studio", CalendarFrom: day.Format(time.RFC3339), CalendarBefore: day.AddDate(0, 0, 1).Format(time.RFC3339)}
	posts, err := h.listPublicationsPage(t.Context(), input, "")
	require.NoError(t, err)
	require.Len(t, posts.Body, 1)
	require.Equal(t, "planned", posts.Body[0].ID)
	require.Equal(t, models.PublicationStatusDraft, posts.Body[0].Status)
	review, err := h.listPublicationsPage(t.Context(), input, "reviewer")
	require.NoError(t, err)
	require.Empty(t, review.Body)
	input.ActivityBucket = "scheduled"
	queue, err := h.listPublicationsPage(t.Context(), input, "")
	require.NoError(t, err)
	require.Empty(t, queue.Body)
}

func TestPublicationListFiltersByConnectedAccount(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	ctx := context.Background()
	now := time.Date(2026, time.August, 9, 12, 0, 0, 0, time.UTC)
	seedFKWorkspace(t, db, "workspace-1", "", "user-1")
	rows := make([]any, 0, 8)
	rows = append(rows,
		&models.SocialAccount{ID: "account-a", WorkspaceID: "workspace-1", Slug: "a", Platform: "youtube", AccountID: "yt-a", AccessTokenEnc: []byte("token"), IsActive: true, CreatedAt: now},
		&models.SocialAccount{ID: "account-b", WorkspaceID: "workspace-1", Slug: "b", Platform: "youtube", AccountID: "yt-b", AccessTokenEnc: []byte("token"), IsActive: true, CreatedAt: now},
	)
	// "both" goes to the two accounts, "only-b" to one, and "nowhere" has no destination yet.
	for _, id := range []string{"both", "only-b", "nowhere"} {
		rows = append(rows, &models.Publication{
			ID: id, WorkspaceID: "workspace-1", CreatedByID: "user-1", Title: id,
			ContentProfile: models.ContentProfileShortVideo, SourceText: id, SourceContent: id,
			Status: models.PublicationStatusDraft, CreatedAt: now, UpdatedAt: now,
		})
	}
	for _, destination := range [][2]string{{"both", "account-a"}, {"both", "account-b"}, {"only-b", "account-b"}} {
		rows = append(rows, &models.Rendition{
			ID: destination[0] + "-" + destination[1], PublicationID: destination[0], SocialAccountID: destination[1],
			TargetKey: destination[1], Platform: "youtube", Profile: models.ContentProfileShortVideo,
			Status: models.RenditionStatusDraft, CreatedAt: now, UpdatedAt: now,
		})
	}
	for _, row := range rows {
		_, err := db.NewInsert().Model(row).Exec(ctx)
		require.NoError(t, err)
	}
	handler := &PublicationHandler{db: db}
	list := func(accountID string) []string {
		page, err := handler.listPublicationsPage(ctx, &ListPublicationsInput{
			WorkspaceID: "workspace-1", AccountID: accountID, Limit: 50,
		}, "")
		require.NoError(t, err)
		ids := make([]string, 0, len(page.Body))
		for _, publication := range page.Body {
			ids = append(ids, publication.ID)
		}
		return ids
	}

	require.ElementsMatch(t, []string{"both"}, list("account-a"))
	require.ElementsMatch(t, []string{"both", "only-b"}, list("account-b"))
	require.Empty(t, list("account-missing"))
	require.ElementsMatch(t, []string{"both", "only-b", "nowhere"}, list(""))
}

// The four activity buckets split a Workspace's posts, and "all" is exactly
// those four together: a failure the person dismissed is in none of them.
func TestTheAllActivityBucketHoldsWhatTheOtherBucketsHoldTogether(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	ctx := context.Background()
	now := time.Date(2026, time.December, 21, 12, 0, 0, 0, time.UTC)
	seedFKWorkspace(t, db, "workspace-1", "", "user-1")
	posts := []models.Publication{
		{ID: "draft", Status: models.PublicationStatusDraft},
		{ID: "ready-undated", Status: models.PublicationStatusReady},
		{ID: "ready-dated", Status: models.PublicationStatusReady, ScheduledAt: now.AddDate(0, 0, 1)},
		{ID: "scheduled", Status: models.PublicationStatusScheduled, ScheduledAt: now.AddDate(0, 0, 2)},
		{ID: "publishing", Status: models.PublicationStatusPublishing, ScheduledAt: now},
		{ID: "published", Status: models.PublicationStatusPublished, ScheduledAt: now.AddDate(0, 0, -1)},
		{ID: "failed", Status: models.PublicationStatusFailed, ScheduledAt: now.AddDate(0, 0, -2)},
		{ID: "failed-dismissed", Status: models.PublicationStatusFailed, ScheduledAt: now.AddDate(0, 0, -3), FailureDismissedAt: now},
	}
	for index := range posts {
		posts[index].WorkspaceID = "workspace-1"
		posts[index].CreatedByID = "user-1"
		posts[index].ContentProfile = models.ContentProfileShortText
		posts[index].CreatedAt = now.Add(time.Duration(index) * time.Minute)
		posts[index].UpdatedAt = posts[index].CreatedAt
	}
	_, err := db.NewInsert().Model(&posts).Exec(ctx)
	require.NoError(t, err)
	handler := &PublicationHandler{db: db}
	list := func(bucket string) []string {
		page, err := handler.listPublicationsPage(ctx, &ListPublicationsInput{
			WorkspaceID: "workspace-1", ActivityBucket: bucket, Limit: 50,
		}, "")
		require.NoError(t, err)
		require.Equal(t, len(page.Body), page.TotalCount)
		ids := make([]string, 0, len(page.Body))
		for _, publication := range page.Body {
			ids = append(ids, publication.ID)
		}
		return ids
	}

	require.ElementsMatch(t, []string{"draft", "ready-undated"}, list("draft"))
	require.ElementsMatch(t, []string{"ready-dated", "scheduled", "publishing"}, list("scheduled"))
	require.ElementsMatch(t, []string{"published"}, list("published"))
	require.ElementsMatch(t, []string{"failed"}, list("failed"))
	// Newest first, like every list that is not a calendar.
	require.Equal(t,
		[]string{"failed", "published", "publishing", "scheduled", "ready-dated", "ready-undated", "draft"},
		list("all"),
	)
}
