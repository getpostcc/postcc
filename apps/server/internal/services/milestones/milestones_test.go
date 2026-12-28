package milestones_test

import (
	"context"
	"testing"
	"time"

	"github.com/openpost/backend/internal/appclient"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/milestones"
	"github.com/openpost/backend/internal/services/milestones/milestonestest"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

func on(ctx context.Context, platform, version string) context.Context {
	return appclient.NewContext(ctx, appclient.Client{Platform: platform, Version: version})
}

func newPeople(t *testing.T, ids ...string) *bun.DB {
	t.Helper()
	db := testdb.New(t)
	for _, id := range ids {
		_, err := db.NewInsert().Model(&models.User{ID: id, Email: id + "@example.com", Username: id}).Exec(t.Context())
		require.NoError(t, err)
	}
	return db
}

func TestOnlyTheFirstTimeCounts(t *testing.T) {
	t.Parallel()
	db := newPeople(t, "ada")
	phone, browser := on(t.Context(), appclient.IOS, "1.2.0"), on(t.Context(), appclient.Web, "")

	milestones.Reach(phone, db, "ada", milestones.WrotePost)
	var first time.Time
	require.NoError(t, db.NewRaw("SELECT reached_at FROM user_milestones").Scan(t.Context(), &first))
	milestones.Reach(browser, db, "ada", milestones.WrotePost)
	milestones.Expect(browser, db, "ada", milestones.WrotePost)
	require.Equal(t, map[string]string{"wrote_post": "ios 1.2.0"}, milestonestest.Of(t, db, "ada"))
	var after time.Time
	require.NoError(t, db.NewRaw("SELECT reached_at FROM user_milestones").Scan(t.Context(), &after))
	require.Equal(t, first, after)

	// A person who is gone, and a request that ended, are no reason to fail.
	milestones.Reach(phone, db, "nobody", milestones.WrotePost)
	milestones.Reach(phone, db, "", milestones.WrotePost)
	ended, end := context.WithCancel(phone)
	end()
	milestones.Reach(ended, db, "ada", milestones.ConnectedAccount)
	require.Equal(t, "ios 1.2.0", milestonestest.Of(t, db, "ada")["connected_account"])
}

func TestAStepThatEndsInAJobKeepsTheClientItWasAskedFrom(t *testing.T) {
	t.Parallel()
	db := newPeople(t, "ada", "bob")

	milestones.Expect(on(t.Context(), appclient.Web, ""), db, "ada", milestones.Published)
	milestones.Expect(on(t.Context(), appclient.Android, "2.0.1"), db, "ada", milestones.Published)
	require.Equal(t, "android 2.0.1 ...", milestonestest.Of(t, db, "ada")["published"])
	milestones.Reach(t.Context(), db, "ada", milestones.Published)
	require.Equal(t, "android 2.0.1", milestonestest.Of(t, db, "ada")["published"])

	milestones.Reach(t.Context(), db, "bob", milestones.Published)
	require.Equal(t, "other", milestonestest.Of(t, db, "bob")["published"], "nobody asked for it from the web or an app")
}

func TestWeeklyCountsHowManyAreLeftAtEachStep(t *testing.T) {
	t.Parallel()
	db := newPeople(t, "ada", "bob", "cleo", "dora", "early")
	now := time.Date(2027, time.January, 13, 9, 0, 0, 0, time.UTC) // a Wednesday
	monday := time.Date(2027, time.January, 11, 0, 0, 0, 0, time.UTC)
	reach := func(user, client string, at time.Time, steps ...milestones.Step) {
		for _, step := range steps {
			_, err := db.ExecContext(t.Context(),
				"INSERT INTO user_milestones (user_id, step, client, reached_at) VALUES (?, ?, ?, ?)", user, string(step), client, at)
			require.NoError(t, err)
		}
	}
	reach("ada", "ios", monday, milestones.SignedUp, milestones.ConnectedAccount, milestones.WrotePost, milestones.StartedTrial)
	reach("ada", "web", now, milestones.Published)
	reach("bob", "ios", now, milestones.SignedUp, milestones.WrotePost)
	reach("cleo", "web", monday.Add(-time.Minute), milestones.SignedUp)
	reach("cleo", "ios", now, milestones.ConnectedAccount)
	reach("early", "web", monday.AddDate(0, 0, -7).Add(-time.Minute), milestones.SignedUp)
	// Bob's post is on its way, and Dora had her account before steps were noted.
	milestones.Expect(on(t.Context(), appclient.IOS, "1.0.0"), db, "bob", milestones.Published)
	reach("dora", "web", now, milestones.WrotePost)

	cohorts, err := milestones.Weekly(t.Context(), db, 2, now)
	require.NoError(t, err)
	require.Len(t, cohorts, 2)
	require.True(t, cohorts[0].Week.Equal(monday))
	require.True(t, cohorts[1].Week.Equal(monday.AddDate(0, 0, -7)))
	cohorts[0].Week, cohorts[1].Week = time.Time{}, time.Time{}
	require.Equal(t, []milestones.Cohort{
		{Client: "ios", SignedUp: 2, ConnectedAccount: 1, WrotePost: 2, StartedTrial: 1, Published: 1},
		{Client: "web", SignedUp: 1, ConnectedAccount: 1},
	}, cohorts)

	_, err = db.NewDelete().Model((*models.User)(nil)).Where("id = ?", "ada").Exec(t.Context())
	require.NoError(t, err)
	require.Empty(t, milestonestest.Of(t, db, "ada"), "the steps go with the account")
	for day := range 7 {
		cohorts, err = milestones.Weekly(t.Context(), db, 1, monday.AddDate(0, 0, day).Add(23*time.Hour))
		require.NoError(t, err)
		require.Len(t, cohorts, 1, "the week runs from Monday to Sunday")
	}
}
