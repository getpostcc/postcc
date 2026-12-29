package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/openpost/backend/internal/providerlimits"
	"github.com/openpost/backend/internal/textutil"
)

// TwitchAdapter works on the streamer's own channel: a chat message, a chat
// announcement, or the title and category of the stream. Twitch has no posts.
// Ported from PostMovo, commit 3249c1e (see NOTICE.md).
type TwitchAdapter struct {
	oauthNetworkApp
	apiURL      string
	revokeURL   string
	validateURL string
}

// What a Twitch or Kick entry does, stored as the message_type setting.
const (
	chatMessage      = "message"
	chatAnnouncement = "announcement"
	chatStreamInfo   = "stream_info"
)

// streamInfoRetryWindow bounds automatic repeats of a title change. Writing the
// same title twice is harmless; writing it much later could undo a newer one.
const streamInfoRetryWindow = 10 * time.Minute

func NewTwitchAdapter(clientID, clientSecret, redirectURI string) *TwitchAdapter {
	return &TwitchAdapter{
		oauthNetworkApp: oauthNetworkApp{
			name: providerTwitch, clientID: clientID, clientSecret: clientSecret, redirectURI: redirectURI,
			authorizeURL: "https://id.twitch.tv/oauth2/authorize", tokenURL: "https://id.twitch.tv/oauth2/token",
			scopes: []string{"channel:manage:broadcast", "user:write:chat", "moderator:manage:announcements"},
		},
		apiURL:      "https://api.twitch.tv/helix",
		revokeURL:   "https://id.twitch.tv/oauth2/revoke",
		validateURL: "https://id.twitch.tv/oauth2/validate",
	}
}

// ValidateAccessToken asks whether a token still works. Twitch wants this
// every hour for each token and may block an app that does not ask.
// https://dev.twitch.tv/docs/authentication/validate-tokens/
func (t *TwitchAdapter) ValidateAccessToken(ctx context.Context, accessToken string) error {
	_, err := DoRequest(ctx, http.MethodGet, t.validateURL, nil, map[string]string{"Authorization": "OAuth " + accessToken})
	if err != nil {
		return fmt.Errorf("twitch token validation: %w", err)
	}
	return nil
}

func (t *TwitchAdapter) RevokeAuthorization(ctx context.Context, accessToken string) error {
	_, err := DoFormURLEncoded(ctx, http.MethodPost, t.revokeURL, map[string]string{
		oauthParamClientID: t.clientID, "token": accessToken,
	}, nil)
	// Twitch answers 400 when the token is no longer valid.
	return alreadyInvalid(err, http.StatusBadRequest)
}

// call sends one request. Twitch wants the app's ID next to every token.
func (t *TwitchAdapter) call(ctx context.Context, token, method, path string, payload, out any) error {
	headers := bearerHeaders(token)
	headers["Client-Id"] = t.clientID
	var body []byte
	var err error
	if payload == nil {
		body, err = DoRequest(ctx, method, t.apiURL+path, nil, headers)
	} else {
		body, err = DoJSON(ctx, method, t.apiURL+path, payload, headers)
	}
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(body, out)
}

func (t *TwitchAdapter) GetProfile(ctx context.Context, token string) (*UserProfile, error) {
	var response struct {
		Data []struct {
			ID              string `json:"id"`
			Login           string `json:"login"`
			DisplayName     string `json:"display_name"`
			ProfileImageURL string `json:"profile_image_url"`
		} `json:"data"`
	}
	if err := t.call(ctx, token, http.MethodGet, "/users", nil, &response); err != nil {
		return nil, fmt.Errorf("twitch profile: %w", err)
	}
	if len(response.Data) == 0 {
		return nil, errors.New("twitch returned no profile")
	}
	user := response.Data[0]
	return oauthNetworkProfile(user.ID, user.Login, user.DisplayName, user.ProfileImageURL)
}

func (t *TwitchAdapter) RefreshAccountMetadata(ctx context.Context, token string, _ AccountMetadataRequest) (*UserProfile, error) {
	return t.GetProfile(ctx, token)
}

// SearchPublishingOptions finds stream categories. Without a search it lists
// the ones people watch most.
func (t *TwitchAdapter) SearchPublishingOptions(ctx context.Context, token string, input PublishingOptionsInput) (PublishingOptionsPage, error) {
	if input.Source != "twitch_categories" {
		return PublishingOptionsPage{}, fmt.Errorf("publishing option source %q is not supported", input.Source)
	}
	query := url.Values{"first": {strconv.Itoa(optionPageSize(input.Limit))}}
	if input.Cursor != "" {
		query.Set("after", input.Cursor)
	}
	path := "/games/top"
	if search := strings.TrimSpace(input.Search); search != "" {
		path = "/search/categories"
		query.Set("query", search)
	}
	var response struct {
		Data []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
		Pagination struct {
			Cursor string `json:"cursor"`
		} `json:"pagination"`
	}
	if err := t.call(ctx, token, http.MethodGet, path+"?"+query.Encode(), nil, &response); err != nil {
		return PublishingOptionsPage{}, fmt.Errorf("twitch categories: %w", err)
	}
	page := PublishingOptionsPage{Options: make([]DestinationOption, 0, len(response.Data)), NextCursor: response.Pagination.Cursor}
	for _, category := range response.Data {
		page.Options = append(page.Options, DestinationOption{Value: category.ID, Label: category.Name})
	}
	return page, nil
}

func (t *TwitchAdapter) Publish(ctx context.Context, token, accountID string, req *PublishRequest) (PublishResult, error) {
	text, err := chatText(req)
	if err != nil {
		return PublishResult{}, err
	}
	kind := textutil.FirstNonEmpty(settingString(req.Settings, "message_type"), chatMessage)
	if problem := providerlimits.ChatTextProblem(providerTwitch, kind, text); problem != "" {
		return PublishResult{}, errors.New(problem)
	}
	switch kind {
	case chatMessage:
		return t.sendMessage(ctx, token, accountID, text, req)
	case chatAnnouncement:
		return t.announce(ctx, token, accountID, text, req)
	case chatStreamInfo:
		return t.changeStream(ctx, token, accountID, text, req)
	default:
		return PublishResult{}, fmt.Errorf("twitch cannot send a %q", kind)
	}
}

func (t *TwitchAdapter) sendMessage(ctx context.Context, token, accountID, text string, req *PublishRequest) (PublishResult, error) {
	return executePublishWrite(req, "send_chat_message", func() (string, error) {
		var response struct {
			Data []struct {
				MessageID  string `json:"message_id"`
				IsSent     bool   `json:"is_sent"`
				DropReason struct {
					Code string `json:"code"`
				} `json:"drop_reason"`
			} `json:"data"`
		}
		payload := map[string]string{"broadcaster_id": accountID, "sender_id": accountID, "message": text}
		if err := t.call(ctx, token, http.MethodPost, "/chat/messages", payload, &response); err != nil {
			return "", fmt.Errorf("twitch chat message: %w", err)
		}
		if len(response.Data) == 0 {
			return "", errors.New("twitch returned no chat message")
		}
		// Twitch answers 200 as well when its filters hold a message back.
		sent := response.Data[0]
		if !sent.IsSent {
			return "", droppedChatMessage(providerTwitch, sent.DropReason.Code)
		}
		if sent.MessageID == "" {
			return "", errors.New("twitch returned no chat message")
		}
		return sent.MessageID, nil
	})
}

// announce posts a highlighted message. Twitch returns no ID for it, so the
// post records its own operation.
func (t *TwitchAdapter) announce(ctx context.Context, token, accountID, text string, req *PublishRequest) (PublishResult, error) {
	return executePublishWrite(req, "send_announcement", func() (string, error) {
		query := url.Values{"broadcaster_id": {accountID}, "moderator_id": {accountID}}
		payload := map[string]string{"message": text}
		if color := settingString(req.Settings, "announcement_color"); color != "" {
			payload["color"] = color
		}
		if err := t.call(ctx, token, http.MethodPost, "/chat/announcements?"+query.Encode(), payload, nil); err != nil {
			return "", fmt.Errorf("twitch announcement: %w", err)
		}
		return "announcement:" + req.OperationID, nil
	})
}

func (t *TwitchAdapter) changeStream(ctx context.Context, token, accountID, title string, req *PublishRequest) (PublishResult, error) {
	return executePreparedPublishWrite(req, streamInfoWrite(), func() (string, error) {
		payload := map[string]string{"title": title}
		if category := settingString(req.Settings, "category_id"); category != "" {
			payload["game_id"] = category
		}
		query := url.Values{"broadcaster_id": {accountID}}
		if err := t.call(ctx, token, http.MethodPatch, "/channels?"+query.Encode(), payload, nil); err != nil {
			return "", fmt.Errorf("twitch stream information: %w", err)
		}
		return "stream:" + req.OperationID, nil
	})
}

// chatText is a post as one chat line: chat has no paragraphs and no files.
func chatText(req *PublishRequest) (string, error) {
	if len(req.PlatformMediaIDs) > 0 || len(req.Media) > 0 {
		return "", errors.New("a chat message carries text only")
	}
	text := strings.Join(strings.Fields(req.Content), " ")
	if text == "" {
		return "", errors.New("a chat message needs text")
	}
	return text, nil
}

// droppedChatMessage is the answer to a message the network took but did not
// show. reason is the network's own code, if it gave one.
func droppedChatMessage(provider, reason string) error {
	return fmt.Errorf("%s did not show the message in chat: %w", provider, &HTTPError{
		StatusCode: http.StatusUnprocessableEntity, Code: provider + ":message_dropped", Subcode: reason,
	})
}

func streamInfoWrite() PublishResult {
	return PublishResult{ProviderState: "change_stream", RetrySafety: PublishRetryIdempotent, IdempotencyTTL: streamInfoRetryWindow}
}

func optionPageSize(limit int) int {
	if limit <= 0 || limit > 100 {
		return 25
	}
	return limit
}
