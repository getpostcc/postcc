package platform

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

const (
	blueskyPostCollection = "app.bsky.feed.post"
	blueskyTIDAlphabet    = "234567abcdefghijklmnopqrstuvwxyz"
	// blueskyRetryWindow is how long an interrupted post may be sent again
	// under its key. The key never expires; after a day the post is too old.
	blueskyRetryWindow = 24 * time.Hour
)

// blueskyRetryPauses are the waits before a post whose outcome is unknown is
// sent again under the same key. Tests shorten them.
var blueskyRetryPauses = []time.Duration{time.Second, 3 * time.Second}

type blueskyCreatedPost struct {
	URI string `json:"uri"`
	CID string `json:"cid"`
}

// blueskyRecordKey names the record before it is sent. A repository holds one
// record per key, so sending a post again under its key cannot publish it
// twice. The key is a TID (https://atproto.com/specs/tid): microseconds and a
// clock number. Both come from the operation, so every attempt has the same one.
func blueskyRecordKey(req *PublishRequest) string {
	var digest [sha256.Size]byte
	started := req.OperationStartedAt
	if req.IdempotencyKey == "" || started.IsZero() {
		_, _ = rand.Read(digest[:])
		started = time.Now()
	} else {
		digest = sha256.Sum256([]byte(req.IdempotencyKey))
	}
	// #nosec G115 -- a Unix time in seconds is positive and far below the limit.
	micros := uint64(started.Unix())*1_000_000 + binary.BigEndian.Uint64(digest[:8])%1_000_000
	value := micros<<10 | uint64(binary.BigEndian.Uint16(digest[8:10]))%1024
	key := make([]byte, 13)
	for index := len(key) - 1; index >= 0; index-- {
		key[index] = blueskyTIDAlphabet[value&31]
		value >>= 5
	}
	return string(key)
}

// createPostOnce creates the post under its key. When the answer does not say
// whether the post was stored, it looks the key up: a stored post is the
// result, and a missing one is sent again under the same key.
func (b *BlueskyAdapter) createPostOnce(ctx context.Context, accessToken, repo, key string, record any) (blueskyCreatedPost, error) {
	payload := map[string]any{"repo": repo, "collection": blueskyPostCollection, "rkey": key, "record": record}
	headers := map[string]string{headerAuthorization: bearerPrefix + accessToken}
	for attempt := 0; ; attempt++ {
		body, err := b.doJSON(ctx, http.MethodPost, b.pdsURL+"/xrpc/com.atproto.repo.createRecord", payload, headers)
		if err == nil {
			var created blueskyCreatedPost
			if err = json.Unmarshal(body, &created); err == nil && created.URI != "" && created.CID != "" {
				return created, nil
			}
			err = fmt.Errorf("decoding bluesky post: %w", errors.Join(err, errors.New("incomplete answer")))
		} else {
			err = fmt.Errorf("posting to bluesky: %w", err)
			if !blueskyOutcomeUnknown(err) {
				return blueskyCreatedPost{}, err
			}
		}
		// A key that is already taken is answered as a server error too.
		if stored, found := b.findPost(ctx, repo, key, headers); found {
			return stored, nil
		}
		if attempt >= len(blueskyRetryPauses) {
			return blueskyCreatedPost{}, err
		}
		select {
		case <-ctx.Done():
			return blueskyCreatedPost{}, err
		case <-time.After(blueskyRetryPauses[attempt]):
		}
	}
}

func (b *BlueskyAdapter) findPost(ctx context.Context, repo, key string, headers map[string]string) (blueskyCreatedPost, bool) {
	query := url.Values{"repo": {repo}, "collection": {blueskyPostCollection}, "rkey": {key}}
	body, err := b.doRequest(ctx, http.MethodGet, b.pdsURL+"/xrpc/com.atproto.repo.getRecord?"+query.Encode(), nil, headers)
	if err != nil {
		return blueskyCreatedPost{}, false
	}
	var stored blueskyCreatedPost
	if json.Unmarshal(body, &stored) != nil || stored.URI == "" || stored.CID == "" {
		return blueskyCreatedPost{}, false
	}
	return stored, true
}

// blueskyOutcomeUnknown reports a failure after which the post may exist.
func blueskyOutcomeUnknown(err error) bool {
	var providerErr *HTTPError
	if errors.As(err, &providerErr) {
		return providerErr.StatusCode >= http.StatusInternalServerError || providerErr.StatusCode == http.StatusRequestTimeout
	}
	return true
}
