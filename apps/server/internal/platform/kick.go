package platform

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/openpost/backend/internal/providerlimits"
	"github.com/openpost/backend/internal/textutil"
)

// KickAdapter works on the streamer's own channel: a chat message, or the
// title and category of the stream. Kick has no posts.
// Ported from PostMovo, commit 3249c1e (see NOTICE.md).
type KickAdapter struct {
	oauthNetworkApp
	apiURL    string
	revokeURL string
}

// kickCategorySearch is the shortest category search Kick takes.
const kickCategorySearch = 3

func NewKickAdapter(clientID, clientSecret, redirectURI string) *KickAdapter {
	return &KickAdapter{
		oauthNetworkApp: oauthNetworkApp{
			name: providerKick, clientID: clientID, clientSecret: clientSecret, redirectURI: redirectURI,
			authorizeURL: "https://id.kick.com/oauth/authorize", tokenURL: "https://id.kick.com/oauth/token",
			scopes: []string{"user:read", "channel:write", "chat:write"},
		},
		apiURL:    "https://api.kick.com/public",
		revokeURL: "https://id.kick.com/oauth/revoke",
	}
}

// GenerateAuthURL is empty because Kick refuses a sign-in without PKCE.
func (*KickAdapter) GenerateAuthURL(string) (string, map[string]string) { return "", nil }

func (k *KickAdapter) PKCEAuthorizationURL(state, codeVerifier string) string {
	return k.authorizationURL(state, pkceChallenge(codeVerifier))
}

func (k *KickAdapter) ExchangeCode(ctx context.Context, code string, extra map[string]string) (*TokenResult, error) {
	return k.exchangePKCECode(ctx, code, extra)
}

// RevokeAuthorization ends one token. Kick does not document its answer for a
// token that is no longer valid, so every likely one counts as that: an expired
// connection must still be removable.
func (k *KickAdapter) RevokeAuthorization(ctx context.Context, token string) error {
	_, err := DoFormURLEncoded(ctx, http.MethodPost, k.revokeURL, map[string]string{"token": token}, map[string]string{
		headerAuthorization: "Basic " + base64.StdEncoding.EncodeToString([]byte(k.clientID+":"+k.clientSecret)),
	})
	return alreadyInvalid(err, http.StatusBadRequest, http.StatusUnauthorized, http.StatusNotFound)
}

// RevokesTokensSeparately: Kick revokes the one token it is given.
func (*KickAdapter) RevokesTokensSeparately() bool { return true }

func (k *KickAdapter) GetProfile(ctx context.Context, token string) (*UserProfile, error) {
	body, err := DoRequest(ctx, http.MethodGet, k.apiURL+"/v1/users", nil, bearerHeaders(token))
	if err != nil {
		return nil, fmt.Errorf("kick profile: %w", err)
	}
	var response struct {
		Data []struct {
			UserID         int64  `json:"user_id"`
			Name           string `json:"name"`
			ProfilePicture string `json:"profile_picture"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &response) != nil || len(response.Data) == 0 || response.Data[0].UserID <= 0 {
		return nil, errors.New("kick returned no profile")
	}
	user := response.Data[0]
	return oauthNetworkProfile(strconv.FormatInt(user.UserID, 10), user.Name, user.Name, user.ProfilePicture)
}

func (k *KickAdapter) RefreshAccountMetadata(ctx context.Context, token string, _ AccountMetadataRequest) (*UserProfile, error) {
	return k.GetProfile(ctx, token)
}

func (k *KickAdapter) SearchPublishingOptions(ctx context.Context, token string, input PublishingOptionsInput) (PublishingOptionsPage, error) {
	if input.Source != "kick_categories" {
		return PublishingOptionsPage{}, fmt.Errorf("publishing option source %q is not supported", input.Source)
	}
	query := url.Values{"limit": {strconv.Itoa(optionPageSize(input.Limit))}}
	if input.Cursor != "" {
		query.Set("cursor", input.Cursor)
	}
	// Kick refuses a shorter search and reads a comma as a second name.
	search := strings.TrimSpace(strings.ReplaceAll(input.Search, ",", " "))
	if utf8.RuneCountInString(search) >= kickCategorySearch {
		query.Set("name", textutil.TruncateRunes(search, 100))
	}
	body, err := DoRequest(ctx, http.MethodGet, k.apiURL+"/v2/categories?"+query.Encode(), nil, bearerHeaders(token))
	if err != nil {
		return PublishingOptionsPage{}, fmt.Errorf("kick categories: %w", err)
	}
	var response struct {
		Data []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
		Pagination struct {
			NextCursor string `json:"next_cursor"`
		} `json:"pagination"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return PublishingOptionsPage{}, fmt.Errorf("kick categories: %w", err)
	}
	page := PublishingOptionsPage{Options: make([]DestinationOption, 0, len(response.Data)), NextCursor: response.Pagination.NextCursor}
	for _, category := range response.Data {
		page.Options = append(page.Options, DestinationOption{Value: strconv.FormatInt(category.ID, 10), Label: category.Name})
	}
	return page, nil
}

func (k *KickAdapter) Publish(ctx context.Context, token, accountID string, req *PublishRequest) (PublishResult, error) {
	text, err := chatText(req)
	if err != nil {
		return PublishResult{}, err
	}
	kind := textutil.FirstNonEmpty(settingString(req.Settings, "message_type"), chatMessage)
	if problem := providerlimits.ChatTextProblem(providerKick, kind, text); problem != "" {
		return PublishResult{}, errors.New(problem)
	}
	switch kind {
	case chatMessage:
		return k.sendMessage(ctx, token, accountID, text, req)
	case chatStreamInfo:
		return k.changeStream(ctx, token, text, req)
	default:
		return PublishResult{}, fmt.Errorf("kick cannot send a %q", kind)
	}
}

func (k *KickAdapter) sendMessage(ctx context.Context, token, accountID, text string, req *PublishRequest) (PublishResult, error) {
	channel, err := strconv.ParseInt(accountID, 10, 64)
	if err != nil {
		return PublishResult{}, errors.New("this Kick channel is invalid; connect it again")
	}
	return executePublishWrite(req, "send_chat_message", func() (string, error) {
		body, err := DoJSON(ctx, http.MethodPost, k.apiURL+"/v1/chat", map[string]any{
			"type": "user", "broadcaster_user_id": channel, "content": text,
		}, bearerHeaders(token))
		if err != nil {
			return "", fmt.Errorf("kick chat message: %w", err)
		}
		var response struct {
			Data struct {
				IsSent    *bool  `json:"is_sent"`
				MessageID string `json:"message_id"`
			} `json:"data"`
		}
		if json.Unmarshal(body, &response) != nil || response.Data.IsSent == nil {
			return "", errors.New("kick returned no chat message")
		}
		if !*response.Data.IsSent {
			return "", droppedChatMessage(providerKick, "")
		}
		if response.Data.MessageID == "" {
			return "", errors.New("kick returned no chat message")
		}
		return response.Data.MessageID, nil
	})
}

func (k *KickAdapter) changeStream(ctx context.Context, token, title string, req *PublishRequest) (PublishResult, error) {
	payload := map[string]any{"stream_title": title}
	if category := settingString(req.Settings, "category_id"); category != "" {
		id, err := strconv.ParseInt(category, 10, 64)
		if err != nil || id < 1 {
			return PublishResult{}, errors.New("choose the Kick category again")
		}
		payload["category_id"] = id
	}
	return executePreparedPublishWrite(req, streamInfoWrite(), func() (string, error) {
		if _, err := DoJSON(ctx, http.MethodPatch, k.apiURL+"/v1/channels", payload, bearerHeaders(token)); err != nil {
			return "", fmt.Errorf("kick stream information: %w", err)
		}
		return "stream:" + req.OperationID, nil
	})
}
