package platform

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
)

// YouTube counts what an app asks for in units, and gives it a number of them
// a day. Every request of this process passes here, whichever feature sends
// it, so what is counted does not depend on that feature remembering to.

var youTubeQuotaCounter atomic.Pointer[func(ctx context.Context, units int)]

// CountYouTubeQuota gives count the cost of each request YouTube answered.
// Call it once at startup.
func CountYouTubeQuota(count func(ctx context.Context, units int)) {
	youTubeQuotaCounter.Store(&count)
}

type youTubeQuotaTransport struct{ http.RoundTripper }

func (t youTubeQuotaTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := t.RoundTripper.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	if count := youTubeQuotaCounter.Load(); count != nil && *count != nil {
		if units := youTubeQuotaUnits(request.Method, request.URL); units > 0 {
			(*count)(request.Context(), units)
		}
	}
	return response, nil
}

// youTubeQuotaUnits is Google's price list, for what PostCC asks for.
// https://developers.google.com/youtube/v3/determine_quota_cost
func youTubeQuotaUnits(method string, target *url.URL) int {
	path, found := strings.CutPrefix(strings.TrimPrefix(target.Path, "/upload"), "/youtube/v3/")
	if !found || target.Host != "www.googleapis.com" {
		return 0
	}
	resource, _, _ := strings.Cut(path, "/")
	switch {
	case resource == "search", resource == "videos" && strings.HasPrefix(target.Path, "/upload/"):
		// Searching and uploading a video have daily limits of their own.
		return 0
	case resource == "captions" && method == http.MethodPost:
		return 400
	case resource == "captions" && method == http.MethodPut:
		return 450
	case resource == "captions", method != http.MethodGet:
		return 50
	default:
		return 1
	}
}
