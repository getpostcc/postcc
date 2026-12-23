package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/auth"
	"github.com/openpost/backend/internal/services/emailverification"
	"github.com/openpost/backend/internal/services/sessions"
	"github.com/openpost/backend/internal/testdb"
	"github.com/openpost/backend/internal/userlanguage"
	"github.com/stretchr/testify/require"
)

// The first email a new person gets is the verification code. It has to be
// in the language of the browser that signed up, which is learned from that
// request; the app tells the server about later changes.
func TestSignUpRemembersTheBrowsersLanguageAndTheAppCanChangeIt(t *testing.T) {
	t.Parallel()

	db := testdb.New(t)
	authService := auth.NewService("language-handler-secret")
	verification := emailverification.NewService(db, emailverification.Config{Secret: "language-handler-secret"})
	sender := &recordingVerificationSender{}
	handler := NewAuthHandler(db, authService, nil, nil, nil, false)
	handler.SetSessionService(sessions.NewService(db))
	handler.SetEmailVerification(verification, sender, true)

	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	handler.Register(api)
	handler.ConfirmEmailVerification(api)
	handler.SetLanguage(api)

	body, err := json.Marshal(map[string]any{"email": "mira@example.com", "username": "mira", "password": "password-1234"})
	require.NoError(t, err)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/auth/register", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	// The person chose Chinese in a browser whose own first language is English.
	request.Header.Set("Cookie", "PARAGLIDE_LOCALE=zh")
	request.Header.Set("Accept-Language", "en-US,en;q=0.9")
	register := httptest.NewRecorder()
	e.ServeHTTP(register, request)
	require.Equal(t, http.StatusOK, register.Code, register.Body.String())
	var pending AuthOutput
	require.NoError(t, json.Unmarshal(register.Body.Bytes(), &pending.Body))

	require.Len(t, sender.verificationMessages, 1)
	require.Equal(t, "zh", sender.verificationMessages[0].Language)
	var userID string
	require.NoError(t, db.NewSelect().Model((*models.User)(nil)).Column("id").Where("email = ?", "mira@example.com").Scan(t.Context(), &userID))
	require.Equal(t, "zh", userlanguage.Of(t.Context(), db, userID))

	confirm := jsonRequest(t, e, http.MethodPost, "/api/v1/auth/email-verification/confirm", map[string]any{
		"challenge_id": pending.Body.EmailVerificationID, "code": sender.verificationMessages[0].Code,
	}, "")
	require.Equal(t, http.StatusOK, confirm.Code, confirm.Body.String())
	var session AuthOutput
	require.NoError(t, json.Unmarshal(confirm.Body.Bytes(), &session.Body))

	changed := jsonRequest(t, e, http.MethodPut, "/api/v1/auth/language", map[string]any{"language": "pt-BR"}, session.Body.Token)
	require.Equal(t, http.StatusNoContent, changed.Code, changed.Body.String())
	require.Equal(t, "pt-BR", userlanguage.Of(t.Context(), db, userID))

	unknown := jsonRequest(t, e, http.MethodPut, "/api/v1/auth/language", map[string]any{"language": "tlh"}, session.Body.Token)
	require.Equal(t, http.StatusBadRequest, unknown.Code, unknown.Body.String())
	anonymous := jsonRequest(t, e, http.MethodPut, "/api/v1/auth/language", map[string]any{"language": "zh"}, "")
	require.Equal(t, http.StatusUnauthorized, anonymous.Code, anonymous.Body.String())
	require.Equal(t, "pt-BR", userlanguage.Of(t.Context(), db, userID))
}
