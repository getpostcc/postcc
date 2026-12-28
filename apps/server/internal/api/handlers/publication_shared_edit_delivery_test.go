package handlers

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/lifecycle"
	"github.com/stretchr/testify/require"
)

func bodies(texts ...string) PublicationUpdateBody {
	var input PublicationUpdateBody
	for _, body := range texts {
		input.Segments = append(input.Segments, PublicationSegmentInput{Body: body})
	}
	return input
}

// In a thread that stopped half-way only the parts that are not out yet can
// take the new text.
func TestSharedTextReachesWhatIsStillToGoOut(t *testing.T) {
	t.Parallel()
	thread := newThreadOutInPart(t)
	require.NoError(t, thread.retry(t, "account-1"))
	out := thread.rows(t, "account-2")[:2]

	require.Empty(t, thread.edit(t, bodies("One", "Two", "Three, again")), "both accounts still had this part to send")
	require.Equal(t, map[string]string{"account-1": "partly_published: text", "account-2": "partly_published: text"},
		thread.edit(t, bodies("One, again", "Two, again", "Three, again")))
	require.Equal(t, []string{"One", "Two, again", "Three, again"}, thread.parts(t, "account-1"))
	require.Equal(t, []string{"One", "Two", "Three, again"}, thread.parts(t, "account-2"))
	require.Equal(t, out, thread.rows(t, "account-2")[:2])

	thread.send(t)
	require.Equal(t, []string{"One", "Two", "Two, again", "Three, again"}, thread.platform.asked["x-1"])
	require.Len(t, thread.platform.asked["x-2"], 3, "an edit sends nothing to an account that failed")
	require.NoError(t, thread.retry(t, "account-2"))
	thread.send(t)
	require.Equal(t, []string{"One", "Two", "Three", "Three, again"}, thread.platform.asked["x-2"])
}

func TestSharedTextLeavesAnUnclearAccount(t *testing.T) {
	t.Parallel()
	thread := newSentThread(t, map[string]error{"x-1 Two": errNoAnswer, "x-2 Three": errRefused})
	thread.send(t)
	clear(thread.platform.answers)
	require.ErrorContains(t, thread.retry(t, "account-1"), lifecycle.ErrRetryNeedsRecovery.Error())
	require.NoError(t, thread.retry(t, "account-2"))
	before := thread.rows(t, "account-1")

	require.Equal(t, map[string]string{"account-1": "unclear: text"}, thread.edit(t, bodies("One", "Two", "Three, again")))
	require.Equal(t, before, thread.rows(t, "account-1"), "it may be out with this text")
	thread.send(t)
	require.Equal(t, []string{"One", "Two"}, thread.platform.asked["x-1"])
	require.Equal(t, []string{"One", "Two", "Three", "Three, again"}, thread.platform.asked["x-2"])
}

// account-1 is disconnected and waits, account-2 failed.
func TestSharedTextReachesAccountsThatCannotSendNow(t *testing.T) {
	t.Parallel()
	post := newPostWaitingFor(t, time.Hour)
	post.addPhotos(t, "photo-1")
	exec := func(query string, args ...any) {
		_, err := post.db.ExecContext(t.Context(), query, args...)
		require.NoError(t, err)
	}
	exec("UPDATE renditions SET status = 'failed', error_message = 'too long', external_id = '' WHERE publication_id = ? AND social_account_id = 'account-2'", post.id)
	exec("UPDATE social_accounts SET is_active = false WHERE id = 'account-1'")
	waiting, failed, jobs := post.rendition(t, "account-1"), post.rendition(t, "account-2"), post.jobs(t)

	require.Empty(t, post.edit(t, bodies("Harbour")))
	for _, account := range []string{"account-1", "account-2"} {
		require.Equal(t, []string{"Harbour"}, post.parts(t, account))
	}
	after := post.rendition(t, "account-1")
	require.Equal(t, []any{waiting.Status, waiting.ReconnectWaitAt}, []any{after.Status, after.ReconnectWaitAt})
	require.Equal(t, []string{failed.ID, models.RenditionStatusFailed, "too long"}, []string{post.rendition(t, "account-2").ID, post.rendition(t, "account-2").Status, post.rendition(t, "account-2").ErrorMessage})
	require.Len(t, post.jobs(t), len(jobs))

	input := bodies("Harbour")
	input.Segments[0].Media = []PublicationMediaInput{{MediaID: "photo-1"}}
	revision := post.load(t).Revision
	require.ErrorContains(t, post.change(t, input), failedDestinationTakesTextOnly)
	require.Equal(t, revision, post.load(t).Revision)
}

func TestSharedTextLeavesTheTimeOfAnAccount(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		scheduled bool
		at        time.Duration
	}{
		"still to come":     {scheduled: true, at: 48 * time.Hour},
		"passed in a draft": {at: -time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			post := newSharedPost(t, test.scheduled, "One")
			at := time.Now().UTC().Add(test.at).Truncate(time.Second)
			_, err := post.db.ExecContext(t.Context(), "UPDATE renditions SET schedule_override = ? WHERE id = ?", at, post.rendition(t, "account-1").ID)
			require.NoError(t, err)
			post.edit(t, bodies("Dawn"))
			require.Equal(t, []string{"Dawn"}, post.parts(t, "account-1"))
			require.WithinDuration(t, at, post.rendition(t, "account-1").ScheduleOverride, 0)
			require.True(t, post.rendition(t, "account-2").ScheduleOverride.IsZero())
			if test.scheduled {
				require.Len(t, post.jobs(t), 2)
			}
		})
	}
}

// The picture some accounts make of the text is part of what went out.
func TestSharedTextLeavesTheCardThatIsOut(t *testing.T) {
	t.Parallel()
	post := newSharedPost(t, false, "One")
	_, err := post.db.ExecContext(t.Context(), "UPDATE social_accounts SET platform = 'pixelfed' WHERE id IN ('account-1', 'account-3')")
	require.NoError(t, err)
	_, err = post.db.ExecContext(t.Context(), "UPDATE renditions SET status = 'draft', external_id = '' WHERE publication_id = ?", post.id)
	require.NoError(t, err)
	_, err = post.db.ExecContext(t.Context(), "UPDATE rendition_segments SET status = 'draft', external_id = '' WHERE rendition_id IN (SELECT id FROM renditions WHERE publication_id = ?)", post.id)
	require.NoError(t, err)
	require.NoError(t, post.change(t, PublicationUpdateBody{Segments: bodies("Dusk").Segments, Renditions: []RenditionInput{
		{SocialAccountID: "account-1", Settings: map[string]any{"text_card": "always"}}, {SocialAccountID: "account-3", Settings: map[string]any{"text_card": "always"}},
	}}))
	before, card := post.mediaOf(t, "account-1"), post.mediaOf(t, "account-3")
	require.Len(t, before, 1)
	require.Len(t, card, 1)
	_, err = post.db.ExecContext(t.Context(), "UPDATE renditions SET status = 'published', external_id = 'out-1' WHERE publication_id = ? AND social_account_id = 'account-3'", post.id)
	require.NoError(t, err)
	out := post.rows(t, "account-3")

	require.Equal(t, map[string]string{"account-3": "published: text"}, post.edit(t, bodies("Dawn")))
	require.NotEqual(t, before, post.mediaOf(t, "account-1"))
	require.Len(t, post.mediaOf(t, "account-1"), 1)
	require.Equal(t, card, post.mediaOf(t, "account-3"))
	require.Equal(t, out, post.rows(t, "account-3"))
	kept, err := post.db.NewSelect().Model((*models.MediaAttachment)(nil)).Where("id = ?", card[0]).Exists(t.Context())
	require.NoError(t, err)
	require.True(t, kept)
}

func (p *waitingPost) tool(t *testing.T, name string, args map[string]any) (map[string]any, string) {
	t.Helper()
	args["post_id"] = p.id
	if args["expected_revision"] == nil {
		args["expected_revision"] = p.load(t).Revision
	}
	out := mcpCallOperation(t, p.mcpTestServer, "web-token", "edit", name, args)
	structured := mcpStructuredContent(t, out)
	return structured, out["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
}

// An assistant asked to rewrite a post sends only its parts, without IDs.
func TestWhatAnAssistantRewritesGoesOut(t *testing.T) {
	t.Parallel()
	for name, args := range map[string]map[string]any{
		"the edit tool":          {},
		"the edit tool with key": {"idempotency_key": "rewrite-1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			thread := newSentThread(t, map[string]error{})
			args["segments"] = bodies("One, again", "Two", "Three, again").Segments
			structured, message := thread.tool(t, mcpToolUpdatePub, args)
			require.NotContains(t, structured, "accounts_not_updated")
			require.Equal(t, "Post updated: "+thread.id, message)
			thread.send(t)
			for _, account := range []string{"x-1", "x-2"} {
				require.Equal(t, []string{"One, again", "Two", "Three, again"}, thread.platform.asked[account])
			}
		})
	}
}

// What a part leaves out stays, and what it empties goes.
func TestAnEditTellsEmptyFromLeftOut(t *testing.T) {
	t.Parallel()
	post := newSharedPost(t, false, "One")
	post.addPhotos(t, "photo-1")
	id := post.sharedIDs(t)[0]
	require.NoError(t, post.change(t, PublicationUpdateBody{
		Segments:   []PublicationSegmentInput{{ID: id, Body: "One", Title: "Dusk", Description: "At the harbour", URL: "https://example.com/dusk", Media: []PublicationMediaInput{{MediaID: "photo-1"}}}},
		Renditions: []RenditionInput{{SocialAccountID: "account-1"}},
	}))
	stored := func() []string {
		row := post.rows(t, "account-1")[0]
		return append([]string{row.Body, row.Title, row.Description, row.URL}, post.mediaOf(t, "account-1")...)
	}
	post.tool(t, mcpToolUpdatePub, map[string]any{"segments": []map[string]any{{"body": "Two"}}})
	require.Equal(t, []string{"Two", "Dusk", "At the harbour", "https://example.com/dusk", "photo-1"}, stored())
	post.tool(t, mcpToolUpdatePub, map[string]any{"segments": []map[string]any{{"body": "Two", "title": "", "url": "", "media": []any{}}}})
	require.Equal(t, []string{"Two", "", "At the harbour", ""}, stored())
	post.tool(t, mcpToolUpdatePub, map[string]any{"segments": []map[string]any{{"body": "Two", "description": ""}}})
	require.Equal(t, []string{"Two", "", "", ""}, stored())

	refused := mcpCallOperation(t, post.mcpTestServer, "web-token", "edit", mcpToolUpdatePub, map[string]any{
		"post_id": post.id, "expected_revision": post.load(t).Revision, "segments": []map[string]any{{"text": "Three"}},
	})
	require.Contains(t, mcpErrorMessage(t, refused), "invalid update_post arguments")
}

func TestAnAssistantHearsWhichAccountsDidNotFollow(t *testing.T) {
	t.Parallel()
	for _, detail := range []string{"summary", "full"} {
		t.Run(detail, func(t *testing.T) {
			t.Parallel()
			post := newSharedPost(t, true, "One", "Two")
			args := map[string]any{"detail": detail, "idempotency_key": "rewrite-1", "segments": bodies("One, again", "Two").Segments, "expected_revision": post.load(t).Revision}
			for range 2 {
				structured, message := post.tool(t, mcpToolUpdatePub, args)
				require.Equal(t, []any{
					map[string]any{"social_account_id": "account-2", "target_key": "x", "platform": "x", "username": "account-2", "reason": "own_version", "fields": []any{"text"}},
					map[string]any{"social_account_id": "account-3", "target_key": "x", "platform": "x", "username": "account-3", "reason": "published", "fields": []any{"text"}},
				}, structured["accounts_not_updated"])
				require.Equal(t, "Post updated: "+post.id+". Not every account took all of the change. Check what these have now: x @account-2 (has its own version: text); x @account-3 (published already: text).", message)
			}
			require.Equal(t, []string{"One, again", "Two"}, post.parts(t, "account-1"))
			require.Equal(t, []string{"One, in my words", "Two, in my words"}, post.parts(t, "account-2"))
			require.Equal(t, []string{"One", "Two"}, post.parts(t, "account-3"))

			// What the assistant is told to do for an account with its own version.
			ids := post.sharedIDs(t)
			post.tool(t, mcpToolPubRenditions, map[string]any{"variants": []map[string]any{
				{"social_account_id": "account-1"}, {"social_account_id": "account-3"},
				{"social_account_id": "account-2", "segments": []map[string]any{{"publication_segment_id": ids[0], "body_override": "Mine, again"}, {"publication_segment_id": ids[1]}}},
			}})
			require.Equal(t, []string{"One, again", "Two"}, post.parts(t, "account-1"))
			require.Equal(t, []string{"Mine, again", "Two"}, post.parts(t, "account-2"))
			require.Equal(t, []string{"One", "Two"}, post.parts(t, "account-3"))
		})
	}
}

// A planned post goes out with the accounts' new versions at its time.
func TestAPlannedPostGoesOutAfterAnAccountIsRewritten(t *testing.T) {
	t.Parallel()
	one := "One, in my words"
	for name, rewrite := range map[string]func(*testing.T, *sentThread){
		"one account": func(t *testing.T, thread *sentThread) {
			require.NoError(t, thread.rewrite(t, "account-1", one, "Two", "Three"))
		},
		"the variants tool": func(t *testing.T, thread *sentThread) {
			thread.tool(t, mcpToolPubRenditions, thread.variants(t, one))
		},
		"the variants tool with key": func(t *testing.T, thread *sentThread) {
			args := thread.variants(t, one)
			args["idempotency_key"] = "variants-1"
			thread.tool(t, mcpToolPubRenditions, args)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			thread := newSentThread(t, map[string]error{})
			planned := thread.load(t).ScheduledAt
			rewrite(t, thread)
			require.Equal(t, planned, thread.load(t).ScheduledAt)
			require.Len(t, thread.jobs(t), 1)
			thread.send(t)
			require.Equal(t, []string{one, "Two", "Three"}, thread.platform.asked["x-1"])
			require.Equal(t, []string{"One", "Two", "Three"}, thread.platform.asked["x-2"])
			require.Equal(t, models.PublicationStatusPublished, thread.load(t).Status)
		})
	}
}

func (s *sentThread) variants(t *testing.T, first string) map[string]any {
	t.Helper()
	ids := s.sharedIDs(t)
	return map[string]any{"variants": []map[string]any{
		{"social_account_id": "account-1", "segments": []map[string]any{{"publication_segment_id": ids[0], "body_override": first}, {"publication_segment_id": ids[1]}, {"publication_segment_id": ids[2]}}},
		{"social_account_id": "account-2"},
	}}
}
