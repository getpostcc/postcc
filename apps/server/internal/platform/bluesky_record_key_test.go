package platform

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// blueskyRepoStub keeps one record per key, as a repository does, and answers a
// second record under a taken key with a server error, as bsky.social does.
type blueskyRepoStub struct {
	records map[string]string
	keys    []string
	// answers replaces the answer to one create, counted from zero.
	answers map[int]blueskyStubAnswer
}

type blueskyStubAnswer struct {
	status int
	stored bool
}

func (s *blueskyRepoStub) roundTrip(t *testing.T) roundTripFunc {
	t.Helper()
	answer := func(req *http.Request, status int, body string) *http.Response {
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: req}
	}
	return func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/xrpc/com.atproto.repo.getRecord" {
			record, ok := s.records[req.URL.Query().Get("rkey")]
			if !ok {
				return answer(req, http.StatusBadRequest, `{"error":"RecordNotFound","message":"Could not locate record"}`), nil
			}
			return answer(req, http.StatusOK, record), nil
		}
		require.Equal(t, "/xrpc/com.atproto.repo.createRecord", req.URL.Path)
		var payload struct {
			Key string `json:"rkey"`
		}
		require.NoError(t, json.NewDecoder(req.Body).Decode(&payload))
		planned, isPlanned := s.answers[len(s.keys)]
		s.keys = append(s.keys, payload.Key)
		if _, taken := s.records[payload.Key]; taken {
			return answer(req, http.StatusInternalServerError, `{"error":"InternalServerError"}`), nil
		}
		record := `{"uri":"at://did:plc:author/app.bsky.feed.post/` + payload.Key + `","cid":"bafypost"}`
		if !isPlanned || planned.stored {
			s.records[payload.Key] = record
		}
		if isPlanned {
			return answer(req, planned.status, `{"error":"UpstreamFailure"}`), nil
		}
		return answer(req, http.StatusOK, record), nil
	}
}

func publishToBlueskyStub(t *testing.T, stub *blueskyRepoStub, req *PublishRequest) (PublishResult, error) {
	t.Helper()
	original, pauses := httpClient, blueskyRetryPauses
	t.Cleanup(func() { httpClient, blueskyRetryPauses = original, pauses })
	httpClient = &http.Client{Transport: stub.roundTrip(t)}
	blueskyRetryPauses = []time.Duration{0, 0}
	return NewBlueskyAdapter("").Publish(t.Context(), "secret", "did:plc:author", req)
}

func blueskyOperation() *PublishRequest {
	return &PublishRequest{Content: "Hello", IdempotencyKey: "pw_one", OperationStartedAt: time.Date(2026, 12, 23, 14, 48, 37, 5, time.UTC)}
}

func TestBlueskyPostIsSentAgainUnderItsKeyAfterAServerError(t *testing.T) {
	stub := &blueskyRepoStub{records: map[string]string{}, answers: map[int]blueskyStubAnswer{0: {status: http.StatusBadGateway}}}
	result, err := publishToBlueskyStub(t, stub, blueskyOperation())
	require.NoError(t, err)
	require.Equal(t, PublishSubmissionAccepted, result.SubmissionState)
	require.Len(t, stub.records, 1)
	require.Len(t, stub.keys, 2)
	require.Equal(t, stub.keys[0], stub.keys[1])
}

func TestBlueskyPostStoredBehindAServerErrorIsNotSentAgain(t *testing.T) {
	stub := &blueskyRepoStub{records: map[string]string{}, answers: map[int]blueskyStubAnswer{0: {status: http.StatusBadGateway, stored: true}}}
	result, err := publishToBlueskyStub(t, stub, blueskyOperation())
	require.NoError(t, err)
	require.Contains(t, result.ExternalID, stub.keys[0])
	require.Len(t, stub.keys, 1)
}

func TestBlueskyLaterAttemptFindsThePostOfTheFirst(t *testing.T) {
	stub := &blueskyRepoStub{records: map[string]string{}}
	first, err := publishToBlueskyStub(t, stub, blueskyOperation())
	require.NoError(t, err)
	second, err := publishToBlueskyStub(t, stub, blueskyOperation())
	require.NoError(t, err)
	require.Equal(t, first.ExternalID, second.ExternalID)
	require.Len(t, stub.records, 1)
}

func TestBlueskyRejectedPostIsNotSentAgain(t *testing.T) {
	stub := &blueskyRepoStub{records: map[string]string{}, answers: map[int]blueskyStubAnswer{0: {status: http.StatusBadRequest}}}
	_, err := publishToBlueskyStub(t, stub, blueskyOperation())
	require.Error(t, err)
	require.Len(t, stub.keys, 1)
}

func TestBlueskyPostStaysRetryableWhenTheServerKeepsFailing(t *testing.T) {
	down := blueskyStubAnswer{status: http.StatusBadGateway}
	stub := &blueskyRepoStub{records: map[string]string{}, answers: map[int]blueskyStubAnswer{0: down, 1: down, 2: down}}
	result, err := publishToBlueskyStub(t, stub, blueskyOperation())
	require.Error(t, err)
	require.Len(t, stub.keys, 3)
	require.Equal(t, PublishRetryIdempotent, result.RetrySafety)
	require.Positive(t, result.IdempotencyTTL)
}

func TestBlueskyRecordKeyBelongsToTheOperation(t *testing.T) {
	key := blueskyRecordKey(blueskyOperation())
	require.Regexp(t, regexp.MustCompile(`^[234567abcdefghij][234567abcdefghijklmnopqrstuvwxyz]{12}$`), key)
	require.Equal(t, key, blueskyRecordKey(blueskyOperation()))

	other := blueskyOperation()
	other.IdempotencyKey = "pw_two"
	require.NotEqual(t, key, blueskyRecordKey(other))

	var value uint64
	for _, char := range key {
		value = value<<5 | uint64(strings.IndexRune(blueskyTIDAlphabet, char)) // #nosec G115 -- the pattern above was matched.
	}
	require.Equal(t, blueskyOperation().OperationStartedAt.Unix(), int64(value>>10)/1_000_000) // #nosec G115 -- a time.

	unnamed := &PublishRequest{Content: "Hello"}
	require.NotEqual(t, blueskyRecordKey(unnamed), blueskyRecordKey(unnamed))
}
