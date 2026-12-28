package handlers

import (
	"net/http"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/appclient"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/apitokens"
	"github.com/openpost/backend/internal/services/auth"
	"github.com/openpost/backend/internal/services/disabledaccounts"
	"github.com/openpost/backend/internal/services/disabledaccounts/disabledtest"
	"github.com/openpost/backend/internal/services/sessions"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

func TestDisabledAccountCannotSignInUntilItIsEnabled(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	authService := auth.NewService("disabled-account-secret")
	hash, err := authService.HashPassword("password-1234")
	require.NoError(t, err)
	_, err = db.NewInsert().Model(&models.User{ID: "user-1", Email: "off@example.com", PasswordHash: hash}).Exec(t.Context())
	require.NoError(t, err)
	disabledtest.Set(t, db, "user-1", true)
	handler := NewAuthHandler(db, authService, nil, nil, nil, false)
	handler.SetSessionService(sessions.NewService(db))
	e := echo.New()
	handler.Login(humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0")))

	credentials := map[string]any{"email": "off@example.com", "password": "password-1234"}
	refused := jsonRequest(t, e, http.MethodPost, "/api/v1/auth/login", credentials, "")
	require.Equal(t, http.StatusConflict, refused.Code, refused.Body.String())
	require.Contains(t, refused.Body.String(), disabledaccounts.SignInMessage)
	require.Contains(t, refused.Body.String(), disabledaccounts.Code)
	require.Empty(t, refused.Header().Get("Set-Cookie"))

	// Someone who does not know the password learns nothing about the account.
	guess := jsonRequest(t, e, http.MethodPost, "/api/v1/auth/login", map[string]any{"email": "off@example.com", "password": "wrong"}, "")
	require.Equal(t, http.StatusUnauthorized, guess.Code)

	disabledtest.Set(t, db, "user-1", false)
	accepted := jsonRequest(t, e, http.MethodPost, "/api/v1/auth/login", credentials, "")
	require.Equal(t, http.StatusOK, accepted.Code, accepted.Body.String())
	require.Equal(t, disabledaccounts.SignInMessage, oidcPublicError(sessionCreationError(sessions.ErrAccountDisabled)))
}

// Browser and phone sessions end at once and stay ended. Keys rest and work
// again. Nobody else notices.
func TestDisablingEndsSessionsAndRestsKeys(t *testing.T) {
	t.Parallel()
	ctx, db := t.Context(), testdb.New(t)
	for _, id := range []string{"user-1", "user-2"} {
		_, err := db.NewInsert().Model(&models.User{ID: id, Email: id + "@example.com"}).Exec(ctx)
		require.NoError(t, err)
	}
	authService, sessionService, tokens := auth.NewService("disabled-account-secret"), sessions.NewService(db), apitokens.NewService(db)
	authenticator := middleware.NewCompositeServiceWithSessions(authService, tokens, sessionService)
	works := func(credential string) bool {
		_, err := authenticator.AuthenticateBearer(ctx, credential)
		return err == nil
	}
	browser := func(userID string) string {
		session, err := sessionService.CreateSession(ctx, sessions.CreateInput{UserID: userID, ExpiresAt: time.Now().Add(time.Hour)})
		require.NoError(t, err)
		token, err := authService.GenerateTokenWithSession(userID, userID+"@example.com", session.ID, session.ExpiresAt)
		require.NoError(t, err)
		return token
	}
	mine, theirs := browser("user-1"), browser("user-2")
	phone, err := sessionService.CreateSession(ctx, sessions.CreateInput{UserID: "user-1", App: &appclient.Client{Platform: appclient.IOS}})
	require.NoError(t, err)
	renew := func() error {
		_, err := sessionService.RenewAppSession(ctx, sessions.RenewInput{UserID: "user-1", SessionID: phone.ID, CredentialVersion: phone.CredentialVersion, Nonce: "nonce"})
		return err
	}
	keys := map[string]string{}
	for _, scope := range []string{apitokens.ScopeMCP, apitokens.ScopeCLI} {
		key, err := tokens.GenerateToken(ctx, "user-1", scope, scope, nil)
		require.NoError(t, err)
		keys[scope] = key.Token
		require.True(t, works(key.Token))
	}
	require.True(t, works(mine))

	disabledtest.Set(t, db, "user-1", true)
	require.False(t, works(mine))
	require.ErrorIs(t, renew(), sessions.ErrRevokedSession)
	_, err = sessionService.CreateSession(ctx, sessions.CreateInput{UserID: "user-1", ExpiresAt: time.Now().Add(time.Hour)})
	require.ErrorIs(t, err, sessions.ErrAccountDisabled)
	for scope, key := range keys {
		require.False(t, works(key), scope)
	}
	require.True(t, works(theirs))

	disabledtest.Set(t, db, "user-1", false)
	require.False(t, works(mine), "an ended session stays ended")
	require.ErrorIs(t, renew(), sessions.ErrRevokedSession)
	for scope, key := range keys {
		require.True(t, works(key), scope)
	}
	require.True(t, works(browser("user-1")))
}

func TestADisabledAccountCannotSignInWithApple(t *testing.T) {
	t.Parallel()
	server := newAppleServer(t)
	server.signInOnIPhone()
	var user models.User
	require.NoError(t, server.db.NewSelect().Model(&user).Scan(t.Context()))
	disabledtest.Set(t, server.db, user.ID, true)
	status, refused := server.send("", server.iPhone(nil))
	require.Equal(t, http.StatusConflict, status)
	require.Equal(t, disabledaccounts.Code, refused["code"])
	require.Equal(t, disabledaccounts.SignInMessage, refused["detail"])
}

// A late post waits for somebody to decide. Nobody can send it for an owner
// whose account is disabled, and the question stays open.
func TestALatePostIsNotSentForADisabledOwner(t *testing.T) {
	t.Parallel()
	post := newWaitingPost(t).asked(t)
	_, err := post.db.ExecContext(t.Context(), "INSERT INTO organization_members (organization_id, user_id, role) SELECT organization_id, 'user-1', 'owner' FROM workspaces WHERE id = 'ws-1' ON CONFLICT (organization_id, user_id) DO UPDATE SET role = 'owner'")
	require.NoError(t, err)
	disabledtest.Set(t, post.db, "user-1", true)
	_, err = post.posts.RetryRendition(t.Context(), "user-1", post.id, "account-1", "")
	require.ErrorContains(t, err, disabledaccounts.SendMessage)
	require.False(t, post.rendition(t, "account-1").ReconnectAskAt.IsZero())
	require.WithinDuration(t, time.Now().Add(7*24*time.Hour), post.jobs(t)[0].RunAt, time.Minute)
}
