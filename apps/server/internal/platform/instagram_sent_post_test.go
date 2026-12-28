package platform

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	instagramBlockedBody   = `{"error":{"code":4,"error_subcode":2207051,"message":"Application request limit reached"}}`
	instagramRefusedBody   = `{"error":{"code":100,"message":"Invalid parameter"}}`
	instagramFailedBody    = `{"id":"container-1","status":"Error: Media upload has failed","status_code":"ERROR"}`
	instagramFinishedBody  = `{"id":"container-1","status_code":"FINISHED"}`
	instagramFinalStage    = "ig1:f:container-1"
	instagramSentStage     = "ig1:p:container-1"
	instagramStorySentRefs = "ig1:t:1:story-1:container-2"
)

// instagramSentGraph answers for an account whose post may be out although
// Meta says otherwise. It counts every media_publish.
type instagramSentGraph struct {
	container string
	publish   string
	media     []string // one answer per lookup, the last one repeats
	stories   string
	published int
	lookups   int
}

func (g *instagramSentGraph) install(t *testing.T) {
	t.Helper()
	t.Setenv("META_GRAPH_API_VERSION", "v25.0")
	client, wait := httpClient, instagramBlockedPublishWait
	t.Cleanup(func() { httpClient, instagramBlockedPublishWait = client, wait })
	instagramBlockedPublishWait = time.Millisecond
	httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch key := req.Method + " " + req.URL.Path; {
		case strings.HasPrefix(key, "GET /v25.0/container-"):
			return jsonResponse(req, g.container), nil
		case key == "POST /v25.0/ig-1/media_publish":
			g.published++
			if g.publish == instagramBlockedBody {
				return jsonResponseWithStatus(req, http.StatusForbidden, g.publish), nil
			}
			return jsonResponseWithStatus(req, http.StatusBadRequest, g.publish), nil
		case key == "GET /v25.0/ig-1/media":
			g.lookups++
			return jsonResponse(req, `{"data":[`+g.media[min(g.lookups, len(g.media))-1]+`]}`), nil
		case key == "GET /v25.0/ig-1/stories":
			g.lookups++
			return jsonResponse(req, `{"data":[`+g.stories+`]}`), nil
		default:
			t.Errorf("unexpected request %s", key)
			return jsonResponseWithStatus(req, http.StatusNotFound, `{}`), nil
		}
	})}
}

func instagramSentItem(id, caption, mediaType string, at time.Time) string {
	return `{"id":"` + id + `","caption":"` + caption + `","media_type":"` + mediaType + `","timestamp":"` + at.UTC().Format(instagramTimestampLayout) + `"}`
}

func instagramLaunchRequest(startedAt time.Time) *PublishRequest {
	return &PublishRequest{
		Content:            "Launch image",
		PlatformMediaIDs:   []string{"https://media.example/image.jpg"},
		Media:              []MediaItem{{ID: "media-1", MimeType: "image/jpeg"}},
		OperationStartedAt: startedAt,
	}
}

func instagramStoriesRequest(startedAt time.Time) *PublishRequest {
	return &PublishRequest{
		Profile:            "story",
		PlatformMediaIDs:   []string{"https://media.example/1.jpg", "https://media.example/2.mp4"},
		Media:              []MediaItem{{ID: "media-1", MimeType: "image/jpeg"}, {ID: "media-2", MimeType: "video/mp4"}},
		OperationStartedAt: startedAt,
	}
}

// The container failed after media_publish was sent. The post counts as out
// only when it is certain which one it is.
func TestInstagramLooksForThePostBeforeItReportsAFailedContainer(t *testing.T) {
	started := time.Now().Add(-15 * time.Minute)
	live := instagramSentItem("live-1", "Launch image", "IMAGE", started.Add(time.Minute))
	for _, tc := range []struct {
		name  string
		media string
		want  string
	}{
		{"the post is out", live + "," + instagramSentItem("other", "Another post", "IMAGE", started.Add(time.Minute)), "live-1"},
		{"an older post with the same words does not hide it", live + "," + instagramSentItem("old", "Launch image", "IMAGE", started.Add(-3*time.Hour)), "live-1"},
		{"only the older post with the same words is there", instagramSentItem("old", "Launch image", "IMAGE", started.Add(-3*time.Hour)), ""},
		{"two that match are not guessed between", live + "," + instagramSentItem("live-2", "Launch image", "IMAGE", started.Add(2*time.Minute)), ""},
		{"the same words on another kind of post", instagramSentItem("reel", "Launch image", "VIDEO", started.Add(time.Minute)), ""},
		{"nothing is out", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			graph := &instagramSentGraph{container: instagramFailedBody, media: []string{tc.media}}
			graph.install(t)

			result, err := NewInstagramAdapter("", "", "").ResumePublish(t.Context(), "page-token", "ig-1", instagramLaunchRequest(started), instagramSentStage)

			require.Zero(t, graph.published, "looking never sends")
			require.Equal(t, tc.want, result.ExternalID)
			if tc.want == "" {
				require.Error(t, err)
				require.Equal(t, PublishSubmissionRejected, result.SubmissionState)
				require.Equal(t, PublishRetryNever, result.RetrySafety)
				return
			}
			require.NoError(t, err)
			require.Equal(t, PublishSubmissionAccepted, result.SubmissionState)
			require.Equal(t, instagramSentStage, result.ProviderReference)
		})
	}
}

func TestInstagramDoesNotLookForAPostItNeverSent(t *testing.T) {
	graph := &instagramSentGraph{container: instagramFailedBody, media: []string{instagramSentItem("live-1", "Launch image", "IMAGE", time.Now())}}
	graph.install(t)

	result, err := NewInstagramAdapter("", "", "").ResumePublish(t.Context(), "page-token", "ig-1", instagramLaunchRequest(time.Now()), instagramFinalStage)

	require.Error(t, err)
	require.Equal(t, PublishSubmissionRejected, result.SubmissionState)
	require.Zero(t, graph.lookups)
}

// Without words only the time tells posts apart, so it is trusted for minutes.
func TestInstagramPostWithoutWordsIsFoundOnlyRightAway(t *testing.T) {
	for _, tc := range []struct {
		name string
		ago  time.Duration
		want string
	}{
		{"minutes later", 5 * time.Minute, "live-1"},
		{"an hour later", time.Hour, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			started := time.Now().Add(-tc.ago)
			graph := &instagramSentGraph{container: instagramFailedBody, media: []string{instagramSentItem("live-1", "", "IMAGE", started.Add(time.Minute))}}
			graph.install(t)
			request := instagramLaunchRequest(started)
			request.Content = ""

			result, _ := NewInstagramAdapter("", "", "").ResumePublish(t.Context(), "page-token", "ig-1", request, instagramSentStage)

			require.Equal(t, tc.want, result.ExternalID)
		})
	}
}

// Meta answers "blocked" for posts that went live as well.
func TestInstagramFindsThePostBehindARefusal(t *testing.T) {
	now := time.Now()
	live := instagramSentItem("live-1", "Launch image", "IMAGE", now)
	for _, tc := range []struct {
		name    string
		answer  string
		media   []string
		want    string
		state   PublishSubmissionState
		lookups int
	}{
		{"blocked, and out a moment later", instagramBlockedBody, []string{"", live}, "live-1", PublishSubmissionAccepted, 2},
		{"blocked, and not out", instagramBlockedBody, []string{""}, "", PublishSubmissionPending, instagramBlockedPublishChecks},
		{"refused, but out", instagramRefusedBody, []string{live}, "live-1", PublishSubmissionAccepted, 1},
		{"refused, and not out", instagramRefusedBody, []string{""}, "", PublishSubmissionRejected, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			graph := &instagramSentGraph{container: instagramFinishedBody, publish: tc.answer, media: tc.media}
			graph.install(t)

			result, err := NewInstagramAdapter("", "", "").ResumePublish(t.Context(), "page-token", "ig-1", instagramLaunchRequest(now), instagramFinalStage)

			require.Equal(t, 1, graph.published, "it is sent once")
			require.Equal(t, tc.lookups, graph.lookups)
			require.Equal(t, tc.want, result.ExternalID)
			require.Equal(t, tc.state, result.SubmissionState)
			require.Equal(t, tc.want == "", err != nil)
		})
	}
}

// After a "blocked" answer the container can stay as it was while the post is
// out. A later check finds it, and never sends it again.
func TestInstagramLaterCheckFindsThePostOfAnUnchangedContainer(t *testing.T) {
	started := time.Now().Add(-20 * time.Minute)
	graph := &instagramSentGraph{container: instagramFinishedBody, media: []string{"", instagramSentItem("live-1", "Launch image", "IMAGE", started.Add(time.Minute))}}
	graph.install(t)
	adapter := NewInstagramAdapter("", "", "")

	result, err := adapter.ResumePublish(t.Context(), "page-token", "ig-1", instagramLaunchRequest(started), instagramSentStage)
	require.NoError(t, err)
	require.Equal(t, PublishSubmissionPending, result.SubmissionState)

	result, err = adapter.ResumePublish(t.Context(), "page-token", "ig-1", instagramLaunchRequest(started), result.ProviderReference)
	require.NoError(t, err)
	require.Equal(t, PublishSubmissionAccepted, result.SubmissionState)
	require.Equal(t, "live-1", result.ExternalID)
	require.Zero(t, graph.published)
}

func TestInstagramLooksForAStoryBeforeItReportsAFailure(t *testing.T) {
	started := time.Now().Add(-time.Minute)
	first := instagramSentItem("story-1", "", "IMAGE", started.Add(10*time.Second))
	second := instagramSentItem("story-2", "", "VIDEO", started.Add(30*time.Second))
	for _, tc := range []struct {
		name      string
		reference string
		stories   string
		want      string
	}{
		{"the second Story is out", instagramStorySentRefs, second + "," + first, "story-1,story-2"},
		{"only the first Story is out", instagramStorySentRefs, first, ""},
		{"an earlier Story is out under an unknown ID", "ig1:t:1:" + instagramUnknownPublishedIDPrefix + "container-1:container-2", second, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			graph := &instagramSentGraph{container: instagramFailedBody, stories: tc.stories}
			graph.install(t)

			result, err := NewInstagramAdapter("", "", "").ResumePublish(t.Context(), "page-token", "ig-1", instagramStoriesRequest(started), tc.reference)

			require.Zero(t, graph.published)
			require.Equal(t, tc.want, result.ExternalID)
			require.Equal(t, tc.want == "", err != nil)
		})
	}
}

// A lookup Meta does not answer changes nothing about the failure.
func TestInstagramKeepsItsFailureWhenTheLookupFails(t *testing.T) {
	t.Setenv("META_GRAPH_API_VERSION", "v25.0")
	client := httpClient
	t.Cleanup(func() { httpClient = client })
	httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/media") {
			recorder := httptest.NewRecorder()
			recorder.WriteHeader(http.StatusInternalServerError)
			return recorder.Result(), nil
		}
		return jsonResponse(req, instagramFailedBody), nil
	})}

	result, err := NewInstagramAdapter("", "", "").ResumePublish(t.Context(), "page-token", "ig-1", instagramLaunchRequest(time.Now()), instagramSentStage)

	var failure *HTTPError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, "instagram_processing_error", failure.Code)
	require.Equal(t, PublishSubmissionRejected, result.SubmissionState)
}

// An account can get two posts that look the same. What is found counts for
// this one only if no other post of ours made it, or may have made it.
func TestInstagramDoesNotTakeThePostOfAnotherPublication(t *testing.T) {
	const words = "Launch image"
	now := time.Now()
	started := now.Add(-5 * time.Minute)
	theirs := instagramSentItem("theirs", words, "IMAGE", now.Add(-2*time.Second))
	ours := instagramSentItem("ours", words, "IMAGE", now.Add(-time.Second))
	story := instagramSentItem("theirs", "", "VIDEO", now.Add(-time.Minute))
	failed := instagramSentGraph{container: instagramFailedBody, media: []string{theirs}}
	refused := instagramSentGraph{container: instagramFinishedBody, publish: instagramRefusedBody, media: []string{theirs}}
	blocked := instagramSentGraph{container: instagramFinishedBody, publish: instagramBlockedBody, media: []string{theirs}}
	stories := instagramSentGraph{container: instagramFailedBody, stories: story}
	live := OtherWrite{State: PublishSubmissionAccepted, ProviderReference: "ig1:p:container-9", ExternalID: "theirs", SameWords: true, UpdatedAt: now}
	with := func(change func(*OtherWrite)) OtherWrite {
		other := live
		change(&other)
		return other
	}
	open := with(func(o *OtherWrite) { o.State, o.ExternalID = PublishSubmissionPending, "" })
	const rejected, pending, accepted = PublishSubmissionRejected, PublishSubmissionPending, PublishSubmissionAccepted
	for _, tc := range []struct {
		name  string
		graph instagramSentGraph
		stage string
		other OtherWrite
		state PublishSubmissionState
		want  string
	}{
		{"refused, and the other is out", refused, instagramFinalStage, live, rejected, ""},
		{"blocked, and the other is out", blocked, instagramFinalStage, live, pending, ""},
		{"the container failed, and the other is out", failed, instagramSentStage, live, rejected, ""},
		{"both are out", instagramSentGraph{container: instagramFailedBody, media: []string{ours + "," + theirs}}, instagramSentStage, live, accepted, "ours"},

		{"refused, and the other is unsure", refused, instagramFinalStage, open, pending, ""},
		{"blocked, and the other is unsure", blocked, instagramFinalStage, open, pending, ""},
		{"the container failed, and the other is unsure", failed, instagramSentStage, open, pending, ""},
		{"two are there, and the other is unsure", instagramSentGraph{container: instagramFailedBody, media: []string{ours + "," + theirs}}, instagramSentStage, open, pending, ""},
		{"the other is out, but nobody knows its ID", failed, instagramSentStage, with(func(o *OtherWrite) { o.ExternalID = "" }), pending, ""},
		{"the other was refused meanwhile", failed, instagramSentStage, with(func(o *OtherWrite) { o.State, o.ExternalID = rejected, "" }), pending, ""},

		{"the other was refused before this one began", failed, instagramSentStage, with(func(o *OtherWrite) {
			o.State, o.ExternalID, o.UpdatedAt = rejected, "", started.Add(-time.Minute)
		}), accepted, "theirs"},
		{"the other is unsure and reads differently", failed, instagramSentStage, with(func(o *OtherWrite) { o.State, o.ExternalID, o.SameWords = pending, "", false }), accepted, "theirs"},
		{"the other was not sent yet", failed, instagramSentStage, with(func(o *OtherWrite) { o.State, o.ExternalID, o.ProviderReference = pending, "", "ig1:f:container-9" }), accepted, "theirs"},
		{"the other is a Story", failed, instagramSentStage, with(func(o *OtherWrite) {
			o.State, o.ExternalID, o.ProviderReference = pending, "", "ig1:t:0:-:container-9"
		}), accepted, "theirs"},

		{"a Story of another post", stories, instagramStorySentRefs, with(func(o *OtherWrite) { o.ExternalID, o.ProviderReference = "first,theirs", "ig1:t:1:first:container-9" }), rejected, ""},
		{"a Story of a sequence that goes on", stories, instagramStorySentRefs, with(func(o *OtherWrite) {
			o.State, o.ExternalID, o.ProviderReference = pending, "", "ig1:s:1:theirs:container-9"
		}), rejected, ""},
		{"a Story while another is unsure", stories, instagramStorySentRefs, with(func(o *OtherWrite) {
			o.State, o.ExternalID, o.ProviderReference, o.SameWords = pending, "", "ig1:t:0:-:container-9", false
		}), pending, ""},
		{"a Story while one of another post is out under an unknown ID", stories, instagramStorySentRefs, with(func(o *OtherWrite) {
			o.ExternalID, o.ProviderReference = "second", "ig1:t:1:"+instagramUnknownPublishedIDPrefix+"container-8:container-9"
		}), pending, ""},
		{"a Story while the last one of another post has no ID", stories, instagramStorySentRefs, with(func(o *OtherWrite) { o.ExternalID, o.ProviderReference = "first", "ig1:t:1:first:container-9" }), pending, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			graph := tc.graph
			graph.install(t)
			request := instagramLaunchRequest(started)
			if tc.stage == instagramStorySentRefs {
				request = instagramStoriesRequest(started)
			}
			request.SetOtherWrites(func(_ context.Context, since time.Time) ([]OtherWrite, error) {
				require.False(t, since.After(now.Add(-instagramNamelessWindow+time.Second)), "a request can hang for minutes")
				return []OtherWrite{tc.other}, nil
			})

			result, err := NewInstagramAdapter("", "", "").ResumePublish(t.Context(), "page-token", "ig-1", request, tc.stage)

			require.Equal(t, tc.state, result.SubmissionState)
			require.Equal(t, tc.want, result.ExternalID)
			require.NotContains(t, result.ProviderReference, "theirs")
			require.Equal(t, tc.graph.publish != "" || tc.state == rejected, err != nil)
			if tc.state == pending {
				checkpoint, err := parseInstagramPublishCheckpoint(result.ProviderReference)
				require.NoError(t, err)
				require.True(t, checkpoint.publishSent(), "the next check looks again instead of sending")
			}
		})
	}
}

func TestInstagramIsUnsureWhileItCannotSeeItsOtherPosts(t *testing.T) {
	graph := &instagramSentGraph{container: instagramFailedBody, media: []string{instagramSentItem("live-1", "Launch image", "IMAGE", time.Now())}}
	graph.install(t)
	request := instagramLaunchRequest(time.Now().Add(-time.Minute))
	request.SetOtherWrites(func(context.Context, time.Time) ([]OtherWrite, error) { return nil, errors.New("no connection") })

	result, err := NewInstagramAdapter("", "", "").ResumePublish(t.Context(), "page-token", "ig-1", request, instagramSentStage)

	require.NoError(t, err)
	require.Equal(t, PublishSubmissionPending, result.SubmissionState)
	require.Empty(t, result.ExternalID)
}

// The container says that the post is out, and only its link is missing.
func TestInstagramDoesNotLinkToThePostOfAnotherPublication(t *testing.T) {
	theirs := instagramSentItem("theirs", "Launch image", "IMAGE", time.Now())
	ours := instagramSentItem("ours", "Launch image", "IMAGE", time.Now())
	for media, want := range map[string]string{theirs: "", ours + "," + theirs: "ours"} {
		graph := &instagramSentGraph{container: `{"id":"container-1","status_code":"PUBLISHED"}`, media: []string{media}}
		graph.install(t)
		request := instagramLaunchRequest(time.Now().Add(-time.Minute))
		request.SetOtherWrites(func(context.Context, time.Time) ([]OtherWrite, error) {
			return []OtherWrite{{State: PublishSubmissionAccepted, ProviderReference: "ig1:p:container-9", ExternalID: "theirs", SameWords: true, UpdatedAt: time.Now()}}, nil
		})

		result, err := NewInstagramAdapter("", "", "").ResumePublish(t.Context(), "page-token", "ig-1", request, instagramSentStage)

		require.NoError(t, err)
		require.Equal(t, PublishSubmissionAccepted, result.SubmissionState)
		require.Equal(t, want, result.ExternalID)
	}
}
