package handlers

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/openpost/backend/internal/jobregistry"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/queue"
	"github.com/openpost/backend/internal/services/crypto"
	"github.com/openpost/backend/internal/services/lifecycle"
	"github.com/openpost/backend/internal/services/providerreadiness"
	"github.com/openpost/backend/internal/services/publisher"
	"github.com/openpost/backend/internal/services/tokenmanager"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// threadPlatform stands in for the platform and keeps every post it was asked
// to publish, in order.
type threadPlatform struct {
	platform.Adapter
	mu    sync.Mutex
	asked map[string][]string
	// with is the poll or the link card of each of those posts.
	with    map[string][]string
	replies map[string]string
	answers map[string]error
}

func (p *threadPlatform) Publish(_ context.Context, _, account string, req *platform.PublishRequest) (platform.PublishResult, error) {
	if err := req.BeginWrite(platform.PublishResult{RetrySafety: platform.PublishRetryNever}); err != nil {
		return platform.PublishResult{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asked[account] = append(p.asked[account], req.Content)
	with := ""
	for _, key := range []string{"poll_options", "url"} {
		if value, _ := req.Settings[key].(string); value != "" {
			with += key + ": " + value
		}
	}
	p.with[account] = append(p.with[account], with)
	if err := p.answers[account+" "+req.Content]; err != nil {
		return platform.PublishResult{}, err
	}
	id := fmt.Sprintf("%s-%d", account, len(p.asked[account]))
	p.replies[id] = req.ReplyToID
	result := platform.AcceptedPublishResult(id)
	return result, req.Checkpoint(result)
}

// sentThread is a thread of three parts that is due on two accounts, with the
// real queue and publisher behind it.
type sentThread struct {
	*waitingPost
	platform *threadPlatform
	worker   func() *queue.BackgroundWorker
}

func newSentThread(t *testing.T, answers map[string]error) *sentThread {
	t.Helper()
	srv := newMCPTestServer(t)
	encryptor := crypto.NewTokenEncryptor("thread-test-key")
	token, err := encryptor.Encrypt("provider-token")
	require.NoError(t, err)
	_, err = srv.db.NewInsert().Model(&models.SocialAccount{
		ID: "account-2", WorkspaceID: "ws-1", Platform: "x", AccountID: "x-2", AccountUsername: "second", Slug: "x-second",
		AccessTokenEnc: token, IsActive: true, CreatedAt: time.Now(),
	}).Exec(t.Context())
	require.NoError(t, err)
	ensurePermissiveProviderReadinessFixture(t, srv.db)
	posts := srv.handler.publicationHandler().publicationApplication()
	soon := time.Now().UTC().Add(time.Hour)
	created, err := posts.Create(t.Context(), "user-1", CreatePublicationBody{
		WorkspaceID: "ws-1", ContentProfile: models.ContentProfileThread, ScheduledAt: &soon, SocialAccountIDs: []string{"account-1", "account-2"},
		Segments: []PublicationSegmentInput{{Body: "One"}, {Body: "Two"}, {Body: "Three"}},
	})
	require.NoError(t, err)
	_, err = posts.Schedule(t.Context(), "user-1", created.ID, created.Revision, providerreadiness.ExecutionIntentProduction)
	require.NoError(t, err)
	for _, table := range []string{"social_accounts", "oauth_grants"} {
		_, err = srv.db.ExecContext(t.Context(), "UPDATE "+table+" SET access_token_encrypted = ?", token)
		require.NoError(t, err)
	}
	provider := &threadPlatform{
		Adapter: platform.NewXAdapter("client", "secret", "https://app.example/callback"),
		asked:   map[string][]string{}, with: map[string][]string{}, replies: map[string]string{}, answers: answers,
	}
	key := platform.AccountProviderKey("x", "", "")
	tokens := tokenmanager.NewTokenManager(srv.db, encryptor)
	tokens.SetProvider(key, provider)
	service := publisher.NewService(srv.db, tokens)
	service.SetProvider(key, provider)
	service.SetProviderReadiness(mcpProviderReadiness(t))
	return &sentThread{
		waitingPost: &waitingPost{mcpTestServer: srv, posts: posts, id: created.ID},
		platform:    provider,
		worker: func() *queue.BackgroundWorker {
			worker := queue.NewWorker(srv.db, "thread-worker", 10*time.Millisecond, queue.Services{Publisher: service, Tokens: tokens})
			worker.SetLane(jobregistry.LanePublish)
			return worker
		},
	}
}

// send makes everything planned due and lets the queue work through it,
// further tries included. The time of the post has passed after that.
func (s *sentThread) send(t *testing.T) {
	t.Helper()
	worker := s.worker()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	go worker.Start(ctx)
	require.Eventually(t, func() bool {
		_, err := s.db.ExecContext(ctx, "UPDATE jobs SET run_at = now() WHERE scope_id = ? AND type = ? AND status = 'pending' AND run_at > now()", s.id, jobTypePublishPublication)
		require.NoError(t, err)
		open, err := s.db.NewSelect().Model((*models.Job)(nil)).Where("scope_id = ? AND type = ? AND status IN ('pending', 'processing')", s.id, jobTypePublishPublication).Count(ctx)
		return err == nil && open == 0
	}, 20*time.Second, 20*time.Millisecond)
	worker.Quiesce()
	require.NoError(t, worker.Wait(t.Context()))
	_, err := s.db.ExecContext(t.Context(), "UPDATE publications SET scheduled_at = now() - interval '1 minute' WHERE id = ? AND scheduled_at > now()", s.id)
	require.NoError(t, err)
}

// whole is the edit the composer sends: a new time, every part and every account.
func (s *sentThread) whole(t *testing.T, texts ...string) PublicationUpdateBody {
	t.Helper()
	later := time.Now().UTC().Add(72 * time.Hour)
	var ids []string
	require.NoError(t, s.db.NewSelect().Model((*models.PublicationSegment)(nil)).Column("id").Where("publication_id = ?", s.id).Order("position ASC").Scan(t.Context(), &ids))
	segments := make([]PublicationSegmentInput, 0, len(ids))
	for index, id := range ids {
		segments = append(segments, PublicationSegmentInput{ID: id, Body: texts[index]})
	}
	return PublicationUpdateBody{ScheduledAt: &later, Segments: segments, Renditions: []RenditionInput{{SocialAccountID: "account-1"}, {SocialAccountID: "account-2"}}}
}

func (s *sentThread) retry(t *testing.T, account string) error {
	t.Helper()
	_, err := s.posts.RetryRendition(t.Context(), "user-1", s.id, account, "")
	return err
}

func (s *sentThread) schedule(t *testing.T) error {
	t.Helper()
	_, err := s.posts.Schedule(t.Context(), "user-1", s.id, s.load(t).Revision, providerreadiness.ExecutionIntentProduction)
	return err
}

// rewrite gives one account its own text and leaves the rest of the post alone.
func (s *sentThread) rewrite(t *testing.T, account string, texts ...string) error {
	t.Helper()
	input := RenditionInput{SocialAccountID: account}
	for index, segment := range s.whole(t, texts...).Segments {
		input.Segments = append(input.Segments, RenditionSegmentInput{PublicationSegmentID: segment.ID, BodyOverride: &texts[index]})
	}
	handler := s.handler.publicationHandler()
	publication, accounts, err := handler.prepareRenditionUpsert(t.Context(), "user-1", s.id, []RenditionInput{input})
	require.NoError(t, err)
	return s.db.RunInTx(t.Context(), nil, func(ctx context.Context, tx bun.Tx) error {
		_, err := handler.upsertRenditionsTx(ctx, tx, "user-1", s.id, publication.Revision, []RenditionInput{input}, accounts)
		return err
	})
}

var (
	errRefused      = platform.NewHTTPError(400, nil, []byte(`{"detail":"This text is not allowed"}`))
	errTooManyPosts = platform.NewHTTPError(429, nil, []byte(`{"detail":"Too Many Requests"}`))
	errNoAnswer     = errors.New("read tcp: connection reset by peer")
)

// newThreadOutInPart is a thread that is out up to its first part on one
// account and up to its second on the other. The platform takes the rest now.
func newThreadOutInPart(t *testing.T) *sentThread {
	t.Helper()
	thread := newSentThread(t, map[string]error{"x-1 Two": errRefused, "x-2 Three": errRefused})
	thread.send(t)
	require.Equal(t, models.PublicationStatusFailed, thread.load(t).Status)
	require.Equal(t, []string{"One", "Two"}, thread.platform.asked["x-1"])
	require.Equal(t, []string{"One", "Two", "Three"}, thread.platform.asked["x-2"])
	clear(thread.platform.answers)
	return thread
}

func TestAThreadGoesOnBelowWhatIsOut(t *testing.T) {
	t.Parallel()
	retryFirst := func(next func(*testing.T, *sentThread) error) func(*testing.T, *sentThread) error {
		return func(t *testing.T, thread *sentThread) error {
			require.NoError(t, thread.retry(t, "account-1"))
			return next(t, thread)
		}
	}
	cancel := func(t *testing.T, thread *sentThread) {
		require.NoError(t, thread.change(t, PublicationUpdateBody{ClearSchedule: true}))
		require.Empty(t, thread.jobs(t))
	}
	later := time.Now().UTC().Add(72 * time.Hour)
	for name, test := range map[string]struct {
		goOn func(*testing.T, *sentThread) error
		// texts are the second and the third part as they go out.
		texts []string
		// The other account is left for its author to send again.
		firstOnly bool
		// Only the first account was written anew.
		ownText bool
	}{
		"sent again one by one": {goOn: retryFirst(func(t *testing.T, thread *sentThread) error {
			thread.send(t)
			return thread.retry(t, "account-2")
		})},
		"sent again together": {goOn: func(t *testing.T, thread *sentThread) error {
			_, err := thread.posts.RetryFailedRenditions(t.Context(), "user-1", thread.id)
			return err
		}},
		"at a new time": {goOn: retryFirst(func(t *testing.T, thread *sentThread) error {
			return thread.change(t, PublicationUpdateBody{ScheduledAt: &later})
		})},
		"at a new time, the whole post": {goOn: retryFirst(func(t *testing.T, thread *sentThread) error {
			return thread.change(t, thread.whole(t, "One", "Two", "Three"))
		})},
		"at a new time with new text": {
			goOn: retryFirst(func(t *testing.T, thread *sentThread) error {
				return thread.change(t, thread.whole(t, "One, again", "Two, again", "Three, again"))
			}),
			texts: []string{"Two, again", "Three, again"},
		},
		"new text for the account in line": {
			goOn: retryFirst(func(t *testing.T, thread *sentThread) error {
				input := thread.whole(t, "One, again", "Two, again", "Three, again")
				input.ScheduledAt = nil
				return thread.change(t, input)
			}),
			texts: []string{"Two, again", "Three, again"}, firstOnly: true,
		},
		"cancelled and scheduled again": {goOn: retryFirst(func(t *testing.T, thread *sentThread) error {
			cancel(t, thread)
			require.NoError(t, thread.change(t, thread.whole(t, "One", "Two", "Three")))
			return thread.schedule(t)
		})},
		"cancelled, written anew and published at once": {
			goOn: retryFirst(func(t *testing.T, thread *sentThread) error {
				cancel(t, thread)
				input := thread.whole(t, "One, again", "Two, again", "Three, again")
				input.ScheduledAt = nil
				require.NoError(t, thread.change(t, input))
				_, err := thread.posts.PublishNow(t.Context(), "user-1", thread.id, thread.load(t).Revision, providerreadiness.ExecutionIntentProduction)
				return err
			}),
			texts: []string{"Two, again", "Three, again"},
		},
		"new text for one account, then a new time": {
			goOn: retryFirst(func(t *testing.T, thread *sentThread) error {
				require.NoError(t, thread.rewrite(t, "account-1", "One, again", "Two, again", "Three, again"))
				return thread.change(t, PublicationUpdateBody{ScheduledAt: &later})
			}),
			texts: []string{"Two, again", "Three, again"}, ownText: true,
		},
		"at a time of its own": {goOn: retryFirst(func(t *testing.T, thread *sentThread) error {
			input := thread.whole(t, "One", "Two", "Three")
			own := later.Add(time.Hour)
			input.Renditions[0].ScheduleOverride = &own
			if err := thread.change(t, input); err != nil {
				return err
			}
			require.WithinDuration(t, own, thread.rendition(t, "account-1").ScheduleOverride, time.Second)
			require.Len(t, thread.jobs(t), 2)
			return nil
		})},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			thread := newThreadOutInPart(t)
			require.NoError(t, test.goOn(t, thread))
			thread.send(t)
			if test.texts == nil {
				test.texts = []string{"Two", "Three"}
			}
			require.Equal(t, append([]string{"One", "Two"}, test.texts...), thread.platform.asked["x-1"], "each part that was not out goes out once")
			require.Equal(t, "x-1-1", thread.platform.replies["x-1-3"], "below the last one that was")
			require.Equal(t, "x-1-3", thread.platform.replies["x-1-4"])
			require.Equal(t, models.RenditionStatusPublished, thread.rendition(t, "account-1").Status)
			if test.firstOnly {
				require.Len(t, thread.platform.asked["x-2"], 3)
				require.Equal(t, models.RenditionStatusFailed, thread.rendition(t, "account-2").Status)
				return
			}
			if test.ownText {
				test.texts[1] = "Three"
			}
			require.Equal(t, []string{"One", "Two", "Three", test.texts[1]}, thread.platform.asked["x-2"])
			require.Equal(t, "x-2-2", thread.platform.replies["x-2-4"])
			require.Equal(t, models.PublicationStatusPublished, thread.load(t).Status)
		})
	}
}

func TestAnAccountThatHasTheWholeThreadGetsNothingMore(t *testing.T) {
	t.Parallel()
	thread := newSentThread(t, map[string]error{"x-1 Two": errRefused})
	thread.send(t)
	clear(thread.platform.answers)
	require.NoError(t, thread.retry(t, "account-1"))
	require.NoError(t, thread.change(t, thread.whole(t, "One, again", "Two, again", "Three, again")))
	thread.send(t)
	require.Equal(t, []string{"One", "Two", "Three"}, thread.platform.asked["x-2"])
	require.Equal(t, []string{"One", "Two", "Two, again", "Three, again"}, thread.platform.asked["x-1"])
	require.Equal(t, models.PublicationStatusPublished, thread.load(t).Status)
}

// The job of a post that was tried until its tries were used up ends as
// failed. The post is not being published any more.
func TestAThreadWhoseTriesWereUsedUpTakesANewTime(t *testing.T) {
	t.Parallel()
	thread := newSentThread(t, map[string]error{"x-1 Two": errTooManyPosts})
	thread.send(t)
	tried := len(thread.platform.asked["x-1"])
	require.Greater(t, tried, 2)
	clear(thread.platform.answers)
	require.NoError(t, thread.retry(t, "account-1"))
	require.NoError(t, thread.change(t, thread.whole(t, "One", "Two", "Three")))
	thread.send(t)
	require.Equal(t, []string{"Two", "Three"}, thread.platform.asked["x-1"][tried:])
	require.Equal(t, "x-1-1", thread.platform.replies[fmt.Sprintf("x-1-%d", tried+1)])
	require.Len(t, thread.platform.asked["x-2"], 3)
	require.Equal(t, models.PublicationStatusPublished, thread.load(t).Status)
}

// Whether a part arrived is unknown when the platform never answered. A person
// has to look, for a new time as for a retry.
func TestAnUnclearAccountIsNotSentAgainByItself(t *testing.T) {
	t.Parallel()
	thread := newSentThread(t, map[string]error{"x-1 Two": errNoAnswer, "x-2 Three": errRefused})
	thread.send(t)
	clear(thread.platform.answers)
	require.ErrorContains(t, thread.retry(t, "account-1"), lifecycle.ErrRetryNeedsRecovery.Error())
	require.NoError(t, thread.retry(t, "account-2"))
	before := thread.rendition(t, "account-1")

	input := thread.whole(t, "One", "Two, again", "Three, again")
	without := input
	without.Renditions = input.Renditions[1:]
	require.ErrorContains(t, thread.change(t, without), unclearDestinationStays)
	without = input
	without.Segments = input.Segments[:2]
	require.ErrorContains(t, thread.change(t, without), unclearDestinationStays)

	require.NoError(t, thread.change(t, input))
	thread.send(t)
	require.Equal(t, []string{"One", "Two"}, thread.platform.asked["x-1"])
	require.Equal(t, []string{"One", "Two", "Three", "Three, again"}, thread.platform.asked["x-2"])
	after := thread.rendition(t, "account-1")
	require.Equal(t, before.ID, after.ID)
	require.Equal(t, models.RenditionStatusFailed, after.Status)
	require.Equal(t, before.ErrorMessage, after.ErrorMessage)
}

// The rest of a post does not wait for the account a person has to look at.
func TestAnUnclearAccountDoesNotHoldUpTheOthers(t *testing.T) {
	t.Parallel()
	thread := newSentThread(t, map[string]error{"x-1 Two": errNoAnswer, "x-2 Three": errRefused})
	thread.send(t)
	clear(thread.platform.answers)
	require.NoError(t, thread.retry(t, "account-2"))
	require.NoError(t, thread.change(t, PublicationUpdateBody{ClearSchedule: true}))
	require.NoError(t, thread.change(t, thread.whole(t, "One", "Two", "Three")))
	require.NoError(t, thread.schedule(t))
	thread.send(t)
	require.Equal(t, []string{"One", "Two"}, thread.platform.asked["x-1"])
	require.Equal(t, []string{"One", "Two", "Three", "Three"}, thread.platform.asked["x-2"])
	require.Equal(t, models.RenditionStatusFailed, thread.rendition(t, "account-1").Status)
	require.Equal(t, models.RenditionStatusPublished, thread.rendition(t, "account-2").Status)
}

func TestWhatIsOutStaysInTheThread(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		edit func(PublicationUpdateBody) PublicationUpdateBody
	}{
		"without the part that is out": {edit: func(input PublicationUpdateBody) PublicationUpdateBody {
			input.Segments = input.Segments[1:]
			return input
		}},
		"without it, accounts left alone": {edit: func(input PublicationUpdateBody) PublicationUpdateBody {
			input.Segments, input.Renditions = input.Segments[1:], nil
			return input
		}},
		"another part before it": {edit: func(input PublicationUpdateBody) PublicationUpdateBody {
			input.Segments[0], input.Segments[1] = input.Segments[1], input.Segments[0]
			return input
		}},
		"one more part": {edit: func(input PublicationUpdateBody) PublicationUpdateBody {
			input.Segments = append(input.Segments, PublicationSegmentInput{Body: "Four"})
			return input
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			thread := newThreadOutInPart(t)
			require.NoError(t, thread.retry(t, "account-1"))
			before, revision := thread.rendition(t, "account-1"), thread.load(t).Revision

			input := test.edit(thread.whole(t, "One", "Two", "Three"))
			require.ErrorContains(t, thread.change(t, input), begunDestinationTakesTextOnly)
			require.Equal(t, revision, thread.load(t).Revision)
			require.Equal(t, before, thread.rendition(t, "account-1"))
			require.Equal(t, []string{"One", "Two", "Three"}, thread.parts(t, "account-1"))

			// The way out the message names.
			_, err := thread.db.NewInsert().Model(&models.SocialAccount{
				ID: "account-3", WorkspaceID: "ws-1", Platform: "x", AccountID: "x-3", AccountUsername: "third", Slug: "x-third",
				AccessTokenEnc: []byte("token"), IsActive: true, CreatedAt: time.Now(),
			}).Exec(t.Context())
			require.NoError(t, err)
			input.Renditions = []RenditionInput{{SocialAccountID: "account-3"}}
			require.NoError(t, thread.change(t, input))
		})
	}
}
