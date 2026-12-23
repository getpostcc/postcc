package handlers

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/userlanguage"
)

// PostCC: the server keeps the language a person uses the app in, so email
// reaches them in it.

type SetLanguageInput struct {
	Body struct {
		Language string `json:"language" minLength:"2" maxLength:"16" doc:"The language the app is shown in, as the app names it: en, zh, pt-BR…"`
	}
}

// SetLanguage records the language the signed-in person uses. The web app
// calls it when the language is chosen and when a session starts in a
// language the server has not been told.
func (h *AuthHandler) SetLanguage(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID:   "set-language",
		Method:        http.MethodPut,
		Path:          "/auth/language",
		Summary:       "Record the language the current user uses the app in",
		Description:   "Email to the user is written in this language where a translation exists, and in English otherwise.",
		Tags:          []string{tagAuth},
		DefaultStatus: http.StatusNoContent,
		Middlewares:   huma.Middlewares{middleware.AuthMiddleware(api, h.authenticator)},
		Errors:        []int{400, 401},
	}, func(ctx context.Context, input *SetLanguageInput) (*struct{}, error) {
		language := userlanguage.Normalize(input.Body.Language)
		if language == "" {
			return nil, huma.Error400BadRequest("the app is not offered in this language")
		}
		if err := userlanguage.Remember(ctx, h.db, middleware.GetUserID(ctx), language, time.Now().UTC()); err != nil {
			return nil, huma.Error500InternalServerError("failed to save the language")
		}
		return nil, nil
	})
}

// rememberRequestLanguage records the language of the browser that signs a
// person up, before the first email goes to them. Failing to record it must
// not fail the sign-up: the email is then written in English.
func (h *AuthHandler) rememberRequestLanguage(ctx context.Context, userID string) {
	if err := userlanguage.Remember(ctx, h.db, userID, middleware.GetRequestLanguage(ctx), time.Now().UTC()); err != nil {
		slog.WarnContext(ctx, "language of a new user was not recorded", "error", err)
	}
}
