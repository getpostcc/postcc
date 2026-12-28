package handlers

import (
	"net/http"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/services/auth"
	"github.com/openpost/backend/internal/services/sessions"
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

// Where plans start with a trial, a second account is a second trial. One mailbox
// gets one account however its address is written, and an inbox that exists
// for ten minutes gets none.
func TestHostedSignUpRefusesThrowawayInboxesAndSecondSpellingsOfAMailbox(t *testing.T) {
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

// A self-hosted instance has no trials, and its operator decides who signs up.
func TestSelfHostedSignUpAcceptsAnyAddress(t *testing.T) {
	t.Parallel()
	e := signupGuardTestServer(t, false)

	for i, email := range []string{"sea.side@gmail.com", "seaside+second@gmail.com", "someone@mailinator.com"} {
		code, body := signUp(t, e, email, "person"+string(rune('a'+i)))
		require.Equal(t, http.StatusOK, code, email+": "+body)
	}
}
