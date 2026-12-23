package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/models"
	analyticsservice "github.com/openpost/backend/internal/services/analytics"
	"github.com/stretchr/testify/require"
)

func TestRecommendedTimesAreReadableByAViewerOfTheWorkspaceOnly(t *testing.T) {
	t.Parallel()
	db := newAnalyticsHandlerTestDB(t, "ws-1", "ws-2")
	_, err := db.NewInsert().Model(&models.WorkspaceMember{WorkspaceID: "ws-1", UserID: "user-1", Role: models.WorkspaceRoleViewer}).Exec(t.Context())
	require.NoError(t, err)

	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	NewAnalyticsHandler(db, testAuthenticator{}, analyticsservice.NewService(db, analyticsHandlerTokenSource{})).RegisterRoutes(api)
	get := func(query string) *httptest.ResponseRecorder {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/analytics/recommended-times?"+query, nil)
		request.Header.Set("Authorization", "Bearer web-token")
		response := httptest.NewRecorder()
		e.ServeHTTP(response, request)
		return response
	}

	require.Equal(t, http.StatusForbidden, get("workspace_id=ws-2").Code)

	before := time.Now().UTC()
	response := get("workspace_id=ws-1&account_ids=unknown")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var body analyticsservice.RecommendedTimes
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Equal(t, "UTC", body.TimeZone)
	require.Zero(t, body.Sample)
	// Nothing has been measured, so the three customary hours come back, each
	// at its next turn.
	require.Len(t, body.Times, 3)
	hours := map[int]bool{}
	for index, suggestion := range body.Times {
		require.Equal(t, analyticsservice.RecommendedTimeBasisCommon, suggestion.Basis)
		require.True(t, suggestion.At.After(before))
		require.True(t, suggestion.At.Before(before.Add(25*time.Hour)))
		require.Zero(t, suggestion.At.Minute())
		if index > 0 {
			require.True(t, suggestion.At.After(body.Times[index-1].At), "soonest first")
		}
		hours[suggestion.At.Hour()] = true
	}
	require.Equal(t, map[int]bool{8: true, 12: true, 18: true}, hours)
}
