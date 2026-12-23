package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

// A handler hides the cause of its failure. The person must still learn that
// the database was away and that trying again helps, while a fault of the
// program stays a 500.
func TestALostDatabaseConnectionAsksToTryAgain(t *testing.T) {
	InstallProblemDetails()
	db := testdb.Open(t, testdb.AdminURL(t))
	e := echo.New()
	e.Use(ExplainDatabaseOutages())
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	register := func(method, path, statement string) {
		huma.Register(api, huma.Operation{OperationID: method + path, Method: method, Path: "/" + path},
			func(ctx context.Context, _ *struct{}) (*struct{}, error) {
				if _, err := db.ExecContext(ctx, statement); err != nil {
					return nil, huma.Error500InternalServerError("failed to do it")
				}
				return nil, errors.New("not reached")
			})
	}
	const killed = "SELECT pg_terminate_backend(pg_backend_pid())"
	register(http.MethodGet, "killed", killed)
	register(http.MethodPost, "killed", killed)
	register(http.MethodGet, "broken", "SELECT * FROM no_such_table")
	call := func(method, path string) *httptest.ResponseRecorder {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		recorder := httptest.NewRecorder()
		e.ServeHTTP(recorder, httptest.NewRequestWithContext(ctx, method, "/api/v1/"+path, nil))
		return recorder
	}

	read := call(http.MethodGet, "killed")
	require.Equal(t, http.StatusServiceUnavailable, read.Code, read.Body.String())
	require.Equal(t, "5", read.Header().Get("Retry-After"))
	require.Equal(t, "application/problem+json", read.Header().Get("Content-Type"))
	require.JSONEq(t, `{"title":"Service Unavailable","status":503,"code":"service_unavailable","detail":"The database connection was interrupted. Try again in a few seconds."}`, read.Body.String())

	write := call(http.MethodPost, "killed")
	require.Equal(t, http.StatusServiceUnavailable, write.Code)
	require.Contains(t, write.Body.String(), "may not have been saved")

	broken := call(http.MethodGet, "broken")
	require.Equal(t, http.StatusInternalServerError, broken.Code, broken.Body.String())
	require.Contains(t, broken.Body.String(), "failed to do it")
}
