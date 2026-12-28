package handlers

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/deliveryfailure"
	"github.com/openpost/backend/internal/jobregistry"
	"github.com/openpost/backend/internal/models"
	publicationservice "github.com/openpost/backend/internal/services/publications"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// seedMissingExtras gives the rendition "video" its list.
func seedMissingExtras(t *testing.T, db *bun.DB, missing ...models.MissingExtra) {
	t.Helper()
	_, err := db.NewUpdate().Model(&models.Rendition{ID: "video", MissingExtras: missing}).Column("missing_extras").WherePK().Exec(t.Context())
	require.NoError(t, err)
}

// A published video without its cover shows what is missing. Adding it, from
// the button or from an assistant, is a job that cannot publish anything.
func TestAddingWhatAPublishedPostMissesNeverPublishesIt(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"/renditions/account-1/retry?target_key=x:video", "/retry-failed"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			srv := newMCPTestServer(t)
			seedPipelinePublication(t, srv.db, models.PublicationStatusPublished)
			seedPipelineRendition(t, srv.db, "video", "x:video", models.RenditionStatusPublished, 0, time.Time{})
			seedPipelineRendition(t, srv.db, "complete", "x:complete", models.RenditionStatusPublished, 1, time.Time{})
			seedMissingExtras(t, srv.db, models.MissingExtra{
				Extra: "thumbnail", Reason: deliveryfailure.ExtraVerifyPhone, PostID: "video-1", Settings: map[string]any{"thumbnail_media_id": "cover"},
			})
			handler := srv.handler.publicationHandler()
			handler.auth = testAuthenticator{}
			server := echo.New()
			handler.RegisterRoutes(humaecho.NewV4WithGroup(server, server.Group("/api/v1"), huma.DefaultConfig("Test", "1")))
			base := "/api/v1/publications/" + pipelinePublicationID
			missing := func() []publicationservice.MissingExtraResponse {
				response := publicationApplicationRequest(t.Context(), t, server, http.MethodGet, base, nil)
				require.Equal(t, http.StatusOK, response.Code, response.Body.String())
				require.NotContains(t, response.Body.String(), "video-1", "the provider's ID and settings stay on the server")
				var publication PublicationResponse
				require.NoError(t, json.Unmarshal(response.Body.Bytes(), &publication))
				require.Empty(t, publication.Renditions[1].MissingExtras)
				return publication.Renditions[0].MissingExtras
			}
			require.Equal(t, []publicationservice.MissingExtraResponse{{Extra: "thumbnail", Reason: "verify_phone"}}, missing())

			for range 2 {
				response := publicationApplicationRequest(t.Context(), t, server, http.MethodPost, base+path, map[string]any{})
				require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			}
			require.Equal(t, []publicationservice.MissingExtraResponse{{Extra: "thumbnail", Reason: "verify_phone", Adding: true}}, missing())
			var jobs []models.Job
			require.NoError(t, srv.db.NewSelect().Model(&jobs).Scan(t.Context()))
			require.Len(t, jobs, 1, "pressing twice adds it once")
			require.Equal(t, jobregistry.TypeRenditionExtras, jobs[0].Type)

			// A job that was lost must not hide the button for good.
			seedMissingExtras(t, srv.db, models.MissingExtra{Extra: "caption", Reason: "busy", PostID: "video-1", AddingSince: time.Now().Add(-3 * time.Hour)})
			require.False(t, missing()[0].Adding)

			// It waits for YouTube's next day, however long ago it was asked for.
			next := time.Now().Add(9 * time.Hour).UTC().Truncate(time.Second)
			seedMissingExtras(t, srv.db, models.MissingExtra{Extra: "caption", Reason: "busy", PostID: "video-1", AddingSince: time.Now().Add(-20 * time.Hour), WaitsUntil: next})
			require.Equal(t, []publicationservice.MissingExtraResponse{{Extra: "caption", Reason: "busy", Adding: true, WaitsUntil: next.Format(time.RFC3339)}}, missing())

			// Three times an hour is enough. Nothing starts, and it says why.
			_, err := srv.db.NewDelete().Model((*models.Job)(nil)).Where("TRUE").Exec(t.Context())
			require.NoError(t, err)
			now := time.Now().UTC()
			seedMissingExtras(t, srv.db, models.MissingExtra{
				Extra: "caption", Reason: "refused", PostID: "video-1", Asked: []time.Time{now.Add(-50 * time.Minute), now.Add(-time.Minute), now},
			})
			response := publicationApplicationRequest(t.Context(), t, server, http.MethodPost, base+path, map[string]any{})
			require.Equal(t, http.StatusTooManyRequests, response.Code, response.Body.String())
			require.Contains(t, response.Body.String(), "rate_limited")
			tool, arguments := mcpToolRetryFailed, map[string]any{"post_id": pipelinePublicationID, "expected_revision": 1}
			if path != "/retry-failed" {
				tool, arguments["variant_id"] = mcpToolRetryOne, "video"
			}
			refused, _ := json.Marshal(mcpCallOperation(t, srv, "web-token", "too-often", tool, arguments))
			require.Contains(t, string(refused), "three times in the last hour")
			require.False(t, missing()[0].Adding)

			// Nothing to add and nothing failed: the endpoint refuses as before.
			_, err = srv.db.NewUpdate().Model((*models.Rendition)(nil)).Set("missing_extras = NULL").Where("id = 'video'").Exec(t.Context())
			require.NoError(t, err)
			response = publicationApplicationRequest(t.Context(), t, server, http.MethodPost, base+path, map[string]any{})
			require.Equal(t, http.StatusConflict, response.Code, response.Body.String())
		})
	}
}

func TestMCPListCountsDestinationsThatMissSomething(t *testing.T) {
	t.Parallel()
	status := mcpPublicationStatusFromResponse(PublicationResponse{Renditions: []RenditionResponse{
		{Status: models.RenditionStatusPublished, MissingExtras: []publicationservice.MissingExtraResponse{{Extra: "thumbnail"}, {Extra: "caption"}}},
		{Status: models.RenditionStatusPublished},
	}})
	require.Equal(t, 1, status.MissingExtrasCount)
	require.Zero(t, status.FailedRenditionCount)
}

// A destination that failed goes out again although the cover of another one
// was asked for too often.
func TestAskingTooOftenForACoverDoesNotHoldBackAFailedPost(t *testing.T) {
	t.Parallel()
	srv := newMCPTestServer(t)
	seedPipelinePublication(t, srv.db, models.PublicationStatusFailed)
	seedPipelineRendition(t, srv.db, "video", "x:video", models.RenditionStatusPublished, 0, time.Time{})
	seedPipelineRendition(t, srv.db, "failed", "x:failed", models.RenditionStatusFailed, 1, time.Time{})
	_, err := srv.db.ExecContext(t.Context(), "UPDATE renditions SET error_action = 'reconnect' WHERE id = 'failed'")
	require.NoError(t, err)
	now := time.Now().UTC()
	seedMissingExtras(t, srv.db, models.MissingExtra{Extra: "caption", Reason: "refused", PostID: "video-1", Asked: []time.Time{now, now, now}})

	_, err = srv.handler.publicationHandler().publicationApplication().RetryFailedRenditions(t.Context(), "user-1", pipelinePublicationID)
	require.NoError(t, err)
	var jobs []models.Job
	require.NoError(t, srv.db.NewSelect().Model(&jobs).Scan(t.Context()))
	require.Len(t, jobs, 1)
	require.Equal(t, jobTypePublishPublication, jobs[0].Type)
}
