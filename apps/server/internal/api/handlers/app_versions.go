package handlers

import (
	"net/http"
	"strings"

	"github.com/labstack/echo/v4"

	"github.com/openpost/backend/internal/appclient"
	"github.com/openpost/backend/internal/services/appversions"
)

// PostCC: an app older than the oldest version that still works can read, and
// has to be updated before it publishes or changes anything.

const problemAppOutdated = "app_outdated"

// outdatedAppMay lists what such an app can still send: signing in, staying
// signed in and leaving, on this phone or another.
var outdatedAppMay = []string{
	"POST /api/v1/auth/login",
	"POST /api/v1/auth/session/renew",
	"POST /api/v1/auth/logout",
	"POST /api/v1/auth/oidc/handoff",
	"POST /api/v1/auth/oidc/apple/native",
	"POST /api/v1/auth/password-reset",
	"POST /api/v1/auth/email-verification",
	"DELETE /api/v1/auth/sessions",
	"DELETE /api/v1/notifications/devices",
}

// RefuseOutdatedApps answers 426 to what an outdated phone app wants to change.
// Nothing has happened then, so the app can send the same request again with the
// same idempotency key once it is updated.
func RefuseOutdatedApps(versions *appversions.Service) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			request := c.Request()
			if !strings.HasPrefix(request.URL.Path, "/api/v1/") {
				return next(c)
			}
			app, ok := appclient.Parse(request.Header.Get(appclient.Header))
			if !ok || outdatedAppAllowed(request) || !versions.Outdated(request.Context(), app) {
				return next(c)
			}
			return writeProblem(c, http.StatusUpgradeRequired, problemAppOutdated, "this version of the app is too old: update it to publish or make changes")
		}
	}
}

func outdatedAppAllowed(request *http.Request) bool {
	switch request.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		// The one read that leads to a change: it starts connecting an account.
		return !strings.HasPrefix(request.URL.Path, "/api/v1/accounts/") || !strings.HasSuffix(request.URL.Path, "/auth-url")
	}
	target := request.Method + " " + request.URL.Path
	for _, allowed := range outdatedAppMay {
		if target == allowed || strings.HasPrefix(target, allowed+"/") {
			return true
		}
	}
	return false
}
