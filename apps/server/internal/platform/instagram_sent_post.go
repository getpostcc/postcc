package platform

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Meta can refuse a media_publish, or fail its container, after it has put the
// post live: seen as code 4 with subcode 2207051, and as a container that then
// reads "Error: Media upload has failed". Before Instagram reports a failure
// it looks for the post, because people publish a failed post again.
//
// An account can get two posts that look the same. The one that is found counts
// only if no other post of ours made it. While another one is just as unsure,
// nobody can tell whose it is: the outcome stays open, and a person has a look
// if it never settles.
//
// The idea, the subcode and the order of the checks come from another version
// of OpenPost, named in NOTICE.md. OpenPost looks from the start of this publish instead of 24 hours
// back, and looks for Stories too.

// instagramBlockedSubcode is Meta's "we restrict certain activity" answer. It
// comes for refused posts and for posts that went live, so it proves neither.
const instagramBlockedSubcode = "2207051"

const (
	// instagramContainerLifetime is how long Meta keeps a container that is not
	// published. A container cannot have made an older post.
	instagramContainerLifetime = 24 * time.Hour
	// instagramClockDrift allows for Meta's whole seconds and its own clock.
	instagramClockDrift = 10 * time.Second
	// instagramNamelessWindow is how long the time alone tells a post without a
	// caption from another one of the same account.
	instagramNamelessWindow = 10 * time.Minute

	instagramBlockedPublishChecks = 4
	instagramTimestampLayout      = "2006-01-02T15:04:05-0700"
)

// instagramBlockedPublishWait is a variable so tests do not sleep.
var instagramBlockedPublishWait = 5 * time.Second

// sentPostDespiteRefusal looks for the post right after Meta refused its
// media_publish. A post behind a "blocked" answer can take a few seconds to
// show up. Other answers that do not end in a failure need no look: the
// container's status settles them.
func (i *InstagramAdapter) sentPostDespiteRefusal(ctx context.Context, accessToken, instagramUserID string, req *PublishRequest, checkpoint PublishResult, sentAt time.Time, refusal error) (mediaID string, unsure bool) {
	parsed, err := parseInstagramPublishCheckpoint(checkpoint.ProviderReference)
	if err != nil || !instagramRejectionConfirmed(refusal) {
		return "", false
	}
	var providerErr *HTTPError
	if !errors.As(refusal, &providerErr) || providerErr.Subcode != instagramBlockedSubcode {
		if instagramIsReadinessRejection(refusal) || isMetaUnavailableTarget(refusal) || instagramConfirmedRateLimit(refusal) {
			return "", false
		}
		return i.sentPost(ctx, accessToken, instagramUserID, req, parsed.references, sentAt)
	}
	for range instagramBlockedPublishChecks {
		select {
		case <-ctx.Done():
			return "", unsure
		case <-time.After(instagramBlockedPublishWait):
		}
		if mediaID, unsure = i.sentPost(ctx, accessToken, instagramUserID, req, parsed.references, sentAt); mediaID != "" {
			return mediaID, false
		}
	}
	return "", unsure
}

// sentPostOfContainer looks for the post of a container whose media_publish
// was sent, whatever the container itself reports.
func (i *InstagramAdapter) sentPostOfContainer(ctx context.Context, accessToken, instagramUserID string, req *PublishRequest, checkpoint instagramPublishCheckpoint) (mediaID string, unsure bool) {
	if req == nil || !checkpoint.publishSent() {
		return "", false
	}
	return i.sentPost(ctx, accessToken, instagramUserID, req, checkpoint.references, instagramPublishStart(req))
}

// instagramPublishStart is the earliest a post of this request can have gone
// live.
func instagramPublishStart(req *PublishRequest) time.Time {
	oldest := time.Now().Add(-instagramContainerLifetime)
	if req.OperationStartedAt.After(oldest) {
		return req.OperationStartedAt
	}
	return oldest
}

// sentPost returns the one post of the account that matches the request, went
// live after since and belongs to no other post of ours. It never guesses: with
// two that match there is no answer. It is unsure when the post it found may as
// well be another one of ours. known are the Stories of the same sequence that
// are already out.
func (i *InstagramAdapter) sentPost(ctx context.Context, accessToken, instagramUserID string, req *PublishRequest, known []string, since time.Time) (mediaID string, unsure bool) {
	wanted, ok := instagramWantedPost(req, known)
	if !ok || (wanted.Caption == "" && time.Since(since) > instagramNamelessWindow) {
		return "", false
	}
	found := i.postsLike(ctx, accessToken, instagramUserID, wanted, instagramIsStory(req), since)
	found = slices.DeleteFunc(found, func(id string) bool { return slices.Contains(known, id) })
	if len(found) == 0 {
		return "", false
	}
	others := instagramPostsOfOthers(ctx, req, since)
	found = slices.DeleteFunc(found, others.made)
	if others.unsure && len(found) > 0 {
		return "", true
	}
	if len(found) != 1 || validateInstagramCheckpointID(found[0]) != nil {
		return "", false
	}
	return found[0], false
}

// postsLike lists the IDs of the account's posts that look as wanted and went
// live after since.
func (i *InstagramAdapter) postsLike(ctx context.Context, accessToken, instagramUserID string, wanted instagramRecentMedia, story bool, since time.Time) []string {
	edge := "/media"
	if story {
		edge = "/stories"
	}
	var found []string
	for _, item := range i.recentMedia(ctx, accessToken, instagramUserID+edge) {
		publishedAt, err := time.Parse(instagramTimestampLayout, item.Timestamp)
		if err != nil || publishedAt.Before(since.Add(-instagramClockDrift)) {
			continue
		}
		if item.MediaType == wanted.MediaType && item.Caption == wanted.Caption {
			found = append(found, item.ID)
		}
	}
	return found
}

// instagramOtherPosts is what the other posts of ours did on the account.
type instagramOtherPosts struct {
	ids []string
	// unsure is true while one that looks like the post in question may be out
	// under an ID nobody knows.
	unsure bool
}

func (o instagramOtherPosts) made(id string) bool { return slices.Contains(o.ids, id) }

func instagramPostsOfOthers(ctx context.Context, req *PublishRequest, since time.Time) instagramOtherPosts {
	if req.otherWrites == nil {
		return instagramOtherPosts{}
	}
	// A request can hang for minutes after its last sign of life.
	writes, err := req.otherWrites(ctx, since.Add(-instagramNamelessWindow))
	if err != nil {
		return instagramOtherPosts{unsure: true}
	}
	var others instagramOtherPosts
	for _, write := range writes {
		ids := strings.FieldsFunc(write.ExternalID, func(r rune) bool { return r == ',' })
		others.ids = append(others.ids, ids...)
		checkpoint, err := parseInstagramPublishCheckpoint(write.ProviderReference)
		if err != nil {
			continue
		}
		// The Stories of a sequence that are out already.
		others.ids = append(others.ids, checkpoint.references...)
		if checkpoint.isStory() != instagramIsStory(req) || (!checkpoint.isStory() && !write.SameWords) {
			continue
		}
		others.unsure = others.unsure || instagramMayBeOutUnknown(write, checkpoint, len(ids), since)
	}
	return others
}

// instagramMayBeOutUnknown reports whether another post of ours may have gone
// live after since without its ID being known. ids counts those that are.
func instagramMayBeOutUnknown(write OtherWrite, checkpoint instagramPublishCheckpoint, ids int, since time.Time) bool {
	if slices.ContainsFunc(checkpoint.references, instagramIDIsUnknown) {
		return true
	}
	if !checkpoint.publishSent() {
		return false
	}
	switch write.State {
	case PublishSubmissionAccepted:
		return ids <= checkpoint.currentIndex
	case PublishSubmissionRejected:
		return !write.UpdatedAt.Before(since.Add(-instagramClockDrift))
	default:
		return true
	}
}

func instagramIDIsUnknown(id string) bool {
	return strings.HasPrefix(id, instagramUnknownPublishedIDPrefix)
}

// publishSent reports whether media_publish was sent for the container. The
// checkpoint is stored before the request goes out.
func (c instagramPublishCheckpoint) publishSent() bool {
	return c.kind == instagramCheckpointPublishKind || c.kind == instagramCheckpointStoryPostKind
}

func (c instagramPublishCheckpoint) isStory() bool {
	return c.kind == instagramCheckpointStoryKind || c.kind == instagramCheckpointStoryMakeKind || c.kind == instagramCheckpointStoryPostKind
}

// instagramWantedPost says what the post of this request looks like once it is
// out. known are the Stories of the same sequence that are already out.
func instagramWantedPost(req *PublishRequest, known []string) (instagramRecentMedia, bool) {
	if req == nil || len(req.PlatformMediaIDs) == 0 {
		return instagramRecentMedia{}, false
	}
	if !instagramIsStory(req) {
		return instagramRecentMedia{Caption: strings.TrimSpace(req.Content), MediaType: instagramPublishedMediaType(req)}, true
	}
	// Stories carry no caption, and one that is out under an unknown ID cannot
	// be told from this one.
	if len(known) >= len(req.Media) || slices.ContainsFunc(known, instagramIDIsUnknown) {
		return instagramRecentMedia{}, false
	}
	return instagramRecentMedia{MediaType: instagramSingleMediaType(req.Media[len(known)])}, true
}

type instagramRecentMedia struct {
	ID        string `json:"id"`
	Caption   string `json:"caption"`
	MediaType string `json:"media_type"`
	Timestamp string `json:"timestamp"`
}

// recentMedia lists what the account published last. A lookup that fails lists
// nothing: it must not turn into a failure of its own.
func (i *InstagramAdapter) recentMedia(ctx context.Context, accessToken, path string) []instagramRecentMedia {
	query := url.Values{
		"fields":              {"id,caption,media_type,timestamp"},
		"limit":               {"10"},
		oauthParamAccessToken: {accessToken},
	}
	respBody, err := doMetaRequest(ctx, http.MethodGet, i.graphURL(path)+"?"+query.Encode(), nil, nil)
	if err != nil {
		return nil
	}
	var response struct {
		Data []instagramRecentMedia `json:"data"`
	}
	if err := json.Unmarshal(respBody, &response); err != nil {
		return nil
	}
	return response.Data
}

// instagramPublishedMediaType is the media type a feed post of this request
// has once it is out.
func instagramPublishedMediaType(req *PublishRequest) string {
	switch {
	case len(req.PlatformMediaIDs) > 1:
		return "CAROUSEL_ALBUM"
	case len(req.Media) > 0:
		return instagramSingleMediaType(req.Media[0])
	default:
		return "IMAGE"
	}
}

func instagramSingleMediaType(media MediaItem) string {
	if isVideoMime(media.MimeType) {
		return "VIDEO"
	}
	return "IMAGE"
}
