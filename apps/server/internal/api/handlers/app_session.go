package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/appclient"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/auth"
	"github.com/openpost/backend/internal/services/sessions"
)

type RenewAppSessionInput struct {
	Authorization string `header:"Authorization" doc:"The phone app's current credential as a bearer token"`
	Body          struct {
		Nonce string `json:"nonce" minLength:"43" maxLength:"128" pattern:"^[A-Za-z0-9._~-]+$" doc:"Random value of at least 32 bytes, base64url encoded. Choose a new one for each renewal, store it next to the credential before sending, and send the same one when retrying"`
	}
}

type RenewAppSessionOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Token     string       `json:"token" doc:"New credential; the one sent with this request stops working"`
		ExpiresAt time.Time    `json:"expires_at" doc:"When the session ends unless the app renews it again"`
		User      *UserProfile `json:"user"`
	}
}

// RenewAppSession registers the exchange that keeps a phone app signed in. The
// route reads the credential itself, because the credential of an exchange
// whose answer was lost is refused everywhere else.
func (h *AuthHandler) RenewAppSession(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "renew-app-session",
		Method:      http.MethodPost,
		Path:        "/auth/session/renew",
		Summary:     "Exchange a phone app credential for a new one",
		Description: "Moves the end of the session to 90 days from now and keeps its ID. The credential sent stops working at once. If the answer is lost, sending the same credential and nonce again returns the same new credential. The same credential with another nonce ends the session, because a copy of it is in use.",
		Tags:        []string{tagAuth},
		Middlewares: huma.Middlewares{middleware.RequestMetadataMiddleware()},
		Errors:      []int{401, 403, 422, 429},
	}, h.renewAppSession)
}

func (h *AuthHandler) renewAppSession(ctx context.Context, input *RenewAppSessionInput) (*RenewAppSessionOutput, error) {
	scheme, token, _ := strings.Cut(strings.TrimSpace(input.Authorization), " ")
	if h.sessions == nil || !strings.EqualFold(scheme, "Bearer") {
		return nil, invalidSessionError()
	}
	claims, err := h.auth.ValidateToken(strings.TrimSpace(token))
	if err != nil || claims.SessionID == "" {
		return nil, invalidSessionError()
	}
	if !h.allowAuthAttempt(claims.SessionID, "session-renew:session", 60, time.Hour) {
		return nil, authRateLimited("session renewal", time.Hour)
	}
	renewal := sessions.RenewInput{
		UserID:            claims.UserID,
		SessionID:         claims.SessionID,
		CredentialVersion: claims.CredentialVersion,
		Nonce:             input.Body.Nonce,
		UserAgent:         middleware.GetUserAgent(ctx),
		IPAddress:         middleware.GetClientIP(ctx),
	}
	if app := middleware.GetRequestApp(ctx); app != nil {
		renewal.AppVersion = app.Version
	}
	session, err := h.sessions.RenewAppSession(ctx, renewal)
	switch {
	case errors.Is(err, sessions.ErrNotAppSession):
		return nil, huma.Error403Forbidden("only a phone app session can be renewed")
	case errors.Is(err, sessions.ErrInvalidSession), errors.Is(err, sessions.ErrExpiredSession),
		errors.Is(err, sessions.ErrRevokedSession):
		return nil, invalidSessionError()
	case err != nil:
		return nil, huma.Error500InternalServerError("failed to renew the session")
	}
	user, err := h.getUserByID(ctx, session.UserID)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to load the account")
	}
	out := &RenewAppSessionOutput{CacheControl: "no-store"}
	if out.Body.Token, err = h.appSessionToken(user, session); err != nil {
		return nil, huma.Error500InternalServerError("failed to renew the session")
	}
	out.Body.ExpiresAt = session.ExpiresAt
	out.Body.User = h.profileForUser(ctx, user)
	return out, nil
}

// issueAppSession signs a person in on the phone app. The app keeps its own
// credential, so the answer sets no cookie.
func (h *AuthHandler) issueAppSession(ctx context.Context, user *models.User, app *appclient.Client) (issuedAuthSession, error) {
	session, err := h.sessions.CreateSession(ctx, sessions.CreateInput{
		UserID:    user.ID,
		UserAgent: middleware.GetUserAgent(ctx),
		IPAddress: middleware.GetClientIP(ctx),
		App:       app,
	})
	if err != nil {
		return issuedAuthSession{}, huma.Error500InternalServerError("failed to create session")
	}
	token, err := h.appSessionToken(user, session)
	if err != nil {
		return issuedAuthSession{}, huma.Error500InternalServerError("failed to generate token")
	}
	resp := &AuthOutput{}
	resp.Body.Token = token
	resp.Body.User = h.profileForUser(ctx, user)
	return issuedAuthSession{response: resp, sessionID: session.ID, token: token}, nil
}

func (h *AuthHandler) appSessionToken(user *models.User, session *models.UserSession) (string, error) {
	return h.auth.GenerateAppToken(auth.AppCredential{
		UserID:    user.ID,
		Email:     user.Email,
		SessionID: session.ID,
		Version:   session.CredentialVersion,
		IssuedAt:  session.CredentialIssuedAt,
		ExpiresAt: session.ExpiresAt,
	})
}

// invalidSessionError tells clients that the sign-in itself is over, not only
// this request.
func invalidSessionError() error {
	return huma.ErrorWithHeaders(
		huma.Error401Unauthorized("invalid or expired token"),
		http.Header{"WWW-Authenticate": []string{middleware.InvalidTokenChallenge}},
	)
}
