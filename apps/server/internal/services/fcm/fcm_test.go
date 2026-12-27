package fcm

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/openpost/backend/internal/services/notifications"
)

// fakeGoogle answers the token exchange and the sends as Google documents them.
func fakeGoogle(t *testing.T, answer http.HandlerFunc) *Sender {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		if r.ParseForm() != nil || r.PostForm.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" || r.PostForm.Get("assertion") == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"access-1","token_type":"Bearer","expires_in":3599}`))
	})
	mux.HandleFunc("POST /v1/projects/push-test/messages:send", answer)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	account, err := json.Marshal(map[string]string{
		"type": "service_account", "project_id": "push-test", "client_email": "push@push-test.example",
		"private_key_id": "key-1", "token_uri": server.URL + "/token",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
	})
	require.NoError(t, err)
	sender, err := newSender(string(account), server.URL)
	require.NoError(t, err)
	return sender
}

func pushTo(token string) notifications.PushMessage {
	return notifications.PushMessage{
		Token: token, Title: "Post published", Body: "Bluesky", Channel: "publishing", ID: "push-1",
		Data: map[string]string{"kind": "post_published", "publication_id": "post-1"},
	}
}

func TestSendPushReachesOnePhoneOnBothSystems(t *testing.T) {
	for token, field := range map[string]string{"cKdUQzTx0kWzYQ0nTqXo1a": "fid", "cKdUQzTx0kWz:APA91bLegacy": "token"} {
		var authorization string
		var body map[string]map[string]any
		sender := fakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
			authorization = r.Header.Get("Authorization")
			_ = json.NewDecoder(r.Body).Decode(&body)
			_, _ = w.Write([]byte(`{"name":"projects/push-test/messages/1"}`))
		})
		require.NoError(t, sender.SendPush(t.Context(), pushTo(token)))
		require.Equal(t, "Bearer access-1", authorization)
		require.Equal(t, map[string]any{
			field:          token,
			"notification": map[string]any{"title": "Post published", "body": "Bluesky"},
			"data":         map[string]any{"kind": "post_published", "publication_id": "post-1"},
			"android": map[string]any{
				"priority": "HIGH", "ttl": "86400s",
				"notification": map[string]any{"channelId": "publishing", "tag": "push-1"},
			},
			"apns": map[string]any{
				"headers": map[string]any{"apns-collapse-id": "push-1"},
				"payload": map[string]any{"aps": map[string]any{"sound": "default", "thread-id": "publishing"}},
			},
		}, body["message"])
	}
}

func TestSendPushTellsADeadPhoneFromATroubledService(t *testing.T) {
	const detail = `"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":`
	const violation = `{"@type":"type.googleapis.com/google.rpc.BadRequest","fieldViolations":[{"field":"message.token","description":"bad"}]}`
	for name, test := range map[string]struct {
		status     int
		answer     string
		retryAfter string
		gone       bool
		delay      time.Duration
	}{
		"uninstalled":     {status: 404, answer: `{"error":{"status":"NOT_FOUND","details":[{` + detail + `"UNREGISTERED"}]}}`, gone: true},
		"other project":   {status: 403, answer: `{"error":{"status":"PERMISSION_DENIED","details":[{` + detail + `"SENDER_ID_MISMATCH"}]}}`, gone: true},
		"malformed token": {status: 400, answer: `{"error":{"status":"INVALID_ARGUMENT","details":[{` + detail + `"INVALID_ARGUMENT"},` + violation + `]}}`, gone: true},
		"bad message":     {status: 400, answer: `{"error":{"status":"INVALID_ARGUMENT","details":[{` + detail + `"INVALID_ARGUMENT"}]}}`},
		"not permitted":   {status: 403, answer: `{"error":{"status":"PERMISSION_DENIED"}}`},
		"busy":            {status: 503, answer: `{"error":{"status":"UNAVAILABLE","details":[{` + detail + `"UNAVAILABLE"}]}}`, retryAfter: "90", delay: 90 * time.Second},
		"rate limited":    {status: 429, answer: `{"error":{"status":"RESOURCE_EXHAUSTED","details":[{` + detail + `"QUOTA_EXCEEDED"}]}}`, delay: time.Minute},
		"no answer":       {status: 502, answer: `<html>`},
	} {
		t.Run(name, func(t *testing.T) {
			err := fakeGoogle(t, func(w http.ResponseWriter, _ *http.Request) {
				if test.retryAfter != "" {
					w.Header().Set("Retry-After", test.retryAfter)
				}
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.answer))
			}).SendPush(t.Context(), pushTo("phone:1"))
			require.Error(t, err)
			require.Equal(t, test.gone, errors.Is(err, notifications.ErrPushDeviceGone))
			require.NotContains(t, err.Error(), "phone:1")
			var delayed *notifications.PushDelayError
			if test.delay > 0 {
				require.ErrorAs(t, err, &delayed)
				require.Equal(t, test.delay, delayed.RetryDelay())
			}
		})
	}
}

func TestPushIsOffWithoutAKeyAndRefusesAnotherKind(t *testing.T) {
	sender, err := New("")
	require.NoError(t, err)
	require.Nil(t, sender)
	_, err = New(`{"type":"authorized_user","client_secret":"hidden"}`)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "hidden")
}
