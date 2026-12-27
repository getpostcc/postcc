package handlers

import (
	"context"
	"net/http"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/auth"
	servicecrypto "github.com/openpost/backend/internal/services/crypto"
	"github.com/openpost/backend/internal/services/notifications"
	"github.com/openpost/backend/internal/services/sessions"
	"github.com/stretchr/testify/require"
)

type silentPush struct{}

func (silentPush) SendPush(context.Context, notifications.PushMessage) error { return nil }

// pushDevices returns the number of registered phones.
func (s *appSessionServer) pushDevices() int64 {
	s.t.Helper()
	count, err := s.db.NewSelect().Model((*models.PushDevice)(nil)).Count(s.t.Context())
	require.NoError(s.t, err)
	return count
}

func newPushDeviceServer(t *testing.T, options notifications.Options) *appSessionServer {
	t.Helper()
	server := newAppSessionServer(t)
	authService := auth.NewService("test-secret")
	api := humaecho.NewV4WithGroup(server.echo, server.echo.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	NewNotificationHandler(server.db, middleware.NewJWTAuthenticatorWithSessions(authService, sessions.NewService(server.db)),
		notifications.NewService(server.db, options)).RegisterRoutes(api)
	return server
}

var phoneRegistration = map[string]string{
	"platform": "ios", "token": "token-1", "app_version": "1.0.0", "language": "zh-Hans", "timezone": "Asia/Tokyo",
}

func TestOnlyThePhoneAppRegistersAPhone(t *testing.T) {
	t.Parallel()
	server := newPushDeviceServer(t, notifications.Options{Push: silentPush{}, Encryptor: servicecrypto.NewTokenEncryptor("push-test")})
	web, _ := server.signIn("")
	phone, _ := server.signIn("ios/1.0.0")
	put := func(token string, body any) int {
		return server.request(http.MethodPut, "/notifications/devices/device-1", token, "", body).Code
	}
	require.Equal(t, http.StatusUnauthorized, put("", phoneRegistration))
	require.Equal(t, http.StatusForbidden, put(web, phoneRegistration))
	require.Equal(t, http.StatusUnprocessableEntity, put(phone, map[string]string{"platform": "web", "token": "token-1"}))
	require.Equal(t, http.StatusBadRequest, put(phone, map[string]string{"platform": "ios", "token": "token-1", "timezone": "Moon/Base"}))
	require.Zero(t, server.pushDevices())

	response := server.request(http.MethodPut, "/notifications/devices/device-1", phone, "", phoneRegistration)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), `"push_available":true`)
	var device models.PushDevice
	require.NoError(t, server.db.NewSelect().Model(&device).Scan(t.Context()))
	require.Equal(t, "zh", device.Language)
	require.Equal(t, "Asia/Tokyo", device.Timezone)

	for range 2 {
		require.Equal(t, http.StatusNoContent, server.request(http.MethodDelete, "/notifications/devices/device-1", phone, "", nil).Code)
	}
	require.Zero(t, server.pushDevices())
}

func TestAPhoneIsForgottenWhenItsSessionEnds(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(server *appSessionServer, web, phone string){
		"signed out": func(server *appSessionServer, _, phone string) {
			require.Equal(t, http.StatusOK, server.request(http.MethodPost, "/auth/logout", phone, "", nil).Code)
		},
		"ended from the device list": func(server *appSessionServer, web, _ string) {
			var session models.UserSession
			require.NoError(t, server.db.NewSelect().Model(&session).Where("client = 'ios'").Scan(t.Context()))
			require.Equal(t, http.StatusOK, server.request(http.MethodDelete, "/auth/sessions/"+session.ID, web, "", nil).Code)
		},
		"password changed": func(server *appSessionServer, web, _ string) {
			require.Equal(t, http.StatusOK, server.request(http.MethodPost, "/auth/password", web, "", map[string]string{
				"current_password": appSessionPassword, "new_password": "replacement-password-456",
			}).Code)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := newPushDeviceServer(t, notifications.Options{Push: silentPush{}, Encryptor: servicecrypto.NewTokenEncryptor("push-test")})
			web, _ := server.signIn("")
			phone, _ := server.signIn("ios/1.0.0")
			require.Equal(t, http.StatusOK, server.request(http.MethodPut, "/notifications/devices/device-1", phone, "", phoneRegistration).Code)
			require.EqualValues(t, 1, server.pushDevices())
			end(server, web, phone)
			require.Zero(t, server.pushDevices())
		})
	}
}

func TestAServerWithoutPushesStoresNoPhone(t *testing.T) {
	t.Parallel()
	server := newPushDeviceServer(t, notifications.Options{})
	phone, _ := server.signIn("ios/1.0.0")
	response := server.request(http.MethodPut, "/notifications/devices/device-1", phone, "", phoneRegistration)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), `"push_available":false`)
	require.Zero(t, server.pushDevices())
}
