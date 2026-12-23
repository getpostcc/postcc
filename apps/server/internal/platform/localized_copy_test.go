package platform

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/openpost/backend/internal/providerlimits"
	"github.com/stretchr/testify/require"
)

// uploadYouTubeForMetadata runs one resumable upload against a fake YouTube
// and returns the insert request's part list and JSON metadata.
func uploadYouTubeForMetadata(t *testing.T, settings map[string]interface{}) (string, map[string]any, error) {
	t.Helper()
	originalClient := httpClient
	t.Cleanup(func() { httpClient = originalClient })

	videoBytes := []byte("video-bytes")
	var parts string
	var metadata map[string]any
	inserts := 0
	httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch {
		case req.Method == http.MethodPost && req.URL.Path == "/upload/youtube/v3/videos":
			inserts++
			parts = req.URL.Query().Get("part")
			body, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(body, &metadata))
			resp := jsonResponse(req, `{}`)
			resp.Header.Set("Location", "https://www.googleapis.com/upload/youtube/v3/videos/session")
			return resp, nil
		case req.Method == http.MethodPut && req.URL.Path == "/upload/youtube/v3/videos/session":
			return jsonResponseWithStatus(req, http.StatusCreated, `{"id":"youtube-video-1"}`), nil
		case req.Method == http.MethodGet && req.URL.Path == "/youtube/v3/videos":
			return jsonResponse(req, `{"items":[{"id":"youtube-video-1","processingDetails":{"processingStatus":"succeeded"},"status":{"uploadStatus":"processed"}}]}`), nil
		default:
			t.Fatalf("unexpected request %s %s", req.Method, req.URL.String())
			return nil, nil
		}
	})}

	base := map[string]interface{}{"privacy": "private", "category_id": "20"}
	for key, value := range settings {
		base[key] = value
	}
	state := ResumableMediaUploadState{TotalBytes: int64(len(videoBytes)), Status: MediaUploadPending, RetryClassification: MediaRetrySafeResume}
	_, err := NewYouTubeAdapter("client-id", "client-secret", "https://app.example/callback").UploadMediaResumable(
		t.Context(), "access-token", "channel-1",
		UploadMediaRequest{
			MimeType:    "video/mp4",
			Size:        int64(len(videoBytes)),
			Title:       "Candy House launch trailer",
			Description: "Match candy and decorate the house.",
			Settings:    base,
			OpenReaderAt: func(offset int64) (io.ReadCloser, error) {
				return io.NopCloser(bytes.NewReader(videoBytes[offset:])), nil
			},
		},
		state,
		func(next ResumableMediaUploadState) error { state = next; return nil },
	)
	if err == nil {
		require.Equal(t, 1, inserts, "the video must be inserted once")
	} else {
		require.Zero(t, inserts, "a rejected upload must not reach YouTube")
	}
	return parts, metadata, err
}

func TestYouTubeUploadSendsTheMainLanguageLinkAndOtherLanguages(t *testing.T) {
	parts, metadata, err := uploadYouTubeForMetadata(t, map[string]interface{}{
		"default_language": "en",
		"cta_link":         "https://play.google.com/store/apps/details?id=com.example.candy",
		"localizations":    `[{"language":"zh-Hans","title":"糖果屋 上线预告","description":"消除糖果，装扮小屋。","link":"https://apps.apple.com/cn/app/id1"}]`,
	})
	require.NoError(t, err)
	require.Equal(t, "snippet,status,paidProductPlacementDetails,localizations", parts)

	snippet := metadata["snippet"].(map[string]any)
	require.Equal(t, "Candy House launch trailer", snippet["title"])
	require.Equal(t, "en", snippet["defaultLanguage"])
	require.Equal(t, "Match candy and decorate the house.\n\nhttps://play.google.com/store/apps/details?id=com.example.candy", snippet["description"])
	require.Equal(t, map[string]any{
		"zh-Hans": map[string]any{
			"title":       "糖果屋 上线预告",
			"description": "消除糖果，装扮小屋。\n\nhttps://apps.apple.com/cn/app/id1",
		},
	}, metadata["localizations"])
}

func TestYouTubeUploadWithoutLocalizedCopyKeepsTheOriginalRequest(t *testing.T) {
	parts, metadata, err := uploadYouTubeForMetadata(t, nil)
	require.NoError(t, err)
	require.Equal(t, "snippet,status,paidProductPlacementDetails", parts)
	snippet := metadata["snippet"].(map[string]any)
	require.Equal(t, "Match candy and decorate the house.", snippet["description"])
	require.NotContains(t, snippet, "defaultLanguage")
	require.NotContains(t, metadata, "localizations")
}

func TestYouTubeUploadRejectsUnusableLocalizationsBeforeProviderIO(t *testing.T) {
	for name, settings := range map[string]map[string]interface{}{
		"missing main language": {"localizations": `[{"language":"zh-Hans","title":"标题"}]`},
		"repeats main language": {"default_language": "en", "localizations": `[{"language":"EN","title":"Title"}]`},
		"listed twice":          {"default_language": "en", "localizations": `[{"language":"ja","title":"一"},{"language":"ja","title":"二"}]`},
		"missing title":         {"default_language": "en", "localizations": `[{"language":"ja","description":"説明"}]`},
		"title too long":        {"default_language": "en", "localizations": `[{"language":"ja","title":"` + strings.Repeat("あ", 101) + `"}]`},
		"angle bracket":         {"default_language": "en", "localizations": `[{"language":"ja","title":"<b>"}]`},
		"description too long":  {"default_language": "en", "localizations": `[{"language":"ja","title":"題","description":"` + strings.Repeat("a", 5001) + `"}]`},
		"link pushes over":      {"default_language": "en", "localizations": `[{"language":"ja","title":"題","description":"` + strings.Repeat("a", 4990) + `","link":"https://example.com/app"}]`},
		"bad link":              {"default_language": "en", "localizations": `[{"language":"ja","title":"題","link":"example.com"}]`},
		"bad language":          {"default_language": "en", "localizations": `[{"language":"japanese","title":"題"}]`},
		"not a list":            {"default_language": "en", "localizations": `{"ja":{"title":"題"}}`},
		"main link pushes over": {"cta_link": "https://example.com/" + strings.Repeat("a", 4990)},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := uploadYouTubeForMetadata(t, settings)
			require.Error(t, err)
		})
	}
}

func publishTikTokForCaption(t *testing.T, content string, settings map[string]interface{}) string {
	t.Helper()
	originalClient := httpClient
	t.Cleanup(func() { httpClient = originalClient })
	createdAt := time.Now().UTC().Add(-time.Minute).Unix()
	caption := ""
	httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.String() {
		case tiktokCreatorInfoURL:
			return jsonResponse(req, `{"data":{"privacy_level_options":["PUBLIC_TO_EVERYONE"]},"error":{"code":"ok"}}`), nil
		case tiktokVideoInitURL:
			var payload struct {
				PostInfo struct {
					Title string `json:"title"`
				} `json:"post_info"`
			}
			require.NoError(t, json.NewDecoder(req.Body).Decode(&payload))
			caption = payload.PostInfo.Title
			return jsonResponse(req, `{"data":{"publish_id":"publish-1"},"error":{"code":"ok"}}`), nil
		case tiktokPublishStatusURL:
			// TikTok spells this response field this way.
			return jsonResponse(req, `{"data":{"status":"PUBLISH_COMPLETE","publicaly_available_post_id":["7511111111111111111"]},"error":{"code":"ok"}}`), nil //nolint:misspell
		case tiktokVideoListURL:
			return jsonResponse(req, `{"data":{"videos":[{"id":"7511111111111111111","create_time":`+jsonNumber(createdAt)+`,"video_description":"x"}]},"error":{"code":"ok"}}`), nil
		default:
			t.Fatalf("unexpected request %s %s", req.Method, req.URL.String())
			return nil, nil
		}
	})}
	merged := map[string]interface{}{"content_posting_method": "DIRECT_POST", "privacy_level": "PUBLIC_TO_EVERYONE"}
	for key, value := range settings {
		merged[key] = value
	}
	request := &PublishRequest{
		Content: content, PlatformMediaIDs: []string{"https://media.example/video.mp4"},
		Media:    []MediaItem{{ID: "media-1", MimeType: "video/mp4"}},
		Settings: merged,
	}
	request.SetWriteFence(func(PublishResult) error { return nil }, func(PublishResult) error { return nil })
	_, err := NewTikTokAdapter("key", "secret", "https://app.example/callback").Publish(t.Context(), "access", "open-1", request)
	require.NoError(t, err)
	return caption
}

func jsonNumber(value int64) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func TestTikTokDirectPostAppendsTheLinkToTheCaption(t *testing.T) {
	caption := publishTikTokForCaption(t, "New trailer is here #candyhouse", map[string]interface{}{
		"cta_link": "https://example.com/candy",
		// TikTok publishes one caption: other languages are stored, never sent.
		"default_language": "en",
		"localizations":    `[{"language":"zh-Hans","description":"新预告来了"}]`,
	})
	require.Equal(t, "New trailer is here #candyhouse\n\nhttps://example.com/candy", caption)
}

func TestTikTokDirectPostWithoutALinkSendsTheCaptionUnchanged(t *testing.T) {
	require.Equal(t, "New trailer is here", publishTikTokForCaption(t, " New trailer is here ", nil))
}

func TestTikTokCaptionOverTheLimitIsShortenedAroundTheWholeLink(t *testing.T) {
	link := "https://example.com/candy"
	caption := publishTikTokForCaption(t, strings.Repeat("a", providerlimits.TikTokCaptionMaxUTF16), map[string]interface{}{"cta_link": link})
	require.True(t, strings.HasSuffix(caption, "\n\n"+link), "the link must survive truncation")
	require.Equal(t, providerlimits.TikTokCaptionMaxUTF16, providerlimits.UTF16Length(caption))
}
