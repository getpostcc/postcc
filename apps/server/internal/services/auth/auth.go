package auth

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

const TokenTTL = 7 * 24 * time.Hour

const passwordHashPrefix = "$openpost$bcrypt-sha256$"

// ErrMissingSigningSecret is returned when the service has no JWT secret. An
// empty HMAC key would let anyone sign a valid session token.
var ErrMissingSigningSecret = errors.New("the JWT signing secret is empty")

type Service struct {
	jwtSecret []byte
}

func NewService(jwtSecret string) *Service {
	return &Service{
		jwtSecret: []byte(jwtSecret),
	}
}

func (s *Service) HashPassword(password string) (string, error) {
	bytes, err := bcrypt.GenerateFromPassword(prehashPassword(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return passwordHashPrefix + string(bytes), nil
}

func (s *Service) CheckPassword(password, hash string) bool {
	if hash == "" {
		// Use the same KDF cost when the account does not exist. The fixed hash
		// is never a credential and cannot make this branch authenticate.
		_ = bcrypt.CompareHashAndPassword([]byte("$2a$10$7EqJtq98hPqEX7fNZaFWoO5EFnENhRcwkpvaUnZeRsAG57IB6du9e"), prehashPassword(password))
		return false
	}
	candidate := []byte(password)
	if strings.HasPrefix(hash, passwordHashPrefix) {
		hash = strings.TrimPrefix(hash, passwordHashPrefix)
		candidate = prehashPassword(password)
	}
	err := bcrypt.CompareHashAndPassword([]byte(hash), candidate)
	return err == nil
}

// prehashPassword lets the documented Unicode password policy exceed
// bcrypt's 72-byte input limit. The versioned database prefix above keeps
// existing raw-bcrypt hashes readable until the user next changes a password.
func prehashPassword(password string) []byte {
	digest := sha256.Sum256([]byte(password))
	encoded := make([]byte, base64.RawStdEncoding.EncodedLen(len(digest)))
	base64.RawStdEncoding.Encode(encoded, digest[:])
	return encoded
}

type Claims struct {
	UserID    string `json:"user_id"`
	Email     string `json:"email"`
	SessionID string `json:"session_id,omitempty"`
	// CredentialVersion tells a phone app session's current credential from the
	// ones it replaced. Every other token leaves it out.
	CredentialVersion int `json:"credential_version,omitempty"`
	jwt.RegisteredClaims
}

// AppCredential describes a phone app credential. The same description always
// signs to the same token, so a lost one can be issued again.
type AppCredential struct {
	UserID    string
	Email     string
	SessionID string
	Version   int
	IssuedAt  time.Time
	ExpiresAt time.Time
}

func (s *Service) GenerateToken(userID, email string) (string, error) {
	return s.GenerateTokenWithSession(userID, email, "", time.Now().UTC().Add(TokenTTL))
}

func (s *Service) GenerateTokenWithSession(userID, email, sessionID string, expiresAt time.Time) (string, error) {
	return s.sign(&Claims{UserID: userID, Email: email, SessionID: sessionID}, time.Now(), expiresAt)
}

// GenerateAppToken signs the credential of a phone app session.
func (s *Service) GenerateAppToken(credential AppCredential) (string, error) {
	return s.sign(&Claims{
		UserID:            credential.UserID,
		Email:             credential.Email,
		SessionID:         credential.SessionID,
		CredentialVersion: credential.Version,
	}, credential.IssuedAt, credential.ExpiresAt)
}

func (s *Service) sign(claims *Claims, issuedAt, expiresAt time.Time) (string, error) {
	claims.RegisteredClaims = jwt.RegisteredClaims{
		ID:        claims.SessionID,
		ExpiresAt: jwt.NewNumericDate(expiresAt.UTC()),
		IssuedAt:  jwt.NewNumericDate(issuedAt),
		Issuer:    "openpost",
	}
	if len(s.jwtSecret) == 0 {
		return "", ErrMissingSigningSecret
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(s.jwtSecret)
}

func (s *Service) ValidateToken(tokenString string) (*Claims, error) {
	if len(s.jwtSecret) == 0 {
		return nil, ErrMissingSigningSecret
	}
	token, err := jwt.ParseWithClaims(tokenString, &Claims{}, func(_ *jwt.Token) (interface{}, error) {
		return s.jwtSecret, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithIssuer("openpost"))

	if err != nil {
		return nil, err
	}

	if claims, ok := token.Claims.(*Claims); ok && token.Valid {
		return claims, nil
	}

	return nil, jwt.ErrSignatureInvalid
}

// ValidateNewPassword enforces the password rules shared by registration,
// password changes, resets, and operator account provisioning.
func ValidateNewPassword(password string) error {
	characters := utf8.RuneCountInString(password)
	if characters < 8 {
		return fmt.Errorf("password must be at least 8 characters")
	}
	if characters > 1024 {
		return fmt.Errorf("password is too long")
	}
	var classes uint8
	for _, c := range password {
		switch {
		case c >= 'A' && c <= 'Z':
			classes |= 1
		case c >= 'a' && c <= 'z':
			classes |= 2
		case c >= '0' && c <= '9':
			classes |= 4
		case c >= '!' && c <= '~':
			classes |= 8
		}
	}
	n := 0
	for ; classes != 0; classes &= classes - 1 {
		n++
	}
	if n < 3 {
		return fmt.Errorf("password must contain at least three of uppercase letters, lowercase letters, digits, and symbols")
	}
	return nil
}
