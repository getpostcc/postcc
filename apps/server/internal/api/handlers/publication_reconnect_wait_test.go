package handlers

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/publicationauth"
	"github.com/openpost/backend/internal/services/reconnectwait"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// waitingPost is a post that was due two days ago. It is out on one account
// and waits for the other to be reconnected.
type waitingPost struct {
	*mcpTestServer
	posts   publicationApplication
	id      string
	planned time.Time
}

func newWaitingPost(t *testing.T) *waitingPost {
	t.Helper()
	return newPostWaitingFor(t, 48*time.Hour)
}

func newPostWaitingFor(t *testing.T, late time.Duration) *waitingPost {
	t.Helper()
	srv := newMCPTestServer(t)
	handler := srv.handler.publicationHandler()
	_, err := srv.db.NewInsert().Model(&models.SocialAccount{
		ID: "account-2", WorkspaceID: "ws-1", Platform: "x", AccountID: "x-2", AccountUsername: "second", Slug: "x-second",
		AccessTokenEnc: []byte("token"), IsActive: true, CreatedAt: time.Now(),
	}).Exec(t.Context())
	require.NoError(t, err)
	soon := time.Now().UTC().Add(time.Hour)
	created, err := handler.publicationApplication().Create(t.Context(), "user-1", CreatePublicationBody{
		WorkspaceID: "ws-1", ContentProfile: models.ContentProfileShortText, SourceText: "Harbour lights",
		ScheduledAt: &soon, SocialAccountIDs: []string{"account-1", "account-2"},
	})
	require.NoError(t, err)
	post := &waitingPost{mcpTestServer: srv, posts: handler.publicationApplication(), id: created.ID, planned: time.Now().UTC().Add(-late).Truncate(time.Second)}
	exec := func(query string, args ...any) {
		_, err := srv.db.ExecContext(t.Context(), query, args...)
		require.NoError(t, err)
	}
	exec("DELETE FROM jobs WHERE scope_id = ?", post.id)
	exec("UPDATE publications SET status = 'scheduled', scheduled_at = ?, actual_run_at = ? WHERE id = ?", post.planned, post.planned, post.id)
	exec("UPDATE renditions SET status = 'published', external_id = 'out-1' WHERE publication_id = ? AND social_account_id = 'account-2'", post.id)
	exec("UPDATE social_accounts SET preflight_failure = 'reconnect_required' WHERE id = 'account-1'")
	require.NoError(t, srv.db.RunInTx(t.Context(), nil, func(ctx context.Context, tx bun.Tx) error {
		return reconnectwait.Start(ctx, tx, reconnectwait.Wait{
			PublicationID: post.id, RenditionID: post.rendition(t, "account-1").ID, ExecutionIntent: "production",
			Actor:     publicationauth.Actor{Origin: publicationauth.OriginLegacy, UserID: "user-1"},
			PlannedAt: post.planned, Since: post.planned,
		}, time.Now())
	}))
	return post
}

func (p *waitingPost) rendition(t *testing.T, account string) models.Rendition {
	t.Helper()
	var rendition models.Rendition
	require.NoError(t, p.db.NewSelect().Model(&rendition).Where("publication_id = ? AND social_account_id = ?", p.id, account).Scan(t.Context()))
	return rendition
}

func (p *waitingPost) load(t *testing.T) models.Publication {
	t.Helper()
	var publication models.Publication
	require.NoError(t, p.db.NewSelect().Model(&publication).Where("id = ?", p.id).Scan(t.Context()))
	return publication
}

func (p *waitingPost) jobs(t *testing.T) []models.Job {
	t.Helper()
	var jobs []models.Job
	require.NoError(t, p.db.NewSelect().Model(&jobs).Where("scope_id = ? AND type = ? AND status = 'pending'", p.id, jobTypePublishPublication).Scan(t.Context()))
	return jobs
}

func (p *waitingPost) change(t *testing.T, input PublicationUpdateBody) error {
	t.Helper()
	input.ExpectedRevision = p.load(t).Revision
	return p.posts.Update(t.Context(), "user-1", p.id, input)
}

// requireStillOut makes sure the edit did not turn the published destination
// into one that would be sent again.
func (p *waitingPost) requireStillOut(t *testing.T) {
	t.Helper()
	out := p.rendition(t, "account-2")
	require.Equal(t, models.RenditionStatusPublished, out.Status)
	require.Equal(t, "out-1", out.ExternalID)
}

func TestAWaitingPostCanBeEditedAndGoesOnWaiting(t *testing.T) {
	t.Parallel()
	post := newWaitingPost(t)
	before := post.jobs(t)
	require.Len(t, before, 1)

	text := "Harbour lights, second draft"
	toTheMinute := post.planned.Truncate(time.Minute)
	// The composer sends the whole post, the unchanged time and the published
	// destination included.
	require.NoError(t, post.change(t, PublicationUpdateBody{
		SourceText: &text, ScheduledAt: &toTheMinute,
		Segments:   []PublicationSegmentInput{{Body: text}},
		Renditions: []RenditionInput{{SocialAccountID: "account-2", Body: text}, {SocialAccountID: "account-1", Body: text}},
	}))
	post.requireStillOut(t)
	waiting := post.rendition(t, "account-1")
	require.Equal(t, text, waiting.Body)
	require.Equal(t, models.RenditionStatusScheduled, waiting.Status)
	require.True(t, waiting.ReconnectWaitAt.Equal(post.planned), "the seven days go on")
	require.Equal(t, models.PublicationStatusScheduled, post.load(t).Status)
	after := post.jobs(t)
	require.Len(t, after, 1)
	require.NotEqual(t, before[0].ID, after[0].ID, "the old job was confirmed for the old text")
	require.WithinDuration(t, reconnectwait.Until(post.planned), after[0].RunAt, time.Second)
	var payload map[string]string
	require.NoError(t, json.Unmarshal([]byte(after[0].Payload), &payload))
	receipts, err := publicationauth.ValidateBatch(t.Context(), post.db, publicationauth.ValidateInput{
		BatchID: payload["authorization_batch_id"], PublicationID: post.id, RenditionID: waiting.ID,
		JobID: after[0].ID, Action: publicationauth.ActionPublish, ExecutionIntent: "production", ScheduledAt: post.planned,
	})
	require.NoError(t, err)
	require.Len(t, receipts, 1)

	// An account that joins now has no time of its own that is still to come.
	require.ErrorIs(t, post.change(t, PublicationUpdateBody{Renditions: []RenditionInput{
		{SocialAccountID: "account-1"}, {SocialAccountID: "account-1", TargetKey: "x:second"},
	}}), errPublicationScheduleFuture)
}

func TestAWaitingPostCanBeMovedAndCancelled(t *testing.T) {
	t.Parallel()
	post := newWaitingPost(t)
	later := time.Now().UTC().Add(72 * time.Hour).Truncate(time.Second)
	require.NoError(t, post.change(t, PublicationUpdateBody{ScheduledAt: &later}))
	jobs := post.jobs(t)
	require.Len(t, jobs, 1)
	require.WithinDuration(t, later, jobs[0].RunAt, time.Second)
	require.True(t, post.rendition(t, "account-1").ReconnectWaitAt.IsZero(), "it is planned like any other post")
	post.requireStillOut(t)
	// Reconnecting must not pull it forward.
	_, err := post.db.ExecContext(t.Context(), "UPDATE social_accounts SET preflight_failure = '' WHERE id = 'account-1'")
	require.NoError(t, err)
	require.NoError(t, reconnectwait.Release(t.Context(), post.db, time.Now()))
	require.WithinDuration(t, later, post.jobs(t)[0].RunAt, time.Second)

	cancelled := newWaitingPost(t)
	require.NoError(t, cancelled.posts.Cancel(t.Context(), "user-1", cancelled.id, cancelled.load(t).Revision))
	require.Empty(t, cancelled.jobs(t))
	rendition := cancelled.rendition(t, "account-1")
	require.Equal(t, models.RenditionStatusDraft, rendition.Status)
	require.True(t, rendition.ReconnectWaitAt.IsZero())
	cancelled.requireStillOut(t)
}

// A post can fail on one account while it waits for another. Sending it to the
// first one again leaves the wait alone.
func TestAFailedAccountCanBeRetriedWhileAnotherWaits(t *testing.T) {
	t.Parallel()
	for name, retry := range map[string]func(*waitingPost) error{
		"this one": func(p *waitingPost) error {
			_, err := p.posts.RetryRendition(t.Context(), "user-1", p.id, "account-2", "")
			return err
		},
		"all that failed": func(p *waitingPost) error {
			_, err := p.posts.RetryFailedRenditions(t.Context(), "user-1", p.id)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			post := newWaitingPost(t)
			_, err := post.db.ExecContext(t.Context(), `UPDATE renditions SET status = 'failed', error_action = 'reconnect', external_id = '' WHERE publication_id = ? AND social_account_id = 'account-2';
				UPDATE publications SET status = 'failed' WHERE id = ?`, post.id, post.id)
			require.NoError(t, err)
			require.NoError(t, retry(post))
			require.Len(t, post.jobs(t), 2)
			require.True(t, post.rendition(t, "account-1").ReconnectWaitAt.Equal(post.planned))
		})
	}
}

func TestAPostInLineCanBeEditedAndKeepsItsTurn(t *testing.T) {
	t.Parallel()
	// The account came back an hour late, and it is this post's turn in five
	// minutes.
	post := newPostWaitingFor(t, time.Hour)
	_, err := post.db.ExecContext(t.Context(), "UPDATE social_accounts SET preflight_failure = '' WHERE id = 'account-1'")
	require.NoError(t, err)
	require.NoError(t, reconnectwait.Release(t.Context(), post.db, time.Now().Add(5*time.Minute)))
	require.True(t, post.rendition(t, "account-1").ReconnectWaitAt.IsZero())
	require.Len(t, post.jobs(t), 1)
	line := post.jobs(t)[0]
	require.WithinDuration(t, time.Now().Add(5*time.Minute), line.RunAt, time.Minute)

	text := "Harbour lights, second draft"
	toTheMinute := post.planned.Truncate(time.Minute)
	require.NoError(t, post.change(t, PublicationUpdateBody{
		SourceText: &text, ScheduledAt: &toTheMinute, Segments: []PublicationSegmentInput{{Body: text}},
		Renditions: []RenditionInput{{SocialAccountID: "account-2", Body: text}, {SocialAccountID: "account-1", Body: text}},
	}))
	post.requireStillOut(t)
	edited := post.rendition(t, "account-1")
	require.Equal(t, text, edited.Body)
	require.Equal(t, models.RenditionStatusScheduled, edited.Status)
	jobs := post.jobs(t)
	require.Len(t, jobs, 1)
	require.NotEqual(t, line.ID, jobs[0].ID)
	require.True(t, jobs[0].RunAt.Equal(line.RunAt), "it keeps its turn")
	var before, after map[string]string
	require.NoError(t, json.Unmarshal([]byte(line.Payload), &before))
	require.NoError(t, json.Unmarshal([]byte(jobs[0].Payload), &after))
	require.Equal(t, before["waiting_since"], after["waiting_since"])
	_, err = publicationauth.ValidateBatch(t.Context(), post.db, publicationauth.ValidateInput{
		BatchID: after["authorization_batch_id"], PublicationID: post.id, RenditionID: edited.ID,
		JobID: jobs[0].ID, Action: publicationauth.ActionPublish, ExecutionIntent: "production", ScheduledAt: post.planned,
	})
	require.NoError(t, err)

	later := time.Now().UTC().Add(72 * time.Hour).Truncate(time.Second)
	require.NoError(t, post.change(t, PublicationUpdateBody{ScheduledAt: &later}))
	require.Len(t, post.jobs(t), 1)
	require.WithinDuration(t, later, post.jobs(t)[0].RunAt, time.Second)
}

// asked reconnects the account of a post that is two days late.
func (p *waitingPost) asked(t *testing.T) *waitingPost {
	t.Helper()
	_, err := p.db.ExecContext(t.Context(), "UPDATE social_accounts SET preflight_failure = '' WHERE id = 'account-1'")
	require.NoError(t, err)
	require.NoError(t, reconnectwait.Release(t.Context(), p.db, time.Now()))
	rendition := p.rendition(t, "account-1")
	require.True(t, rendition.ReconnectWaitAt.IsZero())
	require.WithinDuration(t, time.Now(), rendition.ReconnectAskAt, time.Minute)
	jobs := p.jobs(t)
	require.Len(t, jobs, 1)
	require.WithinDuration(t, reconnectwait.Until(rendition.ReconnectAskAt), jobs[0].RunAt, time.Second, "nothing goes out by itself")
	response := renditionResponse(rendition, nil)
	require.Empty(t, response.ReconnectWaitUntil)
	require.Equal(t, formatOptionalTime(reconnectwait.Until(rendition.ReconnectAskAt)), response.LateAnswerUntil)
	return p
}

func TestALatePostGoesOutOnceItsAuthorSaysSo(t *testing.T) {
	t.Parallel()
	post := newWaitingPost(t).asked(t)
	var waiting models.Job
	require.NoError(t, post.db.NewSelect().Model(&waiting).Where("id = ?", post.jobs(t)[0].ID).Scan(t.Context()))

	// Sending what failed is no answer to the question.
	_, err := post.posts.RetryFailedRenditions(t.Context(), "user-1", post.id)
	require.Error(t, err)
	require.False(t, post.rendition(t, "account-1").ReconnectAskAt.IsZero())

	jobID, err := post.posts.RetryRendition(t.Context(), "user-1", post.id, "account-1", "")
	require.NoError(t, err)
	jobs := post.jobs(t)
	require.Len(t, jobs, 1, "the job that waited is gone")
	require.Equal(t, jobID, jobs[0].ID)
	require.NotEqual(t, waiting.ID, jobID)
	require.WithinDuration(t, time.Now(), jobs[0].RunAt, time.Minute)
	rendition := post.rendition(t, "account-1")
	require.True(t, rendition.ReconnectAskAt.IsZero())
	require.Equal(t, models.RenditionStatusScheduled, rendition.Status)
	var payload map[string]string
	require.NoError(t, json.Unmarshal([]byte(jobs[0].Payload), &payload))
	receipts, err := publicationauth.ValidateBatch(t.Context(), post.db, publicationauth.ValidateInput{
		BatchID: payload["authorization_batch_id"], PublicationID: post.id, RenditionID: rendition.ID,
		JobID: jobID, Action: publicationauth.ActionPublish, ExecutionIntent: "production", ScheduledAt: jobs[0].RunAt,
	})
	require.NoError(t, err)
	require.Equal(t, "user-1", receipts[0].ActorUserID)
	post.requireStillOut(t)

	// The answer counts once.
	_, err = post.posts.RetryRendition(t.Context(), "user-1", post.id, "account-1", "")
	require.Error(t, err)
	require.Len(t, post.jobs(t), 1)
}

func TestALatePostCanBeEditedMovedAndCancelledInstead(t *testing.T) {
	t.Parallel()
	post := newWaitingPost(t).asked(t)
	askedAt := post.rendition(t, "account-1").ReconnectAskAt
	text := "Harbour lights, second draft"
	require.NoError(t, post.change(t, PublicationUpdateBody{
		SourceText: &text, Segments: []PublicationSegmentInput{{Body: text}},
		Renditions: []RenditionInput{{SocialAccountID: "account-2", Body: text}, {SocialAccountID: "account-1", Body: text}},
	}))
	edited := post.rendition(t, "account-1")
	require.Equal(t, text, edited.Body)
	require.True(t, edited.ReconnectAskAt.Equal(askedAt), "the question stands")
	require.True(t, edited.ReconnectWaitAt.IsZero())
	require.WithinDuration(t, reconnectwait.Until(askedAt), post.jobs(t)[0].RunAt, time.Second)

	later := time.Now().UTC().Add(72 * time.Hour).Truncate(time.Second)
	require.NoError(t, post.change(t, PublicationUpdateBody{ScheduledAt: &later}))
	require.True(t, post.rendition(t, "account-1").ReconnectAskAt.IsZero())
	require.Len(t, post.jobs(t), 1)
	require.WithinDuration(t, later, post.jobs(t)[0].RunAt, time.Second)

	cancelled := newWaitingPost(t).asked(t)
	require.NoError(t, cancelled.posts.Cancel(t.Context(), "user-1", cancelled.id, cancelled.load(t).Revision))
	require.Empty(t, cancelled.jobs(t))
	require.True(t, cancelled.rendition(t, "account-1").ReconnectAskAt.IsZero())
	cancelled.requireStillOut(t)
}

func TestAWaitingDestinationSaysUntilWhen(t *testing.T) {
	t.Parallel()
	rendition := models.Rendition{Status: models.RenditionStatusScheduled, ReconnectWaitAt: time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC)}
	require.Equal(t, "2027-01-11T09:00:00Z", renditionResponse(rendition, nil).ReconnectWaitUntil)
	require.Empty(t, renditionResponse(rendition, nil).LateAnswerUntil)
	status := mcpPublicationStatusFromResponse(PublicationResponse{Renditions: []RenditionResponse{
		{ReconnectWaitUntil: "2027-01-12T09:00:00Z"}, {ReconnectWaitUntil: "2027-01-11T09:00:00Z"}, {LateAnswerUntil: "2027-01-10T09:00:00Z"}, {},
	}})
	require.Equal(t, "2027-01-11T09:00:00Z", status.ReconnectWaitUntil)
	require.Equal(t, "2027-01-10T09:00:00Z", status.LateAnswerUntil)
	rendition.Status = models.RenditionStatusFailed
	require.Empty(t, renditionResponse(rendition, nil).ReconnectWaitUntil)
}
