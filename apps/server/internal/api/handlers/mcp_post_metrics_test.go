package handlers

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/stretchr/testify/require"
)

// YouTube allows showing its numbers and not calculating from them, so an
// assistant gets them on their own row, with no engagement and in no total.
func TestMCPPostMetricsKeepsYouTubeOutOfTotals(t *testing.T) {
	t.Parallel()
	srv := newMCPPublishTestServer(t)
	srv.handler.SetToolMode("")
	ctx, now := t.Context(), time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	insert := func(model any) {
		t.Helper()
		_, err := srv.db.NewInsert().Model(model).Exec(ctx)
		require.NoError(t, err)
	}
	insert(&models.SocialAccount{ID: "account-sky", WorkspaceID: "ws-1", Platform: "bluesky", AccountID: "did:1", AccountUsername: "sky", Slug: "sky", AccessTokenEnc: []byte("token"), IsActive: true, CreatedAt: now})
	insert(&models.Publication{ID: "sent", WorkspaceID: "ws-1", CreatedByID: "user-1", Title: "sent", Intent: "post", ContentProfile: "long_video", SourceText: "sent", SourceContent: "sent", Status: models.PublicationStatusPublished, CreatedAt: now, UpdatedAt: now})
	for platformName, account := range map[string]string{"youtube": "account-youtube", "bluesky": "account-sky"} {
		insert(&models.Rendition{ID: "r-" + platformName, PublicationID: "sent", SocialAccountID: account, TargetKey: account, Platform: platformName, Profile: "long_video", Status: models.RenditionStatusPublished, SettingsJSON: "{}", CreatedAt: now, UpdatedAt: now})
		insert(&models.AnalyticsRenditionSnapshot{ID: "s-" + platformName, WorkspaceID: "ws-1", PublicationID: "sent", RenditionID: "r-" + platformName, SocialAccountID: account, Platform: platformName, MetricsJSON: `{"views":100,"likes":7}`, MetricMetadataJSON: "{}", CapturedAt: now})
	}

	result := mcpRequireToolSuccess(t, srv, "metrics", "get_post_metrics", map[string]any{"post_id": "sent"})
	encoded, err := json.Marshal(result["structuredContent"])
	require.NoError(t, err)
	var out struct {
		Variants []mcpVariantMetrics `json:"variants"`
		Totals   map[string]int64    `json:"totals"`
	}
	require.NoError(t, json.Unmarshal(encoded, &out))
	require.Equal(t, map[string]int64{"views": 100, "engagements": 7, "reactions": 0, "impressions": 0, "reach": 0}, out.Totals)
	require.Len(t, out.Variants, 2)
	for _, variant := range out.Variants {
		require.EqualValues(t, 100, variant.Views)
		require.Equal(t, variant.Platform == "youtube", variant.ReportedOnly)
		if variant.ReportedOnly {
			require.Zero(t, variant.Engagements)
			require.Equal(t, []string{"views"}, variant.Measured)
		}
	}
}
