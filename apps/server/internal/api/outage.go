package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/api/handlers"
	"github.com/openpost/backend/internal/database"
)

const (
	outageRetryAfterSeconds = "5"
	outageReadDetail        = "The database connection was interrupted. Try again in a few seconds."
	outageWriteDetail       = "The database connection was interrupted, so this may not have been saved. Check before you try again."
)

// ExplainDatabaseOutages answers 503 with a retry hint instead of 500 when a
// request failed because the database refused or closed its connection.
// Handlers report that as their own server fault and drop the cause, so the
// request remembers it (database.WatchOutage) and the response is replaced
// just before it is written.
func ExplainDatabaseOutages() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			if !strings.HasPrefix(c.Request().URL.Path, "/api/") {
				return next(c)
			}
			ctx, unavailable := database.WatchOutage(c.Request().Context())
			c.SetRequest(c.Request().WithContext(ctx))
			response := c.Response()
			response.Before(func() {
				if response.Status != http.StatusInternalServerError || !unavailable() {
					return
				}
				detail := outageWriteDetail
				if method := c.Request().Method; method == http.MethodGet || method == http.MethodHead {
					detail = outageReadDetail
				}
				body, err := json.Marshal(handlers.ServiceUnavailableProblem(detail))
				if err != nil {
					return
				}
				response.Status = http.StatusServiceUnavailable
				header := response.Header()
				header.Set("Retry-After", outageRetryAfterSeconds)
				header.Set(echo.HeaderContentType, "application/problem+json")
				header.Del(echo.HeaderContentLength)
				response.Writer = &replacedBody{ResponseWriter: response.Writer, body: body}
			})
			return next(c)
		}
	}
}

// replacedBody writes body once and drops what the handler writes.
type replacedBody struct {
	http.ResponseWriter
	body []byte
}

func (w *replacedBody) Write(dropped []byte) (int, error) {
	if w.body != nil {
		body := w.body
		w.body = nil
		if _, err := w.ResponseWriter.Write(body); err != nil {
			return 0, err
		}
	}
	return len(dropped), nil
}

func (w *replacedBody) Unwrap() http.ResponseWriter { return w.ResponseWriter }
