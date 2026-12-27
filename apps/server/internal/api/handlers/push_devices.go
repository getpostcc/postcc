package handlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/services/notifications"
)

// PostCC: the phone app registers the phone it runs on each time it opens and
// when Firebase gives it a new address.

type SavePushDeviceInput struct {
	DeviceID string `path:"device_id" minLength:"1" maxLength:"128" doc:"The app's own random ID for this phone"`
	Body     struct {
		Platform   string `json:"platform" enum:"ios,android"`
		Token      string `json:"token" minLength:"1" maxLength:"4096" doc:"Firebase installation ID, or a registration token from an app that still uses those"`
		AppVersion string `json:"app_version,omitempty" maxLength:"40"`
		Language   string `json:"language,omitempty" maxLength:"35" doc:"Language the app is shown in, as a language tag. Pushes are written in it"`
		Timezone   string `json:"timezone,omitempty" maxLength:"64" doc:"IANA time zone of the phone" example:"Europe/Lisbon"`
	}
}

type SavePushDeviceOutput struct {
	Body struct {
		PushAvailable bool `json:"push_available" doc:"False when this server sends no pushes. Nothing is stored then"`
	}
}

type RemovePushDeviceInput struct {
	DeviceID string `path:"device_id" minLength:"1" maxLength:"128" doc:"The ID the phone was registered with"`
}

func (h *NotificationHandler) registerPushDeviceRoutes(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "save-push-device",
		Method:      http.MethodPut,
		Path:        "/notifications/devices/{device_id}",
		Summary:     "Send notifications to the phone this app session runs on",
		Description: "Registers or updates the phone. It belongs to the session that registered it: signing out, or ending the session in any other way, removes it. Only a session of the phone app can register a phone.",
		Tags:        []string{tagNotifications},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.auth)},
		Errors:      []int{400, 403, 500},
	}, func(ctx context.Context, input *SavePushDeviceInput) (*SavePushDeviceOutput, error) {
		if middleware.GetSessionApp(ctx) == nil {
			return nil, huma.Error403Forbidden("only the phone app can register a phone")
		}
		output := &SavePushDeviceOutput{}
		if output.Body.PushAvailable = h.service.PushAvailable(); !output.Body.PushAvailable {
			return output, nil
		}
		err := h.service.SavePushDevice(ctx, notifications.PushDeviceInput{
			UserID: middleware.GetUserID(ctx), SessionID: middleware.GetSessionID(ctx), DeviceID: input.DeviceID,
			Platform: input.Body.Platform, Token: input.Body.Token, AppVersion: input.Body.AppVersion,
			Language: input.Body.Language, Timezone: input.Body.Timezone,
		})
		if errors.Is(err, notifications.ErrInvalidPushDevice) {
			return nil, huma.Error400BadRequest("invalid phone registration")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to register the phone")
		}
		return output, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "remove-push-device",
		Method:      http.MethodDelete,
		Path:        "/notifications/devices/{device_id}",
		Summary:     "Stop sending notifications to one of the current user's phones",
		Description: "Repeating the request for a removed phone is safe.",
		Tags:        []string{tagNotifications},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.auth)},
		Errors:      []int{403, 500},
	}, func(ctx context.Context, input *RemovePushDeviceInput) (*struct{}, error) {
		if middleware.GetSessionID(ctx) == "" {
			return nil, huma.Error403Forbidden("a signed-in session is required")
		}
		if err := h.service.RemovePushDevice(ctx, middleware.GetUserID(ctx), input.DeviceID); err != nil {
			return nil, huma.Error500InternalServerError("failed to remove the phone")
		}
		return nil, nil
	})
}
