package handlers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/services/waitlist"
	"github.com/uptrace/bun"
)

type JoinWaitlistInput struct {
	Body struct {
		Email string `json:"email" minLength:"3" maxLength:"254" doc:"Email address to notify when Hosted registration opens"`
	}
}

type JoinWaitlistOutput struct {
	Body struct {
		Joined bool `json:"joined"`
	}
}

// SetWaitlist sends newcomers to the waitlist instead of sign-up. Without
// SetAdmission it does so for everyone.
func (h *AuthHandler) SetWaitlist(service *waitlist.Service) {
	h.waitlist = service
	h.admission = waitlist.Admission{Always: true}
}

// SetAdmission says when the waitlist takes over from sign-up.
func (h *AuthHandler) SetAdmission(admission waitlist.Admission) {
	h.admission = admission
}

// waitlistOpen reports whether a newcomer joins the waitlist now.
func (h *AuthHandler) waitlistOpen(ctx context.Context, db bun.IDB) (bool, error) {
	if h.waitlist == nil {
		return false, nil
	}
	return h.admission.Closed(ctx, db, time.Now().UTC())
}

// registrationFull reports whether the waitlist is open only because the
// instance holds as many accounts as it takes.
func (h *AuthHandler) registrationFull(ctx context.Context, waitlistOpen bool) (bool, error) {
	if !waitlistOpen {
		return false, nil
	}
	now, err := h.admission.Current(ctx, h.db)
	return !now.Always, err
}

func (h *AuthHandler) JoinWaitlist(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID:  "join-hosted-waitlist",
		Method:       http.MethodPost,
		Path:         "/auth/waitlist",
		Summary:      "Join the Hosted launch waitlist",
		Tags:         []string{tagAuth},
		MaxBodyBytes: 4096,
		Middlewares:  huma.Middlewares{middleware.RequestMetadataMiddleware()},
		Errors:       []int{400, 403, 429, 503},
	}, func(ctx context.Context, input *JoinWaitlistInput) (*JoinWaitlistOutput, error) {
		open, err := h.waitlistOpen(ctx, h.db)
		if err != nil {
			return nil, huma.Error503ServiceUnavailable("could not save your email; please try again")
		}
		if !open {
			return nil, huma.Error403Forbidden("the Hosted waitlist is closed")
		}
		if !h.allowAuthAttempt(clientIP(ctx), "waitlist:ip", 10, time.Hour) {
			return nil, huma.Error429TooManyRequests("too many waitlist attempts; try again later")
		}
		if err := h.waitlist.Join(ctx, input.Body.Email); err != nil {
			if errors.Is(err, waitlist.ErrInvalidEmail) {
				return nil, huma.Error400BadRequest(err.Error())
			}
			return nil, huma.Error503ServiceUnavailable("could not save your email; please try again")
		}
		out := &JoinWaitlistOutput{}
		out.Body.Joined = true
		return out, nil
	})
}
