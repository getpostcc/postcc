package notifications

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/jobregistry"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/usage"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

func TestAllowanceLevelForMarksTheLastFifthAndTheEnd(t *testing.T) {
	t.Parallel()
	require.Equal(t, AllowanceFine, AllowanceLevelFor(10, 3))
	require.Equal(t, AllowanceLow, AllowanceLevelFor(10, 2))
	require.Equal(t, AllowanceUsedUp, AllowanceLevelFor(10, 0))
	require.Equal(t, AllowanceUsedUp, AllowanceLevelFor(10, -1), "more scheduled than the plan lets out")
	// A small limit still warns before its last post.
	require.Equal(t, AllowanceFine, AllowanceLevelFor(3, 2))
	require.Equal(t, AllowanceLow, AllowanceLevelFor(3, 1))
	require.Equal(t, AllowanceFine, AllowanceLevelFor(30, 7))
	require.Equal(t, AllowanceLow, AllowanceLevelFor(30, 6))
}

func nudgeNotifications(t *testing.T, db *bun.DB, userID string) []models.UserNotification {
	t.Helper()
	var rows []models.UserNotification
	require.NoError(t, db.NewSelect().Model(&rows).Where("user_id = ?", userID).Order("created_at ASC", "id ASC").Scan(t.Context()))
	return rows
}

// seedNudgeAccount adds the account that seedQueuedPublication publishes to.
func seedNudgeAccount(t *testing.T, db *bun.DB, id, workspaceID string) {
	t.Helper()
	_, err := db.NewInsert().Model(&models.SocialAccount{
		ID: id, WorkspaceID: workspaceID, Platform: "x", AccountID: "x-" + id, AccessTokenEnc: []byte("ciphertext"), IsActive: true,
	}).Exec(t.Context())
	require.NoError(t, err)
}

func seedNudgeMember(t *testing.T, db *bun.DB, userID, role string) {
	t.Helper()
	_, err := db.NewInsert().Model(&models.User{ID: userID, Email: userID + "@example.com", PasswordHash: "hash"}).Exec(t.Context())
	require.NoError(t, err)
	_, err = db.NewInsert().Model(&models.WorkspaceMember{
		WorkspaceID: "workspace-1", UserID: userID, Role: role, Status: models.WorkspaceMemberStatusActive,
	}).Exec(t.Context())
	require.NoError(t, err)
}

func TestPlanNudgeSweepTellsPublishersOnceWhenTheMonthRunsLowAndOnceWhenItIsUsedUp(t *testing.T) {
	db := notificationsTestDB(t)
	now := time.Date(2026, 9, 20, 9, 0, 0, 0, time.UTC)
	service := NewService(db, Options{EmailDelivery: &recordingNotificationSender{}, PublicURL: "https://app.openpost.test"})
	service.now = func() time.Time { return now }
	seedNudgeMember(t, db, "viewer-1", models.WorkspaceRoleViewer)
	seedNudgeAccount(t, db, "account-1", "workspace-1")
	counters := usage.NewService(db)
	_, err := counters.IncrementMonthly(t.Context(), "workspace-1", entitlements.LimitPublicationsMonthly, 8, now)
	require.NoError(t, err)

	// Without a plan that counts posts there is nothing to run out of.
	require.NoError(t, service.RunPlanNudgeSweep(t.Context()))
	require.Empty(t, nudgeNotifications(t, db, "user-1"))

	service.SetPlans(entitlements.NewSubscriptionService(db, entitlements.NewCloudBootstrapService()).
		WithFreePlan(entitlements.PlanSnapshot{PlanID: "free", Limits: map[entitlements.LimitKey]int64{entitlements.LimitPublicationsMonthly: 10}}))
	require.NoError(t, service.RunPlanNudgeSweep(t.Context()))
	require.NoError(t, service.RunPlanNudgeSweep(t.Context()), "the next hour finds the same state")

	told := nudgeNotifications(t, db, "user-1")
	require.Len(t, told, 1)
	require.Equal(t, TypeAllowanceLow, told[0].Type)
	require.Equal(t, "This month's posts are running low", told[0].Title)
	require.Equal(t, "2 of 10 posts are left this month.", told[0].Body)
	require.Equal(t, "/home", told[0].Href)
	require.Empty(t, nudgeNotifications(t, db, "viewer-1"), "someone who cannot publish is not told")
	emails, err := db.NewSelect().Model((*models.Job)(nil)).Where("type = ?", jobregistry.TypeNotificationEmail).Count(t.Context())
	require.NoError(t, err)
	require.EqualValues(t, 1, emails, "the email goes out once as well")

	// A post scheduled for this month takes a place too; the last two used up the month.
	seedQueuedPublication(t, db, "waiting", now.Add(24*time.Hour))
	_, err = counters.IncrementMonthly(t.Context(), "workspace-1", entitlements.LimitPublicationsMonthly, 1, now)
	require.NoError(t, err)
	require.NoError(t, service.RunPlanNudgeSweep(t.Context()))
	require.NoError(t, service.RunPlanNudgeSweep(t.Context()))

	told = nudgeNotifications(t, db, "user-1")
	require.Len(t, told, 2)
	bodies := map[string]string{}
	for _, notification := range told {
		bodies[notification.Title] = notification.Body
	}
	require.Equal(t, "All 10 posts of this month are published or scheduled. The count starts again next month.", bodies["This month's posts are used up"])
}

func seedSentPublication(t *testing.T, db *bun.DB, workspaceID, id string, sentAt time.Time) {
	t.Helper()
	_, err := db.NewInsert().Model(&models.Publication{
		ID: id, WorkspaceID: workspaceID, CreatedByID: "user-1", SourceText: id, SourceContent: id,
		Status: models.PublicationStatusPublished, ScheduledAt: sentAt, ActualRunAt: sentAt,
		MetadataJSON: "{}", ReleasePlanJSON: "{}", CreatedAt: sentAt.Add(-time.Hour), UpdatedAt: sentAt,
	}).Exec(t.Context())
	require.NoError(t, err)
	_, err = db.NewInsert().Model(&models.Rendition{
		ID: "rendition-" + id, PublicationID: id, SocialAccountID: "account-" + workspaceID, Platform: "x",
		Body: id, SettingsJSON: "{}", Status: models.RenditionStatusPublished, CreatedAt: sentAt.Add(-time.Hour), UpdatedAt: sentAt,
	}).Exec(t.Context())
	require.NoError(t, err)
}

func TestPlanNudgeSweepRemindsAWeekWithNothingPlannedOnItsThirdMorningOnce(t *testing.T) {
	db := notificationsTestDB(t)
	// The week of Monday 14 September 2026 in Shanghai; its third morning is Wednesday 10:00 there.
	_, err := db.NewUpdate().Model((*models.Workspace)(nil)).Set("timezone = ?", "Asia/Shanghai").Set("week_start = ?", 1).Where("TRUE").Exec(t.Context())
	require.NoError(t, err)
	_, err = db.NewInsert().Model(&models.WorkspaceMember{WorkspaceID: "workspace-2", UserID: "user-1", Role: models.WorkspaceRoleAdmin, Status: models.WorkspaceMemberStatusActive}).Exec(t.Context())
	require.NoError(t, err)
	seedNudgeAccount(t, db, "account-1", "workspace-1")
	seedNudgeAccount(t, db, "account-workspace-1", "workspace-1")
	seedNudgeAccount(t, db, "account-workspace-2", "workspace-2")
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)
	// One Workspace posted last week and the week before; the other last posted two months ago.
	seedSentPublication(t, db, "workspace-1", "last-week", time.Date(2026, 9, 9, 12, 0, 0, 0, shanghai))
	seedSentPublication(t, db, "workspace-1", "week-before", time.Date(2026, 9, 2, 12, 0, 0, 0, shanghai))
	seedSentPublication(t, db, "workspace-2", "long-ago", time.Date(2026, 7, 8, 12, 0, 0, 0, shanghai))
	service := NewService(db, Options{})
	now := time.Date(2026, 9, 16, 9, 30, 0, 0, shanghai)
	// Reads the variable each time: the test moves the clock by assigning to it.
	service.now = func() time.Time { return now.In(time.UTC) }

	require.NoError(t, service.RunPlanNudgeSweep(t.Context()))
	require.Empty(t, nudgeNotifications(t, db, "user-1"), "Wednesday 09:30 is too early")

	now = time.Date(2026, 9, 16, 10, 30, 0, 0, shanghai)
	require.NoError(t, service.RunPlanNudgeSweep(t.Context()))
	require.NoError(t, service.RunPlanNudgeSweep(t.Context()))

	told := nudgeNotifications(t, db, "user-1")
	require.Len(t, told, 1, "once for the week, and only where there is a rhythm to keep")
	require.Equal(t, TypeWeekUnplanned, told[0].Type)
	require.Equal(t, "workspace-1", told[0].WorkspaceID)
	require.Equal(t, "Nothing is planned for this week yet", told[0].Title)
	require.Equal(t, "Schedule a post to keep your 2-week streak going.", told[0].Body)

	// Next week has a post waiting, so there is nothing to remind anyone of.
	seedQueuedPublication(t, db, "planned", time.Date(2026, 9, 25, 12, 0, 0, 0, shanghai))
	now = time.Date(2026, 9, 23, 10, 30, 0, 0, shanghai)
	require.NoError(t, service.RunPlanNudgeSweep(t.Context()))
	require.Len(t, nudgeNotifications(t, db, "user-1"), 1)
}

func TestWeekUnplannedIsAReminderThatCanBeTurnedOffAndIsNeverEmailed(t *testing.T) {
	t.Parallel()
	policy, known := topicPolicyFor(TypeWeekUnplanned)
	require.True(t, known)
	require.True(t, policy.definition.InAppMutable)
	require.False(t, policy.definition.EmailMutable)
	require.Equal(t, []EmailFrequency{EmailFrequencyOff}, policy.definition.EmailFrequencies)
	require.True(t, policy.definition.DefaultPreference.InApp)
	require.Equal(t, EmailFrequencyOff, policy.definition.DefaultPreference.EmailFrequency)
	require.False(t, policy.definition.DefaultPreference.wantsPush())

	// The three that are worth an email are emailed at once unless the person says otherwise.
	for _, topic := range []string{TypePublishFailed, TypeAccountNeedsAttention, TypeAllowanceLow} {
		require.Equal(t, EmailFrequencyImmediate, DefaultPreferences()[topic].EmailFrequency, topic)
	}
}
