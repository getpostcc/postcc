package videoprocessing

import (
	"testing"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

func TestEnqueuePendingAnalysisSkipsUploadsThatFailed(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	for _, row := range []any{&models.Organization{ID: "o", Name: "Org"}, &models.Workspace{ID: "w", OrganizationID: "o", Name: "Workspace"}} {
		_, err := db.NewInsert().Model(row).Exec(t.Context())
		require.NoError(t, err)
	}
	media := []models.MediaAttachment{
		// A second upload of a file the workspace has: the row stays, the file does not.
		{ID: "failed-upload", FileHash: "pending:failed-upload", ProcessingStatus: statusFailed, AnalysisStatus: statusPending},
		{ID: "uploading", FileHash: "pending:uploading", ProcessingStatus: "uploading", AnalysisStatus: statusPending},
		{ID: "never-analyzed", FileHash: "sha256:1", ProcessingStatus: statusReady, AnalysisStatus: statusPending},
		{ID: "interrupted", FileHash: "sha256:2", ProcessingStatus: statusFailed, AnalysisStatus: statusPending},
	}
	for index := range media {
		media[index].WorkspaceID, media[index].MimeType = "w", "video/mp4"
		media[index].FilePath, media[index].OriginalFilename = media[index].ID+".mp4", media[index].ID+".mp4"
	}
	_, err := db.NewInsert().Model(&media).Exec(t.Context())
	require.NoError(t, err)

	require.NoError(t, NewService(db, nil, nil).EnqueuePendingAnalysis(t.Context()))

	var queued []string
	require.NoError(t, db.NewSelect().Model((*models.Job)(nil)).Column("id").Where("type = ?", JobTypeAnalyze).Scan(t.Context(), &queued))
	require.ElementsMatch(t, []string{analysisJobID("never-analyzed"), analysisJobID("interrupted")}, queued)
}
