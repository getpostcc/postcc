package handlers

import (
	"net/http"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/allowancecarry"
	"github.com/openpost/backend/internal/services/auth"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/mediastore"
	"github.com/openpost/backend/internal/services/sessions"
	"github.com/openpost/backend/internal/services/startertasks"
	"github.com/openpost/backend/internal/services/usage"
	"github.com/openpost/backend/internal/services/workspaceprovisioning"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

func signupGuardTestServer(t *testing.T, guarded bool) *echo.Echo {
	t.Helper()
	db := testdb.New(t)
	handler := NewAuthHandler(db, auth.NewService("signup-guard-secret"), nil, nil, nil, false)
	handler.SetSessionService(sessions.NewService(db))
	handler.SetSignupGuard(guarded)
	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	handler.Register(api)
	return e
}

func signUp(t *testing.T, e *echo.Echo, email, username string) (int, string) {
	t.Helper()
	response := jsonRequest(t, e, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"email": email, "username": username, "password": "password-1234",
	}, "")
	return response.Code, response.Body.String()
}

// With a free plan, a second account is a second set of rewards. One mailbox
// gets one account however its address is written, and an inbox that exists
// for ten minutes gets none.
func TestFreePlanSignUpRefusesThrowawayInboxesAndSecondSpellingsOfAMailbox(t *testing.T) {
	t.Parallel()
	e := signupGuardTestServer(t, true)

	code, body := signUp(t, e, "sea.side@gmail.com", "seaside")
	require.Equal(t, http.StatusOK, code, body)

	code, body = signUp(t, e, "SeaSide+second@googlemail.com", "seaside2")
	require.Equal(t, http.StatusConflict, code, body)
	require.Contains(t, body, "email already registered")

	code, body = signUp(t, e, "someone@mailinator.com", "someone")
	require.Equal(t, http.StatusBadRequest, code, body)
	require.Contains(t, body, "temporary email addresses cannot sign up")

	code, body = signUp(t, e, "other@gmail.com", "other")
	require.Equal(t, http.StatusOK, code, body)
}

// An instance without a free plan has nothing to collect twice, and its
// operator decides who signs up.
func TestSignUpWithoutAFreePlanAcceptsAnyAddress(t *testing.T) {
	t.Parallel()
	e := signupGuardTestServer(t, false)

	for i, email := range []string{"sea.side@gmail.com", "seaside+second@gmail.com", "someone@mailinator.com"} {
		code, body := signUp(t, e, email, "person"+string(rune('a'+i)))
		require.Equal(t, http.StatusOK, code, email+": "+body)
	}
}

// Deleting the account removes the person's data, but registering again with
// the same mailbox must not pay the starter rewards again or empty the month.
// Only a keyed hash of the mailbox is kept for that, never the address.
func TestDeletingTheAccountDoesNotStartTheFreePlanOver(t *testing.T) {
	t.Parallel()
	allowancecarry.RememberDepartedMailboxes("signup-guard-test")
	db := testdb.New(t)
	ctx := t.Context()
	now := time.Now().UTC()

	authService := auth.NewService("signup-guard-secret")
	passwordHash, err := authService.HashPassword("current-password-123")
	require.NoError(t, err)
	user := &models.User{ID: "user-1", Email: "sea.side@gmail.com", DisplayName: "Person", PasswordHash: passwordHash, CreatedAt: now}
	require.NoError(t, insertAccountLifecycleFixture(ctx, db, user, now))

	grants := []models.AllowanceGrant{
		{ID: "reward-draft", LimitKey: string(entitlements.LimitPublicationsMonthly), Amount: 5, Source: models.AllowanceGrantSourceTask, SourceKey: startertasks.FirstDraft},
		{ID: "reward-trial", LimitKey: string(entitlements.LimitSocialAccounts), Amount: 14, Source: models.AllowanceGrantSourceTask, SourceKey: startertasks.ThreeInWeek, ExpiresAt: now.Add(-24 * time.Hour)},
	}
	for i := range grants {
		grants[i].OrganizationID, grants[i].CreatedAt = "org-1", now.Add(-48*time.Hour)
	}
	_, err = db.NewInsert().Model(&grants).Exec(ctx)
	require.NoError(t, err)
	_, err = db.NewInsert().Model(&models.UsageCounter{
		WorkspaceID: "workspace-1", Metric: string(entitlements.LimitPublicationsMonthly), PeriodStart: usage.MonthStart(now), Value: 12,
	}).Exec(ctx)
	require.NoError(t, err)
	// Someone else's departure, past the twelve months it is kept for.
	_, err = db.NewRaw(`
		INSERT INTO departed_allowance_grants (mailbox_key, limit_key, amount, source, source_key, created_at, kept_at)
		VALUES ('long-gone', 'social_accounts', 1, 'task', 'first_account', ?, ?)`,
		now.Add(-400*24*time.Hour), now.Add(-366*24*time.Hour)).Exec(ctx)
	require.NoError(t, err)

	sessionService := sessions.NewService(db)
	session, err := sessionService.CreateSession(ctx, sessions.CreateInput{UserID: user.ID, ExpiresAt: now.Add(time.Hour)})
	require.NoError(t, err)
	token, err := authService.GenerateTokenWithSession(user.ID, user.Email, session.ID, session.ExpiresAt)
	require.NoError(t, err)
	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	NewAccountLifecycleHandler(
		db, authService, middleware.NewJWTAuthenticatorWithSessions(authService, sessionService),
		mediastore.BlobStorage(&accountLifecycleStorage{}),
	).RegisterRoutes(api)

	deleted := jsonRequest(t, e, http.MethodDelete, "/api/v1/auth/account", map[string]string{
		"current_password": "current-password-123", "confirm_email": "sea.side@gmail.com",
	}, token)
	require.Equal(t, http.StatusOK, deleted.Code, deleted.Body.String())
	require.Zero(t, countRows[models.User](t, db, "id = ?", "user-1"))

	var kept []struct {
		MailboxKey string `bun:"mailbox_key"`
		SourceKey  string `bun:"source_key"`
	}
	require.NoError(t, db.NewSelect().TableExpr("departed_allowance_grants").Column("mailbox_key", "source_key").OrderExpr("source_key").Scan(ctx, &kept))
	require.Len(t, kept, 2, "the expired departure is forgotten and this one is kept")
	for _, row := range kept {
		require.Len(t, row.MailboxKey, 64)
		require.NotContains(t, row.MailboxKey, "seaside")
	}
	requireNoReferences(t, db, []string{"user-1", "org-1", "workspace-1", "sea.side@gmail.com", "seaside@gmail.com"})

	// The same person comes back under another spelling of the address and
	// creates an organization.
	_, err = db.NewInsert().Model(&models.User{
		ID: "user-2", Email: "seaside+back@gmail.com", Username: "seasideback", PasswordHash: passwordHash, CreatedAt: now,
	}).Exec(ctx)
	require.NoError(t, err)
	require.NoError(t, workspaceprovisioning.Create(ctx, db, workspaceprovisioning.Boundary{
		Organization:       &models.Organization{ID: "org-2", Name: "Again", CreatedByID: "user-2", CreatedAt: now, UpdatedAt: now},
		OrganizationMember: &models.OrganizationMember{OrganizationID: "org-2", UserID: "user-2", Role: models.OrganizationRoleOwner, CreatedAt: now},
		Workspace:          &models.Workspace{ID: "workspace-2", OrganizationID: "org-2", Name: "Again", Timezone: "UTC", WeekStart: 1, CreatedAt: now},
		WorkspaceMember:    &models.WorkspaceMember{WorkspaceID: "workspace-2", UserID: "user-2", Role: models.WorkspaceRoleAdmin, Status: models.WorkspaceMemberStatusActive, CreatedAt: now, UpdatedAt: now},
	}))

	var restored []models.AllowanceGrant
	require.NoError(t, db.NewSelect().Model(&restored).Where("organization_id = ?", "org-2").OrderExpr("source_key").Scan(ctx))
	require.Len(t, restored, 2)
	require.Equal(t, startertasks.FirstDraft, restored[0].SourceKey)
	require.EqualValues(t, 5, restored[0].Amount)
	require.Equal(t, startertasks.ThreeInWeek, restored[1].SourceKey)
	require.True(t, restored[1].ExpiresAt.Before(now), "a trial that ran out stays run out")
	var counter models.UsageCounter
	require.NoError(t, db.NewSelect().Model(&counter).Where("workspace_id = ?", "workspace-2").Scan(ctx))
	require.EqualValues(t, 12, counter.Value, "the month does not start over")

	// What was kept is used up.
	for _, table := range []string{"departed_allowance_grants", "departed_usage", "carried_allowance_grants", "carried_usage"} {
		var rows int
		require.NoError(t, db.NewSelect().TableExpr(table).ColumnExpr("count(*)").Scan(ctx, &rows))
		require.Zero(t, rows, table)
	}
}
