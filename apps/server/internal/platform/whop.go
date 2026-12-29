package platform

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openpost/backend/internal/providerlimits"
	"github.com/openpost/backend/internal/textutil"
)

// WhopAdapter posts to the forums and community chats of the businesses a
// person runs on Whop. It never touches products, prices or payments.
// Ported from PostMovo, commit 3249c1e (see NOTICE.md), which connects
// with an API key; here the person signs in.
type WhopAdapter struct {
	oauthNetworkApp
	apiURL      string
	userInfoURL string
	revokeURL   string
	fileWait    time.Duration
}

const (
	// whopAPIVersion pins the dated version these requests were written for.
	whopAPIVersion = "2026-12-23"
	// whopFileChecks times whopFileWait is how long a picture may take. One was
	// ready about a second after its upload.
	whopFileChecks = 60
	whopFileWait   = 500 * time.Millisecond
	// whopMessageRetryWindow is how long Whop remembers an Idempotency-Key.
	whopMessageRetryWindow = 24 * time.Hour
)

// Where a Whop post goes: the setting "post_to". A forum is the default.
const whopPostToChat = "chat"

// whopAltText keeps a description inside the brackets of a Markdown picture.
var whopAltText = strings.NewReplacer("\\", "\\\\", "[", "\\[", "]", "\\]", "\r", "", "\n", " ")

func NewWhopAdapter(clientID, clientSecret, redirectURI string) *WhopAdapter {
	return &WhopAdapter{
		oauthNetworkApp: oauthNetworkApp{
			name: providerWhop, clientID: clientID, clientSecret: clientSecret, redirectURI: redirectURI,
			authorizeURL: "https://api.whop.com/oauth/authorize", tokenURL: "https://api.whop.com/oauth/token", jsonToken: true,
			scopes: []string{
				"openid", "profile", "email", "company:basic:read",
				"forum:read", "forum:post:create", "chat:read", "chat:message:create",
			},
		},
		apiURL:      "https://api.whop.com/api/v1",
		userInfoURL: "https://api.whop.com/oauth/userinfo",
		revokeURL:   "https://api.whop.com/oauth/revoke",
		fileWait:    whopFileWait,
	}
}

// GenerateAuthURL is empty because Whop refuses a sign-in without PKCE.
func (*WhopAdapter) GenerateAuthURL(string) (string, map[string]string) { return "", nil }

// PKCEAuthorizationURL also sends the nonce Whop asks for. It guards the ID
// token, which nothing here reads: the profile comes from the API.
func (w *WhopAdapter) PKCEAuthorizationURL(state, codeVerifier string) string {
	extra := pkceChallenge(codeVerifier)
	digest := sha256.Sum256([]byte("nonce:" + state))
	extra.Set("nonce", base64.RawURLEncoding.EncodeToString(digest[:]))
	return w.authorizationURL(state, extra)
}

func (w *WhopAdapter) ExchangeCode(ctx context.Context, code string, extra map[string]string) (*TokenResult, error) {
	return w.exchangePKCECode(ctx, code, extra)
}

// RevokeAuthorization ends the refresh token. Whop cannot revoke an access
// token; that one ends by itself within the hour.
func (w *WhopAdapter) RevokeAuthorization(ctx context.Context, token string) error {
	_, err := DoJSON(ctx, http.MethodPost, w.revokeURL, map[string]string{
		"token": token, oauthParamClientID: w.clientID, oauthParamClientSecret: w.clientSecret,
	}, nil)
	return alreadyInvalid(err, http.StatusBadRequest, http.StatusUnauthorized, http.StatusNotFound)
}

func (*WhopAdapter) RevokesTokensSeparately() bool { return true }

func (w *WhopAdapter) call(ctx context.Context, token, method, path string, payload any, headers map[string]string, out any) error {
	all := bearerHeaders(token)
	all["Api-Version-Date"] = whopAPIVersion
	for name, value := range headers {
		all[name] = value
	}
	body, err := DoJSON(ctx, method, w.apiURL+path, payload, all)
	if err != nil {
		return err
	}
	if json.Unmarshal(body, out) != nil {
		return errors.New("whop did not answer with JSON")
	}
	return nil
}

func (w *WhopAdapter) GetProfile(ctx context.Context, token string) (*UserProfile, error) {
	body, err := DoRequest(ctx, http.MethodGet, w.userInfoURL, nil, bearerHeaders(token))
	if err != nil {
		return nil, fmt.Errorf("whop profile: %w", err)
	}
	var user struct {
		Subject  string `json:"sub"`
		Name     string `json:"name"`
		Username string `json:"preferred_username"`
		Picture  string `json:"picture"`
	}
	if err := json.Unmarshal(body, &user); err != nil {
		return nil, fmt.Errorf("whop profile: %w", err)
	}
	return oauthNetworkProfile(user.Subject, textutil.FirstNonEmpty(user.Username, user.Name, user.Subject), user.Name, user.Picture)
}

func (w *WhopAdapter) RefreshAccountMetadata(ctx context.Context, token string, _ AccountMetadataRequest) (*UserProfile, error) {
	return w.GetProfile(ctx, token)
}

type whopBusiness struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// ListDestinationOptions lists the forums and chats of every business the
// person belongs to. A business that keeps one of them from this person is
// left out; nobody loses the others over it.
func (w *WhopAdapter) ListDestinationOptions(ctx context.Context, token string, _ DestinationOptionsInput) (map[string][]DestinationOption, error) {
	var businesses struct {
		Data []whopBusiness `json:"data"`
	}
	if err := w.call(ctx, token, http.MethodGet, "/accounts?first=50", nil, nil, &businesses); err != nil {
		return nil, fmt.Errorf("whop businesses: %w", err)
	}
	groups := map[string][]DestinationOption{"whop_forums": {}, "whop_chats": {}}
	for source, list := range map[string]func(context.Context, string, string) ([]DestinationOption, error){
		"whop_forums": w.forums, "whop_chats": w.chats,
	} {
		for _, business := range businesses.Data {
			places, err := list(ctx, token, business.ID)
			var refused *HTTPError
			if errors.As(err, &refused) && refused.StatusCode == http.StatusForbidden && len(businesses.Data) > 1 {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("%s: %w", strings.ReplaceAll(source, "_", " "), err)
			}
			for _, place := range places {
				if len(businesses.Data) > 1 {
					place.Label = business.Title + " · " + place.Label
				}
				groups[source] = append(groups[source], place)
			}
		}
	}
	return groups, nil
}

func (w *WhopAdapter) forums(ctx context.Context, token, businessID string) ([]DestinationOption, error) {
	var response struct {
		Data []struct {
			Experience struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"experience"`
		} `json:"data"`
	}
	if err := w.call(ctx, token, http.MethodGet, "/forums?first=100&account_id="+url.QueryEscape(businessID), nil, nil, &response); err != nil {
		return nil, err
	}
	forums := make([]DestinationOption, 0, len(response.Data))
	for _, forum := range response.Data {
		forums = append(forums, DestinationOption{Value: forum.Experience.ID, Label: forum.Experience.Name})
	}
	return forums, nil
}

func (w *WhopAdapter) chats(ctx context.Context, token, businessID string) ([]DestinationOption, error) {
	var response struct {
		Data []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := w.call(ctx, token, http.MethodGet, "/channels?kind=community&first=100&account_id="+url.QueryEscape(businessID), nil, nil, &response); err != nil {
		return nil, err
	}
	chats := make([]DestinationOption, 0, len(response.Data))
	for _, chat := range response.Data {
		chats = append(chats, DestinationOption{Value: chat.ID, Label: textutil.FirstNonEmpty(chat.Name, chat.ID)})
	}
	return chats, nil
}

type whopFile struct {
	ID            string            `json:"id"`
	URL           string            `json:"url"`
	UploadStatus  string            `json:"upload_status"`
	UploadURL     string            `json:"upload_url"`
	UploadHeaders map[string]string `json:"upload_headers"`
}

// UploadMediaWithMetadata stores a picture as a public file, because every
// member of the forum has to load it. It returns "<file ID> <address>": a chat
// message takes the ID, and a forum post shows the address.
func (w *WhopAdapter) UploadMediaWithMetadata(ctx context.Context, token, _ string, req UploadMediaRequest) (string, error) {
	data, err := io.ReadAll(io.LimitReader(req.Reader, providerlimits.WhopImageMaxBytes+1))
	if err != nil {
		return "", fmt.Errorf("reading the Whop picture: %w", err)
	}
	if len(data) > providerlimits.WhopImageMaxBytes {
		return "", errors.New("this picture is too big for Whop")
	}
	if err := checkUploadWrite(ctx, req); err != nil {
		return "", err
	}
	var file whopFile
	payload := map[string]any{"filename": discordFilename(req.Filename, 0), "visibility": "public", "byte_size": len(data)}
	if err := w.call(ctx, token, http.MethodPost, "/files", payload, nil, &file); err != nil {
		return "", fmt.Errorf("whop media upload: %w", err)
	}
	if file.ID == "" || !IsSafeContentURL(file.UploadURL) {
		return "", errors.New("whop returned no upload address")
	}
	// The address belongs to a storage service, which must not see the token.
	headers := map[string]string{headerContentType: req.MimeType}
	for name, value := range file.UploadHeaders {
		headers[http.CanonicalHeaderKey(name)] = value
	}
	if _, err := DoRequestNoRedirect(ctx, http.MethodPut, file.UploadURL, bytes.NewReader(data), headers); err != nil {
		return "", fmt.Errorf("whop media upload: %w", err)
	}
	address, err := w.fileAddress(ctx, token, file.ID)
	if err != nil {
		return "", err
	}
	return file.ID + " " + address, nil
}

// fileAddress waits until Whop has taken the file in; it has no address before.
func (w *WhopAdapter) fileAddress(ctx context.Context, token, id string) (string, error) {
	for range whopFileChecks {
		var file whopFile
		if err := w.call(ctx, token, http.MethodGet, "/files/"+url.PathEscape(id), nil, nil, &file); err != nil {
			return "", fmt.Errorf("whop media status: %w", err)
		}
		switch {
		case file.UploadStatus == "failed":
			return "", fmt.Errorf("whop could not process this picture: %w", &HTTPError{
				StatusCode: http.StatusUnprocessableEntity, Code: "whop:media_format",
			})
		case file.UploadStatus == "ready" && IsSafeContentURL(file.URL):
			return file.URL, nil
		}
		timer := time.NewTimer(w.fileWait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", fmt.Errorf("whop media status: %w", ctx.Err())
		case <-timer.C:
		}
	}
	// Nothing was posted yet, so the next try starts over with a new file.
	return "", fmt.Errorf("whop is still processing this picture: %w", &HTTPError{
		StatusCode: http.StatusServiceUnavailable, Code: "whop:media_processing",
	})
}

func (w *WhopAdapter) Publish(ctx context.Context, token, _ string, req *PublishRequest) (PublishResult, error) {
	text := strings.TrimSpace(req.Content)
	if text == "" && len(req.PlatformMediaIDs) == 0 {
		return PublishResult{}, errors.New("a Whop post needs text or a picture")
	}
	if settingString(req.Settings, "post_to") == whopPostToChat {
		return w.sendMessage(ctx, token, text, req)
	}
	return w.createForumPost(ctx, token, text, req)
}

// createForumPost puts the pictures into the text. That is the way a forum is
// known to show them, and only without angle brackets around the address.
func (w *WhopAdapter) createForumPost(ctx context.Context, token, text string, req *PublishRequest) (PublishResult, error) {
	forum := settingString(req.Settings, "forum")
	if forum == "" {
		return PublishResult{}, errors.New("choose the Whop forum for this post")
	}
	content := whopLineBreaks(text)
	for index, stored := range req.PlatformMediaIDs {
		_, address, _ := strings.Cut(stored, " ")
		if !IsSafeContentURL(address) {
			return PublishResult{}, errors.New("whop has no address for this picture; add it again")
		}
		alt := ""
		if index < len(req.MediaAltTexts) {
			alt = whopAltText.Replace(strings.TrimSpace(req.MediaAltTexts[index]))
		}
		content = strings.TrimSpace(content + "\n\n![" + alt + "](" + address + ")")
	}
	post := map[string]any{"experience_id": forum, "content": content}
	if title := settingString(req.Settings, "title"); title != "" {
		post["title"] = title
	}
	if settingBool(req.Settings, "pinned") {
		post["pinned"] = true
	}
	return executePublishWrite(req, "create_forum_post", func() (string, error) {
		return w.create(ctx, token, "/forum_posts", post, nil)
	})
}

// sendMessage may ask again after a lost answer: Whop sends the first message
// back when it sees the same Idempotency-Key within a day.
func (w *WhopAdapter) sendMessage(ctx context.Context, token, text string, req *PublishRequest) (PublishResult, error) {
	chat := settingString(req.Settings, "chat")
	if chat == "" {
		return PublishResult{}, errors.New("choose the Whop chat for this message")
	}
	if problem := providerlimits.ChatTextProblem(providerWhop, whopPostToChat, text); problem != "" {
		return PublishResult{}, errors.New(problem)
	}
	if spaced := whopLineBreaks(text); utf8.RuneCountInString(spaced) <= providerlimits.WhopChatTextLimit {
		text = spaced
	}
	message := map[string]any{"channel_id": chat, "content": text}
	attachments := make([]map[string]string, 0, len(req.PlatformMediaIDs))
	for _, stored := range req.PlatformMediaIDs {
		id, _, _ := strings.Cut(stored, " ")
		attachments = append(attachments, map[string]string{"id": id})
	}
	if len(attachments) > 0 {
		message["attachments"] = attachments
	}
	prepared := PublishResult{ProviderState: "send_chat_message", RetrySafety: PublishRetryNever}
	headers := map[string]string{}
	if req.IdempotencyKey != "" {
		headers["Idempotency-Key"] = req.IdempotencyKey
		prepared.RetrySafety, prepared.IdempotencyTTL = PublishRetryIdempotent, whopMessageRetryWindow
	}
	return executePreparedPublishWrite(req, prepared, func() (string, error) {
		id, err := w.create(ctx, token, "/messages", message, headers)
		// Neither answer is a refusal, for an earlier request with this key
		// reached Whop: it is still at work, or it had other content, such as
		// pictures that got new IDs when they were uploaded again.
		var providerErr *HTTPError
		if errors.As(err, &providerErr) && (providerErr.StatusCode == http.StatusConflict ||
			providerErr.StatusCode == http.StatusBadRequest && providerErr.Code == "idempotency_key_mismatch") {
			return "", errors.New("whop already has an earlier request for this message")
		}
		return id, err
	})
}

func (w *WhopAdapter) create(ctx context.Context, token, path string, payload any, headers map[string]string) (string, error) {
	var created struct {
		ID string `json:"id"`
	}
	if err := w.call(ctx, token, http.MethodPost, path, payload, headers, &created); err != nil {
		return "", fmt.Errorf("whop post: %w", err)
	}
	if created.ID == "" {
		return "", errors.New("whop returned no post ID")
	}
	return created.ID, nil
}

// whopLineBreaks makes a single line break show. Whop reads Markdown, which
// joins two lines unless the first ends in two spaces.
func whopLineBreaks(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for index := range lines[:len(lines)-1] {
		if strings.TrimSpace(lines[index]) != "" && strings.TrimSpace(lines[index+1]) != "" && !strings.HasSuffix(lines[index], "  ") {
			lines[index] += "  "
		}
	}
	return strings.Join(lines, "\n")
}
