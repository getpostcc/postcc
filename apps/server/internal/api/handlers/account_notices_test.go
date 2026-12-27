package handlers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/servertext"
	"github.com/openpost/backend/internal/services/auth"
	"github.com/openpost/backend/internal/services/ratelimit"
	"github.com/openpost/backend/internal/services/sessions"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

func newAccountNoticeServer(t *testing.T, sender *recordingEmailChangeSender, supportEmail string) (*echo.Echo, *bun.DB, string) {
	t.Helper()
	db := testdb.New(t)
	authService := auth.NewService("test-secret")
	passwordHash, err := authService.HashPassword("current-password-123")
	require.NoError(t, err)
	now := time.Now().UTC()
	_, err = db.NewInsert().Model(&models.User{ID: "user-1", Email: "person@example.com", PasswordHash: passwordHash, CreatedAt: now}).Exec(t.Context())
	require.NoError(t, err)
	sessionService := sessions.NewService(db)
	session, err := sessionService.CreateSession(t.Context(), sessions.CreateInput{UserID: "user-1", ExpiresAt: now.Add(time.Hour)})
	require.NoError(t, err)
	token, err := authService.GenerateTokenWithSession("user-1", "person@example.com", session.ID, session.ExpiresAt)
	require.NoError(t, err)
	e := echo.New()
	handler := NewAccountLifecycleHandler(db, authService, middleware.NewJWTAuthenticatorWithSessions(authService, sessionService), &accountLifecycleStorage{})
	handler.SetNotices(sender, "https://app.example.com/", supportEmail)
	handler.SetRateLimiter(ratelimit.NewShared(db))
	handler.RegisterRoutes(humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0")))
	return e, db, token
}

func TestExportingAndDeletingAnAccountIsToldByEmail(t *testing.T) {
	t.Parallel()
	for _, support := range []string{"support@example.com", ""} {
		sender := &recordingEmailChangeSender{}
		e, _, token := newAccountNoticeServer(t, sender, support)

		refused := jsonRequest(t, e, http.MethodPost, "/api/v1/auth/account/export", map[string]string{"current_password": "wrong"}, token)
		require.NotEqual(t, http.StatusOK, refused.Code)
		refused = jsonRequest(t, e, http.MethodDelete, "/api/v1/auth/account", map[string]string{"current_password": "current-password-123", "confirm_email": "other@example.com"}, token)
		require.NotEqual(t, http.StatusOK, refused.Code)
		require.Empty(t, sender.notifications, "nothing happened, nothing is told")

		exported := jsonRequest(t, e, http.MethodPost, "/api/v1/auth/account/export", map[string]string{"current_password": "current-password-123"}, token)
		require.Equal(t, http.StatusOK, exported.Code, exported.Body.String())
		deleted := jsonRequest(t, e, http.MethodDelete, "/api/v1/auth/account", map[string]string{"current_password": "current-password-123", "confirm_email": "person@example.com"}, token)
		require.Equal(t, http.StatusOK, deleted.Code, deleted.Body.String())

		require.Len(t, sender.notifications, 2)
		first, second := sender.notifications[0], sender.notifications[1]
		require.Equal(t, "Your PostCC data was exported", first.Title)
		require.Equal(t, "https://app.example.com/settings?tab=security", first.ActionURL)
		require.Equal(t, "Your PostCC account was deleted", second.Title)
		require.Empty(t, second.ActionURL, "there is nothing left to open")
		contact := support
		if contact == "" {
			contact = "your server administrator"
		}
		for _, message := range sender.notifications {
			require.Equal(t, "person@example.com", message.Recipient)
			require.NotEmpty(t, message.IdempotencyKey)
			require.Contains(t, message.Body, contact)
			for _, text := range []string{message.Title, message.Body} {
				require.NotEqual(t, text, servertext.Translate("zh", text), "not translated")
			}
		}
	}
}

// The notices share the mail quota of sign-in codes, so nobody can use it up by
// exporting over and over. A wrong password costs none of the five.
func TestExportingIsLimitedAndSoAreItsEmails(t *testing.T) {
	t.Parallel()
	sender := &recordingEmailChangeSender{}
	e, db, token := newAccountNoticeServer(t, sender, "")
	export := func(password string) *httptest.ResponseRecorder {
		return jsonRequest(t, e, http.MethodPost, "/api/v1/auth/account/export", map[string]string{"current_password": password}, token)
	}
	for range 6 {
		require.Equal(t, http.StatusUnauthorized, export("wrong").Code)
	}
	for range 5 {
		exported := export("current-password-123")
		require.Equal(t, http.StatusOK, exported.Code, exported.Body.String())
	}
	for range 3 {
		refused := export("current-password-123")
		require.Equal(t, http.StatusTooManyRequests, refused.Code, refused.Body.String())
		require.Equal(t, "3600", refused.Header().Get("Retry-After"))
	}
	require.Len(t, sender.notifications, 5)

	_, err := db.ExecContext(t.Context(), "UPDATE auth_rate_limits SET expires_at = ?", time.Now().Add(-time.Second).UnixMilli())
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, export("current-password-123").Code, "the hour is over")
}

func TestAnAccountIsDeletedAlthoughTheNoticeCannotBeSent(t *testing.T) {
	t.Parallel()
	e, db, token := newAccountNoticeServer(t, &recordingEmailChangeSender{err: errors.New("the mail provider is away")}, "")
	deleted := jsonRequest(t, e, http.MethodDelete, "/api/v1/auth/account", map[string]string{"current_password": "current-password-123", "confirm_email": "person@example.com"}, token)
	require.Equal(t, http.StatusOK, deleted.Code, deleted.Body.String())
	users, err := db.NewSelect().Model((*models.User)(nil)).Count(t.Context())
	require.NoError(t, err)
	require.Zero(t, users)
}
