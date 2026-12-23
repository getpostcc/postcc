package handlers

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/auth"
	"github.com/openpost/backend/internal/services/emailverification"
	"github.com/openpost/backend/internal/services/sessions"
	"github.com/openpost/backend/internal/services/waitlist"
	"github.com/openpost/backend/internal/services/workspaceteam"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

func TestClosedRegistrationAdmitsTheFirstAccountAndInvitees(t *testing.T) {
	t.Parallel()

	db := testdb.New(t)
	authService := auth.NewService("closed-registration-handler-secret")
	handler := NewAuthHandler(db, authService, nil, nil, nil, true)
	handler.SetSessionService(sessions.NewService(db))
	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	handler.Configuration(api)
	handler.Register(api)

	registrationEnabled := func() bool {
		t.Helper()
		response := jsonRequest(t, e, http.MethodGet, "/api/v1/auth/config", nil, "")
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var body struct {
			RegistrationEnabled bool `json:"registration_enabled"`
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
		return body.RegistrationEnabled
	}
	register := func(email, invitationToken string) int {
		t.Helper()
		body := map[string]any{"email": email, "password": "password-1234"}
		if invitationToken != "" {
			body["invitation_token"] = invitationToken
		}
		return jsonRequest(t, e, http.MethodPost, "/api/v1/auth/register", body, "").Code
	}

	require.True(t, registrationEnabled(), "a fresh instance offers sign-up to its first administrator")
	require.Equal(t, http.StatusOK, register("owner@example.com", ""))
	var owner models.User
	require.NoError(t, db.NewSelect().Model(&owner).Where("email = ?", "owner@example.com").Scan(t.Context()))
	require.True(t, owner.IsAdmin)

	require.False(t, registrationEnabled())
	require.Equal(t, http.StatusForbidden, register("stranger@example.com", ""))

	const token = "invitation-token-for-the-invitee"
	seedFKWorkspace(t, db, "workspace-1", "", owner.ID)
	_, err := db.NewInsert().Model(&models.WorkspaceInvitation{
		ID: "invitation-1", WorkspaceID: "workspace-1", Email: "invitee@example.com", Role: "editor",
		InvitedByUserID: owner.ID, TokenHash: workspaceteam.HashInvitationToken(token), ExpiresAt: time.Now().Add(time.Hour),
	}).Exec(t.Context())
	require.NoError(t, err)

	require.Equal(t, http.StatusForbidden, register("stranger@example.com", token), "the token admits only its invited address")
	require.Equal(t, http.StatusForbidden, register("invitee@example.com", "not-the-invitation-token"))
	require.Equal(t, http.StatusOK, register("invitee@example.com", token))

	users, err := db.NewSelect().Model((*models.User)(nil)).Count(t.Context())
	require.NoError(t, err)
	require.EqualValues(t, 2, users)
}

func TestHostedWaitlistAdmitsInviteesWithoutAPurchaseChoice(t *testing.T) {
	t.Parallel()

	db := testdb.New(t)
	handler := NewAuthHandler(db, auth.NewService("hosted-invitee-handler-secret"), nil, nil, nil, false)
	handler.SetSessionService(sessions.NewService(db))
	handler.SetWaitlist(waitlist.NewService(db, ""))
	handler.SetPurchaseChoices(nil, true)
	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	handler.Register(api)

	const owner = "owner-1"
	seedFKWorkspace(t, db, "workspace-1", "", owner)
	const token = "hosted-invitation-token"
	_, err := db.NewInsert().Model(&models.WorkspaceInvitation{
		ID: "invitation-1", WorkspaceID: "workspace-1", Email: "invitee@example.com", Role: "editor",
		InvitedByUserID: owner, TokenHash: workspaceteam.HashInvitationToken(token), ExpiresAt: time.Now().Add(time.Hour),
	}).Exec(t.Context())
	require.NoError(t, err)

	register := func(email, invitationToken string) int {
		t.Helper()
		body := map[string]any{"email": email, "password": "password-1234"}
		if invitationToken != "" {
			body["invitation_token"] = invitationToken
		}
		return jsonRequest(t, e, http.MethodPost, "/api/v1/auth/register", body, "").Code
	}

	require.Equal(t, http.StatusForbidden, register("invitee@example.com", ""))
	require.Equal(t, http.StatusForbidden, register("stranger@example.com", token))
	require.Equal(t, http.StatusOK, register("invitee@example.com", token))
}

func TestHostedRegistrationLimitSendsLaterVisitorsToTheWaitlist(t *testing.T) {
	t.Parallel()

	db := testdb.New(t)
	const secret = "registration-limit-handler-secret"
	sender := &recordingVerificationSender{}
	handler := NewAuthHandler(db, auth.NewService(secret), nil, nil, nil, false)
	handler.SetSessionService(sessions.NewService(db))
	handler.SetEmailVerification(emailverification.NewService(db, emailverification.Config{
		Secret: secret, PromoteFirstVerified: true, RegistrationLimit: 2,
	}), sender, true)
	handler.SetWaitlist(waitlist.NewService(db, ""))
	handler.SetAdmission(waitlist.Admission{Limit: 2})
	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	handler.Configuration(api)
	handler.Register(api)
	handler.JoinWaitlist(api)
	handler.ConfirmEmailVerification(api)

	signUpOpen := func() bool {
		t.Helper()
		response := jsonRequest(t, e, http.MethodGet, "/api/v1/auth/config", nil, "")
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var body struct {
			RegistrationEnabled bool `json:"registration_enabled"`
			WaitlistEnabled     bool `json:"waitlist_enabled"`
			RegistrationFull    bool `json:"registration_full"`
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
		require.Equal(t, body.WaitlistEnabled, body.RegistrationFull, "this waitlist opens only because the instance is full")
		require.NotEqual(t, body.RegistrationEnabled, body.WaitlistEnabled, "a visitor is offered sign-up or the waitlist, never both")
		return body.RegistrationEnabled
	}
	// register returns the status and, for an admitted sign-up, its challenge.
	register := func(email string) (int, string) {
		t.Helper()
		response := jsonRequest(t, e, http.MethodPost, "/api/v1/auth/register", map[string]any{"email": email, "password": "password-1234"}, "")
		var pending AuthOutput
		if response.Code == http.StatusOK {
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &pending.Body))
		}
		return response.Code, pending.Body.EmailVerificationID
	}
	confirm := func(email, challengeID string) int {
		t.Helper()
		for _, message := range sender.verificationMessages {
			if message.Recipient == email {
				return jsonRequest(t, e, http.MethodPost, "/api/v1/auth/email-verification/confirm", map[string]any{"challenge_id": challengeID, "code": message.Code}, "").Code
			}
		}
		t.Fatalf("no verification code was sent to %s", email)
		return 0
	}
	joinWaitlist := func(email string) int {
		t.Helper()
		return jsonRequest(t, e, http.MethodPost, "/api/v1/auth/waitlist", map[string]any{"email": email}, "").Code
	}

	require.True(t, signUpOpen())
	require.Equal(t, http.StatusForbidden, joinWaitlist("early@example.com"), "the waitlist stays closed while sign-up has room")
	status, first := register("first@example.com")
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, http.StatusOK, confirm("first@example.com", first))
	status, second := register("second@example.com")
	require.Equal(t, http.StatusOK, status)

	require.False(t, signUpOpen(), "a sign-up waiting for its code holds a place")
	status, _ = register("third@example.com")
	require.Equal(t, http.StatusForbidden, status)
	require.Equal(t, http.StatusOK, joinWaitlist("third@example.com"))

	// The second sign-up never confirmed; after a day its place is free again.
	_, err := db.NewUpdate().Model((*models.User)(nil)).
		Set("created_at = ?", time.Now().UTC().Add(-25*time.Hour)).
		Where("email = ?", "second@example.com").Exec(t.Context())
	require.NoError(t, err)
	require.True(t, signUpOpen())
	status, third := register("third@example.com")
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, http.StatusOK, confirm("third@example.com", third))

	require.False(t, signUpOpen())
	require.Equal(t, http.StatusForbidden, confirm("second@example.com", second), "a late code cannot confirm an account into a full instance")
	confirmed, err := db.NewSelect().Model((*models.User)(nil)).Where("email_verified_at IS NOT NULL").Count(t.Context())
	require.NoError(t, err)
	require.EqualValues(t, 2, confirmed)
}
