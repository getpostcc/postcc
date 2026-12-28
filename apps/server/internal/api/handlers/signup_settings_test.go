package handlers

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/auth"
	"github.com/openpost/backend/internal/services/billing"
	"github.com/openpost/backend/internal/services/emailverification"
	"github.com/openpost/backend/internal/services/sessions"
	"github.com/openpost/backend/internal/services/waitlist"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// setSignupSettings writes the one row the operator's console writes.
func setSignupSettings(t *testing.T, db bun.IDB, waitlistOnly bool, limit int) {
	t.Helper()
	_, err := db.NewRaw(`INSERT INTO signup_settings (waitlist_only, account_limit) VALUES (?, ?)
		ON CONFLICT (only_row) DO UPDATE SET waitlist_only = EXCLUDED.waitlist_only, account_limit = EXCLUDED.account_limit, updated_at = now()`,
		waitlistOnly, limit).Exec(t.Context())
	require.NoError(t, err)
}

// One running server, deployed with the waitlist on. The operator opens
// sign-up, limits it and closes it again, and each change holds at once.
func TestTheOperatorsRowReplacesTheDeploymentsSignUpSettings(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	const secret = "signup-settings-handler-secret"
	sender := &recordingVerificationSender{}
	handler := NewAuthHandler(db, auth.NewService(secret), nil, nil, nil, false)
	handler.SetSessionService(sessions.NewService(db))
	handler.SetEmailVerification(emailverification.NewService(db, emailverification.Config{Secret: secret, RegistrationLimit: 50}), sender, true)
	handler.SetWaitlist(waitlist.NewService(db, ""))
	handler.SetAdmission(waitlist.Admission{Always: true, Limit: 50})
	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	handler.Configuration(api)
	handler.Register(api)
	handler.JoinWaitlist(api)
	handler.ConfirmEmailVerification(api)

	type offer struct {
		SignUp   bool `json:"registration_enabled"`
		Waitlist bool `json:"waitlist_enabled"`
		Full     bool `json:"registration_full"`
	}
	offered := func() offer {
		t.Helper()
		response := jsonRequest(t, e, http.MethodGet, "/api/v1/auth/config", nil, "")
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var body offer
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
		return body
	}
	register := func(email string) (int, string) {
		t.Helper()
		response := jsonRequest(t, e, http.MethodPost, "/api/v1/auth/register", map[string]any{"email": email, "password": "password-1234"}, "")
		var pending AuthOutput
		if response.Code == http.StatusOK {
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &pending.Body))
		}
		return response.Code, pending.Body.EmailVerificationID
	}
	refused := func(email string) {
		t.Helper()
		status, _ := register(email)
		require.Equal(t, http.StatusForbidden, status)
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

	require.Equal(t, offer{Waitlist: true}, offered(), "no row: the deployment's setting holds")
	refused("early@example.com")

	setSignupSettings(t, db, false, 0)
	require.Equal(t, offer{SignUp: true}, offered())
	status, first := register("first@example.com")
	require.Equal(t, http.StatusOK, status)
	status, second := register("second@example.com")
	require.Equal(t, http.StatusOK, status)

	setSignupSettings(t, db, false, 1)
	require.Equal(t, offer{Waitlist: true, Full: true}, offered())
	refused("third@example.com")
	require.Equal(t, http.StatusOK, confirm("first@example.com", first))
	require.Equal(t, http.StatusForbidden, confirm("second@example.com", second), "the one place is taken")

	setSignupSettings(t, db, false, 2)
	require.Equal(t, http.StatusOK, confirm("second@example.com", second), "a raised limit makes room at once")

	setSignupSettings(t, db, true, 0)
	require.Equal(t, offer{Waitlist: true}, offered(), "closed by the operator, not because it is full")
	refused("third@example.com")

	_, err := db.NewRaw("DELETE FROM signup_settings").Exec(t.Context())
	require.NoError(t, err)
	require.Equal(t, offer{Waitlist: true}, offered(), "without the row the deployment decides again")
}

func TestSigningUpWithAProviderFollowsTheOperatorsRow(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	authHandler := NewAuthHandler(db, auth.NewService("signup-settings-oidc-secret"), nil, nil, nil, false)
	authHandler.SetPurchaseChoices(billing.NewService(nil, "", billing.PaddleConfig{PurchaseChoiceSecret: "pppppppppppppppppppppppppppppppp"}), true)
	authHandler.SetWaitlist(waitlist.NewService(db, ""))
	e := echo.New()
	NewOIDCHandler(nil, authHandler, nil).registerPublicRoutes(humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0")))
	start := func() (int, string) {
		response := jsonRequest(t, e, http.MethodGet, "/api/v1/auth/oidc/google/start?signup=true", nil, "")
		// The phone app asks Apple itself, without this page.
		apple := jsonRequest(t, e, http.MethodPost, "/api/v1/auth/oidc/apple/native", map[string]any{
			"identity_token": "token", "authorization_code": "code", "nonce": strings.Repeat("n", 40), "signup": true,
		}, "")
		require.Equal(t, response.Code, apple.Code, apple.Body.String())
		return response.Code, response.Body.String()
	}

	status, body := start()
	require.Equal(t, http.StatusForbidden, status, body)

	setSignupSettings(t, db, false, 0)
	status, body = start()
	require.Equal(t, http.StatusBadRequest, status, body)
	require.Contains(t, body, "purchase choice is required", "sign-up is open, so it goes on to the next question")

	setSignupSettings(t, db, false, 1)
	_, err := db.NewInsert().Model(&models.User{ID: "one", Email: "one@example.com", EmailVerifiedAt: time.Now()}).Exec(t.Context())
	require.NoError(t, err)
	status, body = start()
	require.Equal(t, http.StatusForbidden, status, body)
}
