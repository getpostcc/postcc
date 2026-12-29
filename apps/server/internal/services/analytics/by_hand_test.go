package analytics

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/byhand"
	"github.com/stretchr/testify/require"
)

// The numbers of a platform left to people stay with the person: a request
// without one gets neither its accounts nor its posts, even when it asks for
// that account alone, and collects nothing there.
func TestResultsOfAPlatformLeftToPeopleStayWithThePerson(t *testing.T) {
	db := newAnalyticsTestDB(t)
	now := time.Now().UTC()
	account := seedAnalyticsAccount(t, db, "")
	channel := models.SocialAccount{ID: "channel", WorkspaceID: account.WorkspaceID, Slug: "channel", Platform: "youtube", AccountID: "UC-1", AccountUsername: "Seaside", AccessTokenEnc: []byte("encrypted"), IsActive: true, CreatedAt: now}
	_, err := db.NewInsert().Model(&channel).Exec(t.Context())
	require.NoError(t, err)
	post := seedAnalyticsPublication(t, db, account.WorkspaceID, "film", now.Add(-24*time.Hour))
	for _, target := range []models.SocialAccount{account, channel} {
		_, err = db.NewInsert().Model(&models.Rendition{ID: "on-" + target.ID, PublicationID: post.ID, SocialAccountID: target.ID, TargetKey: target.ID, Platform: target.Platform, Status: models.RenditionStatusPublished, ExternalID: "remote-" + target.ID, CreatedAt: now, UpdatedAt: now}).Exec(t.Context())
		require.NoError(t, err)
		_, err = db.NewInsert().Model(&models.AnalyticsRenditionSnapshot{ID: "of-" + target.ID, WorkspaceID: account.WorkspaceID, PublicationID: post.ID, RenditionID: "on-" + target.ID, SocialAccountID: target.ID, Platform: target.Platform, MetricsJSON: `{"views":100}`, MetricMetadataJSON: "{}", CapturedAt: now.Add(-time.Hour)}).Exec(t.Context())
		require.NoError(t, err)
	}
	service := NewService(db, staticTokenSource{})
	service.SetFeatureGate(alwaysEnabledGate{})
	for _, name := range []string{"test", "youtube"} {
		service.SetProvider(name, &fakeAnalyticsAdapter{support: platform.AnalyticsSupport{Account: true, Content: true}})
	}
	byhand.SetPlatforms([]string{"youtube"})
	t.Cleanup(func() { byhand.SetPlatforms(nil) })
	alone := byhand.WithoutPerson(t.Context())

	whole, err := service.OverviewWithOptions(t.Context(), account.WorkspaceID, 30, OverviewOptions{})
	require.NoError(t, err)
	require.Len(t, whole.Accounts, 2)
	partial, err := service.OverviewWithOptions(alone, account.WorkspaceID, 30, OverviewOptions{})
	require.NoError(t, err)
	require.Len(t, partial.Accounts, 1)
	require.Equal(t, 1, partial.ContentTotal)
	requireNothingOfTheChannel(t, partial)
	for _, options := range []OverviewOptions{{AccountID: channel.ID}, {AccountIDs: []string{channel.ID}}} {
		none, err := service.OverviewWithOptions(alone, account.WorkspaceID, 30, options)
		require.NoError(t, err)
		require.Zero(t, none.ContentTotal)
		requireNothingOfTheChannel(t, none)
	}

	_, err = service.RefreshWorkspace(alone, account.WorkspaceID)
	require.NoError(t, err)
	var jobs []models.Job
	require.NoError(t, db.NewSelect().Model(&jobs).Scan(t.Context()))
	require.NotEmpty(t, jobs)
	for _, job := range jobs {
		require.NotContains(t, job.Payload, "channel")
	}
}

func requireNothingOfTheChannel(t *testing.T, overview Overview) {
	t.Helper()
	encoded, err := json.Marshal(overview)
	require.NoError(t, err)
	for _, mark := range []string{"youtube", "channel", "Seaside", "UC-1"} {
		require.NotContains(t, string(encoded), mark)
	}
}
