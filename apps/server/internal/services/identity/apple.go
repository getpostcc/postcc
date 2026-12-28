package identity

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/signups"
	"github.com/uptrace/bun"
	"golang.org/x/oauth2"
)

// PostCC: Sign in with Apple. Apple is an OpenID Connect provider with a few
// ways of its own, from its documentation as read on 2026-12-28
// (https://developer.apple.com/documentation/signinwithapplerestapi and
// technote TN3194):
//
//   - the client secret is a token signed with the team's key;
//   - the web and Android use a Services ID and the iPhone app its App ID, and
//     the person has the same subject in both;
//   - the answer to the web is a form, which holds the person's name, once;
//   - an app that deletes accounts has to revoke the person's tokens.
const (
	AppleProviderID = "apple"
	appleIssuer     = "https://appleid.apple.com"

	appleSecretTTL = time.Hour
	// appleRevocationTries spreads the attempts to reach Apple over a month.
	appleRevocationTries = 40
	appleRevocationBatch = 10
	maxProvidedName      = 120
)

// ErrProviderUnreachable means the provider did not answer, or not as expected.
var ErrProviderUnreachable = errors.New("identity provider could not be reached")

// AppleConfig is an Apple developer team's key and the two names PostCC has
// there: ServicesID for the web and Android, AppID for the iPhone app.
type AppleConfig struct {
	TeamID     string
	KeyID      string
	PrivateKey string
	ServicesID string
	AppID      string
}

// AppleKey signs client secrets.
type AppleKey struct {
	teamID, keyID, appID string
	key                  *ecdsa.PrivateKey
}

// AppleProvider describes Apple as a first-party provider. Without any of the
// settings it is switched off.
func AppleProvider(config AppleConfig) (EnvironmentProviderConfig, error) {
	provider := EnvironmentProviderConfig{
		ID: AppleProviderID, Source: "first_party", Name: "Apple", Scopes: []string{"email", "name"}, JITEnabled: true,
	}
	if config == (AppleConfig{}) {
		return provider, nil
	}
	for _, value := range []string{config.TeamID, config.KeyID, config.PrivateKey, config.ServicesID, config.AppID} {
		if strings.TrimSpace(value) == "" {
			return provider, errors.New("the team ID, key ID, private key, Services ID and App ID must be configured together")
		}
	}
	// The key itself must never reach an error text.
	key, err := jwt.ParseECPrivateKeyFromPEM([]byte(config.PrivateKey))
	if err != nil || key.Curve != elliptic.P256() {
		return provider, errors.New("the private key must be the .p8 file from Apple's developer account")
	}
	provider.Issuer = appleIssuer
	provider.ClientID = strings.TrimSpace(config.ServicesID)
	provider.Apple = &AppleKey{
		teamID: strings.TrimSpace(config.TeamID), keyID: strings.TrimSpace(config.KeyID),
		appID: strings.TrimSpace(config.AppID), key: key,
	}
	return provider, nil
}

func (k *AppleKey) clientSecret(clientID string, now time.Time) (string, error) {
	token := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{
		"iss": k.teamID, "iat": now.Unix(), "exp": now.Add(appleSecretTTL).Unix(), "aud": appleIssuer, "sub": clientID,
	})
	token.Header["kid"] = k.keyID
	return token.SignedString(k.key)
}

func (s *Service) appleKey(providerID string) *AppleKey {
	for _, configured := range s.config.FirstParty {
		if configured.ID == providerID {
			return configured.Apple
		}
	}
	return nil
}

// KeepProvidedName stores the name Apple's form brings for a request that is
// still open. Whoever sends it knows the request's state.
func (s *Service) KeepProvidedName(ctx context.Context, providerID, state, name string) error {
	name = cleanProvidedName(name)
	if name == "" {
		return nil
	}
	_, err := s.db.NewUpdate().
		Model((*models.OIDCAuthRequest)(nil)).
		Set("provided_name = ?", name).
		Where("provider_id = ? AND state_hash = ? AND consumed_at IS NULL", strings.TrimSpace(providerID), hashSecret(state)).
		Exec(ctx)
	return err
}

// providedName returns the name Apple gave with this request, or with one a few
// minutes ago: whoever presses "Sign in" first and "Sign up" next is introduced
// by Apple only at the first. The name goes with the expired requests.
func (s *Service) providedName(ctx context.Context, request *models.OIDCAuthRequest, verified VerifiedIdentity) (string, error) {
	if verified.Name != "" {
		return verified.Name, nil
	}
	if request.ProvidedName != "" {
		_, err := s.db.NewUpdate().Model((*models.OIDCAuthRequest)(nil)).
			Set("provided_for = ?", hashSecret(verified.Subject)).Where("id = ?", request.ID).Exec(ctx)
		return request.ProvidedName, err
	}
	var name string
	err := s.db.NewSelect().Model((*models.OIDCAuthRequest)(nil)).Column("provided_name").
		Where("provider_id = ? AND provided_for = ? AND expires_at > ?", request.ProviderID, hashSecret(verified.Subject), s.now()).
		Order("created_at DESC").Limit(1).Scan(ctx, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return name, err
}

func cleanProvidedName(name string) string {
	name = strings.ToValidUTF8(name, "")
	name = strings.Map(func(character rune) rune {
		if unicode.IsControl(character) {
			return ' '
		}
		return character
	}, name)
	characters := []rune(strings.Join(strings.Fields(name), " "))
	return strings.TrimSpace(string(characters[:min(len(characters), maxProvidedName)]))
}

// AppleNativeInput is what Apple gives the app on an iPhone, and what the app
// wants with it. Nonce is the random value whose SHA-256 the app gave Apple.
type AppleNativeInput struct {
	IdentityToken     string
	AuthorizationCode string
	Nonce             string
	Name              string
	Intent            string
	UserID            string
	SessionID         string
	ReauthAction      string
	Origin            signups.Origin
}

// CompleteAppleNative checks a sign-in from an iPhone and carries out its
// intent. Apple takes the authorization code once, so the same answer never
// works twice.
func (s *Service) CompleteAppleNative(ctx context.Context, input AppleNativeInput) (*Completion, error) {
	provider, err := s.GetProvider(ctx, AppleProviderID)
	if err != nil {
		return nil, err
	}
	key := s.appleKey(provider.ID)
	if key == nil {
		return nil, ErrProviderDisabled
	}
	runtime, err := s.runtime(ctx, *provider)
	if err != nil {
		_ = s.recordProviderHealth(ctx, provider.ID, "unavailable", safeOperationalError(err))
		return nil, fmt.Errorf("%w: %w", ErrProviderUnreachable, err)
	}
	exchangeCtx := oidc.ClientContext(ctx, runtime.HTTPClient)
	verifier := runtime.Provider.Verifier(&oidc.Config{ClientID: key.appID})
	idToken, err := verifier.Verify(exchangeCtx, input.IdentityToken)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidAuthRequest, err)
	}
	digest := sha256.Sum256([]byte(input.Nonce))
	if input.Nonce == "" || subtle.ConstantTimeCompare([]byte(hex.EncodeToString(digest[:])), []byte(idToken.Nonce)) != 1 {
		return nil, ErrNonceMismatch
	}
	verified, err := s.normalizedIdentity(exchangeCtx, *provider, runtime, nil, idToken)
	if err != nil {
		return nil, err
	}
	if verified.Name == "" {
		verified.Name = cleanProvidedName(input.Name)
	}
	if err := s.checkNewSignIn(ctx, *provider, input.Intent, verified); err != nil {
		return nil, err
	}
	verified.ClientID = key.appID
	if verified.RefreshToken, err = s.redeemAppleCode(exchangeCtx, runtime, verifier, key, input.AuthorizationCode, idToken.Subject); err != nil {
		return nil, err
	}
	return s.carryOut(ctx, *provider, models.OIDCAuthRequest{
		ProviderID: provider.ID, UserID: input.UserID, SessionID: input.SessionID,
		Intent: input.Intent, ReauthAction: input.ReauthAction, Native: true, SignUpOrigin: input.Origin.Encode(),
	}, verified)
}

// checkNewSignIn reports what stands in the way of a new account before Apple's
// one-time code is spent. The app can then send the same answer again, to sign
// up or to link it to the account the person signed in to.
func (s *Service) checkNewSignIn(ctx context.Context, provider models.IdentityProvider, intent string, verified VerifiedIdentity) error {
	if intent != models.OIDCIntentLogin && intent != models.OIDCIntentSignup {
		return nil
	}
	known, err := s.db.NewSelect().Model((*models.UserIdentity)(nil)).
		Where("provider_id = ? AND subject = ?", provider.ID, verified.Subject).Exists(ctx)
	if err != nil || known {
		return err
	}
	if err := requireVerifiedEmail(provider, verified); err != nil {
		return err
	}
	if err := s.ensureJITEmailAvailable(ctx, verified.Email); err != nil {
		return err
	}
	// The same mailbox may have an account under another spelling.
	if err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		return s.requireFreeMailbox(ctx, tx, verified.Email)
	}); err != nil {
		return err
	}
	if intent == models.OIDCIntentLogin && s.config.RequireExplicitSignup {
		return ErrExplicitSignupRequired
	}
	return nil
}

// redeemAppleCode spends the authorization code and returns the refresh token.
func (s *Service) redeemAppleCode(
	ctx context.Context,
	runtime *ProviderRuntime,
	verifier *oidc.IDTokenVerifier,
	key *AppleKey,
	code, subject string,
) (string, error) {
	secret, err := key.clientSecret(key.appID, s.now())
	if err != nil {
		return "", err
	}
	client := oauth2.Config{ClientID: key.appID, ClientSecret: secret, Endpoint: runtime.OAuth2.Endpoint}
	token, err := client.Exchange(ctx, strings.TrimSpace(code))
	var refused *oauth2.RetrieveError
	switch {
	case errors.As(err, &refused) && refused.ErrorCode == "invalid_grant":
		return "", fmt.Errorf("%w: Apple refused the authorization code", ErrInvalidAuthRequest)
	case errors.As(err, &refused):
		return "", fmt.Errorf("%w: Apple answered %q", ErrProviderUnreachable, refused.ErrorCode)
	case err != nil:
		return "", fmt.Errorf("%w: %w", ErrProviderUnreachable, err)
	}
	raw, _ := token.Extra("id_token").(string)
	redeemed, err := verifier.Verify(ctx, raw)
	if err != nil || redeemed.Subject != subject {
		return "", fmt.Errorf("%w: the code and the token are not from one sign-in", ErrInvalidAuthRequest)
	}
	return token.RefreshToken, nil
}

// keepAppleAuthorization remembers the refresh token of a sign-in at Apple. A
// person who left and is back is no longer reported as gone.
func (s *Service) keepAppleAuthorization(ctx context.Context, providerID string, verified VerifiedIdentity) error {
	if s.appleKey(providerID) == nil || verified.RefreshToken == "" {
		return nil
	}
	encrypted, err := s.encryptor.Encrypt(verified.RefreshToken)
	if err != nil {
		return err
	}
	return s.db.RunInTx(ctx, &sql.TxOptions{}, func(txCtx context.Context, tx bun.Tx) error {
		var linked models.UserIdentity
		if err := tx.NewSelect().Model(&linked).Column("id").
			Where("provider_id = ? AND subject = ?", providerID, verified.Subject).Scan(txCtx); err != nil {
			return err
		}
		if _, err := tx.NewDelete().Model((*models.AppleAuthorization)(nil)).
			Where("identity_id IS NULL AND subject = ?", verified.Subject).Exec(txCtx); err != nil {
			return err
		}
		now := s.now()
		_, err := tx.NewInsert().Model(&models.AppleAuthorization{
			ID: uuid.NewString(), IdentityID: linked.ID, Subject: verified.Subject, ClientID: verified.ClientID,
			RefreshTokenEnc: encrypted, RevokeAfter: now, CreatedAt: now, UpdatedAt: now,
		}).
			On("CONFLICT (identity_id, client_id) DO UPDATE").
			Set("refresh_token_encrypted = EXCLUDED.refresh_token_encrypted").
			Set("updated_at = EXCLUDED.updated_at").
			Exec(txCtx)
		return err
	})
}

// RevokeDepartedAppleSignIns tells Apple about people who deleted their account
// or unlinked Apple. It stops at the first failure: the row it concerns waits
// longer each time, and the others are due at the next look.
func (s *Service) RevokeDepartedAppleSignIns(ctx context.Context) error {
	if s.appleKey(AppleProviderID) == nil {
		return nil
	}
	for range appleRevocationBatch {
		row, err := s.claimAppleRevocation(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := s.revokeAppleAuthorization(ctx, row); err != nil {
			if row.RevokeAttempts < appleRevocationTries {
				return err
			}
			log.Printf("gave up telling Apple about a removed sign-in after %d tries: %v", row.RevokeAttempts, err)
		}
		if _, err := s.db.NewDelete().Model(row).WherePK().Where("identity_id IS NULL").Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

// claimAppleRevocation takes the next due row and puts off its next attempt, so
// two workers never send the same one.
func (s *Service) claimAppleRevocation(ctx context.Context) (*models.AppleAuthorization, error) {
	now := s.now()
	var row models.AppleAuthorization
	err := s.db.NewUpdate().Model(&row).
		Set("revoke_attempts = revoke_attempts + 1").
		Set("revoke_after = ?::timestamptz + LEAST(interval '1 minute' * power(2, LEAST(revoke_attempts, 11)), interval '1 day')", now).
		Set("updated_at = ?", now).
		Where("id = (?)", s.db.NewSelect().Model((*models.AppleAuthorization)(nil)).Column("id").
			Where("identity_id IS NULL AND revoke_after <= ?", now).
			Order("revoke_after").Limit(1).For("UPDATE SKIP LOCKED")).
		Returning("*").
		Scan(ctx)
	return &row, err
}

func (s *Service) revokeAppleAuthorization(ctx context.Context, row *models.AppleAuthorization) error {
	key := s.appleKey(AppleProviderID)
	refreshToken, err := s.encryptor.Decrypt(row.RefreshTokenEnc)
	if err != nil {
		return errors.New("the stored token cannot be read")
	}
	provider, err := s.GetProvider(ctx, AppleProviderID)
	if err != nil {
		return err
	}
	runtime, err := s.runtime(ctx, *provider)
	if err != nil {
		return err
	}
	secret, err := key.clientSecret(row.ClientID, s.now())
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, runtime.RevocationEndpoint, strings.NewReader(url.Values{
		"client_id": {row.ClientID}, "client_secret": {secret}, "token": {refreshToken}, "token_type_hint": {"refresh_token"},
	}.Encode()))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := runtime.HTTPClient.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<16))
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("apple answered the revocation with %d", response.StatusCode)
	}
	return nil
}
