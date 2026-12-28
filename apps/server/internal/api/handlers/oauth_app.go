package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/applinks"
	"github.com/openpost/backend/internal/services/oauthstate"
)

// PostCC: connecting an account from the phone app. The provider's page opens
// in the phone's browser, which is signed out here, so the callback cannot
// connect anything. It parks the provider's code, opens the app at one fixed
// address with a one-time claim, and the app finishes with its own session.
//
// The address belongs to the signed app alone (applinks). The claim would be
// useless to another app anyway: only the session of the person who started the
// connection can use it. It is also new,
// so a person who lures somebody else through their own authorization link never
// receives it, and that account cannot end up in the wrong workspace.

// How an account connection ended.
const (
	accountConnectionConnected = "connected"
	accountConnectionSelect    = "selection_required"
	accountConnectionCancelled = "cancelled"
	accountConnectionFailed    = "failed"
	// accountConnectionAuthorized tells the app to finish with its claim.
	accountConnectionAuthorized = "authorized"
)

// accountConnectionResult is how one provider callback ended. Browsers follow
// location; the phone app reads the rest.
type accountConnectionResult struct {
	status       string
	reason       string
	workspaceID  string
	connectionID string
	accountIDs   []string
	location     string
}

func (input *GetAuthURLInput) fromApp() bool { return input.Client == "app" }

// appCallbackLocation answers a provider callback of a connection the phone app
// started, or "" for every other callback.
func (h *OAuthHandler) appCallbackLocation(ctx context.Context, input *OAuthCallbackInput) string {
	if !oauthstate.FromApp(input.State) {
		return ""
	}
	payload, err := h.oauthStates.Consume(ctx, input.State)
	switch {
	case errors.Is(err, oauthstate.ErrInvalidState), errors.Is(err, oauthstate.ErrExpiredState):
		// The provider's page stayed open too long, or its answer came twice.
		return h.appCallbackFailure(input.Platform, "expired", err)
	case err != nil:
		return h.appCallbackFailure(input.Platform, "authorization_failed", err)
	case payload.Platform != input.Platform:
		return h.appCallbackFailure(input.Platform, "invalid_state", nil)
	case isOAuthCancellation(strings.ToLower(input.Error)), strings.EqualFold(input.Error, accountConnectionCancelled):
		return h.appReturnURL(input.Platform, accountConnectionCancelled, "", "")
	case input.Error != "":
		return h.appCallbackFailure(input.Platform, "authorization_failed", nil)
	case input.Code == "":
		return h.appCallbackFailure(input.Platform, "missing_code", nil)
	}
	if payload.CodeEncrypted, err = h.crypto.Encrypt(input.Code); err != nil {
		return h.appCallbackFailure(input.Platform, "account_save_failed", err)
	}
	claim, err := h.oauthStates.Park(ctx, *payload)
	if err != nil {
		return h.appCallbackFailure(input.Platform, "account_save_failed", err)
	}
	return h.appReturnURL(input.Platform, accountConnectionAuthorized, "connection_id", claim)
}

func (h *OAuthHandler) appCallbackFailure(platformName, reason string, cause error) string {
	logAccountConnectionError(platformName, reason, cause)
	return h.appReturnURL(platformName, accountConnectionFailed, "reason", reason)
}

func (h *OAuthHandler) appReturnURL(platformName, status, name, value string) string {
	query := url.Values{"platform": {platformName}, "status": {status}}
	if name != "" {
		query.Set(name, value)
	}
	return applinks.ReturnURL(h.publicURL, applinks.ForChannel, query)
}

type CompleteAppConnectionInput struct {
	Body struct {
		ConnectionID string `json:"connection_id" minLength:"16" maxLength:"128" doc:"connection_id from the address the app was opened with"`
	}
}

type CompleteAppConnectionOutput struct {
	Body struct {
		Status       string   `json:"status" enum:"connected,selection_required,failed"`
		Platform     string   `json:"platform"`
		WorkspaceID  string   `json:"workspace_id"`
		AccountIDs   []string `json:"account_ids,omitempty" doc:"Accounts that are connected now"`
		ConnectionID string   `json:"connection_id,omitempty" doc:"With selection_required: the pending selection to choose an account from"`
		Reason       string   `json:"reason,omitempty" doc:"With failed: why, as a stable code"`
	}
}

// CompleteAppConnection registers the step that finishes a connection the phone
// app started.
func (h *OAuthHandler) CompleteAppConnection(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "complete-app-account-connection",
		Method:      http.MethodPost,
		Path:        "/accounts/app-connections",
		Summary:     "Finish connecting an account from the phone app",
		Description: "Call this once with the connection_id the app was opened with and status=authorized. Only the person who started the connection can finish it.",
		Tags:        []string{tagAccounts},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.auth)},
		Errors:      []int{400, 401},
	}, func(ctx context.Context, input *CompleteAppConnectionInput) (*CompleteAppConnectionOutput, error) {
		payload, err := h.oauthStates.Claim(ctx, input.Body.ConnectionID, middleware.GetUserID(ctx))
		if err != nil {
			return nil, huma.Error400BadRequest("This connection expired. Start it again.")
		}
		code, err := h.crypto.Decrypt(payload.CodeEncrypted)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to finish the connection")
		}
		callback := &OAuthCallbackInput{Platform: payload.Platform, Code: code}
		var result *accountConnectionResult
		if session, failure := h.callbackSessionFromState(callback, payload); failure != nil {
			result, err = h.redirectWithOAuthFailure(payload.Platform, failure.reason, failure.cause, failure.workspaceID)
		} else {
			result, err = h.connectOAuthCallback(ctx, callback, session)
		}
		if err != nil {
			return nil, err
		}
		out := &CompleteAppConnectionOutput{}
		out.Body.Status = result.status
		out.Body.Platform = payload.Platform
		out.Body.WorkspaceID = payload.WorkspaceID
		out.Body.AccountIDs = result.accountIDs
		out.Body.ConnectionID = result.connectionID
		out.Body.Reason = result.reason
		return out, nil
	})
}
