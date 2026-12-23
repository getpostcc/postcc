package postingplans_test

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/postingplans"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

var (
	shanghai = mustLocation("Asia/Shanghai")
	// Monday 21 December 2026, 07:00 in Shanghai.
	monday  = time.Date(2026, 12, 21, 7, 0, 0, 0, shanghai)
	created = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
)

func mustLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

func at(day, hour, minute int) time.Time {
	return time.Date(2026, 12, day, hour, minute, 0, 0, shanghai).UTC()
}

func everyDay() []int { return []int{0, 1, 2, 3, 4, 5, 6} }

func seedWorkspace(t *testing.T, db *bun.DB, id string, accounts ...string) {
	t.Helper()
	_, err := db.NewInsert().Model(&models.Organization{ID: "organization-" + id, Name: id, CreatedByID: "user-1", CreatedAt: created, UpdatedAt: created}).Exec(t.Context())
	require.NoError(t, err)
	_, err = db.NewInsert().Model(&models.Workspace{ID: id, OrganizationID: "organization-" + id, Name: id, Timezone: "Asia/Shanghai", CreatedAt: created}).Exec(t.Context())
	require.NoError(t, err)
	for _, account := range accounts {
		_, err := db.NewInsert().Model(&models.SocialAccount{
			ID: account, WorkspaceID: id, Slug: account, Platform: "tiktok", AccountID: "provider-" + account,
			AccountUsername: account, AccessTokenEnc: []byte("encrypted"), IsActive: true, CreatedAt: created,
		}).Exec(t.Context())
		require.NoError(t, err)
	}
}

// seedScheduledPost stores a post scheduled at the given time on the accounts.
func seedScheduledPost(t *testing.T, db *bun.DB, workspaceID, id string, when time.Time, accounts ...string) {
	t.Helper()
	_, err := db.NewInsert().Model(&models.Publication{
		ID: id, WorkspaceID: workspaceID, CreatedByID: "user-1", Title: id, Intent: "post",
		ContentProfile: "short_text", SourceText: id, SourceContent: id, Status: models.PublicationStatusScheduled,
		ScheduledAt: when, CreatedAt: created, UpdatedAt: created,
	}).Exec(t.Context())
	require.NoError(t, err)
	for _, account := range accounts {
		_, err := db.NewInsert().Model(&models.Rendition{
			ID: id + "-" + account, PublicationID: id, SocialAccountID: account, TargetKey: account,
			Platform: "tiktok", Profile: "short_text", SettingsJSON: "{}", Status: models.RenditionStatusScheduled,
			CreatedAt: created, UpdatedAt: created,
		}).Exec(t.Context())
		require.NoError(t, err)
	}
}

func savePlan(t *testing.T, db *bun.DB, planID, name string, times ...postingplans.TimeInput) postingplans.Plan {
	t.Helper()
	input := postingplans.SaveInput{PlanID: planID, Times: &times}
	if name != "" {
		input.Name = &name
	}
	plan, err := postingplans.Save(t.Context(), db, "studio", input)
	require.NoError(t, err)
	return plan
}

func place(t *testing.T, db *bun.DB, planID string, count, delay int, accounts ...string) postingplans.PlaceResult {
	t.Helper()
	result, err := postingplans.Place(t.Context(), db, postingplans.PlaceInput{
		WorkspaceID: "studio", PlanID: planID, AccountIDs: accounts, Count: count,
		After: monday, Location: shanghai, DelayMinutes: delay,
	})
	require.NoError(t, err)
	require.Len(t, result.Placements, count)
	return result
}

func TestPlansKeepTheWorkspaceScheduleAsTheDefault(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	seedWorkspace(t, db, "studio", "tiktok-1")
	seedWorkspace(t, db, "elsewhere", "foreign-1")
	// A time written by the older posting schedule endpoints.
	_, err := db.NewInsert().Model(&models.PostingSchedule{ID: "legacy", WorkspaceID: "studio", DayOfWeek: 1, UTCHour: 10, IsActive: true}).Exec(t.Context())
	require.NoError(t, err)

	daily := savePlan(t, db, "", "Short videos daily",
		postingplans.TimeInput{Days: everyDay(), Hour: 9},
		postingplans.TimeInput{Days: []int{1, 1}, Hour: 9},
		postingplans.TimeInput{Days: []int{3}, Hour: 21, Minute: 30, AccountID: "tiktok-1"},
	)
	require.Equal(t, "Short videos daily", daily.Name)
	require.Len(t, daily.Times, 8, "one row per day, repeats dropped")

	plans, err := postingplans.List(t.Context(), db, "studio")
	require.NoError(t, err)
	require.Len(t, plans, 2)
	require.True(t, plans[0].Default)
	require.Equal(t, postingplans.DefaultPlanID, plans[0].ID)
	require.Len(t, plans[0].Times, 1)
	require.Equal(t, "legacy", plans[0].Times[0].ID)
	require.Equal(t, daily.ID, plans[1].ID)

	renamed := "  Shorts   daily "
	updated, err := postingplans.Save(t.Context(), db, "studio", postingplans.SaveInput{PlanID: daily.ID, Name: &renamed})
	require.NoError(t, err)
	require.Equal(t, "Shorts daily", updated.Name)
	require.Len(t, updated.Times, 8, "times stay when only the name changes")

	duplicate := "shorts DAILY"
	_, err = postingplans.Save(t.Context(), db, "studio", postingplans.SaveInput{Name: &duplicate})
	require.ErrorIs(t, err, postingplans.ErrInvalid)

	foreign := []postingplans.TimeInput{{Days: []int{1}, Hour: 9, AccountID: "foreign-1"}}
	_, err = postingplans.Save(t.Context(), db, "studio", postingplans.SaveInput{PlanID: daily.ID, Times: &foreign})
	require.ErrorIs(t, err, postingplans.ErrInvalid)

	// Saving the default plan replaces its times and leaves the named plan alone.
	savePlan(t, db, postingplans.DefaultPlanID, "", postingplans.TimeInput{Days: []int{5}, Hour: 18})
	plans, err = postingplans.List(t.Context(), db, "studio")
	require.NoError(t, err)
	require.Len(t, plans[0].Times, 1)
	require.Equal(t, 18, plans[0].Times[0].Hour)
	require.Len(t, plans[1].Times, 8)

	require.ErrorIs(t, postingplans.Delete(t.Context(), db, "studio", postingplans.DefaultPlanID), postingplans.ErrInvalid)
	require.ErrorIs(t, postingplans.Delete(t.Context(), db, "elsewhere", daily.ID), postingplans.ErrNotFound)
	require.NoError(t, postingplans.Delete(t.Context(), db, "studio", daily.ID))
	remaining, err := db.NewSelect().Model((*models.PostingSchedule)(nil)).Where("workspace_id = ?", "studio").Count(t.Context())
	require.NoError(t, err)
	require.EqualValues(t, 1, remaining, "the plan's times go with it")
}

func TestAPostGoesOutOnAllItsAccountsAtTheNextTimeFreeForEveryOne(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	seedWorkspace(t, db, "studio", "tiktok-1", "youtube-1")
	plan := savePlan(t, db, "", "Daily",
		postingplans.TimeInput{Days: everyDay(), Hour: 9},
		postingplans.TimeInput{Days: everyDay(), Hour: 12},
	)
	// TikTok already has a post at 09:00 on Monday.
	seedScheduledPost(t, db, "studio", "earlier", at(21, 9, 0), "tiktok-1")

	result := place(t, db, plan.ID, 3, 0, "tiktok-1", "youtube-1")
	require.False(t, result.Customary)
	for index, want := range []time.Time{at(21, 12, 0), at(22, 9, 0), at(22, 12, 0)} {
		placement := result.Placements[index]
		require.Equal(t, want, placement.At, "post %d", index+1)
		require.True(t, placement.SameTime())
		require.Len(t, placement.Destinations, 2)
	}
}

func TestAnAccountWithTimesOfItsOwnKeepsToThem(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	seedWorkspace(t, db, "studio", "tiktok-1", "youtube-1")
	plan := savePlan(t, db, "", "Mixed",
		postingplans.TimeInput{Days: everyDay(), Hour: 20},
		postingplans.TimeInput{Days: everyDay(), Hour: 9, AccountID: "tiktok-1"},
		postingplans.TimeInput{Days: everyDay(), Hour: 12, AccountID: "tiktok-1"},
	)

	result := place(t, db, plan.ID, 2, 0, "tiktok-1", "youtube-1")
	first, second := result.Placements[0], result.Placements[1]
	require.False(t, first.SameTime())
	require.Equal(t, at(21, 9, 0), first.At, "the post's time is its earliest account time")
	require.Equal(t, []postingplans.DestinationTime{
		{AccountID: "tiktok-1", At: at(21, 9, 0)}, {AccountID: "youtube-1", At: at(21, 20, 0)},
	}, first.Destinations)
	require.Equal(t, []postingplans.DestinationTime{
		{AccountID: "tiktok-1", At: at(21, 12, 0)}, {AccountID: "youtube-1", At: at(22, 20, 0)},
	}, second.Destinations)
}

func TestRandomDelayKeepsPostsApart(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	seedWorkspace(t, db, "studio", "tiktok-1")
	plan := savePlan(t, db, "", "Morning",
		postingplans.TimeInput{Days: everyDay(), Hour: 9},
		postingplans.TimeInput{Days: everyDay(), Hour: 9, Minute: 5},
		postingplans.TimeInput{Days: everyDay(), Hour: 9, Minute: 30},
	)
	seedScheduledPost(t, db, "studio", "earlier", at(21, 9, 0), "tiktok-1")

	// Both posts may move by up to 5 minutes, so 09:05 could collide.
	result := place(t, db, plan.ID, 1, 5, "tiktok-1")
	require.Equal(t, at(21, 9, 30), result.Placements[0].At)
}

func TestAnEmptyDefaultPlanUsesCustomaryHoursAndAnEmptyNamedPlanRefuses(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	seedWorkspace(t, db, "studio", "tiktok-1")

	result := place(t, db, postingplans.DefaultPlanID, 1, 0, "tiktok-1")
	require.True(t, result.Customary)
	require.Equal(t, at(21, 8, 0), result.Placements[0].At)

	empty := savePlan(t, db, "", "Empty")
	_, err := postingplans.Place(t.Context(), db, postingplans.PlaceInput{
		WorkspaceID: "studio", PlanID: empty.ID, AccountIDs: []string{"tiktok-1"}, Count: 1, After: monday, Location: shanghai,
	})
	require.ErrorIs(t, err, postingplans.ErrInvalid)
}
