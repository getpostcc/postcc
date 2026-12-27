package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/services/identity"
)

// PostCC: a sign-in a phone app starts runs in the phone's browser and comes
// back through one configured address. That address carries a one-time code or
// an error code and nothing else, and the browser is left signed out. The app
// exchanges the code together with the value whose challenge it sent. Linking a
// sign-in and confirming who somebody is happen in that exchange, which then
// also needs the credential of the session that asked.

// Error codes the phone app receives, in the address it is opened with or in the
// answer to the exchange.
const (
	nativeErrorCancelled           = "cancelled"
	nativeErrorEmailInUse          = "email_in_use"
	nativeErrorEmailUnverified     = "email_unverified"
	nativeErrorIdentityInUse       = "identity_in_use"
	nativeErrorIdentityMismatch    = "identity_mismatch"
	nativeErrorSignupRequired      = "signup_required"
	nativeErrorRegistrationsClosed = "registrations_closed"
	nativeErrorUnavailable         = "provider_unavailable"
	nativeErrorExpired             = "expired"
	nativeErrorFailed              = "failed"
)

var errOIDCCancelled = errors.New("the person cancelled the sign-in")

func nativeErrorCode(err error) string {
	switch {
	case errors.Is(err, errOIDCCancelled):
		return nativeErrorCancelled
	case errors.Is(err, identity.ErrEmailConflict):
		return nativeErrorEmailInUse
	case errors.Is(err, identity.ErrVerifiedEmailRequired):
		return nativeErrorEmailUnverified
	case errors.Is(err, identity.ErrIdentityCollision):
		return nativeErrorIdentityInUse
	case errors.Is(err, identity.ErrExplicitSignupRequired):
		return nativeErrorSignupRequired
	case errors.Is(err, identity.ErrRegistrationsClosed), errors.Is(err, identity.ErrJITDisabled):
		return nativeErrorRegistrationsClosed
	case errors.Is(err, identity.ErrProviderDisabled), errors.Is(err, identity.ErrProviderNotFound),
		errors.Is(err, identity.ErrProviderUnreachable):
		return nativeErrorUnavailable
	case errors.Is(err, identity.ErrBrowserBinding), errors.Is(err, identity.ErrInvalidAuthRequest),
		errors.Is(err, identity.ErrNonceMismatch):
		return nativeErrorExpired
	default:
		return nativeErrorFailed
	}
}

// nativeProblem is the answer to an app whose sign-in, link or confirmation is
// refused, with the same codes as the address the app is opened with.
func nativeProblem(purpose string, err error) error {
	code := nativeErrorCode(err)
	switch code {
	case nativeErrorIdentityInUse:
		if purpose == identity.NativePurposeReauth {
			return newProblem(http.StatusConflict, nativeErrorIdentityMismatch, "this is not the sign-in linked to the account")
		}
		return newProblem(http.StatusConflict, code, "this sign-in is already linked to another account")
	case nativeErrorEmailInUse:
		return newProblem(http.StatusConflict, code, "an account already uses this email: sign in to it, then link this sign-in")
	case nativeErrorSignupRequired:
		return newProblem(http.StatusConflict, code, "there is no account for this sign-in yet")
	case nativeErrorRegistrationsClosed:
		return newProblem(http.StatusForbidden, code, "registration is closed")
	case nativeErrorEmailUnverified:
		return newProblem(http.StatusForbidden, code, "the provider gave no verified email")
	case nativeErrorExpired:
		return newProblem(http.StatusBadRequest, code, "this sign-in is invalid, expired or already used")
	case nativeErrorUnavailable:
		if errors.Is(err, identity.ErrProviderUnreachable) {
			return newProblem(http.StatusServiceUnavailable, code, "the provider could not be reached")
		}
		return newProblem(http.StatusNotFound, code, "this way to sign in is not set up")
	default:
		return huma.Error500InternalServerError("failed to finish the sign-in")
	}
}

func (h *OIDCHandler) nativeErrorRedirect(err error) (*huma.StreamResponse, error) {
	location, locationErr := h.nativeCallbackLocation("error", nativeErrorCode(err))
	if locationErr != nil {
		return nil, locationErr
	}
	return oidcRedirect(location), nil
}

// nativeCallback finishes a browser sign-in for the phone app. Every outcome
// goes back to the app, because the browser has nothing to show.
func (h *OIDCHandler) nativeCallback(ctx context.Context, input *OIDCCallbackInput) (*huma.StreamResponse, error) {
	code, err := h.completeNative(ctx, input)
	if err != nil {
		return h.nativeErrorRedirect(err)
	}
	location, err := h.nativeCallbackLocation("code", code)
	if err != nil {
		return nil, err
	}
	return oidcRedirect(location, expiredOIDCBindingCookie(middleware.IsSecureRequest(ctx))), nil
}

func (h *OIDCHandler) completeNative(ctx context.Context, input *OIDCCallbackInput) (string, error) {
	switch {
	case isOAuthCancellation(input.Error):
		return "", errOIDCCancelled
	case input.Error != "":
		return "", errors.New("identity provider sign-in failed")
	case input.Code == "":
		return "", identity.ErrInvalidAuthRequest
	}
	completion, err := h.identity.Complete(
		ctx, input.ProviderID, input.State, input.Code, oidcBindingCookieValue(input.Cookie),
	)
	if err != nil {
		return "", err
	}
	h.captureCompletedSignup(ctx, completion)
	return h.identity.CreateNativeHandoff(ctx, completion)
}

// isOAuthCancellation reports a provider error that means the person said no.
// Apple uses its own name for it.
func isOAuthCancellation(code string) bool {
	return code == "access_denied" || code == "user_cancelled_authorize"
}

func (h *OIDCHandler) nativeCallbackLocation(name, value string) (string, error) {
	nativeURL, err := url.Parse(h.identity.NativeCallbackURL())
	if err != nil || nativeURL.Scheme == "" {
		return "", huma.Error500InternalServerError("native OIDC callback is not configured")
	}
	query := nativeURL.Query()
	query.Set(name, value)
	nativeURL.RawQuery = query.Encode()
	return nativeURL.String(), nil
}

func (h *OIDCHandler) exchangeNativeHandoff(ctx context.Context, input *OIDCNativeHandoffInput) (*OIDCNativeHandoffOutput, error) {
	if !h.auth.allowAuthAttempt(clientIP(ctx), "native-handoff:ip", 60, 15*time.Minute) {
		return nil, authRateLimited("sign-in", 15*time.Minute)
	}
	handoff, err := h.identity.ConsumeNativeHandoff(ctx, input.Body.Code, input.Body.CodeVerifier, middleware.GetSessionID(ctx))
	if err != nil {
		return nil, huma.Error400BadRequest("OIDC handoff code is invalid or expired")
	}
	out := &OIDCNativeHandoffOutput{}
	out.Body.Purpose = handoff.Purpose
	out.Body.Action = handoff.Action
	switch handoff.Purpose {
	case identity.NativePurposeLogin:
		if err := h.startNativeSession(ctx, handoff.UserID, handoff.Assurance, out); err != nil {
			return nil, err
		}
	case identity.NativePurposeReauth, identity.NativePurposeLink:
		grant, err := h.finishNativeHandoff(ctx, handoff)
		if err != nil {
			return nil, err
		}
		out.Body.ReauthGrant = grant
	default:
		return nil, huma.Error400BadRequest("OIDC handoff purpose is invalid")
	}
	return out, nil
}

// finishNativeHandoff links the sign-in or confirms the person, and returns the
// grant of a confirmation.
func (h *OIDCHandler) finishNativeHandoff(ctx context.Context, handoff *identity.NativeHandoff) (string, error) {
	completion, err := h.identity.FinishNativeHandoff(ctx, handoff)
	if err != nil {
		return "", nativeProblem(handoff.Purpose, err)
	}
	if err := h.recordCompletionAssurance(ctx, completion, handoff.SessionID, handoff.UserID); err != nil {
		return "", huma.Error500InternalServerError("failed to record OIDC session assurance")
	}
	return completion.ReauthGrant, nil
}

// startNativeSession signs the person in on the device that exchanged the code,
// so an abandoned code leaves no session behind.
func (h *OIDCHandler) startNativeSession(
	ctx context.Context,
	userID string,
	assurance func(sessionID string) identity.AssuranceInput,
	out *OIDCNativeHandoffOutput,
) error {
	user, err := h.auth.getUserByID(ctx, userID)
	if err != nil {
		return huma.Error400BadRequest("OIDC handoff account is unavailable")
	}
	issued, err := h.auth.issueAuthSession(ctx, user)
	if err != nil {
		return err
	}
	if err := h.identity.RecordAssurance(ctx, assurance(issued.sessionID)); err != nil {
		if h.auth.sessions != nil {
			_ = h.auth.sessions.RevokeSession(ctx, user.ID, issued.sessionID)
		}
		return huma.Error500InternalServerError("failed to record OIDC session assurance")
	}
	out.Body.Token = issued.token
	out.Body.User = issued.response.Body.User
	return nil
}
