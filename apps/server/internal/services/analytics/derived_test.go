package analytics

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/platform"
	"github.com/stretchr/testify/require"
)

func derivedTestContent(id, accountID, provider string, publishedAt time.Time, views, likes int64) ContentOverview {
	values := platform.AnalyticsValues{platform.MetricViews: views, platform.MetricLikes: likes}
	item := insightTestContent(id, accountID, provider, publishedAt, likes, legacyMetricMetadata(values, platform.AnalyticsMetricSubjectContent, provider))
	item.Metrics = values
	item.PublicationID = item.Reference.PublicationID
	item.Status, item.MetricAvailability = string(platform.AnalyticsStatusOK), "available"
	item.ReportedOnly = ReportedOnly(provider)
	return item
}

// Everything PostCC works out itself leaves YouTube out; the numbers YouTube
// reports stay visible on their own rows.
func TestReportedOnlyNumbersAreNeverCalculatedWith(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	content := []ContentOverview{
		derivedTestContent("video-1", "channel", "youtube", now, 9000, 700),
		derivedTestContent("video-2", "channel", "youtube", now, 10, 1),
		derivedTestContent("video-3", "channel", "youtube", now, 10, 1),
		derivedTestContent("post-1", "sky", "bluesky", now, 100, 5),
		derivedTestContent("post-2", "sky", "bluesky", now, 50, 4),
	}
	followers := func(id, provider string, first, last int64) AccountOverview {
		values := platform.AnalyticsValues{platform.MetricFollowers: last}
		series, delta := followerSeriesDelta([]SeriesPoint{{Date: "2026-12-01", Value: first}, {Date: "2026-12-02", Value: last}})
		if ReportedOnly(provider) {
			delta = nil
		}
		return AccountOverview{ID: id, Platform: provider, Username: id, Metrics: values, MetricMetadata: legacyMetricMetadata(values, platform.AnalyticsMetricSubjectAccount, provider), FollowerSeries: series, FollowerDelta: delta, ReportedOnly: ReportedOnly(provider)}
	}
	channel, sky := followers("channel", "youtube", 5000, 4000), followers("sky", "bluesky", 10, 12)
	projectContentVisibility(content)

	mixed := summarizeWholeAccountContent(content)
	require.Equal(t, MetricSummary{Value: 150, Measured: 2, Excluded: 3}, mixed.Visibility)
	require.Equal(t, MetricSummary{Value: 9, Measured: 2, Excluded: 3}, mixed.Engagement)
	summary := selectedFollowerSummary([]AccountOverview{channel, sky})
	require.EqualValues(t, 12, summary.Value)
	require.EqualValues(t, 2, *summary.Delta)
	require.Equal(t, 1, summary.Excluded)
	require.Equal(t, sky.FollowerSeries, combinedFollowerSeries([]AccountOverview{channel, sky}))

	// One channel alone keeps the plain sum of its views, marked as not comparable.
	alone := summarizeWholeAccountContent(content[:3])
	require.Equal(t, MetricSummary{Value: 9020, Measured: 3, ReportedOnly: true}, alone.Visibility)
	require.Equal(t, MetricSummary{Excluded: 3}, alone.Engagement)
	require.Nil(t, selectedFollowerSummary([]AccountOverview{channel}).Delta)
	// Two channels may belong to different owners and are not added up.
	other := derivedTestContent("video-4", "channel-2", "youtube", now, 40, 1)
	require.Equal(t, MetricSummary{Excluded: 4}, summarizeWholeAccountContent(append(content[:3:3], other)).Visibility)

	require.Empty(t, dailyFollowerTrend([]AccountOverview{channel}))
	for _, item := range buildHighlights(content, "visibility") {
		require.NotEqual(t, "youtube", item.Platform)
	}
	require.Empty(t, buildTakeaways(content[:3], []AccountOverview{channel}))
	for _, insight := range buildOverviewInsights(content[:3], []AccountOverview{channel}, now.AddDate(0, 0, -1), now) {
		require.Equal(t, InsightStatusInsufficientData, insight.Status, insight.Kind)
	}

	performance := buildAccountPerformance(content, []AccountOverview{channel, sky})
	require.Equal(t, "sky", performance[0].AccountID, "a channel is listed after the accounts that can be ranked")
	require.EqualValues(t, 9020, performance[1].Visibility.Value)
	require.Zero(t, performance[1].Engagement.Measured)
	require.Nil(t, performance[1].FollowerDelta)

	// Two channels are not ranked against each other either: they go by name.
	channelContent := []ContentOverview{
		derivedTestContent("post-3", "sky", "bluesky", now, 100, 5),
		derivedTestContent("video-5", "b-channel", "youtube", now, 9000, 1),
		derivedTestContent("video-6", "a-channel", "youtube", now, 10, 1),
	}
	projectContentVisibility(channelContent)
	channels := buildAccountPerformance(channelContent, nil)
	require.Equal(t, []string{"sky", "a-channel", "b-channel"}, []string{channels[0].AccountID, channels[1].AccountID, channels[2].AccountID})

	posts := exportPostsTable(content, []string{platform.MetricViews}, time.UTC)
	require.Nil(t, posts.Rows[0][6], "no engagement total is worked out for a YouTube video")
	require.EqualValues(t, 9000, posts.Rows[0][7])
	grouped := exportGroupedTable(content, []string{platform.MetricViews}, ExportGroupMonth, time.UTC)
	require.Equal(t, []any{now.Format("2006-01"), 5, int64(9), int64(150)}, grouped.Rows[0][:4])
}

func TestReportedOnlySnapshotsMakeNoDailyChange(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	rows := func(provider string) []renditionTrendRow {
		row := renditionTrendRow{RenditionID: "r", SocialAccountID: "a", Platform: provider, MetricMetadataJSON: "{}", PublishedAt: now, Day: "2026-12-01", MetricsJSON: `{"views":10,"likes":1}`}
		later := row
		later.Day, later.MetricsJSON = "2026-12-02", `{"views":30,"likes":2}`
		return []renditionTrendRow{row, later}
	}
	for provider, days := range map[string]int{"youtube": 0, "bluesky": 2} {
		engagement, views, visibility := map[string][]DailyBreakdownItem{}, map[string][]DailyBreakdownItem{}, map[string][]DailyBreakdownItem{}
		appendRenditionTrend(rows(provider), now.Add(-time.Hour), engagement, views, visibility)
		require.Len(t, engagement, days, provider)
		require.Len(t, views, days, provider)
		require.Len(t, visibility, days, provider)
	}
}

// Ranked orders put YouTube videos after the posts that can be ranked, by date
// and not by views. By date they stand among the others.
func TestReportedOnlyContentIsNeverRanked(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	order := func(sort string) (rows, posts []string) {
		content := []ContentOverview{
			derivedTestContent("video-old", "channel", "youtube", now.Add(-4*time.Hour), 9000, 700),
			derivedTestContent("post-few", "sky", "bluesky", now.Add(-3*time.Hour), 50, 4),
			derivedTestContent("video-new", "channel", "youtube", now.Add(-2*time.Hour), 10, 1),
			derivedTestContent("post-many", "sky", "bluesky", now.Add(-5*time.Hour), 100, 5),
		}
		for i := range content {
			if !content[i].ReportedOnly {
				content[i].Engagement = projectedContentEngagement(content[i].Metrics, content[i].MetricMetadata)
			}
		}
		projectContentVisibility(content)
		orderContentOverviews(content, sort)
		for _, item := range content {
			rows = append(rows, item.Reference.RenditionID)
		}
		for _, publication := range buildPublicationOverviews(content) {
			posts = append(posts, publication.Renditions[0].Reference.RenditionID)
		}
		return rows, posts
	}
	ranked := []string{"post-many", "post-few", "video-new", "video-old"}
	for _, sort := range []string{"visibility", "views", "engagement"} {
		rows, posts := order(sort)
		require.Equal(t, ranked, rows, sort)
		require.Equal(t, ranked, posts, sort)
	}
	rows, _ := order("newest")
	require.Equal(t, []string{"video-new", "post-few", "video-old", "post-many"}, rows)
}
