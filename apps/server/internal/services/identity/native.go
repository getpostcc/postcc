package identity

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/openpost/backend/internal/models"
)

const (
	NativePurposeLogin  = "login"
	NativePurposeReauth = "reauth"
	NativePurposeLink   = "link"
)

// appChallengePattern is an unpadded base64url SHA-256 digest.
var appChallengePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// NativeHandoff is what waits for the phone app under its one-time code: who
// the provider says the person is, and what the app asked for. Nothing has
// happened yet. A login starts its session when the app exchanges the code, and
// a link or a confirmation is carried out by FinishNativeHandoff.
type NativeHandoff struct {
	Purpose    string
	UserID     string
	SessionID  string
	Action     string
	ProviderID string
	Identity   VerifiedIdentity
	// NewUser says that this sign-in created the account.
	NewUser bool
}

// finishesInApp reports whether the phone app, and not the browser, carries out
// the request. The app asks with its own credential and opens the provider's
// page in the phone's browser, which never sees the binding cookie. The session
// and the value behind the app's challenge take the place of that cookie, so
// somebody who is only sent the provider's address links and confirms nothing.
func finishesInApp(request *models.OIDCAuthRequest) bool {
	return request.Native && (request.Intent == models.OIDCIntentLink || request.Intent == models.OIDCIntentReauth)
}

// CreateNativeHandoff keeps a checked provider answer until the phone app that
// asked for it exchanges the returned code.
func (s *Service) CreateNativeHandoff(ctx context.Context, completion *Completion) (string, error) {
	request := completion.Request
	if !request.Native || request.AppChallenge == "" {
		return "", ErrNativeHandoff
	}
	handoff := NativeHandoff{
		UserID: request.UserID, SessionID: request.SessionID, Action: request.ReauthAction,
		ProviderID: completion.Provider.ID, Identity: completion.Identity,
	}
	switch request.Intent {
	case models.OIDCIntentLogin, models.OIDCIntentSignup:
		if completion.User == nil {
			return "", ErrNativeHandoff
		}
		handoff.Purpose, handoff.UserID, handoff.NewUser = NativePurposeLogin, completion.User.ID, completion.NewUser
	case models.OIDCIntentReauth:
		handoff.Purpose = NativePurposeReauth
	case models.OIDCIntentLink:
		handoff.Purpose = NativePurposeLink
	default:
		return "", ErrNativeHandoff
	}
	payload, err := json.Marshal(handoff)
	if err != nil {
		return "", err
	}
	encrypted, err := s.encryptor.Encrypt(string(payload))
	if err != nil {
		return "", err
	}
	raw, err := randomToken(32)
	if err != nil {
		return "", err
	}
	now := s.now()
	row := &models.OIDCNativeHandoff{
		ID:             uuid.NewString(),
		CodeHash:       hashSecret(raw),
		UserID:         handoff.UserID,
		SessionID:      handoff.SessionID,
		Purpose:        handoff.Purpose,
		Action:         handoff.Action,
		TokenEncrypted: encrypted,
		AppChallenge:   request.AppChallenge,
		ExpiresAt:      now.Add(NativeHandoffTTL),
		CreatedAt:      now,
	}
	if _, err := s.db.NewInsert().Model(row).Exec(ctx); err != nil {
		return "", err
	}
	return raw, nil
}

// ConsumeNativeHandoff exchanges a code once. The app shows the value whose
// challenge it sent when it started. What a signed-in app asked for also needs
// the session that asked. A wrong value or session uses the code up.
func (s *Service) ConsumeNativeHandoff(ctx context.Context, code, verifier, sessionID string) (*NativeHandoff, error) {
	now := s.now()
	var row models.OIDCNativeHandoff
	if err := s.db.NewUpdate().
		Model(&row).
		Set("consumed_at = ?", now).
		Where("code_hash = ? AND consumed_at IS NULL AND expires_at > ?", hashSecret(code), now).
		Returning("*").
		Scan(ctx); errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNativeHandoff
	} else if err != nil {
		return nil, err
	}
	if row.AppChallenge == "" || subtle.ConstantTimeCompare([]byte(appChallenge(verifier)), []byte(row.AppChallenge)) != 1 {
		return nil, ErrNativeHandoff
	}
	if row.SessionID != "" && row.SessionID != sessionID {
		return nil, ErrNativeHandoff
	}
	payload, err := s.encryptor.Decrypt(row.TokenEncrypted)
	if err != nil {
		return nil, fmt.Errorf("%w: decrypt", ErrNativeHandoff)
	}
	var handoff NativeHandoff
	if err := json.Unmarshal([]byte(payload), &handoff); err != nil {
		return nil, fmt.Errorf("%w: decode", ErrNativeHandoff)
	}
	return &handoff, nil
}

// FinishNativeHandoff links the sign-in or grants the confirmation the app
// asked for, now that the session that asked has come back for it.
func (s *Service) FinishNativeHandoff(ctx context.Context, handoff *NativeHandoff) (*Completion, error) {
	request := models.OIDCAuthRequest{
		ProviderID: handoff.ProviderID, UserID: handoff.UserID, SessionID: handoff.SessionID,
		ReauthAction: handoff.Action, Native: true,
	}
	switch handoff.Purpose {
	case NativePurposeReauth:
		request.Intent = models.OIDCIntentReauth
	case NativePurposeLink:
		request.Intent = models.OIDCIntentLink
	default:
		return nil, ErrNativeHandoff
	}
	provider, err := s.GetProvider(ctx, handoff.ProviderID)
	if err != nil {
		return nil, err
	}
	return s.carryOut(ctx, *provider, request, handoff.Identity)
}

func appChallenge(verifier string) string {
	digest := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

// nativeStatePrefix marks the states of sign-ins a phone app started, so the
// callback goes back to the app even when the request is used up or gone. It
// chooses between two fixed addresses and proves nothing.
const nativeStatePrefix = "app-"

// IsNativeState reports whether a phone app started the sign-in a provider
// answers, so a refusal can go back to the app as well.
func IsNativeState(state string) bool { return strings.HasPrefix(state, nativeStatePrefix) }

// Assurance describes the completed sign-in for a session.
func (c *Completion) Assurance(sessionID, userID string) AssuranceInput {
	return c.Identity.assurance(c.Provider.ID, sessionID, userID)
}

// Assurance describes the sign-in for the session it starts.
func (h *NativeHandoff) Assurance(sessionID string) AssuranceInput {
	return h.Identity.assurance(h.ProviderID, sessionID, h.UserID)
}

func (v VerifiedIdentity) assurance(providerID, sessionID, userID string) AssuranceInput {
	return AssuranceInput{
		SessionID:   sessionID,
		ProviderID:  providerID,
		UserID:      userID,
		AuthTime:    v.AuthTime,
		ACR:         v.ACR,
		AMR:         v.AMR,
		UpstreamSID: v.UpstreamSID,
	}
}
