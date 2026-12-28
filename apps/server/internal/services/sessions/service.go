package sessions

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/openpost/backend/internal/appclient"
	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
)

// lastUsedResolution is how stale a session's last_used_at may become before a
// request records new activity. Writing it on every authenticated request
// turned each read into a committed write.
const lastUsedResolution = 5 * time.Minute

const (
	// AppSessionTTL is how long a phone app session lasts after the app last
	// exchanged its credential.
	AppSessionTTL = 90 * 24 * time.Hour
	// replacedCredentialGrace is how long a replaced credential can still be
	// exchanged once its replacement has been used, so two exchanges that cross
	// each other both succeed.
	replacedCredentialGrace = 10 * time.Minute
)

var (
	ErrInvalidSession = errors.New("invalid session")
	ErrExpiredSession = errors.New("expired session")
	ErrRevokedSession = errors.New("revoked session")
	// ErrAccountDisabled refuses a session for an account an operator turned
	// off. The sessions it had ended with that (9023_disabled_accounts.sql).
	ErrAccountDisabled = errors.New("account is disabled")
	// ErrReplacedCredential reports a phone app credential that was exchanged
	// for a new one.
	ErrReplacedCredential = errors.New("replaced session credential")
	// ErrNotAppSession reports an exchange for a session no phone app owns.
	ErrNotAppSession = errors.New("not a phone app session")
	// ErrRenewalNonceRequired reports an exchange that names no random value.
	ErrRenewalNonceRequired = errors.New("renewal nonce is required")
)

type Service struct {
	db  *bun.DB
	now func() time.Time
}

type CreateInput struct {
	UserID    string
	UserAgent string
	IPAddress string
	ExpiresAt time.Time
	// App is the phone app that signed in, or nil for every other client. It
	// decides how long the session lasts; ExpiresAt is for the others.
	App *appclient.Client
}

// RenewInput describes one exchange of a phone app credential.
type RenewInput struct {
	UserID            string
	SessionID         string
	CredentialVersion int
	// Nonce is a random value the phone keeps next to the credential it is
	// about to exchange and sends again with every retry of that exchange.
	Nonce      string
	AppVersion string
	UserAgent  string
	IPAddress  string
}

func NewService(db *bun.DB) *Service {
	return &Service{db: db, now: func() time.Time { return time.Now().UTC() }}
}

// SetNowForTest replaces the clock.
func (s *Service) SetNowForTest(now func() time.Time) { s.now = now }

func (s *Service) CreateSession(ctx context.Context, input CreateInput) (*models.UserSession, error) {
	now := s.now()
	session := &models.UserSession{
		ID:         uuid.NewString(),
		UserID:     strings.TrimSpace(input.UserID),
		UserAgent:  strings.TrimSpace(input.UserAgent),
		IPAddress:  strings.TrimSpace(input.IPAddress),
		ExpiresAt:  input.ExpiresAt.UTC(),
		LastUsedAt: now,
		CreatedAt:  now,
		Client:     appclient.Web,
	}
	if input.App != nil {
		session.Client = input.App.Platform
		session.AppVersion = input.App.Version
		issueCredential(session, now)
	}
	err := s.db.RunInTx(ctx, &sql.TxOptions{}, func(ctx context.Context, tx bun.Tx) error {
		// The lock makes a sign-in and the disabling take turns.
		var user models.User
		err := tx.NewSelect().Model(&user).Column("disabled_at").Where("id = ?", session.UserID).For("SHARE").Scan(ctx)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if !user.DisabledAt.IsZero() {
			return ErrAccountDisabled
		}
		_, err = tx.NewInsert().Model(session).Exec(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	return session, nil
}

func (s *Service) ValidateSession(ctx context.Context, userID, sessionID string) (*models.UserSession, error) {
	session, err := s.activeSession(ctx, s.db.NewSelect(), userID, sessionID)
	if err != nil {
		return nil, err
	}
	return session, s.recordUse(ctx, session)
}

// ValidateCredential checks a signed-in request. A phone app credential stops
// working here the moment it is exchanged for a new one.
func (s *Service) ValidateCredential(ctx context.Context, userID, sessionID string, version int) (*models.UserSession, error) {
	session, err := s.activeSession(ctx, s.db.NewSelect(), userID, sessionID)
	if err != nil {
		return nil, err
	}
	if session.CredentialVersion != version {
		return nil, ErrReplacedCredential
	}
	if err := s.confirmCredential(ctx, session); err != nil {
		return nil, err
	}
	return session, s.recordUse(ctx, session)
}

// confirmCredential notes that the phone has its new credential, so the one it
// replaced only needs to work for a moment longer.
func (s *Service) confirmCredential(ctx context.Context, session *models.UserSession) error {
	until := s.now().Add(replacedCredentialGrace)
	if !session.PreviousCredentialUntil.After(until) {
		return nil
	}
	_, err := s.db.NewUpdate().
		Model((*models.UserSession)(nil)).
		Set("previous_credential_until = ?", until).
		Where("id = ? AND credential_version = ? AND previous_credential_until > ?", session.ID, session.CredentialVersion, until).
		Exec(ctx)
	return err
}

func (s *Service) activeSession(ctx context.Context, query *bun.SelectQuery, userID, sessionID string) (*models.UserSession, error) {
	session := new(models.UserSession)
	if err := query.
		Model(session).
		Where("id = ? AND user_id = ?", sessionID, userID).
		Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrInvalidSession
		}
		return nil, err
	}
	if !session.RevokedAt.IsZero() {
		return nil, ErrRevokedSession
	}
	if !session.ExpiresAt.After(s.now()) {
		return nil, ErrExpiredSession
	}
	return session, nil
}

func (s *Service) recordUse(ctx context.Context, session *models.UserSession) error {
	now := s.now()
	if now.Sub(session.LastUsedAt) < lastUsedResolution {
		return nil
	}
	if err := s.TouchLastUsedAt(ctx, session.ID, now); err != nil {
		return err
	}
	session.LastUsedAt = now
	return nil
}

// RenewAppSession exchanges a phone app credential and moves the session's end
// to AppSessionTTL from now. The returned session describes the credential to
// issue. Exchanging the replaced credential again with the same nonce describes
// the same one, until the phone has shown it received the new credential.
//
// The replaced credential with another nonce, and any older credential, end
// the session. The phone never sends either, so a copy is in use somewhere,
// and either side may be the owner.
func (s *Service) RenewAppSession(ctx context.Context, input RenewInput) (*models.UserSession, error) {
	if input.Nonce == "" {
		return nil, ErrRenewalNonceRequired
	}
	nonceHash := hashNonce(input.Nonce)
	var session *models.UserSession
	var outcome error
	err := s.db.RunInTx(ctx, &sql.TxOptions{}, func(txCtx context.Context, tx bun.Tx) error {
		current, err := s.activeSession(txCtx, tx.NewSelect().For("UPDATE"), input.UserID, input.SessionID)
		if err != nil {
			return err
		}
		if !appclient.IsApp(current.Client) {
			return ErrNotAppSession
		}
		now := s.now()
		switch {
		case input.CredentialVersion == current.CredentialVersion:
			rotateCredential(current, input, now)
			current.RenewalNonceHash = nonceHash
		case input.CredentialVersion == current.CredentialVersion-1 && current.PreviousCredentialUntil.After(now) &&
			subtle.ConstantTimeCompare([]byte(nonceHash), []byte(current.RenewalNonceHash)) == 1:
			session = current
			return nil
		default:
			current.RevokedAt = now
			outcome = ErrRevokedSession
		}
		session = current
		_, err = tx.NewUpdate().Model(current).WherePK().Exec(txCtx)
		return err
	})
	if err == nil {
		err = outcome
	}
	if err != nil {
		return nil, err
	}
	return session, nil
}

func hashNonce(nonce string) string {
	hash := sha256.Sum256([]byte(nonce))
	return hex.EncodeToString(hash[:])
}

// issueCredential moves the session to its next credential. Whole seconds keep
// the credential identical when it is described again from the stored row.
func issueCredential(session *models.UserSession, now time.Time) {
	session.CredentialVersion++
	session.CredentialIssuedAt = now.Truncate(time.Second)
	session.ExpiresAt = session.CredentialIssuedAt.Add(AppSessionTTL)
}

func rotateCredential(session *models.UserSession, input RenewInput, now time.Time) {
	issueCredential(session, now)
	session.PreviousCredentialUntil = session.ExpiresAt
	session.LastUsedAt = now
	session.UserAgent = strings.TrimSpace(input.UserAgent)
	session.IPAddress = strings.TrimSpace(input.IPAddress)
	if version := strings.TrimSpace(input.AppVersion); version != "" {
		session.AppVersion = version
	}
}

func (s *Service) ListActiveSessions(ctx context.Context, userID string) ([]models.UserSession, error) {
	var sessions []models.UserSession
	err := s.db.NewSelect().
		Model(&sessions).
		Where("user_id = ?", userID).
		Where("revoked_at IS NULL").
		Where("expires_at > ?", s.now()).
		Order("last_used_at DESC").
		Order("created_at DESC").
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return []models.UserSession{}, nil
	}
	return sessions, err
}

func (s *Service) RevokeSession(ctx context.Context, userID, sessionID string) error {
	result, err := s.db.NewUpdate().
		Model((*models.UserSession)(nil)).
		Set("revoked_at = ?", s.now()).
		Where("id = ? AND user_id = ? AND revoked_at IS NULL", sessionID, userID).
		Exec(ctx)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Service) TouchLastUsedAt(ctx context.Context, sessionID string, at time.Time) error {
	_, err := s.db.NewUpdate().
		Model((*models.UserSession)(nil)).
		Set("last_used_at = ?", at.UTC()).
		Where("id = ?", sessionID).
		Exec(ctx)
	return err
}
