package platform_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/lifecycle"
	"github.com/openpost/backend/internal/services/providerwrite"
	"github.com/stretchr/testify/require"
)

// Meta reports a failure for a post that is out. The delivery ends as live,
// and neither the worker nor a person can send it a second time.
func TestInstagramPostThatIsOutIsDeliveredOnce(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer storyAnswer
		// later is true when the worker finds out on its next check.
		later bool
	}{
		{"media_publish is refused", storyAnswer{http.StatusBadRequest, ordinaryRejectionBody}, false},
		{"the answer is lost and the container fails", storyAnswer{http.StatusInternalServerError, unknownErrorBody}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			container := "FINISHED"
			graph := func(r *http.Request, _ url.Values) (int, string) {
				switch {
				case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/ig-1/media"):
					return http.StatusOK, fmt.Sprintf(`{"data":[{"id":"live-1","caption":"Launch update","media_type":"IMAGE","timestamp":%q}]}`,
						time.Now().UTC().Format("2006-01-02T15:04:05-0700"))
				case r.Method == http.MethodGet:
					return http.StatusOK, fmt.Sprintf(`{"status_code":%q}`, container)
				case strings.HasSuffix(r.URL.Path, "/ig-1/media"):
					return http.StatusOK, `{"id":"container-1"}`
				default:
					require.True(t, strings.HasSuffix(r.URL.Path, "/ig-1/media_publish"), r.URL.Path)
					container = "ERROR"
					return tc.answer.status, tc.answer.body
				}
			}
			run := runMetaWrite(t, metaWriteScenario{
				name: "instagram photo", provider: "instagram", account: "ig-1", pending: true, finalWrite: "media_publish",
				request: platform.PublishRequest{
					Content: "Launch update", PlatformMediaIDs: []string{"https://media.example/photo.jpg"},
					Media: []platform.MediaItem{{ID: "media", MimeType: "image/jpeg"}},
				},
				answers: func(*testing.T, int) func(*http.Request, url.Values) (int, string) { return graph },
			}, tc.answer.status)
			if tc.later {
				requirePendingOutcome(t, run.err)
				run.makeDue(t)
				run.err = run.executeAgain(t)
			}
			require.NoError(t, run.err)
			delivery := run.delivery(t)
			require.Equal(t, providerwrite.DeliveryLive, delivery.State)
			require.Equal(t, "live-1", delivery.ExternalID)
			require.NoError(t, run.executeAgain(t))
			require.Equal(t, 1, run.graph.writes["media_publish"], "it is sent once")
			require.ErrorIs(t, run.manualRetry(t), lifecycle.ErrRetryNeedsRecovery)
		})
	}
}

// instagramTwins is a post and a second one with the same words, sent to the
// same account through the durable write fence.
type instagramTwins struct {
	*metaWriteRun
	first providerwrite.Input
	// publish answers the next media_publish, live lists what the account shows.
	publish   storyAnswer
	container string
	live      []string
}

func newInstagramTwins(t *testing.T, publish storyAnswer) *instagramTwins {
	t.Helper()
	twins := &instagramTwins{publish: publish, container: "FINISHED"}
	graph := func(r *http.Request, _ url.Values) (int, string) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/ig-1/media"):
			return http.StatusOK, `{"data":[` + strings.Join(twins.live, ",") + `]}`
		case r.Method == http.MethodGet:
			return http.StatusOK, fmt.Sprintf(`{"status_code":%q}`, twins.container)
		case strings.HasSuffix(r.URL.Path, "/ig-1/media"):
			return http.StatusOK, `{"id":"container-1"}`
		default:
			return twins.publish.status, twins.publish.body
		}
	}
	twins.metaWriteRun = runMetaWrite(t, metaWriteScenario{
		name: "instagram photo", provider: "instagram", account: "ig-1", pending: true, finalWrite: "media_publish",
		request: platform.PublishRequest{
			Content: "Launch update", PlatformMediaIDs: []string{"https://media.example/photo.jpg"},
			Media: []platform.MediaItem{{ID: "media", MimeType: "image/jpeg"}},
		},
		answers: func(*testing.T, int) func(*http.Request, url.Values) (int, string) { return graph },
	}, publish.status)
	twins.first = twins.input
	return twins
}

func (twins *instagramTwins) shows(id string, at time.Time) {
	twins.live = append(twins.live, fmt.Sprintf(`{"id":%q,"caption":"Launch update","media_type":"IMAGE","timestamp":%q}`, id, at.UTC().Format("2006-01-02T15:04:05-0700")))
}

// sendSecond sends the other post, with rendition text of its own.
func (twins *instagramTwins) sendSecond(t *testing.T, text string) {
	t.Helper()
	second, now := twins.first, time.Now().UTC()
	second.OperationID, second.AuthorizationID, second.PublicationID, second.RenditionID = "operation-2", "authorization-2", "publication-2", "rendition-2"
	for _, row := range []any{
		&models.Publication{ID: second.PublicationID, WorkspaceID: second.WorkspaceID, CreatedByID: "user-1", Title: "Second", Status: models.PublicationStatusScheduled},
		&models.Rendition{ID: second.RenditionID, PublicationID: second.PublicationID, SocialAccountID: second.SocialAccountID, TargetKey: second.TargetKey, Platform: "instagram", Profile: models.ContentProfileShortText, Body: text, Status: models.RenditionStatusScheduled},
		&models.PublicationAuthorization{
			ID: second.AuthorizationID, BatchID: "batch-2", WorkspaceID: second.WorkspaceID, PublicationID: second.PublicationID,
			RenditionID: second.RenditionID, Action: "publish", ActorOrigin: "worker", ActorUserID: "user-1", PublicationRevision: 1,
			SocialAccountID: second.SocialAccountID, TargetKey: second.TargetKey, ScheduledAt: now,
			ContentHash: "sha256:content", MediaHash: "sha256:media", SettingsHash: "sha256:settings", PolicyMode: "scheduled", ConfirmedAt: now,
		},
	} {
		_, err := twins.db.NewInsert().Model(row).Exec(t.Context())
		require.NoError(t, err)
	}
	twins.input = second
	twins.err = twins.executeAgain(t)
}

func (twins *instagramTwins) checkAgain(t *testing.T, input providerwrite.Input) models.ProviderDelivery {
	t.Helper()
	twins.input = input
	twins.makeDue(t)
	twins.err = twins.executeAgain(t)
	return twins.delivery(t)
}

// The first post is out. The second, with the same words, was refused.
func TestInstagramRefusedPostIsNotMistakenForItsTwin(t *testing.T) {
	twins := newInstagramTwins(t, storyAnswer{http.StatusOK, `{"id":"live-1"}`})
	require.NoError(t, twins.err)
	require.Equal(t, "live-1", twins.delivery(t).ExternalID)
	twins.shows("live-1", time.Now())

	twins.publish = storyAnswer{http.StatusBadRequest, ordinaryRejectionBody}
	twins.sendSecond(t, "")

	require.Error(t, twins.err)
	require.Equal(t, 2, twins.graph.writes["media_publish"], "it was sent")
	second := twins.delivery(t)
	require.NotEqual(t, providerwrite.DeliveryLive, second.State)
	require.Empty(t, second.ExternalID)
}

// Nobody knows of either post whether it is out, and the account shows one.
func TestInstagramTwinsThatAreBothUnsureAreLeftToAPerson(t *testing.T) {
	lost := storyAnswer{http.StatusInternalServerError, unknownErrorBody}
	start := func(t *testing.T, text string) *instagramTwins {
		t.Helper()
		twins := newInstagramTwins(t, lost)
		requirePendingOutcome(t, twins.err)
		twins.sendSecond(t, text)
		requirePendingOutcome(t, twins.err)
		twins.container = "ERROR"
		twins.shows("live-1", time.Now())
		return twins
	}

	t.Run("until neither can settle any more", func(t *testing.T) {
		twins := start(t, "")
		second := twins.input
		for _, input := range []providerwrite.Input{twins.first, second} {
			delivery := twins.checkAgain(t, input)
			requirePendingOutcome(t, twins.err)
			require.Equal(t, providerwrite.DeliveryProcessing, delivery.State)
			require.Empty(t, delivery.ExternalID)
		}
		_, err := twins.db.NewUpdate().Model((*models.ProviderWriteAttempt)(nil)).
			Set("sending_started_at = ?", time.Now().UTC().Add(-25*time.Hour)).Where("TRUE").Exec(t.Context())
		require.NoError(t, err)
		for _, input := range []providerwrite.Input{twins.first, second} {
			require.Equal(t, providerwrite.DeliveryManualResolution, twins.checkAgain(t, input).State)
			require.ErrorIs(t, twins.manualRetry(t), lifecycle.ErrRetryNeedsRecovery, "it is not sent again")
		}
	})

	t.Run("or until one of them has settled", func(t *testing.T) {
		twins := start(t, "")
		second := twins.input
		_, err := twins.db.NewUpdate().Model((*models.ProviderWriteAttempt)(nil)).
			Set("status = ?, submission_state = ?, external_id = 'live-1'", providerwrite.StatusAccepted, platform.PublishSubmissionAccepted).
			Where("operation_id = ?", twins.first.OperationID).Exec(t.Context())
		require.NoError(t, err)
		require.Equal(t, providerwrite.DeliveryRejected, twins.checkAgain(t, second).State)
	})

	t.Run("unless they read differently", func(t *testing.T) {
		twins := start(t, "Another update")
		require.Equal(t, "live-1", twins.checkAgain(t, twins.input).ExternalID)
	})
}

// The next check knows as well when the post was sent.
func TestInstagramLaterCheckDoesNotTakeAnOlderPost(t *testing.T) {
	twins := newInstagramTwins(t, storyAnswer{http.StatusInternalServerError, unknownErrorBody})
	requirePendingOutcome(t, twins.err)
	twins.container = "ERROR"
	twins.shows("older", time.Now().Add(-3*time.Hour))

	delivery := twins.checkAgain(t, twins.first)

	require.Equal(t, providerwrite.DeliveryRejected, delivery.State)
	require.Empty(t, delivery.ExternalID)
}
