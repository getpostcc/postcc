package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/danielgtaylor/huma/v2"

	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/billing"
	"github.com/openpost/backend/internal/services/identity"
)

// PostCC: Sign in with Apple. On an iPhone the system signs the person in and
// the app hands Apple's answer over. Everywhere else the usual browser sign-in
// runs, except that Apple answers with a form.

type AppleNativeSignInInput struct {
	Body struct {
		IdentityToken     string `json:"identity_token" minLength:"1" maxLength:"8192" doc:"Identity token from Apple"`
		AuthorizationCode string `json:"authorization_code" minLength:"1" maxLength:"2048" doc:"Authorization code from the same answer. It works once"`
		Nonce             string `json:"nonce" minLength:"32" maxLength:"128" doc:"The random value the app kept. The app gave Apple its SHA-256 as lowercase hexadecimal"`
		Name              string `json:"name,omitempty" maxLength:"200" doc:"The person's name. Apple tells the app only the first time"`
		Purpose           string `json:"purpose,omitempty" enum:"login,link,reauth" default:"login"`
		Signup            bool   `json:"signup,omitempty" doc:"With login: the person agreed to create an account"`
		ReauthGrant       string `json:"reauth_grant,omitempty" doc:"With link: a confirmation for identity.link"`
		Action            string `json:"action,omitempty" doc:"With reauth: what the person confirms"`
	}
}

type OIDCFormCallbackInput struct {
	ProviderID string `path:"provider_id"`
	RawBody    []byte `contentType:"application/x-www-form-urlencoded"`
}

func (h *OIDCHandler) registerAppleRoutes(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "sign-in-with-apple",
		Method:      http.MethodPost,
		Path:        "/auth/oidc/apple/native",
		Summary:     "Sign in with Apple from the iPhone app",
		Description: "Signs the person in, links Apple to the signed-in account, or confirms who the person is. A refusal carries one of the codes the browser sign-in returns to the app. After email_in_use and signup_required the same answer from Apple can be sent again, within the five minutes its code is valid.",
		Tags:        []string{tagAuth},
		Middlewares: huma.Middlewares{middleware.RequestMetadataMiddleware(), middleware.OptionalAuthMiddleware(api, h.authenticator)},
		Errors:      []int{400, 401, 403, 404, 409, 429, 500, 503},
	}, h.signInWithApple)

	huma.Register(api, huma.Operation{
		OperationID: "complete-oidc-login-form",
		Method:      http.MethodPost,
		Path:        "/auth/oidc/{provider_id}/callback",
		Summary:     "Take an OIDC answer that arrives as a form",
		Tags:        []string{tagAuth},
		Hidden:      true,
	}, h.formCallback)
}

// formCallback turns Apple's form into the usual callback. The form comes from
// Apple's site, so the browser leaves out the cookie that binds the sign-in to
// it; following the redirect it sends the cookie along.
func (h *OIDCHandler) formCallback(ctx context.Context, input *OIDCFormCallbackInput) (*huma.StreamResponse, error) {
	form, err := url.ParseQuery(string(input.RawBody))
	if err != nil {
		return nil, huma.Error400BadRequest("invalid sign-in answer")
	}
	if err := h.identity.KeepProvidedName(ctx, input.ProviderID, form.Get("state"), appleFormName(form.Get("user"))); err != nil {
		return nil, huma.Error500InternalServerError("failed to continue the sign-in")
	}
	query := url.Values{}
	for _, name := range []string{"code", "state", "error"} {
		if value := form.Get(name); value != "" {
			query.Set(name, value)
		}
	}
	return oidcRedirect(h.identity.PublicURL() + "/api/v1/auth/oidc/" + url.PathEscape(input.ProviderID) + "/callback?" + query.Encode()), nil
}

// appleFormName writes the name in Apple's form the way its script is written.
func appleFormName(raw string) string {
	var user struct {
		Name struct {
			FirstName string `json:"firstName"`
			LastName  string `json:"lastName"`
		} `json:"name"`
	}
	if json.Unmarshal([]byte(raw), &user) != nil {
		return ""
	}
	first, last := strings.TrimSpace(user.Name.FirstName), strings.TrimSpace(user.Name.LastName)
	if strings.ContainsFunc(first+last, func(character rune) bool {
		return unicode.In(character, unicode.Han, unicode.Hangul, unicode.Hiragana, unicode.Katakana)
	}) {
		return last + first
	}
	return strings.TrimSpace(first + " " + last)
}

func (h *OIDCHandler) signInWithApple(ctx context.Context, input *AppleNativeSignInInput) (*OIDCNativeHandoffOutput, error) {
	if !h.auth.allowAuthAttempt(clientIP(ctx), "native-handoff:ip", 60, 15*time.Minute) {
		return nil, authRateLimited("sign-in", 15*time.Minute)
	}
	body := input.Body
	request := identity.AppleNativeInput{
		IdentityToken: body.IdentityToken, AuthorizationCode: body.AuthorizationCode, Nonce: body.Nonce, Name: body.Name,
		Origin: signUpOrigin(ctx, nil, true),
	}
	if err := h.appleIntent(ctx, input, &request); err != nil {
		return nil, err
	}
	completion, err := h.identity.CompleteAppleNative(ctx, request)
	if err != nil {
		return nil, nativeProblem(body.Purpose, err)
	}
	out := &OIDCNativeHandoffOutput{}
	out.Body.Purpose, out.Body.Action = body.Purpose, request.ReauthAction
	if body.Purpose != identity.NativePurposeLogin {
		if err := h.recordCompletionAssurance(ctx, completion, request.SessionID, request.UserID); err != nil {
			return nil, huma.Error500InternalServerError("failed to record OIDC session assurance")
		}
		out.Body.ReauthGrant = completion.ReauthGrant
		return out, nil
	}
	h.captureCompletedSignup(ctx, completion)
	h.noteSignup(ctx, completion.NewUser, completion.User.ID)
	return out, h.startNativeSession(ctx, completion.User.ID, func(sessionID string) identity.AssuranceInput {
		return completion.Assurance(sessionID, completion.User.ID)
	}, out)
}

// appleIntent decides what the app may do with Apple's answer.
func (h *OIDCHandler) appleIntent(ctx context.Context, input *AppleNativeSignInInput, request *identity.AppleNativeInput) error {
	if input.Body.Purpose == identity.NativePurposeLogin {
		request.Intent = models.OIDCIntentLogin
		if !input.Body.Signup {
			return nil
		}
		request.Intent = models.OIDCIntentSignup
		closed, err := h.auth.waitlistOpen(ctx, h.auth.db)
		if err != nil {
			return huma.Error500InternalServerError("failed to start sign-up")
		}
		if closed {
			return nativeProblem(input.Body.Purpose, identity.ErrRegistrationsClosed)
		}
		if h.auth.purchaseChoiceRequired {
			return purchaseChoiceAPIError(billing.ErrPurchaseChoiceMissing)
		}
		return nil
	}
	request.UserID, request.SessionID = middleware.GetUserID(ctx), middleware.GetSessionID(ctx)
	if request.SessionID == "" {
		return huma.Error401Unauthorized("sign in first")
	}
	if input.Body.Purpose == identity.NativePurposeReauth {
		request.Intent, request.ReauthAction = models.OIDCIntentReauth, strings.TrimSpace(input.Body.Action)
		if request.ReauthAction == "" {
			return huma.Error400BadRequest("reauthentication action is required")
		}
		return nil
	}
	request.Intent = models.OIDCIntentLink
	if err := h.identity.ConsumeReauthGrant(
		ctx, input.Body.ReauthGrant, request.UserID, request.SessionID, reauthActionIdentityLink,
	); err != nil {
		return huma.Error401Unauthorized("recent reauthentication is required")
	}
	return nil
}
