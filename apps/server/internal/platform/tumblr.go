package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/openpost/backend/internal/providerlimits"
	"github.com/openpost/backend/internal/textutil"
)

// TumblrAdapter posts to any blog of the connected Tumblr user in Tumblr's
// block format (NPF). It reads the user's blogs only, never their posts:
// Tumblr allows content it returned to be kept for three days at most.
// Ported from PostMovo, commit 3249c1e (see NOTICE.md).
type TumblrAdapter struct {
	oauthNetworkApp
	apiURL string
}

// Tumblr's "state" of a new post.
const (
	tumblrPublished = "published"
	tumblrQueue     = "queue"
	tumblrDraft     = "draft"
	tumblrPrivate   = "private"
)

var (
	tumblrBlogName = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	// tumblrRefusals names the reasons Tumblr gives inside its errors array.
	// Source: github.com/tumblr/docs, api.md, "Creating a post".
	tumblrRefusals = map[int]string{
		8004: "tumblr:daily_media_limit",
		8005: "tumblr:media_format",
		8010: "tumblr:video_transcoding",
		8011: "tumblr:daily_video_limit",
		8022: "tumblr:queue_full",
		8023: "tumblr:daily_post_limit",
	}
)

func NewTumblrAdapter(clientID, clientSecret, redirectURI string) *TumblrAdapter {
	return &TumblrAdapter{
		oauthNetworkApp: oauthNetworkApp{
			name: providerTumblr, clientID: clientID, clientSecret: clientSecret, redirectURI: redirectURI,
			authorizeURL: "https://www.tumblr.com/oauth2/authorize", tokenURL: "https://api.tumblr.com/v2/oauth2/token",
			scopes: []string{"basic", "write", "offline_access"},
		},
		apiURL: "https://api.tumblr.com/v2",
	}
}

type tumblrBlog struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	Primary bool   `json:"primary"`
	Avatar  []struct {
		URL string `json:"url"`
	} `json:"avatar"`
}

func (t *TumblrAdapter) blogs(ctx context.Context, token string) ([]tumblrBlog, error) {
	body, err := DoRequest(ctx, http.MethodGet, t.apiURL+"/user/info", nil, bearerHeaders(token))
	if err != nil {
		return nil, fmt.Errorf("tumblr profile: %w", err)
	}
	var response struct {
		Response struct {
			User struct {
				Blogs []tumblrBlog `json:"blogs"`
			} `json:"user"`
		} `json:"response"`
	}
	if json.Unmarshal(body, &response) != nil || len(response.Response.User.Blogs) == 0 {
		return nil, errors.New("tumblr returned no blog")
	}
	return response.Response.User.Blogs, nil
}

// GetProfile names the connection after the user's primary blog, which is
// also where posts go unless the post picks another blog.
func (t *TumblrAdapter) GetProfile(ctx context.Context, token string) (*UserProfile, error) {
	blogs, err := t.blogs(ctx, token)
	if err != nil {
		return nil, err
	}
	blog := blogs[0]
	if primary := slices.IndexFunc(blogs, func(candidate tumblrBlog) bool { return candidate.Primary }); primary >= 0 {
		blog = blogs[primary]
	}
	avatar := ""
	if len(blog.Avatar) > 0 {
		avatar = blog.Avatar[0].URL
	}
	return oauthNetworkProfile(blog.Name, blog.Name, blog.Title, avatar)
}

func (t *TumblrAdapter) RefreshAccountMetadata(ctx context.Context, token string, _ AccountMetadataRequest) (*UserProfile, error) {
	return t.GetProfile(ctx, token)
}

func (t *TumblrAdapter) ListDestinationOptions(ctx context.Context, token string, _ DestinationOptionsInput) (map[string][]DestinationOption, error) {
	blogs, err := t.blogs(ctx, token)
	if err != nil {
		return nil, err
	}
	options := make([]DestinationOption, 0, len(blogs))
	for _, blog := range blogs {
		options = append(options, DestinationOption{Value: blog.Name, Label: textutil.FirstNonEmpty(blog.Title, blog.Name)})
	}
	return map[string][]DestinationOption{"tumblr_blogs": options}, nil
}

// tumblrTextBlocks turns every paragraph into a block with live links.
func tumblrTextBlocks(text string) []map[string]any {
	blocks := []map[string]any{}
	linksLeft := providerlimits.TumblrMaxInlineLinks
	for _, paragraph := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n\n") {
		runes := []rune(strings.TrimSpace(paragraph))
		for len(runes) > 0 {
			size := min(len(runes), providerlimits.TumblrBlockTextLimit)
			block := map[string]any{"type": "text", "text": string(runes[:size])}
			if links := tumblrLinks(string(runes[:size]), linksLeft); len(links) > 0 {
				block["formatting"] = links
				linksLeft -= len(links)
			}
			blocks = append(blocks, block)
			runes = runes[size:]
		}
	}
	return blocks
}

// tumblrLinks marks web addresses; Tumblr counts positions in code points.
func tumblrLinks(text string, most int) []map[string]any {
	if most <= 0 {
		return nil
	}
	spans := linkURLPattern.FindAllStringIndex(text, most)
	links := make([]map[string]any, 0, len(spans))
	for _, span := range spans {
		address := trimURLTail(text[span[0]:span[1]])
		start := utf8.RuneCountInString(text[:span[0]])
		links = append(links, map[string]any{"type": "link", "url": address, "start": start, "end": start + utf8.RuneCountInString(address)})
	}
	return links
}

func tumblrMediaBlock(index int, item UploadMediaRequest, alt string) map[string]any {
	media := map[string]any{"type": item.MimeType, "identifier": tumblrPart(index)}
	if item.Width > 0 && item.Height > 0 {
		media["width"], media["height"] = item.Width, item.Height
	}
	if isVideoMime(item.MimeType) {
		return map[string]any{"type": "video", "media": media}
	}
	block := map[string]any{"type": "image", "media": []map[string]any{media}}
	if alt = strings.TrimSpace(alt); alt != "" {
		block["alt_text"] = alt
	}
	return block
}

func tumblrPart(index int) string { return "file-" + strconv.Itoa(index) }

// tumblrPost builds the request body: pictures first, as Tumblr's own app
// does, then the title and text.
func tumblrPost(req *PublishRequest, media []UploadMediaRequest) (map[string]any, error) {
	content := make([]map[string]any, 0, len(media)+4)
	for index, item := range media {
		alt := ""
		if index < len(req.MediaAltTexts) {
			alt = req.MediaAltTexts[index]
		}
		content = append(content, tumblrMediaBlock(index, item, alt))
	}
	if title := settingString(req.Settings, "title"); title != "" {
		content = append(content, map[string]any{"type": "text", "subtype": "heading1", "text": title})
	}
	content = append(content, tumblrTextBlocks(req.Content)...)
	if len(content) == 0 {
		return nil, errors.New("a Tumblr post needs text or media")
	}
	if len(content) > providerlimits.TumblrMaxBlocks {
		return nil, &HTTPError{StatusCode: http.StatusUnprocessableEntity, Code: "tumblr:too_many_paragraphs"}
	}
	post := map[string]any{"content": content, "state": tumblrState(req.Settings)}
	if tags := networkTags(req.Settings); len(tags) > 0 {
		// Tumblr separates tags by commas, so a tag cannot hold one.
		for index := range tags {
			tags[index] = strings.ReplaceAll(tags[index], ",", " ")
		}
		post["tags"] = strings.Join(tags, ",")
	}
	if source := settingString(req.Settings, "source_url"); source != "" {
		post["source_url"] = source
	}
	return post, nil
}

func tumblrState(settings map[string]interface{}) string {
	return textutil.FirstNonEmpty(settingString(settings, "status"), tumblrPublished)
}

func (t *TumblrAdapter) Publish(ctx context.Context, token, accountID string, req *PublishRequest) (PublishResult, error) {
	return t.PublishWithMedia(ctx, token, accountID, req, nil)
}

func (t *TumblrAdapter) PublishWithMedia(ctx context.Context, token, accountID string, req *PublishRequest, media []UploadMediaRequest) (PublishResult, error) {
	blog := textutil.FirstNonEmpty(settingString(req.Settings, "blog"), accountID)
	if !tumblrBlogName.MatchString(blog) {
		return PublishResult{}, errors.New("choose the Tumblr blog for this post")
	}
	state := tumblrState(req.Settings)
	if !slices.Contains([]string{tumblrPublished, tumblrQueue, tumblrDraft, tumblrPrivate}, state) {
		return PublishResult{}, fmt.Errorf("tumblr cannot save a post as %q", state)
	}
	post, err := tumblrPost(req, media)
	if err != nil {
		return PublishResult{}, err
	}
	payload, err := json.Marshal(post)
	if err != nil {
		return PublishResult{}, err
	}
	return executePublishWrite(req, "create_post", func() (string, error) {
		body, err := t.send(ctx, token, blog, payload, media)
		if err != nil {
			return "", fmt.Errorf("tumblr post: %w", tumblrRefusal(body, err))
		}
		var created struct {
			Response struct {
				ID json.Number `json:"id"`
			} `json:"response"`
		}
		if json.Unmarshal(body, &created) != nil || created.Response.ID == "" {
			return "", errors.New("tumblr returned no post ID")
		}
		externalID := blog + ":" + created.Response.ID.String()
		if state == tumblrQueue || state == tumblrDraft {
			// Nothing is public yet, so the ID must not turn into a link.
			externalID += ":" + state
		}
		return externalID, nil
	})
}

// tumblrRefusal replaces Tumblr's general status with the reason in its
// errors array, which NewHTTPError does not read.
func tumblrRefusal(body []byte, err error) error {
	var providerErr *HTTPError
	if !errors.As(err, &providerErr) {
		return err
	}
	var response struct {
		Errors []struct {
			Code int `json:"code"`
		} `json:"errors"`
	}
	if json.Unmarshal(body, &response) == nil {
		for _, item := range response.Errors {
			if code, ok := tumblrRefusals[item.Code]; ok {
				providerErr.Code = code
				break
			}
		}
	}
	return err
}

func (t *TumblrAdapter) send(ctx context.Context, token, blog string, payload []byte, media []UploadMediaRequest) ([]byte, error) {
	endpoint := t.apiURL + "/blog/" + url.PathEscape(blog) + "/posts"
	if len(media) == 0 {
		headers := bearerHeaders(token)
		headers[headerContentType] = contentTypeJSON
		body, _, err := sendProviderRequest(ctx, httpClient, http.MethodPost, endpoint, strings.NewReader(string(payload)), headers)
		return body, err
	}
	return streamNetworkForm(ctx, endpoint, bearerHeaders(token), func(form *multipart.Writer) error {
		if err := writeNetworkFormPart(form, "json", "", contentTypeJSON, strings.NewReader(string(payload))); err != nil {
			return err
		}
		for index, item := range media {
			if err := writeNetworkFormPart(form, tumblrPart(index), discordFilename(item.Filename, index), item.MimeType, item.Reader); err != nil {
				return err
			}
		}
		return nil
	})
}

// tumblrContentURL links a post that is on the blog. Drafts and queued posts
// carry a third part and have no public page.
func tumblrContentURL(externalID string) string {
	blog, id, ok := strings.Cut(externalID, ":")
	if !ok || !tumblrBlogName.MatchString(blog) || !numericContent.MatchString(id) {
		return ""
	}
	return "https://www.tumblr.com/" + blog + "/" + id
}
