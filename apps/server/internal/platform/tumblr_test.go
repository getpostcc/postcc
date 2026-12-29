package platform

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"
)

func testTumblr(base string) *TumblrAdapter {
	tumblr := NewTumblrAdapter("client", "app-secret", "https://app.example/callback")
	tumblr.apiURL = base
	return tumblr
}

// readTumblrPost returns the post and the files of either request form.
func readTumblrPost(t *testing.T, r *http.Request) (map[string]any, map[string]string) {
	t.Helper()
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return readNetworkJSON(t, r), nil
	}
	post, files := map[string]any{}, map[string]string{}
	form, err := r.MultipartReader()
	if err != nil {
		t.Errorf("form: %v", err)
		return nil, nil
	}
	first := true
	for part, err := form.NextPart(); err == nil; part, err = form.NextPart() {
		data, _ := io.ReadAll(part)
		if part.FormName() == "json" {
			if !first {
				t.Error("Tumblr wants the JSON part first")
			}
			_ = json.Unmarshal(data, &post)
		} else {
			files[part.FormName()] = part.Header.Get("Content-Type") + " " + string(data)
		}
		first = false
	}
	return post, files
}

//nolint:paralleltest // Swaps the package HTTP client.
func TestTumblrPostsBlocksAndFiles(t *testing.T) {
	var post map[string]any
	var files map[string]string
	create := func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		post, files = readTumblrPost(t, r)
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"meta":{"status":201},"response":{"id":"1234567891234567"}}`)
	}
	tumblr := testTumblr(networkTestServer(t, map[string]http.HandlerFunc{
		"GET /user/info":        networkAnswer(http.StatusOK, `{"response":{"user":{"name":"ana","blogs":[{"name":"side","title":"Side"},{"name":"ana","title":"Ana's blog","primary":true,"avatar":[{"url":"https://example.com/a.png"}]}]}}}`),
		"POST /blog/ana/posts":  create,
		"POST /blog/side/posts": create,
	}))

	profile, err := tumblr.GetProfile(t.Context(), "token")
	require.NoError(t, err)
	require.Equal(t, &UserProfile{ID: "ana", Username: "ana", DisplayName: "Ana's blog", AvatarURL: "https://example.com/a.png"}, profile, "the primary blog names the connection")
	options, err := tumblr.ListDestinationOptions(t.Context(), "token", DestinationOptionsInput{})
	require.NoError(t, err)
	require.Equal(t, []DestinationOption{{Value: "side", Label: "Side"}, {Value: "ana", Label: "Ana's blog"}}, options["tumblr_blogs"])

	result, err := tumblr.Publish(t.Context(), "token", "ana", &PublishRequest{
		Title: "🌳 see", Content: "🌳 see https://example.com/x.\n\nSecond", Settings: map[string]any{"title": "News", "tags": "launch, indie dev"},
	})
	require.NoError(t, err)
	require.Equal(t, "ana:1234567891234567", result.ExternalID)
	require.Equal(t, "https://www.tumblr.com/ana/1234567891234567", DeterministicContentURL("tumblr", "", "ana", "", result.ExternalID))
	require.Equal(t, "published", post["state"])
	require.Equal(t, "launch,indie dev", post["tags"])
	require.Equal(t, []any{
		map[string]any{"type": "text", "subtype": "heading1", "text": "News"},
		// Tumblr counts code points: the tree is one, then " see ".
		map[string]any{"type": "text", "text": "🌳 see https://example.com/x.", "formatting": []any{
			map[string]any{"type": "link", "url": "https://example.com/x", "start": float64(6), "end": float64(27)},
		}},
		map[string]any{"type": "text", "text": "Second"},
	}, post["content"])

	result, err = tumblr.PublishWithMedia(t.Context(), "token", "ana", &PublishRequest{
		Title: "Look", Content: "Look", MediaAltTexts: []string{"A cat"}, Settings: map[string]any{"blog": "side", "status": "draft"},
	}, []UploadMediaRequest{{MimeType: "image/png", Filename: "cat.png", Width: 4, Height: 3, Reader: strings.NewReader("pixels")}})
	require.NoError(t, err)
	require.Equal(t, "side:1234567891234567:draft", result.ExternalID)
	require.Empty(t, DeterministicContentURL("tumblr", "", "ana", "", result.ExternalID), "a draft has no public page")
	require.Equal(t, map[string]string{"file-0": "image/png pixels"}, files)
	require.Equal(t, []any{
		map[string]any{"type": "image", "alt_text": "A cat", "media": []any{
			map[string]any{"type": "image/png", "identifier": "file-0", "width": float64(4), "height": float64(3)},
		}},
		// The title taken from the text would show the same line twice.
		map[string]any{"type": "text", "text": "Look"},
	}, post["content"])

	_, err = tumblr.PublishWithMedia(t.Context(), "token", "ana", &PublishRequest{},
		[]UploadMediaRequest{{MimeType: "video/mp4", Filename: "a.mp4", Reader: strings.NewReader("film")}})
	require.NoError(t, err)
	require.Equal(t, []any{map[string]any{"type": "video", "media": map[string]any{"type": "video/mp4", "identifier": "file-0"}}}, post["content"])
}

func TestTumblrRefusesWhatItCannotSend(t *testing.T) {
	t.Parallel()
	tumblr := testTumblr("https://tumblr.invalid")
	for name, req := range map[string]*PublishRequest{
		"needs text or media": {},
		"choose the Tumblr":   {Content: "Hello", Settings: map[string]any{"blog": "../x"}},
		"cannot save a post":  {Content: "Hello", Settings: map[string]any{"status": "scheduled"}},
		"too_many_paragraphs": {Content: strings.Repeat("a\n\n", 1001)},
	} {
		req.SetWriteFence(func(PublishResult) error { t.Error("nothing may be sent"); return nil }, nil)
		_, err := tumblr.Publish(t.Context(), "token", "ana", req)
		require.ErrorContains(t, err, name)
	}
}

func TestTumblrTextBlocksStayWithinItsLimits(t *testing.T) {
	t.Parallel()
	blocks := tumblrTextBlocks(strings.Repeat("字", 5000))
	require.Len(t, blocks, 2)
	require.Len(t, []rune(blocks[0]["text"].(string)), 4096)
	links := 0
	for _, block := range tumblrTextBlocks(strings.Repeat("https://example.com/a\n\n", 150)) {
		marked, _ := block["formatting"].([]map[string]any)
		links += len(marked)
	}
	require.Equal(t, 100, links)
	require.Equal(t, "https://en.wikipedia.org/wiki/Go_(game)", trimURLTail("https://en.wikipedia.org/wiki/Go_(game)."))
	require.Equal(t, "https://example.com", trimURLTail("https://example.com)!"))
}

//nolint:paralleltest // Swaps the package HTTP client.
func TestTumblrReportsRefusalsAndLostAnswers(t *testing.T) {
	networkWriteTest{
		route: "POST /blog/ana/posts",
		publish: func(ctx context.Context, base string, req *PublishRequest) (PublishResult, error) {
			req.Content = "Look"
			return testTumblr(base).PublishWithMedia(ctx, "token", "ana", req,
				[]UploadMediaRequest{{MimeType: "image/png", Filename: "cat.png", Reader: strings.NewReader("pixels")}})
		},
		expired:      `{"meta":{"status":401,"msg":"Unauthorized"},"response":[],"errors":[{"title":"Unauthorized","code":1016,"detail":"Unable to authorize"}]}`,
		limited:      `{"meta":{"status":429,"msg":"Limit Exceeded"},"response":[]}`,
		tooBigStatus: http.StatusBadRequest,
		tooBig:       `{"meta":{"status":400,"msg":"Bad Request"},"response":[],"errors":[{"title":"Bad Request","code":8005,"detail":"This image is too large."}]}`,
		tooBigCode:   "tumblr:media_format",
		afterTimeout: PublishRetryNever,
	}.run(t)
}

func TestTumblrLinksEndWhereTheAddressDoes(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]map[string]any{
		"官网 https://getpostcc.com，欢迎试用":        {"url": "https://getpostcc.com", "start": 3, "end": 24},
		"https://getpostcc.com。":               {"url": "https://getpostcc.com", "start": 0, "end": 21},
		"见https://getpostcc.com/pricing谢谢":     {"url": "https://getpostcc.com/pricing", "start": 1, "end": 30},
		"（https://getpostcc.com）":              {"url": "https://getpostcc.com", "start": 1, "end": 22},
		"„https://münchen.example/straße“":     {"url": "https://münchen.example/straße", "start": 1, "end": 31},
		"см. https://пример.example/страница.": {"url": "https://пример.example/страница", "start": 4, "end": 35},
	} {
		want["type"] = "link"
		require.Equal(t, []map[string]any{want}, tumblrLinks(text, 1), text)
	}
}

// A file that breaks off on our side leaves Tumblr with half a request. That
// has to look like half a request, and like our fault.
//
//nolint:paralleltest // Swaps the package HTTP client.
func TestTumblrFileThatBreaksOffHereIsNotAPost(t *testing.T) {
	torn := func() io.Reader {
		return io.MultiReader(strings.NewReader(strings.Repeat("film", 50_000)), iotest.ErrReader(io.ErrUnexpectedEOF))
	}
	bodies := make(chan error, 2)
	base := networkTestServer(t, map[string]http.HandlerFunc{
		"POST /blog/ana/posts": func(w http.ResponseWriter, r *http.Request) {
			_, err := io.Copy(io.Discard, r.Body)
			bodies <- err
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"response":{"id":"1"}}`)
		},
	})
	writes := 0
	req := &PublishRequest{Content: "Look"}
	req.SetWriteFence(func(PublishResult) error { writes++; return nil }, nil)
	_, err := testTumblr(base).PublishWithMedia(t.Context(), "token", "ana", req,
		[]UploadMediaRequest{{MimeType: "video/mp4", Filename: "a.mp4", Reader: torn()}})
	var local *LocalMediaError
	require.ErrorAs(t, err, &local)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	require.Equal(t, 1, writes)
	require.Error(t, <-bodies, "the request ends early")

	var sent strings.Builder
	form := multipart.NewWriter(&sent)
	require.ErrorAs(t, writeNetworkFormPart(form, "file-0", "a.mp4", "video/mp4", torn()), &local)
	require.NotContains(t, sent.String(), form.Boundary()+"--")

	// A connection the network closes is not a problem with our file.
	reader, writer := io.Pipe()
	require.NoError(t, reader.Close())
	err = writeNetworkFormPart(multipart.NewWriter(writer), "file-0", "a.mp4", "video/mp4", strings.NewReader("film"))
	require.ErrorIs(t, err, io.ErrClosedPipe)
	require.False(t, errors.As(err, &local))
}
