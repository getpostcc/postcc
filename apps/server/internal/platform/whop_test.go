package platform

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func whopTestAdapter(base string) *WhopAdapter {
	whop := NewWhopAdapter("client", "app-secret", "https://app.example/callback")
	whop.apiURL, whop.tokenURL, whop.userInfoURL, whop.revokeURL = base, base+"/token", base+"/userinfo", base+"/revoke"
	whop.fileWait = time.Millisecond
	return whop
}

//nolint:paralleltest // Swaps the package HTTP client.
func TestWhopSignsInWithPKCEAndANonce(t *testing.T) {
	var exchanged, revoked map[string]any
	whop := whopTestAdapter(networkTestServer(t, map[string]http.HandlerFunc{
		"POST /token": func(w http.ResponseWriter, r *http.Request) {
			exchanged = readNetworkJSON(t, r)
			_, _ = io.WriteString(w, `{"access_token":"a1","refresh_token":"r1","expires_in":3600,"token_type":"Bearer"}`)
		},
		"GET /userinfo": func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer a1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `{"sub":"user_1","name":"Ana","preferred_username":"ana","picture":"https://example.com/a.png"}`)
		},
		"POST /revoke": func(w http.ResponseWriter, r *http.Request) {
			if revoked = readNetworkJSON(t, r); revoked["token"] == "a1" {
				w.WriteHeader(http.StatusBadRequest)
			}
		},
	}))

	address, _ := whop.GenerateAuthURL("state-1")
	require.Empty(t, address)
	signIn, err := url.Parse(whop.PKCEAuthorizationURL("state-1", "verifier"))
	require.NoError(t, err)
	query := signIn.Query()
	require.Equal(t, "S256", query.Get("code_challenge_method"))
	require.Len(t, query.Get("nonce"), 43)
	require.NotContains(t, query.Get("nonce"), "state-1")
	require.Equal(t, "openid profile email company:basic:read forum:read forum:post:create chat:read chat:message:create", query.Get("scope"))

	token, err := whop.ExchangeCode(t.Context(), "code", map[string]string{"code_verifier": "verifier"})
	require.NoError(t, err)
	require.Equal(t, "r1", token.RefreshToken)
	require.Equal(t, "verifier", exchanged["code_verifier"])
	require.Equal(t, "app-secret", exchanged["client_secret"])
	profile, err := whop.GetProfile(t.Context(), token.AccessToken)
	require.NoError(t, err)
	require.Equal(t, &UserProfile{ID: "user_1", Username: "ana", DisplayName: "Ana", AvatarURL: "https://example.com/a.png"}, profile)

	// Whop takes back only the refresh token, so the refusal for the other one
	// must not stop the disconnect before its turn.
	require.ErrorIs(t, whop.RevokeAuthorization(t.Context(), "a1"), ErrAuthorizationAlreadyInvalid)
	require.True(t, whop.RevokesTokensSeparately())
	require.NoError(t, whop.RevokeAuthorization(t.Context(), "r1"))
	require.Equal(t, map[string]any{"token": "r1", "client_id": "client", "client_secret": "app-secret"}, revoked)
}

//nolint:paralleltest // Swaps the package HTTP client.
func TestWhopOffersOnlyThePersonsOwnForumsAndChats(t *testing.T) {
	businesses := `{"data":[{"id":"biz_1","title":"Ana's shop"}]}`
	forumsAllowed := map[string]bool{"biz_1": true}
	whop := whopTestAdapter(networkTestServer(t, map[string]http.HandlerFunc{
		"GET /accounts": func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, businesses) },
		"GET /forums": func(w http.ResponseWriter, r *http.Request) {
			if !forumsAllowed[r.URL.Query().Get("account_id")] {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_, _ = io.WriteString(w, `{"data":[{"id":"feed_1","experience":{"id":"exp_1","name":"News"}}]}`)
		},
		"GET /channels": func(w http.ResponseWriter, r *http.Request) {
			business := r.URL.Query().Get("account_id")
			if business == "" || r.URL.Query().Get("kind") != "community" {
				t.Errorf("private or foreign chats asked for: %s", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `{"data":[{"id":"chat_`+business+`","name":"Lounge"},{"id":"chat_x","name":null}]}`)
		},
	}))
	options, err := whop.ListDestinationOptions(t.Context(), "token", DestinationOptionsInput{})
	require.NoError(t, err)
	require.Equal(t, map[string][]DestinationOption{
		"whop_forums": {{Value: "exp_1", Label: "News"}},
		"whop_chats":  {{Value: "chat_biz_1", Label: "Lounge"}, {Value: "chat_x", Label: "chat_x"}},
	}, options)

	// Two businesses: the name says which one, and one that keeps its forums
	// from this person does not hide the others.
	businesses = `{"data":[{"id":"biz_1","title":"Ana's shop"},{"id":"biz_2","title":"Club"}]}`
	options, err = whop.ListDestinationOptions(t.Context(), "token", DestinationOptionsInput{})
	require.NoError(t, err)
	require.Equal(t, []DestinationOption{{Value: "exp_1", Label: "Ana's shop · News"}}, options["whop_forums"])
	require.Len(t, options["whop_chats"], 4)

	businesses, forumsAllowed = `{"data":[{"id":"biz_1","title":"Ana's shop"}]}`, nil
	_, err = whop.ListDestinationOptions(t.Context(), "token", DestinationOptionsInput{})
	require.ErrorContains(t, err, "whop forums")
}

// whopStorage answers the upload that leaves the API for a storage service.
func whopStorage(t *testing.T, status int) *string {
	t.Helper()
	seen := new(string)
	inner := httpClient.Transport
	httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "uploads.example" {
			return inner.RoundTrip(r)
		}
		data, _ := io.ReadAll(r.Body)
		*seen = strings.Join([]string{r.Method, r.Header.Get("X-Upload"), r.Header.Get("Content-Type"), r.Header.Get("Authorization"), string(data)}, "|")
		return &http.Response{StatusCode: status, Body: http.NoBody, Header: http.Header{}, Request: r}, nil
	})
	return seen
}

//nolint:paralleltest // Swaps the package HTTP client.
func TestWhopPicturesReachTheForumAndTheChat(t *testing.T) {
	var file, post, message map[string]any
	reads, lastStatus, version, key := 0, "ready", "", ""
	whop := whopTestAdapter(networkTestServer(t, map[string]http.HandlerFunc{
		"POST /files": func(w http.ResponseWriter, r *http.Request) {
			file, version = readNetworkJSON(t, r), r.Header.Get("Api-Version-Date")
			_, _ = io.WriteString(w, `{"id":"file_1","url":null,"upload_status":"pending","upload_url":"https://uploads.example/put","upload_headers":{"x-upload":"1"}}`)
		},
		"GET /files/file_1": func(w http.ResponseWriter, _ *http.Request) {
			if reads++; reads == 1 {
				_, _ = io.WriteString(w, `{"id":"file_1","url":null,"upload_status":"processing"}`)
				return
			}
			_, _ = io.WriteString(w, `{"id":"file_1","url":"https://assets.example/a.png","upload_status":"`+lastStatus+`"}`)
		},
		"POST /forum_posts": func(w http.ResponseWriter, r *http.Request) {
			post = readNetworkJSON(t, r)
			_, _ = io.WriteString(w, `{"id":"post_1"}`)
		},
		"POST /messages": func(w http.ResponseWriter, r *http.Request) {
			message, key = readNetworkJSON(t, r), r.Header.Get("Idempotency-Key")
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"id":"post_2"}`)
		},
	}))
	uploaded := whopStorage(t, http.StatusOK)
	upload := func() (string, error) {
		return whop.UploadMediaWithMetadata(t.Context(), "token", "", UploadMediaRequest{
			MimeType: "image/png", Filename: "door.png", Reader: strings.NewReader("pixels"),
		})
	}
	picture, err := upload()
	require.NoError(t, err)
	require.Equal(t, "file_1 https://assets.example/a.png", picture)
	require.Equal(t, "PUT|1|image/png||pixels", *uploaded, "the token stays with the API")
	require.Equal(t, map[string]any{"filename": "door.png", "visibility": "public", "byte_size": 6.0}, file)
	require.Equal(t, "2026-12-23", version)

	result, err := whop.Publish(t.Context(), "token", "user_1", &PublishRequest{
		Content: "Hello\nthere", PlatformMediaIDs: []string{picture}, MediaAltTexts: []string{"A [red]\ndoor"},
		Settings: map[string]any{"forum": "exp_1", "title": "News", "pinned": true},
	})
	require.NoError(t, err)
	require.Equal(t, "post_1", result.ExternalID)
	require.Equal(t, map[string]any{
		"experience_id": "exp_1", "title": "News", "pinned": true,
		"content": "Hello  \nthere\n\n![A \\[red\\] door](https://assets.example/a.png)",
	}, post)

	result, err = whop.Publish(t.Context(), "token", "user_1", &PublishRequest{
		Content: "Hello", PlatformMediaIDs: []string{picture}, IdempotencyKey: "key-1",
		Settings: map[string]any{"post_to": "chat", "chat": "chat_1", "forum": "exp_1", "title": "News"},
	})
	require.NoError(t, err)
	require.Equal(t, "post_2", result.ExternalID)
	require.Equal(t, "key-1", key)
	require.Equal(t, map[string]any{"channel_id": "chat_1", "content": "Hello", "attachments": []any{map[string]any{"id": "file_1"}}}, message)

	lastStatus = "failed"
	_, err = upload()
	var refused *HTTPError
	require.ErrorAs(t, err, &refused)
	require.Equal(t, "whop:media_format", refused.Code)
	lastStatus = "processing"
	_, err = upload()
	require.ErrorAs(t, err, &refused)
	require.Equal(t, "whop:media_processing", refused.Code)

	_, err = whop.UploadMediaWithMetadata(t.Context(), "token", "", UploadMediaRequest{MimeType: "image/png", Reader: io.LimitReader(zeros{}, 11<<20)})
	require.ErrorContains(t, err, "too big")
	for settings, problem := range map[string]string{
		`{}`: "choose the Whop forum", `{"post_to":"chat","forum":"exp_1"}`: "choose the Whop chat",
	} {
		values := map[string]any{}
		require.NoError(t, json.Unmarshal([]byte(settings), &values))
		_, err = whop.Publish(t.Context(), "token", "user_1", &PublishRequest{Content: "Hello", Settings: values})
		require.ErrorContains(t, err, problem)
	}
	_, err = whop.Publish(t.Context(), "token", "user_1", &PublishRequest{Content: strings.Repeat("a", 5001), Settings: map[string]any{"post_to": "chat", "chat": "chat_1"}})
	require.ErrorContains(t, err, "at most 5000 characters")
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { return len(p), nil }

//nolint:paralleltest // Swaps the package HTTP client.
func TestWhopRefusalsAndLostAnswers(t *testing.T) {
	publish := func(settings map[string]any) func(context.Context, string, *PublishRequest) (PublishResult, error) {
		return func(ctx context.Context, base string, req *PublishRequest) (PublishResult, error) {
			req.Content, req.Settings, req.IdempotencyKey = "Hello", settings, "key-1"
			return whopTestAdapter(base).Publish(ctx, "token", "user_1", req)
		}
	}
	refusals := networkWriteTest{
		route: "POST /forum_posts", publish: publish(map[string]any{"forum": "exp_1"}),
		expired:      `{"error":{"type":"unauthorized","message":"The token has expired"}}`,
		limited:      `{"error":{"type":"rate_limit_exceeded","message":"Slow down"}}`,
		tooBig:       `{"error":{"type":"invalid_request","message":"Content is too long"}}`,
		tooBigStatus: http.StatusUnprocessableEntity, tooBigCode: "invalid_request",
		afterTimeout: PublishRetryNever,
	}
	refusals.run(t)
	// Whop recognises a repeated chat message, so a lost answer may be asked for again.
	refusals.route, refusals.publish, refusals.afterTimeout = "POST /messages", publish(map[string]any{"post_to": "chat", "chat": "chat_1"}), PublishRetryIdempotent
	refusals.run(t)

	// "Still working on the first one" and "the first one had other content" are
	// no refusals: a message may have gone out already.
	for status, body := range map[int]string{
		http.StatusConflict:   `{"error":{"type":"conflict","code":"idempotency_request_in_progress"}}`,
		http.StatusBadRequest: `{"error":{"type":"invalid_request","code":"idempotency_key_mismatch"}}`,
	} {
		result, _, err := refusals.send(t.Context(), t, networkAnswer(status, body))
		var refused *HTTPError
		require.Error(t, err)
		require.NotErrorAs(t, err, &refused)
		require.Equal(t, PublishRetryIdempotent, result.RetrySafety)
	}
	_, _, err := refusals.send(t.Context(), t, networkAnswer(http.StatusBadRequest, `{"error":{"type":"invalid_request"}}`))
	var refused *HTTPError
	require.ErrorAs(t, err, &refused, "any other bad request is one")
}

//nolint:paralleltest // Swaps the package HTTP client.
func TestWhopStorageRefusesABigPicture(t *testing.T) {
	whop := whopTestAdapter(networkTestServer(t, map[string]http.HandlerFunc{
		"POST /files": networkAnswer(http.StatusCreated, `{"id":"file_1","upload_status":"pending","upload_url":"https://uploads.example/put"}`),
	}))
	whopStorage(t, http.StatusRequestEntityTooLarge)
	_, err := whop.UploadMediaWithMetadata(t.Context(), "token", "", UploadMediaRequest{MimeType: "image/png", Reader: strings.NewReader("pixels")})
	var refused *HTTPError
	require.ErrorAs(t, err, &refused)
	require.Equal(t, http.StatusRequestEntityTooLarge, refused.StatusCode)
}
