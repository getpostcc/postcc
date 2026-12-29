package platform

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func twitchTestAdapter(base string) *TwitchAdapter {
	adapter := NewTwitchAdapter("client", "app-secret", "https://app.example/twitch")
	adapter.apiURL, adapter.tokenURL, adapter.revokeURL = base+"/helix", base+"/token", base+"/revoke"
	return adapter
}

func kickTestAdapter(base string) *KickAdapter {
	adapter := NewKickAdapter("client", "app-secret", "https://app.example/kick")
	adapter.apiURL, adapter.tokenURL, adapter.revokeURL = base, base+"/token", base+"/revoke"
	return adapter
}

//nolint:paralleltest // Swaps the package HTTP client.
func TestTwitchSendsChatMessagesAnnouncementsAndStreamInfo(t *testing.T) {
	var message, announcement, stream map[string]any
	expectChannel := func(r *http.Request, query string) {
		if r.Header.Get("Client-Id") != "client" || r.Header.Get("Authorization") != "Bearer token" || r.URL.RawQuery != query {
			t.Errorf("unexpected request %s, headers %v", r.URL, r.Header)
		}
	}
	base := networkTestServer(t, map[string]http.HandlerFunc{
		"GET /helix/users": networkAnswer(http.StatusOK, `{"data":[{"id":"141","login":"streamer","display_name":"Streamer","profile_image_url":"https://cdn.example/a.png"}]}`),
		"POST /helix/chat/messages": func(w http.ResponseWriter, r *http.Request) {
			expectChannel(r, "")
			message = readNetworkJSON(t, r)
			_, _ = io.WriteString(w, `{"data":[{"message_id":"m1","is_sent":true}]}`)
		},
		"POST /helix/chat/announcements": func(w http.ResponseWriter, r *http.Request) {
			expectChannel(r, "broadcaster_id=141&moderator_id=141")
			announcement = readNetworkJSON(t, r)
			w.WriteHeader(http.StatusNoContent)
		},
		"PATCH /helix/channels": func(w http.ResponseWriter, r *http.Request) {
			expectChannel(r, "broadcaster_id=141")
			stream = readNetworkJSON(t, r)
			w.WriteHeader(http.StatusNoContent)
		},
	})
	adapter := twitchTestAdapter(base)
	profile, err := adapter.GetProfile(t.Context(), "token")
	require.NoError(t, err)
	require.Equal(t, UserProfile{ID: "141", Username: "streamer", DisplayName: "Streamer", AvatarURL: "https://cdn.example/a.png"}, *profile)

	result, err := adapter.Publish(t.Context(), "token", "141", &PublishRequest{Content: "Live\nin  ten minutes", OperationID: "op-1"})
	require.NoError(t, err)
	require.Equal(t, "m1", result.ExternalID)
	require.Equal(t, map[string]any{"broadcaster_id": "141", "sender_id": "141", "message": "Live in ten minutes"}, message)

	result, err = adapter.Publish(t.Context(), "token", "141", &PublishRequest{Content: "New video", OperationID: "op-2", Settings: map[string]any{"message_type": "announcement", "announcement_color": "purple"}})
	require.NoError(t, err)
	require.Equal(t, "announcement:op-2", result.ExternalID)
	require.Equal(t, map[string]any{"message": "New video", "color": "purple"}, announcement)

	result, err = adapter.Publish(t.Context(), "token", "141", &PublishRequest{Content: "Speedrun night", OperationID: "op-3", Settings: map[string]any{"message_type": "stream_info", "category_id": "509658"}})
	require.NoError(t, err)
	require.Equal(t, "stream:op-3", result.ExternalID)
	require.Equal(t, map[string]any{"title": "Speedrun night", "game_id": "509658"}, stream)
	require.Empty(t, DeterministicContentURL("twitch", "", "streamer", "", "m1"), "a chat message has no page")
}

//nolint:paralleltest // Swaps the package HTTP client.
func TestTwitchValidatesATokenTheWayItAsksFor(t *testing.T) {
	adapter := NewTwitchAdapter("client", "app-secret", "https://app.example/twitch")
	require.Equal(t, "https://id.twitch.tv/oauth2/validate", adapter.validateURL)
	adapter.validateURL = networkTestServer(t, map[string]http.HandlerFunc{
		"GET /validate": func(w http.ResponseWriter, r *http.Request) {
			switch r.Header.Get("Authorization") {
			case "OAuth good":
				_, _ = io.WriteString(w, `{"client_id":"client","login":"streamer","user_id":"141","expires_in":5520838}`)
			case "OAuth busy":
				w.WriteHeader(http.StatusServiceUnavailable)
			default:
				networkAnswer(http.StatusUnauthorized, `{"status":401,"message":"invalid access token"}`)(w, r)
			}
		},
	}) + "/validate"

	require.NoError(t, adapter.ValidateAccessToken(t.Context(), "good"))
	for token, status := range map[string]int{"dead-token": http.StatusUnauthorized, "busy": http.StatusServiceUnavailable} {
		err := adapter.ValidateAccessToken(t.Context(), token)
		var answer *HTTPError
		require.ErrorAs(t, err, &answer)
		require.Equal(t, status, answer.StatusCode)
		require.NotContains(t, err.Error(), token)
	}
}

//nolint:paralleltest // Swaps the package HTTP client.
func TestTwitchRefusalsAndLostAnswers(t *testing.T) {
	publish := func(settings map[string]any) func(context.Context, string, *PublishRequest) (PublishResult, error) {
		return func(ctx context.Context, base string, req *PublishRequest) (PublishResult, error) {
			req.Content, req.Settings = "Hello", settings
			return twitchTestAdapter(base).Publish(ctx, "token", "141", req)
		}
	}
	refusals := networkWriteTest{
		route:   "POST /helix/chat/messages",
		publish: publish(nil),
		expired: `{"error":"Unauthorized","status":401,"message":"Invalid OAuth token"}`,
		limited: `{"error":"Too Many Requests","status":429,"message":"slow down"}`,
		// Chat takes no files; this is Twitch's answer to a text over its limit.
		tooBig: `{"error":"Unprocessable Entity","status":422,"message":"The message is too large"}`, tooBigStatus: http.StatusUnprocessableEntity,
		afterTimeout: PublishRetryNever,
	}
	refusals.run(t)
	refusals.route, refusals.publish = "POST /helix/chat/announcements", publish(map[string]any{"message_type": "announcement"})
	refusals.run(t)
	// Writing the same stream title again changes nothing.
	refusals.route, refusals.publish, refusals.afterTimeout = "PATCH /helix/channels", publish(map[string]any{"message_type": "stream_info"}), PublishRetryIdempotent
	refusals.run(t)

	base := networkTestServer(t, map[string]http.HandlerFunc{
		"POST /helix/chat/messages": networkAnswer(http.StatusOK, `{"data":[{"message_id":"","is_sent":false,"drop_reason":{"code":"msg_rejected","message":"held"}}]}`),
	})
	_, err := twitchTestAdapter(base).Publish(t.Context(), "token", "141", &PublishRequest{Content: "Hello"})
	var dropped *HTTPError
	require.ErrorAs(t, err, &dropped)
	require.Equal(t, "twitch:message_dropped", dropped.Code)
	require.Equal(t, "msg_rejected", dropped.Subcode)

	for text, settings := range map[string]map[string]any{
		"  \n": nil, strings.Repeat("a", 501): nil,
		strings.Repeat("a", 141): {"message_type": "stream_info"},
		"Hello":                  {"message_type": "post"},
	} {
		_, err := twitchTestAdapter(base).Publish(t.Context(), "token", "141", &PublishRequest{Content: text, Settings: settings})
		require.Error(t, err, text)
		require.NotErrorAs(t, err, &dropped, "nothing was sent")
	}
	_, err = twitchTestAdapter(base).Publish(t.Context(), "token", "141", &PublishRequest{Content: "Look", PlatformMediaIDs: []string{"1"}})
	require.ErrorContains(t, err, "text only")
}

//nolint:paralleltest // Swaps the package HTTP client.
func TestStreamCategoriesAreSearched(t *testing.T) {
	seen := []string{}
	answer := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			seen = append(seen, r.URL.String())
			_, _ = io.WriteString(w, body)
		}
	}
	base := networkTestServer(t, map[string]http.HandlerFunc{
		"GET /helix/games/top":         answer(`{"data":[{"id":"1","name":"Chatting"}],"pagination":{"cursor":"next"}}`),
		"GET /helix/search/categories": answer(`{"data":[{"id":"2","name":"Chess"}],"pagination":{}}`),
		"GET /v2/categories":           answer(`{"data":[{"id":101,"name":"Rust"}],"message":"OK","pagination":{"next_cursor":"more"}}`),
	})
	twitch, kick := twitchTestAdapter(base), kickTestAdapter(base)
	for _, step := range []struct {
		adapter PublishingOptionsProvider
		input   PublishingOptionsInput
		request string
		page    PublishingOptionsPage
	}{
		{twitch, PublishingOptionsInput{Source: "twitch_categories", Cursor: "c"}, "/helix/games/top?after=c&first=25", PublishingOptionsPage{Options: []DestinationOption{{Value: "1", Label: "Chatting"}}, NextCursor: "next"}},
		{twitch, PublishingOptionsInput{Source: "twitch_categories", Search: " che ", Limit: 10}, "/helix/search/categories?first=10&query=che", PublishingOptionsPage{Options: []DestinationOption{{Value: "2", Label: "Chess"}}}},
		{kick, PublishingOptionsInput{Source: "kick_categories", Search: "rust", Limit: 10}, "/v2/categories?limit=10&name=rust", PublishingOptionsPage{Options: []DestinationOption{{Value: "101", Label: "Rust"}}, NextCursor: "more"}},
		// Kick refuses a search of fewer than three letters.
		{kick, PublishingOptionsInput{Source: "kick_categories", Search: "ru", Cursor: "more"}, "/v2/categories?cursor=more&limit=25", PublishingOptionsPage{Options: []DestinationOption{{Value: "101", Label: "Rust"}}, NextCursor: "more"}},
	} {
		page, err := step.adapter.SearchPublishingOptions(t.Context(), "token", step.input)
		require.NoError(t, err)
		require.Equal(t, step.page, page)
		require.Equal(t, step.request, seen[len(seen)-1])
	}
	_, err := kick.SearchPublishingOptions(t.Context(), "token", PublishingOptionsInput{Source: "twitch_categories"})
	require.ErrorContains(t, err, "not supported")
}

//nolint:paralleltest // Swaps the package HTTP client.
func TestKickSignsInWithPKCEAndSendsChatMessages(t *testing.T) {
	var message, stream map[string]any
	var revoked url.Values
	base := networkTestServer(t, map[string]http.HandlerFunc{
		"GET /v1/users": networkAnswer(http.StatusOK, `{"data":[{"user_id":77,"name":"streamer","profile_picture":"https://cdn.example/a.webp"}],"message":"OK"}`),
		"POST /v1/chat": func(w http.ResponseWriter, r *http.Request) {
			message = readNetworkJSON(t, r)
			_, _ = io.WriteString(w, `{"data":{"is_sent":true,"message_id":"k1"},"message":"OK"}`)
		},
		"PATCH /v1/channels": func(w http.ResponseWriter, r *http.Request) {
			stream = readNetworkJSON(t, r)
			w.WriteHeader(http.StatusNoContent)
		},
		"POST /revoke": func(_ http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			revoked = r.PostForm
			if user, password, ok := r.BasicAuth(); !ok || user != "client" || password != "app-secret" {
				t.Error("Kick wants the app's own sign-in to revoke a token")
			}
		},
	})
	adapter := kickTestAdapter(base)
	plain, _ := adapter.GenerateAuthURL("state")
	require.Empty(t, plain, "Kick refuses a sign-in without PKCE")
	signIn, err := url.Parse(adapter.PKCEAuthorizationURL("state-1", "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"))
	require.NoError(t, err)
	require.Equal(t, "id.kick.com", signIn.Host)
	require.Equal(t, "S256", signIn.Query().Get("code_challenge_method"))
	require.Equal(t, "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM", signIn.Query().Get("code_challenge"))
	require.Equal(t, "user:read channel:write chat:write", signIn.Query().Get("scope"))
	_, err = adapter.ExchangeCode(t.Context(), "code", nil)
	require.ErrorContains(t, err, "PKCE")

	profile, err := adapter.GetProfile(t.Context(), "token")
	require.NoError(t, err)
	require.Equal(t, UserProfile{ID: "77", Username: "streamer", DisplayName: "streamer", AvatarURL: "https://cdn.example/a.webp"}, *profile)

	result, err := adapter.Publish(t.Context(), "token", "77", &PublishRequest{Content: "Live now", OperationID: "op-1"})
	require.NoError(t, err)
	require.Equal(t, "k1", result.ExternalID)
	require.Equal(t, map[string]any{"type": "user", "broadcaster_user_id": float64(77), "content": "Live now"}, message)

	result, err = adapter.Publish(t.Context(), "token", "77", &PublishRequest{Content: "Ranked", OperationID: "op-2", Settings: map[string]any{"message_type": "stream_info", "category_id": "101"}})
	require.NoError(t, err)
	require.Equal(t, "stream:op-2", result.ExternalID)
	require.Equal(t, map[string]any{"stream_title": "Ranked", "category_id": float64(101)}, stream)

	require.NoError(t, adapter.RevokeAuthorization(t.Context(), "refresh"))
	require.Equal(t, url.Values{"token": {"refresh"}}, revoked)
}

//nolint:paralleltest // Swaps the package HTTP client.
func TestKickRefusalsAndLostAnswers(t *testing.T) {
	refusals := networkWriteTest{
		route: "POST /v1/chat",
		publish: func(ctx context.Context, base string, req *PublishRequest) (PublishResult, error) {
			req.Content = "Hello"
			return kickTestAdapter(base).Publish(ctx, "token", "77", req)
		},
		expired: `{"data":{},"message":"Unauthorized"}`,
		limited: `{"data":{},"message":"Too many requests"}`,
		tooBig:  `{"data":{},"message":"Invalid request"}`, tooBigStatus: http.StatusBadRequest,
		afterTimeout: PublishRetryNever,
	}
	refusals.run(t)
	refusals.route, refusals.afterTimeout = "PATCH /v1/channels", PublishRetryIdempotent
	refusals.publish = func(ctx context.Context, base string, req *PublishRequest) (PublishResult, error) {
		req.Content, req.Settings = "Hello", map[string]any{"message_type": "stream_info"}
		return kickTestAdapter(base).Publish(ctx, "token", "77", req)
	}
	refusals.run(t)

	base := networkTestServer(t, map[string]http.HandlerFunc{
		"POST /v1/chat": networkAnswer(http.StatusOK, `{"data":{"is_sent":false,"message_id":""},"message":"OK"}`),
	})
	_, err := kickTestAdapter(base).Publish(t.Context(), "token", "77", &PublishRequest{Content: "Hello"})
	var dropped *HTTPError
	require.ErrorAs(t, err, &dropped)
	require.Equal(t, "kick:message_dropped", dropped.Code)

	// To Kick these are 100 characters, but 2,500 bytes.
	_, err = kickTestAdapter(base).Publish(t.Context(), "token", "77", &PublishRequest{Content: strings.Repeat("👨‍👩‍👧‍👦", 100)})
	require.ErrorContains(t, err, "2048 bytes")
	require.NotErrorAs(t, err, &dropped)
}
