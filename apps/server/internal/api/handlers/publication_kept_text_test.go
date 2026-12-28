package handlers

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"

	"github.com/openpost/backend/internal/capabilities"
	"github.com/openpost/backend/internal/services/publicationlink"
	"github.com/openpost/backend/internal/services/publicationpoll"
	"github.com/stretchr/testify/require"
)

// A choice is a poll or a link card on a shared part, for every account.
type choice struct {
	settings map[string]any
	// below is what it adds to the text, and with what goes out beside it.
	below, with string
}

func choices() map[string]choice {
	forAll := func(choice map[string]any) map[string]any {
		return map[string]any{"account-1": choice, "account-2": choice}
	}
	poll := func(mode string) map[string]any {
		return map[string]any{publicationpoll.SettingsKey: map[string]any{
			"question": "Which?", "duration_seconds": 86400,
			"options":      []any{map[string]any{"id": "1", "text": "Red"}, map[string]any{"id": "2", "text": "Blue"}},
			"destinations": forAll(map[string]any{"mode": mode}),
		}}
	}
	return map[string]choice{
		"text poll":   {settings: poll("text"), below: "\n\nWhich?\n1. Red\n2. Blue"},
		"native poll": {settings: poll("native"), below: "\n\nWhich?", with: "poll_options: Red\nBlue"},
		"link card": {settings: map[string]any{
			publicationlink.SettingsKey: map[string]any{"destinations": forAll(map[string]any{"mode": "custom", "url": "https://example.com/card"})},
		}, with: "url: https://example.com/card"},
	}
}

// own is the second account's thread: its own text for a part, or "" where it
// sends the shared one. A part it leaves out is nil.
func (s *sentThread) own(t *testing.T, on int, settings map[string]any, texts ...*string) {
	t.Helper()
	ids := s.sharedIDs(t)
	parts := make([]PublicationSegmentInput, len(ids))
	var rows []RenditionSegmentInput
	for index, body := range []string{"One", "Two", "Three"} {
		parts[index] = PublicationSegmentInput{ID: ids[index], Body: body}
		if index == on {
			parts[index].Settings = settings
		}
		if texts[index] == nil {
			continue
		}
		row := RenditionSegmentInput{PublicationSegmentID: ids[index]}
		if *texts[index] != "" {
			row.BodyOverride = texts[index]
		}
		rows = append(rows, row)
	}
	require.NoError(t, s.change(t, PublicationUpdateBody{
		Segments: parts, Renditions: []RenditionInput{{SocialAccountID: "account-1"}, {SocialAccountID: "account-2", Segments: rows}},
	}))
}

// Taking the last part out and adding new ones is what an assistant is told to
// do when one edit does both.
func TestTextKeptOfTheLastPartStaysAboveNewParts(t *testing.T) {
	t.Parallel()
	thread := newSentThread(t, map[string]error{})
	thread.own(t, -1, nil, text(""), text(""), text("Three, mine"))
	for _, texts := range [][]string{{"One", "Two"}, {"One", "Two", "Four", "Five"}, {"One", "Two", "Four", "Five, again"}} {
		structured, _ := thread.tool(t, mcpToolUpdatePub, map[string]any{"segments": bodies(texts...).Segments, "expected_revision": thread.load(t).Revision})
		require.Equal(t, []any{map[string]any{
			"social_account_id": "account-2", "target_key": "x", "platform": "x", "username": "second", "reason": "own_version", "fields": []any{"text"},
		}}, structured["accounts_not_updated"], texts)
	}
	thread.send(t)
	require.Equal(t, []string{"One", "Two", "Three, mine", "Four", "Five, again"}, thread.platform.asked["x-2"])
	require.Equal(t, []string{"One", "Two", "Four", "Five, again"}, thread.platform.asked["x-1"])
}

// echo saves every account the way it was read, as a client does that changes
// something else.
func (s *sentThread) echo(t *testing.T) {
	t.Helper()
	structured, _ := s.tool(t, mcpToolPubRenditions, map[string]any{"variants": s.read(t)})
	require.NotContains(t, structured, "accounts_not_updated")
}

// read is every account the way a client reads it, without the fields it left out.
func (s *sentThread) read(t *testing.T, leftOut ...string) []map[string]any {
	t.Helper()
	post, err := s.posts.Get(t.Context(), "user-1", s.id)
	require.NoError(t, err)
	variants := make([]map[string]any, 0, len(post.Renditions))
	for _, rendition := range post.Renditions {
		encoded, err := json.Marshal(rendition.Segments)
		require.NoError(t, err)
		var rows []map[string]any
		require.NoError(t, json.Unmarshal(encoded, &rows))
		for _, row := range rows {
			maps.DeleteFunc(row, func(key string, _ any) bool {
				return slices.Contains(leftOut, key) || !slices.Contains([]string{
					"publication_segment_id", "part_removed", "body_override", "title_override", "description_override", "url_override", "media_inherited", "settings",
				}, key)
			})
		}
		variants = append(variants, map[string]any{"social_account_id": rendition.SocialAccountID, "segments": rows})
	}
	return variants
}

func TestAPollOrLinkCardGoesOutWithItsOwnPart(t *testing.T) {
	t.Parallel()
	for name, choice := range choices() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			thread := newSentThread(t, map[string]error{})
			thread.own(t, 1, choice.settings, text("One, mine"), text("Two, mine"), text(""))
			require.Equal(t, map[string]string{"account-2": "own_version: text"}, thread.edit(t, bodies("Two", "Three")))
			thread.echo(t)
			require.Equal(t, map[string]string{"account-2": "own_version: text"}, thread.edit(t, bodies("Two", "Three, again")))
			require.Empty(t, thread.issues(t))
			thread.send(t)
			require.Equal(t, []string{"One, mine", "Two, mine" + choice.below, "Three, again"}, thread.platform.asked["x-2"])
			require.Equal(t, []string{"", choice.with, ""}, thread.platform.with["x-2"])
			require.Equal(t, []string{"Two" + choice.below, "Three, again"}, thread.platform.asked["x-1"])
			require.Equal(t, []string{choice.with, ""}, thread.platform.with["x-1"])
		})
	}
}

func TestAnAccountWithoutThePartGetsNoPollOrLinkCard(t *testing.T) {
	t.Parallel()
	for name, choice := range choices() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			thread := newSentThread(t, map[string]error{})
			thread.own(t, 1, choice.settings, text(""), nil, text("Three, mine"))
			require.Equal(t, map[string]string{"account-2": "own_version: text"}, thread.edit(t, bodies("One", "Two")))
			thread.echo(t)
			require.Equal(t, map[string]string{"account-2": "own_version: text"}, thread.edit(t, bodies("One, again", "Two")))
			require.Empty(t, thread.issues(t))
			thread.send(t)
			require.Equal(t, []string{"One, again", "Three, mine"}, thread.platform.asked["x-2"])
			require.Equal(t, []string{"", ""}, thread.platform.with["x-2"])
			require.Equal(t, []string{"One, again", "Two" + choice.below}, thread.platform.asked["x-1"])
		})
	}
}

// The part with the poll or the card goes, and the account's own text for it
// stays. The naming says that the choice went, and nothing brings it back.
func TestTheNamingSaysWhatWentWithThePart(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ lost, said string }{
		"text poll":   {lost: "poll", said: "poll"},
		"native poll": {lost: "poll", said: "poll"},
		"link card":   {lost: "link_card", said: "link card"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			thread := newSentThread(t, map[string]error{})
			mine := "Two, mine https://example.com/mine"
			thread.own(t, 1, choices()[name].settings, text(""), &mine, text(""))
			structured, message := thread.tool(t, mcpToolUpdatePub, map[string]any{"segments": bodies("One", "Three").Segments})
			require.Equal(t, []any{map[string]any{
				"social_account_id": "account-2", "target_key": "x", "platform": "x", "username": "second",
				"reason": "own_version", "fields": []any{"text"}, "lost": []any{test.lost},
			}}, structured["accounts_not_updated"])
			require.Contains(t, message, "x @second (has its own version: text; gone with the removed part: "+test.said+").")
			thread.echo(t)
			require.Equal(t, map[string]string{"account-2": "own_version: text"}, thread.edit(t, bodies("One", "Three", "Four")))
			require.Empty(t, thread.issues(t))
			thread.send(t)
			require.Equal(t, []string{"One", mine, "Three", "Four"}, thread.platform.asked["x-2"])
			card := ""
			if test.lost == "link_card" {
				card = "url: https://example.com/mine"
			}
			require.Equal(t, []string{"", card, "", ""}, thread.platform.with["x-2"])
			require.Equal(t, []string{"One", "Three", "Four"}, thread.platform.asked["x-1"])
		})
	}
}

// With nothing but kept text left, one row does not become the whole thread in
// one post.
func TestAnAccountLeftWithOnlyKeptTextSendsJustThat(t *testing.T) {
	t.Parallel()
	for name, choice := range choices() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			thread := newSentThread(t, map[string]error{})
			thread.own(t, 2, choice.settings, text("One, mine"), text(""), nil)
			require.Equal(t, map[string]string{"account-2": "own_version: text"}, thread.edit(t, bodies("Three")))
			require.Equal(t, map[string]string{"account-2": "own_version: text"}, thread.edit(t, bodies("Three", "Four")))
			thread.echo(t)
			require.Empty(t, thread.issues(t))
			thread.send(t)
			require.Equal(t, []string{"One, mine"}, thread.platform.asked["x-2"])
			require.Equal(t, []string{""}, thread.platform.with["x-2"])
			require.Equal(t, []string{"Three" + choice.below, "Four"}, thread.platform.asked["x-1"])
		})
	}
}

// A first comment hangs on the first part. When that part goes and the account
// does not send the next one, the comment must not stand for it.
func TestAFirstCommentNeverStandsForAPart(t *testing.T) {
	t.Parallel()
	for name, choice := range choices() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			thread := newSentThread(t, map[string]error{})
			ids := thread.sharedIDs(t)
			require.NoError(t, thread.change(t, PublicationUpdateBody{
				Segments: []PublicationSegmentInput{{ID: ids[0], Body: "One"}, {ID: ids[1], Body: "Two", Settings: choice.settings}, {ID: ids[2], Body: "Three"}},
				Renditions: []RenditionInput{{SocialAccountID: "account-1"}, {SocialAccountID: "account-2", Segments: []RenditionSegmentInput{
					{PublicationSegmentID: ids[0], BodyOverride: text("One, mine")}, {PublicationSegmentID: ids[2]}, {PublicationSegmentID: ids[0], BodyOverride: text("A comment")},
				}}},
			}))
			require.Equal(t, map[string]string{"account-2": "own_version: text"}, thread.edit(t, bodies("Two", "Three")))
			thread.echo(t)
			thread.send(t)
			require.Equal(t, []string{"One, mine", "Three", "A comment"}, thread.platform.asked["x-2"])
			require.Equal(t, []string{"", "", ""}, thread.platform.with["x-2"])
		})
	}
}

// What is out keeps its words when its part goes.
func TestTheRecordOfWhatWentOutKeepsItsWords(t *testing.T) {
	t.Parallel()
	post := newSharedPost(t, false, "One", "Two")
	post.edit(t, bodies("Two"))
	loaded, err := post.posts.Get(t.Context(), "user-1", post.id)
	require.NoError(t, err)
	for _, rendition := range loaded.Renditions {
		if rendition.SocialAccountID != "account-3" {
			continue
		}
		require.Equal(t, "One", rendition.Segments[0].Body)
		require.True(t, rendition.Segments[0].PartRemoved)
		require.Equal(t, "Two", rendition.Segments[1].Body)
		require.False(t, rendition.Segments[1].PartRemoved)
	}
}

func (s *sentThread) issues(t *testing.T) []capabilities.ValidationIssue {
	t.Helper()
	issues, err := s.handler.publicationHandler().validatePublicationByIDWithDB(t.Context(), s.db, s.id)
	require.NoError(t, err)
	return issues
}
