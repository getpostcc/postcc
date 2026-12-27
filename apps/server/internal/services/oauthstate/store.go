package oauthstate

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
)

const (
	challengeType = "oauth_state"
	defaultTTL    = 10 * time.Minute
	parkedType    = "app_connection"
	// parkedTTL covers the moment between the browser closing and the app
	// claiming the connection. Provider codes do not last much longer.
	parkedTTL = 5 * time.Minute
	// appStatePrefix marks the states of connections the phone app started, so
	// a callback knows where to go even when the state is used up or gone. It
	// chooses between two fixed addresses and proves nothing.
	appStatePrefix = "app-"
)

type Store struct {
	db  *bun.DB
	ttl time.Duration
}

type Payload struct {
	UserID          string `json:"user_id"`
	WorkspaceID     string `json:"workspace_id"`
	Platform        string `json:"platform"`
	ServerName      string `json:"server_name,omitempty"`
	ExecutionIntent string `json:"execution_intent"`
	// CodeVerifierEncrypted is a PKCE code verifier encrypted with the token
	// encryptor. It is never stored in plaintext.
	CodeVerifierEncrypted []byte `json:"code_verifier_encrypted,omitempty"`
	// App marks a connection the phone app started (PostCC). Its callback
	// parks the provider's code, encrypted, until the app claims it.
	App           bool   `json:"app,omitempty"`
	CodeEncrypted []byte `json:"code_encrypted,omitempty"`
}

func NewStore(db *bun.DB) *Store {
	return &Store{db: db, ttl: defaultTTL}
}

func (s *Store) Create(ctx context.Context, payload Payload) (string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	state := uuid.NewString()
	if payload.App {
		state = appStatePrefix + state
	}
	challenge := &models.AuthChallenge{
		ID:        state,
		UserID:    payload.UserID,
		Type:      challengeType,
		Payload:   string(raw),
		ExpiresAt: time.Now().UTC().Add(s.ttl),
		CreatedAt: time.Now().UTC(),
	}

	if _, err := s.db.NewInsert().Model(challenge).Exec(ctx); err != nil {
		return "", err
	}

	return state, nil
}

// FromApp reports whether the phone app started the connection a state is for.
func FromApp(state string) bool { return strings.HasPrefix(state, appStatePrefix) }

func (s *Store) Consume(ctx context.Context, state string) (*Payload, error) {
	challenge := new(models.AuthChallenge)
	err := s.db.NewDelete().
		Model(challenge).
		Where("id = ?", state).
		Where("type = ?", challengeType).
		Returning("*").
		Scan(ctx)
	return readPayload(challenge, err)
}

// Park keeps an authorized connection until the person who started it claims
// it, and returns the claim. The claim is new, so somebody who sent their own
// authorization link to another person never learns it.
func (s *Store) Park(ctx context.Context, payload Payload) (string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	claim := rand.Text()
	now := time.Now().UTC()
	_, err = s.db.NewInsert().Model(&models.AuthChallenge{
		ID:        claimID(claim),
		UserID:    payload.UserID,
		Type:      parkedType,
		Payload:   string(raw),
		ExpiresAt: now.Add(parkedTTL),
		CreatedAt: now,
	}).Exec(ctx)
	return claim, err
}

// Claim takes a parked connection once, for the person who started it.
func (s *Store) Claim(ctx context.Context, claim, userID string) (*Payload, error) {
	challenge := new(models.AuthChallenge)
	err := s.db.NewDelete().
		Model(challenge).
		Where("id = ? AND type = ? AND user_id = ?", claimID(claim), parkedType, userID).
		Returning("*").
		Scan(ctx)
	return readPayload(challenge, err)
}

func claimID(claim string) string {
	digest := sha256.Sum256([]byte(claim))
	return parkedType + "_" + hex.EncodeToString(digest[:])
}

func readPayload(challenge *models.AuthChallenge, err error) (*Payload, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrInvalidState
	}
	if err != nil {
		return nil, err
	}
	if time.Now().UTC().After(challenge.ExpiresAt) {
		return nil, ErrExpiredState
	}
	var payload Payload
	if err := json.Unmarshal([]byte(challenge.Payload), &payload); err != nil {
		return nil, err
	}
	return &payload, nil
}

var (
	ErrInvalidState = errors.New("invalid oauth state")
	ErrExpiredState = errors.New("expired oauth state")
)
