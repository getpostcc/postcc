package analytics

import (
	"fmt"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

func resultsAt(day time.Time, hour int, values ...int64) []timedResult {
	results := make([]timedResult, 0, len(values))
	for index, value := range values {
		results = append(results, timedResult{publishedAt: day.AddDate(0, 0, index).Add(time.Duration(hour) * time.Hour), value: value})
	}
	return results
}

func TestRecommendedOwnHoursPickTheHourWhosePostsStandAboveTheAccountsUsual(t *testing.T) {
	t.Parallel()
	day := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	measured := append(resultsAt(day, 20, 900, 950, 1000, 1100), resultsAt(day, 8, 10, 20, 30, 40)...)
	measured = append(measured, resultsAt(day, 13, 400, 410, 420, 430)...)

	hours, sample := recommendedOwnHours(map[string][]timedResult{"account-1": measured}, time.UTC)

	require.Equal(t, []int{20}, hours, "the middling and the weak hour are not recommended")
	require.Equal(t, 12, sample)
}

func TestRecommendedOwnHoursFollowTheWorkspaceClock(t *testing.T) {
	t.Parallel()
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)
	day := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	measured := append(resultsAt(day, 12, 900, 950, 1000, 1100, 1200, 1300), resultsAt(day, 1, 10, 20, 30, 40, 50, 60)...)

	hours, _ := recommendedOwnHours(map[string][]timedResult{"account-1": measured}, shanghai)

	require.Equal(t, []int{20}, hours, "12:00 UTC is 20:00 in Shanghai")
}

// Posting at one hour only says nothing about the other hours, so there is
// nothing to recommend from.
func TestRecommendedOwnHoursNeedSomethingToCompare(t *testing.T) {
	t.Parallel()
	day := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)

	hours, sample := recommendedOwnHours(map[string][]timedResult{
		"account-1": resultsAt(day, 18, 5, 900, 40, 12, 300, 77, 1000, 3, 250, 60),
	}, time.UTC)

	require.Empty(t, hours)
	require.Equal(t, 10, sample)
}

// One runaway post must not make its hour the answer.
func TestRecommendedOwnHoursIgnoreASingleRunawayPost(t *testing.T) {
	t.Parallel()
	day := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	measured := append(resultsAt(day, 9, 100, 110, 120, 130, 140, 150, 160, 170, 180, 190), resultsAt(day, 23, 5_000_000)...)

	hours, _ := recommendedOwnHours(map[string][]timedResult{"account-1": measured}, time.UTC)

	require.NotContains(t, hours, 23)
}

// A small account's good hour counts as much as a large account's: each post
// is placed among its own account's posts.
func TestRecommendedOwnHoursWeighAccountsAlike(t *testing.T) {
	t.Parallel()
	day := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	large := append(resultsAt(day, 7, 800_000, 810_000, 820_000, 830_000, 840_000), resultsAt(day, 19, 900_000, 910_000, 920_000, 930_000, 940_000)...)
	small := append(resultsAt(day, 7, 10, 11, 12, 13, 14), resultsAt(day, 19, 90, 91, 92, 93, 94)...)

	hours, sample := recommendedOwnHours(map[string][]timedResult{"large": large, "small": small}, time.UTC)

	require.Equal(t, []int{19}, hours)
	require.Equal(t, 20, sample)
}

func TestNextTimeAtHourLeavesRoomToFinishThePost(t *testing.T) {
	t.Parallel()
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)
	now := time.Date(2026, 12, 18, 9, 50, 0, 0, time.UTC) // 17:50 in Shanghai

	require.Equal(t, time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC), nextTimeAtHour(now, shanghai, 20))
	require.Equal(t, time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC), nextTimeAtHour(now, shanghai, 18), "ten minutes away is too close")
	require.Equal(t, time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC), nextTimeAtHour(now, shanghai, 8))
}

func seedTimedPost(t *testing.T, db *bun.DB, account models.SocialAccount, id string, publishedAt time.Time, metrics string) {
	t.Helper()
	publication := models.Publication{
		ID: id, WorkspaceID: account.WorkspaceID, CreatedByID: "user-1", Title: id,
		Intent: "post", ContentProfile: "short_text", SourceText: id, SourceContent: id,
		Status: models.PublicationStatusPublished, ActualRunAt: publishedAt, CreatedAt: publishedAt, UpdatedAt: publishedAt,
	}
	_, err := db.NewInsert().Model(&publication).Exec(t.Context())
	require.NoError(t, err)
	rendition := models.Rendition{
		ID: id + "-out", PublicationID: id, SocialAccountID: account.ID, Platform: account.Platform,
		Status: models.RenditionStatusPublished, ExternalID: id,
	}
	_, err = db.NewInsert().Model(&rendition).Exec(t.Context())
	require.NoError(t, err)
	if metrics == "" {
		return
	}
	snapshot := models.AnalyticsRenditionSnapshot{
		ID: id + "-snapshot", WorkspaceID: account.WorkspaceID, PublicationID: id, RenditionID: rendition.ID,
		SocialAccountID: account.ID, Platform: account.Platform, MetricsJSON: metrics, CapturedAt: publishedAt.Add(80 * time.Hour),
	}
	_, err = db.NewInsert().Model(&snapshot).Exec(t.Context())
	require.NoError(t, err)
}

func seedTimedAccount(t *testing.T, db *bun.DB, id, provider string) models.SocialAccount {
	t.Helper()
	account := models.SocialAccount{
		ID: id, WorkspaceID: "workspace-1", Slug: id, Platform: provider, AccountID: "provider-" + id,
		AccountUsername: id, AccessTokenEnc: []byte("encrypted"), IsActive: true, CreatedAt: time.Now().UTC(),
	}
	_, err := db.NewInsert().Model(&account).Exec(t.Context())
	require.NoError(t, err)
	return account
}

func TestRecommendedTimesComeFromStoredResultsOfTheChosenAccounts(t *testing.T) {
	t.Parallel()
	db := newAnalyticsTestDB(t)
	_, err := db.NewUpdate().Model((*models.Workspace)(nil)).Set("timezone = ?", "Asia/Shanghai").Where("id = ?", "workspace-1").Exec(t.Context())
	require.NoError(t, err)
	now := time.Date(2026, 12, 18, 9, 50, 0, 0, time.UTC) // 17:50 in Shanghai
	day := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

	// Twelve posts: the six at 13:00 UTC (21:00 in Shanghai) were seen most.
	strong := seedTimedAccount(t, db, "strong", "test")
	for index := range 6 {
		seedTimedPost(t, db, strong, fmt.Sprintf("evening-%d", index), day.AddDate(0, 0, index).Add(13*time.Hour), fmt.Sprintf(`{"views":%d}`, 900+index))
		seedTimedPost(t, db, strong, fmt.Sprintf("dawn-%d", index), day.AddDate(0, 0, index).Add(22*time.Hour), fmt.Sprintf(`{"views":%d}`, 10+index))
	}
	// Still climbing: went out yesterday, so it is not compared yet.
	seedTimedPost(t, db, strong, "fresh", now.Add(-20*time.Hour), `{"views":5000000}`)
	// Never measured.
	seedTimedPost(t, db, strong, "unmeasured", day.Add(3*time.Hour), "")

	// Nine measured posts are too few to compare.
	thin := seedTimedAccount(t, db, "thin", "test")
	for index := range 9 {
		seedTimedPost(t, db, thin, fmt.Sprintf("thin-%d", index), day.AddDate(0, 0, index).Add(time.Duration(index%2)*5*time.Hour), fmt.Sprintf(`{"views":%d}`, index*100))
	}

	// YouTube's results may be shown but not scored.
	youtube := seedTimedAccount(t, db, "channel", "youtube")
	for index := range 6 {
		seedTimedPost(t, db, youtube, fmt.Sprintf("yt-high-%d", index), day.AddDate(0, 0, index).Add(3*time.Hour), fmt.Sprintf(`{"views":%d}`, 9000+index))
		seedTimedPost(t, db, youtube, fmt.Sprintf("yt-low-%d", index), day.AddDate(0, 0, index).Add(15*time.Hour), fmt.Sprintf(`{"views":%d}`, index))
	}

	service := NewService(db, staticTokenSource{})
	service.now = func() time.Time { return now }
	common := []int{8, 12, 18}

	everyone, err := service.RecommendedTimes(t.Context(), "workspace-1", RecommendedTimesOptions{CommonHours: common})
	require.NoError(t, err)
	require.Equal(t, "Asia/Shanghai", everyone.TimeZone)
	require.Equal(t, 12, everyone.Sample, "the fresh, the unmeasured, the thin account's and YouTube's posts are left out")
	require.Equal(t, []RecommendedTime{
		{At: time.Date(2026, 12, 18, 13, 0, 0, 0, time.UTC), Basis: RecommendedTimeBasisOwn},   // today 21:00
		{At: time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC), Basis: RecommendedTimeBasisCommon}, // tomorrow 08:00
		{At: time.Date(2026, 12, 19, 4, 0, 0, 0, time.UTC), Basis: RecommendedTimeBasisCommon}, // tomorrow 12:00
	}, everyone.Times)

	onlyThin, err := service.RecommendedTimes(t.Context(), "workspace-1", RecommendedTimesOptions{AccountIDs: []string{thin.ID, youtube.ID}, CommonHours: common})
	require.NoError(t, err)
	require.Zero(t, onlyThin.Sample)
	require.Equal(t, []RecommendedTime{
		{At: time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC), Basis: RecommendedTimeBasisCommon},  // tomorrow 08:00
		{At: time.Date(2026, 12, 19, 4, 0, 0, 0, time.UTC), Basis: RecommendedTimeBasisCommon},  // tomorrow 12:00
		{At: time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC), Basis: RecommendedTimeBasisCommon}, // tomorrow 18:00: today's is ten minutes away
	}, onlyThin.Times)
}
