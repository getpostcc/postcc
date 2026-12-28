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

func TestYouTubeQuotaUnitsFollowGooglesPriceList(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		method, target string
		units          int
	}{
		{http.MethodGet, youtubeAPIBaseURL + "/videos?part=status&id=1", 1},
		{http.MethodGet, youtubeAPIBaseURL + "/commentThreads?videoId=1", 1},
		{http.MethodPost, youtubeAPIBaseURL + "/comments?part=snippet", 50},
		{http.MethodPost, youtubeAPIBaseURL + "/comments/setModerationStatus?id=1", 50},
		{http.MethodDelete, youtubeAPIBaseURL + "/comments?id=1", 50},
		{http.MethodPost, youtubeAPIBaseURL + "/playlistItems?part=snippet", 50},
		{http.MethodPost, youtubeUploadBaseURL + "/thumbnails/set?videoId=1", 50},
		{http.MethodGet, youtubeAPIBaseURL + "/captions?videoId=1", 50},
		{http.MethodPost, youtubeUploadBaseURL + "/captions?part=snippet", 400},
		// Uploading has a daily limit of its own, and so does searching.
		{http.MethodPost, youtubeUploadBaseURL + "/videos?uploadType=resumable", 0},
		{http.MethodPut, youtubeUploadBaseURL + "/videos?upload_id=1", 0},
		{http.MethodGet, youtubeAPIBaseURL + "/search?q=1", 0},
		{http.MethodGet, youtubeAnalyticsAPIBaseURL + "/reports", 0},
		{http.MethodGet, googleUserInfoURL, 0},
		{http.MethodPost, "https://graph.facebook.com/youtube/v3/comments", 0},
	} {
		target, err := url.Parse(test.target)
		require.NoError(t, err)
		require.Equal(t, test.units, youTubeQuotaUnits(test.method, target), "%s %s", test.method, test.target)
	}
}

func TestEveryAnsweredYouTubeRequestIsCounted(t *testing.T) {
	used := 0
	CountYouTubeQuota(func(_ context.Context, units int) { used += units })
	t.Cleanup(func() { CountYouTubeQuota(nil) })
	status := http.StatusOK
	client := &http.Client{Transport: youTubeQuotaTransport{roundTripFunc(func(*http.Request) (*http.Response, error) {
		if status == 0 {
			return nil, io.ErrUnexpectedEOF
		}
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})}}
	ask := func(method, target string) {
		_, _ = doYouTubeRequestWithClient(t.Context(), client, method, target, nil, nil)
	}

	ask(http.MethodPost, youtubeUploadBaseURL+"/captions?part=snippet")
	require.Equal(t, 400, used)
	status = http.StatusForbidden
	ask(http.MethodGet, youtubeAPIBaseURL+"/videos?id=1")
	require.Equal(t, 401, used, "Google counts what it refuses as well")
	status = 0
	ask(http.MethodPost, youtubeAPIBaseURL+"/comments?part=snippet")
	require.Equal(t, 401, used, "a request that never arrived costs nothing")

	_, counted := newDefaultHTTPClient().Transport.(youTubeQuotaTransport)
	require.True(t, counted, "every platform request goes through the counter")
}
