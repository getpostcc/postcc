package platform_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/providerwrite"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// fakeMastodon keeps one status for each Idempotency-Key, as Mastodon does for
// an hour, and can lose the answer after it has stored the status.
type fakeMastodon struct {
	t        *testing.T
	statuses map[string]string
	keys     []string
	// answers says how each send in turn ends; the last one repeats.
	answers []string
}

func (m *fakeMastodon) RoundTrip(r *http.Request) (*http.Response, error) {
	require.Equal(m.t, http.MethodPost, r.Method)
	require.Equal(m.t, "/api/v1/statuses", r.URL.Path)
	raw, err := io.ReadAll(r.Body)
	require.NoError(m.t, err)
	form, err := url.ParseQuery(string(raw))
	require.NoError(m.t, err)
	require.Equal(m.t, "Launch update", form.Get("status"))
	key := r.Header.Get("Idempotency-Key")
	answer := m.answers[min(len(m.keys), len(m.answers)-1)]
	m.keys = append(m.keys, key)
	respond := func(status int, body string) (*http.Response, error) {
		return &http.Response{
			StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}},
			Body: io.NopCloser(strings.NewReader(body)), Request: r,
		}, nil
	}
	if answer == "unauthorized" {
		return respond(http.StatusUnauthorized, `{"error":"The access token was revoked"}`)
	}
	if m.statuses[key] == "" {
		m.statuses[key] = "status-" + strconv.Itoa(len(m.statuses)+1)
	}
	switch answer {
	case "lost":
		return nil, errors.New("connection reset by peer")
	case "unavailable":
		return respond(http.StatusServiceUnavailable, `{"error":"try again"}`)
	}
	return respond(http.StatusOK, `{"id":"`+m.statuses[key]+`","url":"https://social.example/@author/`+m.statuses[key]+`"}`)
}

func mastodonWrite(t *testing.T, answers ...string) (*fakeMastodon, *bun.DB, func(operation string) (platform.PublishResult, error)) {
	t.Helper()
	server := &fakeMastodon{t: t, statuses: map[string]string{}, answers: answers}
	platform.ReplaceHTTPClientForTest(t, &http.Client{Transport: server})
	db := testdb.New(t)
	service := providerwrite.New(db)
	fingerprint, err := providerwrite.Fingerprint("test", map[string]string{"content": "never persisted"})
	require.NoError(t, err)
	input := providerwrite.Input{
		OperationID: "operation-1", AuthorizationID: "authorization-1", WorkspaceID: "workspace-1", PublicationID: "publication-1",
		RenditionID: "rendition-1", SocialAccountID: "account-1", TargetKey: "mastodon:account-1",
		Provider: "mastodon", Operation: "publish", PayloadFingerprint: fingerprint,
	}
	seedMetaWriteParents(t, db, input)
	return server, db, func(operation string) (platform.PublishResult, error) {
		input.OperationID = operation
		return service.Execute(t.Context(), input, func(ctx context.Context, control *providerwrite.Control) (platform.PublishResult, error) {
			request := platform.PublishRequest{Content: "Launch update"}
			control.BindPublishRequest(&request)
			return platform.NewMastodonAdapter("", "", "", "https://social.example").Publish(ctx, "token", "account-1", &request)
		}, nil, nil)
	}
}

// Mastodon stored the post but the answer was lost. The repeated job sends the
// same key, so there is still one post and PostCC gets its address.
func TestMastodonRetryAfterALostAnswerLeavesOnePost(t *testing.T) {
	for _, answer := range []string{"lost", "unavailable"} {
		t.Run(answer, func(t *testing.T) {
			server, db, publish := mastodonWrite(t, answer, "ok")

			_, err := publish("operation-1")
			require.Error(t, err)
			_, err = db.NewUpdate().Model((*models.ProviderWriteAttempt)(nil)).
				Set("reconcile_after = ?", time.Now().UTC().Add(-time.Minute)).
				Where("operation_id = ?", "operation-1").Exec(t.Context())
			require.NoError(t, err)
			result, err := publish("operation-1")

			require.NoError(t, err)
			require.Equal(t, "https://social.example/@author/status-1", result.ExternalURL)
			require.Len(t, server.keys, 2)
			require.NotEmpty(t, server.keys[0])
			require.Equal(t, server.keys[0], server.keys[1])
			require.Len(t, server.statuses, 1)
		})
	}
}

// The person had withdrawn the access: nothing was posted. After connecting
// again, Retry posts it once.
func TestMastodonRetryAfterReconnectingPostsOnce(t *testing.T) {
	server, _, publish := mastodonWrite(t, "unauthorized", "ok")

	_, err := publish("operation-1")
	require.Error(t, err)
	require.False(t, providerwrite.IsAmbiguous(err), "a refused post is not in doubt: %v", err)
	require.Empty(t, server.statuses)

	result, err := publish("operation-2")
	require.NoError(t, err)
	require.Equal(t, "https://social.example/@author/status-1", result.ExternalURL)
	require.Len(t, server.statuses, 1)
}
