package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// youtubeExtrasFake is YouTube as the extras see it. Each answer is what the
// endpoint says now; uploads counts the videos that were created.
type youtubeExtrasFake struct {
	uploads                              int
	thumbnail, playlist, caption, status youtubeReply
	playlistItems, captionItems          string
	captionInserts, playlistInserts      int
	thumbnailSets                        int
}

// youtubeReply is one answer, or the error that came instead of one.
type youtubeReply struct {
	status int
	body   string
	err    error
	before func()
}

func (r youtubeReply) to(req *http.Request) (*http.Response, error) {
	if r.before != nil {
		r.before()
	}
	if r.err != nil {
		return nil, r.err
	}
	return jsonResponseWithStatus(req, r.status, r.body), nil
}

func answer(status int, body string) youtubeReply { return youtubeReply{status: status, body: body} }

func (f *youtubeExtrasFake) install(t *testing.T) {
	t.Helper()
	original := httpClient
	t.Cleanup(func() { httpClient = original })
	if f.status.status == 0 {
		f.status = answer(http.StatusOK, `{"items":[{"id":"video-1","processingDetails":{"processingStatus":"succeeded"},"status":{"uploadStatus":"processed"}}]}`)
	}
	httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.Method + " " + req.URL.Path {
		case "POST /upload/youtube/v3/videos":
			f.uploads++
			resp := jsonResponse(req, `{}`)
			resp.Header.Set("Location", "https://www.googleapis.com/upload/youtube/v3/videos/session")
			return resp, nil
		case "PUT /upload/youtube/v3/videos/session":
			return jsonResponseWithStatus(req, http.StatusCreated, `{"id":"video-1"}`), nil
		case "POST /upload/youtube/v3/thumbnails/set":
			f.thumbnailSets++
			return f.thumbnail.to(req)
		case "GET /youtube/v3/playlistItems":
			return jsonResponse(req, f.playlistItems), nil
		case "POST /youtube/v3/playlistItems":
			f.playlistInserts++
			return f.playlist.to(req)
		case "GET /youtube/v3/captions":
			return jsonResponse(req, f.captionItems), nil
		case "POST /upload/youtube/v3/captions":
			f.captionInserts++
			return f.caption.to(req)
		case "GET /youtube/v3/videos":
			return f.status.to(req)
		}
		return nil, fmt.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
	})}
}

func youtubeExtrasRequest(leaveOut func(error) bool) UploadMediaRequest {
	return UploadMediaRequest{
		MimeType: "video/mp4", Size: 5, Title: "Launch",
		ThumbnailMimeType: "image/jpeg", ThumbnailSize: 5, ThumbnailReader: strings.NewReader("cover"),
		CaptionMimeType: "text/vtt", CaptionFilename: "en.vtt", CaptionSize: 6, CaptionReader: strings.NewReader("WEBVTT"),
		Settings: map[string]any{"privacy": "private", "category_id": "22", "playlist_id": "list-1", "caption_language": "en"},
		OpenReaderAt: func(offset int64) (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader([]byte("video")[offset:])), nil
		},
		LeaveOutExtra: leaveOut,
	}
}

func always(error) bool { return true }

// The video is on YouTube before its cover, playlist entry and captions are
// sent. Whatever happens to those, the post must not fail, or people publish
// the video again.
func TestAYouTubeVideoStandsWithoutItsExtras(t *testing.T) {
	fake := &youtubeExtrasFake{
		thumbnail: answer(http.StatusForbidden, `{"error":{"errors":[{"domain":"youtube.thumbnail","reason":"forbidden"}]}}`),
		playlist:  answer(http.StatusNotFound, `{"error":{"code":404,"errors":[{"reason":"playlistNotFound"}]}}`),
		caption:   youtubeReply{err: io.ErrUnexpectedEOF},
		status:    answer(http.StatusServiceUnavailable, `{}`),
	}
	fake.install(t)
	var state ResumableMediaUploadState
	checkpoints := 0
	videoID, err := NewYouTubeAdapter("", "", "").UploadMediaResumable(t.Context(), "token", "channel-1", youtubeExtrasRequest(always),
		ResumableMediaUploadState{Status: MediaUploadPending, RetryClassification: MediaRetrySafeResume},
		func(next ResumableMediaUploadState) error { state = next; checkpoints++; return nil })

	require.NoError(t, err)
	require.Equal(t, "video-1", videoID)
	require.Equal(t, 1, fake.uploads)
	require.Len(t, state.Extras, 3)
	require.Equal(t, []string{ExtraThumbnail, ExtraPlaylist, ExtraCaption}, []string{state.Extras[0].Extra, state.Extras[1].Extra, state.Extras[2].Extra})
	var refusal *HTTPError
	require.ErrorAs(t, state.Extras[0].Err, &refusal)
	require.Equal(t, YouTubeThumbnailVerificationCode, refusal.Code)
	require.ErrorAs(t, state.Extras[1].Err, &refusal)
	require.Equal(t, http.StatusNotFound, refusal.StatusCode)
	require.ErrorIs(t, state.Extras[2].Err, io.ErrUnexpectedEOF)

	// A worker that takes over goes on from the checkpoint: nothing is tried
	// again on this path, and the video least of all.
	again, err := NewYouTubeAdapter("", "", "").UploadMediaResumable(t.Context(), "token", "channel-1", youtubeExtrasRequest(always), state,
		func(ResumableMediaUploadState) error { return nil })
	require.NoError(t, err)
	require.Equal(t, "video-1", again)
	require.Equal(t, []int{1, 1, 1, 1}, []int{fake.uploads, fake.thumbnailSets, fake.playlistInserts, fake.captionInserts})
}

// YouTube takes the cover of a Short only once it has processed the video. A
// Short that takes long is out all the same, and gets its cover later.
func TestAShortStillProcessingGetsItsCoverLater(t *testing.T) {
	interval, polls := youtubeShortsThumbnailPollInterval, youtubeShortsThumbnailMaxPolls
	t.Cleanup(func() { youtubeShortsThumbnailPollInterval, youtubeShortsThumbnailMaxPolls = interval, polls })
	youtubeShortsThumbnailPollInterval, youtubeShortsThumbnailMaxPolls = 0, 2
	short := func(leaveOut func(error) bool) UploadMediaRequest {
		req := youtubeExtrasRequest(leaveOut)
		req.OutputProfile, req.CaptionReader = "youtube.short", nil
		delete(req.Settings, "playlist_id")
		return req
	}
	fake := &youtubeExtrasFake{
		thumbnail: answer(http.StatusOK, `{"items":[{}]}`),
		status:    answer(http.StatusOK, `{"items":[{"id":"video-1","status":{"uploadStatus":"uploaded"},"processingDetails":{"processingStatus":"processing"}}]}`),
	}
	fake.install(t)
	youtube := NewYouTubeAdapter("", "", "")
	var state ResumableMediaUploadState
	videoID, err := youtube.UploadMediaResumable(t.Context(), "token", "channel-1", short(always),
		ResumableMediaUploadState{Status: MediaUploadPending, RetryClassification: MediaRetrySafeResume},
		func(next ResumableMediaUploadState) error { state = next; return nil })
	require.NoError(t, err)
	require.Equal(t, "video-1", videoID)
	require.Len(t, state.Extras, 1)
	require.Equal(t, ExtraThumbnail, state.Extras[0].Extra)
	classification, _ := MediaRetryClassificationForError(state.Extras[0].Err)
	require.Equal(t, MediaRetrySafeResume, classification, "waiting is all it takes")

	require.Error(t, youtube.AddExtra(t.Context(), "token", "video-1", ExtraThumbnail, short(nil)))
	require.Equal(t, []int{1, 0}, []int{fake.uploads, fake.thumbnailSets}, "still processing")

	fake.status = answer(http.StatusOK, `{"items":[{"id":"video-1","status":{"uploadStatus":"processed"},"processingDetails":{"processingStatus":"succeeded"}}]}`)
	require.NoError(t, youtube.AddExtra(t.Context(), "token", "video-1", ExtraThumbnail, short(nil)))
	require.Equal(t, []int{1, 1}, []int{fake.uploads, fake.thumbnailSets})
}

func TestAYouTubeUploadStopsWhereTheVideoItselfIsInDoubt(t *testing.T) {
	refused := answer(http.StatusForbidden, `{"error":{"errors":[{"reason":"forbidden"}]}}`)
	upload := func(t *testing.T, ctx context.Context, fake *youtubeExtrasFake, req UploadMediaRequest) error {
		t.Helper()
		fake.install(t)
		_, err := NewYouTubeAdapter("", "", "").UploadMediaResumable(ctx, "token", "channel-1", req,
			ResumableMediaUploadState{ProviderMediaID: "video-1", TotalBytes: 5}, func(ResumableMediaUploadState) error { return nil })
		return err
	}
	accepted := answer(http.StatusOK, `{}`)

	t.Run("YouTube gave up on the video", func(t *testing.T) {
		err := upload(t, t.Context(), &youtubeExtrasFake{
			thumbnail: refused, playlist: refused, caption: refused, playlistItems: `{}`, captionItems: `{}`,
			status: answer(http.StatusOK, `{"items":[{"id":"video-1","status":{"uploadStatus":"rejected","rejectionReason":"duplicate"}}]}`),
		}, youtubeExtrasRequest(always))
		classification, _ := MediaRetryClassificationForError(err)
		require.Equal(t, MediaRetryTerminal, classification)
	})
	t.Run("the worker no longer owns the post", func(t *testing.T) {
		req := youtubeExtrasRequest(always)
		lost := errors.New("lease lost")
		req.BeforeWrite = func(context.Context) error { return lost }
		fake := &youtubeExtrasFake{thumbnail: accepted}
		require.ErrorIs(t, upload(t, t.Context(), fake, req), lost)
		require.Zero(t, fake.thumbnailSets)
	})
	t.Run("the worker is stopping", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		err := upload(t, ctx, &youtubeExtrasFake{thumbnail: youtubeReply{err: context.Canceled, before: cancel}}, youtubeExtrasRequest(always))
		require.ErrorIs(t, err, context.Canceled)
	})
	t.Run("a new access token may be all it takes", func(t *testing.T) {
		err := upload(t, t.Context(), &youtubeExtrasFake{thumbnail: refused}, youtubeExtrasRequest(func(error) bool { return false }))
		var answer *HTTPError
		require.ErrorAs(t, err, &answer)
	})
}

// Adding later looks first, so that an answer that was lost adds nothing twice.
// It has no way to send the video.
func TestYouTubeTakesAnExtraLaterOnce(t *testing.T) {
	accepted := answer(http.StatusOK, `{"items":[{}]}`)
	fake := &youtubeExtrasFake{thumbnail: accepted, playlist: accepted, caption: accepted, playlistItems: `{"items":[]}`, captionItems: `{"items":[]}`}
	fake.install(t)
	var youtube ExtrasAdder = NewYouTubeAdapter("", "", "")
	for _, extra := range []string{ExtraThumbnail, ExtraPlaylist, ExtraCaption} {
		require.NoError(t, youtube.AddExtra(t.Context(), "token", "video-1", extra, youtubeExtrasRequest(nil)))
	}
	require.Equal(t, []int{0, 1, 1, 1}, []int{fake.uploads, fake.thumbnailSets, fake.playlistInserts, fake.captionInserts})

	fake.playlistItems = `{"items":[{"id":"entry"}]}`
	fake.captionItems = `{"items":[{"snippet":{"language":"en","name":"en.vtt"}}]}`
	require.NoError(t, youtube.AddExtra(t.Context(), "token", "video-1", ExtraPlaylist, youtubeExtrasRequest(nil)))
	require.NoError(t, youtube.AddExtra(t.Context(), "token", "video-1", ExtraCaption, youtubeExtrasRequest(nil)))
	require.Equal(t, []int{0, 1, 1}, []int{fake.uploads, fake.playlistInserts, fake.captionInserts}, "what is there is not added again")

	require.Error(t, youtube.AddExtra(t.Context(), "token", "video-1", "video", youtubeExtrasRequest(nil)))
	require.Error(t, youtube.AddExtra(t.Context(), "token", "../videos", ExtraThumbnail, youtubeExtrasRequest(nil)))
	require.Zero(t, fake.uploads)
}

// Google answers 403 both when requests come too fast and when the quota of
// the day is used up. Only the first passes within minutes.
func TestYouTubeTellsAShortLimitFromTheQuotaOfTheDay(t *testing.T) {
	for _, tc := range []struct {
		status         int
		domain, reason string
		wantStatus     int
		wantCode       string
	}{
		{http.StatusForbidden, "usageLimits", "rateLimitExceeded", http.StatusTooManyRequests, "403"},
		{http.StatusForbidden, "usageLimits", "userRateLimitExceeded", http.StatusTooManyRequests, "403"},
		{http.StatusTooManyRequests, "youtube.thumbnail", "uploadRateLimitExceeded", http.StatusTooManyRequests, "429"},
		{http.StatusForbidden, "youtube.quota", "quotaExceeded", http.StatusForbidden, YouTubeDailyQuotaCode},
		{http.StatusForbidden, "youtube.thumbnail", "forbidden", http.StatusForbidden, YouTubeThumbnailVerificationCode},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			refusal := answer(tc.status, fmt.Sprintf(`{"error":{"code":%d,"errors":[{"domain":%q,"reason":%q}]}}`, tc.status, tc.domain, tc.reason))
			(&youtubeExtrasFake{thumbnail: refusal}).install(t)
			err := NewYouTubeAdapter("", "", "").AddExtra(t.Context(), "token", "video-1", ExtraThumbnail, youtubeExtrasRequest(nil))
			var answer *HTTPError
			require.ErrorAs(t, err, &answer)
			require.Equal(t, tc.wantStatus, answer.StatusCode)
			require.Equal(t, tc.wantCode, answer.Code)
		})
	}
}
