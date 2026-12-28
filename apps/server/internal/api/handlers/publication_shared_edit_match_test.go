package handlers

import (
	"testing"

	"github.com/openpost/backend/internal/capabilities"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/publicationlink"
	"github.com/openpost/backend/internal/services/publicationpoll"
	"github.com/stretchr/testify/require"
)

// newPlainPost is a thread on two accounts that share all of it.
func newPlainPost(t *testing.T, parts ...PublicationSegmentInput) *waitingPost {
	t.Helper()
	bodies := make([]string, len(parts))
	for index, part := range parts {
		bodies[index] = part.Body
	}
	post := newSharedPost(t, false, bodies...)
	post.addPhotos(t, "photo-1", "photo-2")
	_, err := post.db.ExecContext(t.Context(), "DELETE FROM renditions WHERE publication_id = ? AND social_account_id = 'account-3'", post.id)
	require.NoError(t, err)
	for index, id := range post.sharedIDs(t) {
		parts[index].ID = id
	}
	require.NoError(t, post.change(t, PublicationUpdateBody{Segments: parts, Renditions: []RenditionInput{{SocialAccountID: "account-1"}, {SocialAccountID: "account-2"}}}))
	return post
}

// sharedParts are the texts of the post with the pictures of each part.
func (p *waitingPost) sharedParts(t *testing.T) []string {
	t.Helper()
	var parts []string
	require.NoError(t, p.db.NewRaw(`SELECT concat_ws(' + ', s.body, (SELECT string_agg(m.media_id, ' + ' ORDER BY m.display_order) FROM publication_segment_media AS m WHERE m.segment_id = s.id)) FROM publication_segments AS s WHERE s.publication_id = ? ORDER BY s.position`, p.id).Scan(t.Context(), &parts))
	return parts
}

// An edit without IDs changes the words of a part and the number of parts at
// once. What a part has beside its shared text must not end up on another one.
func TestAnEditThatFitsSeveralPartsAsksForTheirIDs(t *testing.T) {
	t.Parallel()
	photo := func(id string) []PublicationMediaInput { return []PublicationMediaInput{{MediaID: id}} }
	own := func(place int, change func(row *RenditionSegmentInput)) func(ids []string) []RenditionSegmentInput {
		return func(ids []string) []RenditionSegmentInput {
			rows := make([]RenditionSegmentInput, len(ids))
			for index, id := range ids {
				rows[index].PublicationSegmentID = id
			}
			change(&rows[place])
			return rows
		}
	}
	apart := false
	for name, test := range map[string]struct {
		stored []PublicationSegmentInput
		// own are the rows of account-2.
		own    func(ids []string) []RenditionSegmentInput
		texts  []string
		refuse bool
		// ids are the parts the new ones are, for the edit that names them.
		ids  []int
		want []string
		mine []string
	}{
		"a part more, and the one with a picture reworded": {
			stored: []PublicationSegmentInput{{Body: "A"}, {Body: "B", Media: photo("photo-1")}, {Body: "C"}},
			texts:  []string{"A", "Something new", "B, reworded", "C"}, refuse: true,
			ids: []int{0, -1, 1, 2}, want: []string{"A", "Something new", "B, reworded + photo-1", "C"},
			mine: []string{"A", "Something new", "B, reworded", "C"},
		},
		"the first part gone, and the second reworded": {
			stored: []PublicationSegmentInput{{Body: "A", Media: photo("photo-1")}, {Body: "B"}, {Body: "C"}},
			texts:  []string{"B, reworded", "C"}, refuse: true,
			ids: []int{1, 2}, want: []string{"B, reworded", "C"}, mine: []string{"B, reworded", "C"},
		},
		"an account's own text for the reworded part": {
			stored: []PublicationSegmentInput{{Body: "A"}, {Body: "B"}, {Body: "C"}},
			own:    own(1, func(row *RenditionSegmentInput) { row.BodyOverride = text("My B") }),
			texts:  []string{"A", "Something new", "B, reworded", "C"}, refuse: true,
			ids: []int{0, -1, 1, 2}, want: []string{"A", "Something new", "B, reworded", "C"},
			mine: []string{"A", "Something new", "My B", "C"},
		},
		"an account's own picture for the reworded part": {
			stored: []PublicationSegmentInput{{Body: "A"}, {Body: "B"}},
			own: own(1, func(row *RenditionSegmentInput) {
				row.MediaInherited, row.Media = &apart, photo("photo-2")
			}),
			texts: []string{"A", "Something new", "B, reworded"}, refuse: true,
			ids: []int{0, -1, 1}, want: []string{"A", "Something new", "B, reworded"}, mine: []string{"A", "Something new", "B, reworded"},
		},
		"an account's own setting for the reworded part": {
			stored: []PublicationSegmentInput{{Body: "A"}, {Body: "B"}},
			own:    own(1, func(row *RenditionSegmentInput) { row.Settings = map[string]any{"reply_settings": "following"} }),
			texts:  []string{"A", "Something new", "B, reworded"}, refuse: true,
			ids: []int{0, -1, 1}, want: []string{"A", "Something new", "B, reworded"}, mine: []string{"A", "Something new", "B, reworded"},
		},
		"a poll on the reworded part": {
			stored: []PublicationSegmentInput{{Body: "A"}, {Body: "B", Settings: map[string]any{publicationpoll.SettingsKey: map[string]any{
				"question": "Which?", "duration_seconds": 86400,
				"options":      []any{map[string]any{"id": "1", "text": "Red"}, map[string]any{"id": "2", "text": "Blue"}},
				"destinations": map[string]any{"account-1": map[string]any{"mode": "omit"}, "account-2": map[string]any{"mode": "omit"}},
			}}}},
			texts: []string{"A", "Something new", "B, reworded"}, refuse: true,
			ids: []int{0, -1, 1}, want: []string{"A", "Something new", "B, reworded"}, mine: []string{"A", "Something new", "B, reworded"},
		},
		"one of two parts with the same words": {
			stored: []PublicationSegmentInput{{Body: "Look", Media: photo("photo-1")}, {Body: "Look", Media: photo("photo-2")}},
			texts:  []string{"Look"}, refuse: true,
			ids: []int{1}, want: []string{"Look + photo-2"}, mine: []string{"Look"},
		},
		"another order, and one part reworded": {
			stored: []PublicationSegmentInput{{Body: "A"}, {Body: "B"}, {Body: "C", Media: photo("photo-1")}},
			texts:  []string{"C, reworded", "B", "A"}, refuse: true,
			ids: []int{2, 1, 0}, want: []string{"C, reworded + photo-1", "B", "A"}, mine: []string{"C, reworded", "B", "A"},
		},
		"nothing but shared text": {
			stored: []PublicationSegmentInput{{Body: "A", Media: photo("photo-1")}, {Body: "B"}, {Body: "C"}},
			texts:  []string{"A", "Something new", "B, reworded", "C"},
			want:   []string{"A + photo-1", "Something new", "B, reworded", "C"}, mine: []string{"A", "Something new", "B, reworded", "C"},
		},
		"as many parts as before between two that stay": {
			stored: []PublicationSegmentInput{{Body: "A"}, {Body: "B", Media: photo("photo-1")}, {Body: "C", Media: photo("photo-2")}, {Body: "D"}},
			texts:  []string{"Something new", "A", "B, reworded", "C, reworded", "D"},
			want:   []string{"Something new", "A", "B, reworded + photo-1", "C, reworded + photo-2", "D"},
			mine:   []string{"Something new", "A", "B, reworded", "C, reworded", "D"},
		},
		"only a part more": {
			stored: []PublicationSegmentInput{{Body: "A", Media: photo("photo-1")}, {Body: "B", Media: photo("photo-2")}},
			texts:  []string{"A", "Something new", "B"},
			want:   []string{"A + photo-1", "Something new", "B + photo-2"}, mine: []string{"A", "Something new", "B"},
		},
		"only a part less": {
			stored: []PublicationSegmentInput{{Body: "A", Media: photo("photo-1")}, {Body: "B"}, {Body: "C", Media: photo("photo-2")}},
			texts:  []string{"B", "C"},
			want:   []string{"B", "C + photo-2"}, mine: []string{"B", "C"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			post := newPlainPost(t, test.stored...)
			ids := post.sharedIDs(t)
			if test.own != nil {
				require.NoError(t, post.change(t, PublicationUpdateBody{Renditions: []RenditionInput{{SocialAccountID: "account-1"}, {SocialAccountID: "account-2", Segments: test.own(ids)}}}))
			}
			mine := post.rows(t, "account-2")
			if test.refuse {
				before, parts := post.load(t), post.sharedParts(t)
				require.ErrorContains(t, post.change(t, bodies(test.texts...)), partsNeedTheirIDs)
				require.Equal(t, before, post.load(t))
				require.Equal(t, parts, post.sharedParts(t))
				require.Equal(t, mine, post.rows(t, "account-2"))
			}
			input := bodies(test.texts...)
			for index, place := range test.ids {
				if place >= 0 {
					input.Segments[index].ID = ids[place]
				}
			}
			post.edit(t, input)
			require.Equal(t, test.want, post.sharedParts(t))
			require.Equal(t, test.mine, post.parts(t, "account-2"))
			require.Equal(t, test.texts, post.parts(t, "account-1"))
		})
	}
}

// An assistant reads the refusal, takes the IDs from the post and tries again.
func TestAnAssistantIsAskedForThePartsIDs(t *testing.T) {
	t.Parallel()
	post := newPlainPost(t, PublicationSegmentInput{Body: "A"}, PublicationSegmentInput{Body: "B", Media: []PublicationMediaInput{{MediaID: "photo-1"}}})
	refused := mcpCallOperation(t, post.mcpTestServer, "web-token", "edit", mcpToolUpdatePub, map[string]any{
		"post_id": post.id, "expected_revision": post.load(t).Revision, "segments": bodies("A", "Something new", "B, reworded").Segments,
	})
	require.Contains(t, mcpErrorMessage(t, refused), partsNeedTheirIDs)
}

// Text an account keeps of a part that is gone stays where it was, however
// often the shared text changes afterwards, and the account is named each time.
func TestTextKeptOfAPartThatIsGoneStaysInItsPlace(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		// mine is the place of the part the account has its own text for.
		mine   int
		first  []string
		then   []PublicationUpdateBody
		want   []string
		others []string
	}{
		"between two parts": {
			mine: 1, first: []string{"One", "Two, in my words", "Three"},
			then: []PublicationUpdateBody{{Title: text("Harbour")}, {Title: text("Pier")}},
			want: []string{"One", "Two, in my words", "Three"}, others: []string{"One", "Three"},
		},
		"above the first part": {
			mine: 0, first: []string{"One, in my words", "Two", "Three"},
			then: []PublicationUpdateBody{{Title: text("Harbour")}, bodies("Two, again", "Three")},
			want: []string{"One, in my words", "Two, again", "Three"}, others: []string{"Two, again", "Three"},
		},
		"and the parts around it change": {
			mine: 1, first: []string{"One", "Two, in my words", "Three"},
			then: []PublicationUpdateBody{bodies("One, again", "Three"), bodies("One, again", "Three", "Four")},
			want: []string{"One, again", "Two, in my words", "Three", "Four"}, others: []string{"One, again", "Three", "Four"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			thread := newSentThread(t, map[string]error{})
			ids := thread.sharedIDs(t)
			rows := make([]RenditionSegmentInput, len(ids))
			for index, id := range ids {
				rows[index].PublicationSegmentID = id
			}
			rows[test.mine].BodyOverride = &test.first[test.mine]
			require.NoError(t, thread.change(t, PublicationUpdateBody{Renditions: []RenditionInput{{SocialAccountID: "account-1"}, {SocialAccountID: "account-2", Segments: rows}}}))

			left := []string{"One", "Two", "Three"}
			left = append(left[:test.mine], left[test.mine+1:]...)
			require.Equal(t, map[string]string{"account-2": "own_version: text"}, thread.edit(t, bodies(left...)))
			require.Equal(t, test.first, thread.parts(t, "account-2"))
			for _, input := range test.then {
				require.Equal(t, map[string]string{"account-2": "own_version: text"}, thread.edit(t, input))
			}
			require.Equal(t, test.want, thread.parts(t, "account-2"))
			require.Equal(t, test.others, thread.parts(t, "account-1"))

			thread.send(t)
			require.Equal(t, test.want, thread.platform.asked["x-2"])
			require.Equal(t, test.others, thread.platform.asked["x-1"])
		})
	}
}

// The text kept of the first part hangs on the next one, which has text of its
// own too.
func TestTextKeptBesideOwnTextStaysInItsPlace(t *testing.T) {
	t.Parallel()
	post := newPlainPost(t, bodies("One", "Two", "Three").Segments...)
	ids := post.sharedIDs(t)
	require.NoError(t, post.change(t, PublicationUpdateBody{Renditions: []RenditionInput{{SocialAccountID: "account-1"}, {SocialAccountID: "account-2", Segments: []RenditionSegmentInput{
		{PublicationSegmentID: ids[0], BodyOverride: text("One, mine")}, {PublicationSegmentID: ids[1], BodyOverride: text("Two, mine")}, {PublicationSegmentID: ids[2]},
	}}}}))
	for _, step := range []struct{ shared, own []string }{
		{shared: []string{"Two", "Three"}, own: []string{"One, mine", "Two, mine", "Three"}},
		{shared: []string{"Two", "Three", "Four"}, own: []string{"One, mine", "Two, mine", "Three", "Four"}},
		{shared: []string{"Three", "Four"}, own: []string{"One, mine", "Two, mine", "Three", "Four"}},
	} {
		require.Equal(t, map[string]string{"account-2": "own_version: text"}, post.edit(t, bodies(step.shared...)))
		require.Equal(t, step.own, post.parts(t, "account-2"))
		require.Equal(t, step.shared, post.parts(t, "account-1"))
	}
}

// The kept text hangs on the part before it. The poll and the link card of that
// part go out once, whoever saves the post next.
func TestTextKeptOfAPartTakesNothingFromItsNeighbour(t *testing.T) {
	t.Parallel()
	thread := newSentThread(t, map[string]error{})
	ids := thread.sharedIDs(t)
	choices := func(choice map[string]any) map[string]any {
		return map[string]any{"account-1": choice, "account-2": choice}
	}
	require.NoError(t, thread.change(t, PublicationUpdateBody{
		Segments: []PublicationSegmentInput{{ID: ids[0], Body: "One", Settings: map[string]any{
			publicationpoll.SettingsKey: map[string]any{
				"question": "Which?", "duration_seconds": 86400,
				"options":      []any{map[string]any{"id": "1", "text": "Red"}, map[string]any{"id": "2", "text": "Blue"}},
				"destinations": choices(map[string]any{"mode": "text"}),
			},
			publicationlink.SettingsKey: map[string]any{"destinations": choices(map[string]any{"mode": "custom", "url": "https://example.com/one"})},
		}}, {ID: ids[1], Body: "Two"}, {ID: ids[2], Body: "Three"}},
		Renditions: []RenditionInput{{SocialAccountID: "account-1"}, {SocialAccountID: "account-2", Segments: []RenditionSegmentInput{
			{PublicationSegmentID: ids[0]}, {PublicationSegmentID: ids[1], BodyOverride: text("Two, mine")}, {PublicationSegmentID: ids[2]},
		}}},
	}))
	poll := "One\n\nWhich?\n1. Red\n2. Blue"
	check := func() {
		t.Helper()
		require.Equal(t, []string{poll, "Two, mine", "Three"}, thread.parts(t, "account-2"))
		rows := thread.rows(t, "account-2")
		require.Contains(t, rows[0].SettingsJSON, "https://example.com/one")
		require.NotContains(t, rows[1].SettingsJSON, "https://example.com/one")
	}
	check()

	require.Equal(t, map[string]string{"account-2": "own_version: text"}, thread.edit(t, bodies("One", "Three")))
	check()
	require.NoError(t, thread.change(t, PublicationUpdateBody{Segments: []PublicationSegmentInput{{ID: ids[0], Body: "One"}, {ID: ids[2], Body: "Three"}}}))
	check()

	thread.send(t)
	require.Equal(t, []string{poll, "Two, mine", "Three"}, thread.platform.asked["x-2"])
	require.Equal(t, []string{poll, "Three"}, thread.platform.asked["x-1"])
}

// The way an assistant makes a video: text and a title, no parts. What goes out
// as the video's title has to be the post's.
func TestAChangedTitleReachesTheAccounts(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		tool  map[string]any
		body  string
		title string
	}{
		"only the title":              {tool: map[string]any{"title": "Harbour"}, body: "At dusk", title: "Harbour"},
		"the title and the text":      {tool: map[string]any{"title": "Harbour", "source_text": "At dawn"}, body: "At dawn", title: "Harbour"},
		"the title and the parts":     {tool: map[string]any{"title": "Harbour", "segments": []map[string]any{{"body": "At dawn"}}}, body: "At dawn", title: "Harbour"},
		"a title for the part itself": {tool: map[string]any{"title": "Harbour", "segments": []map[string]any{{"body": "At dawn", "title": "Pier"}}}, body: "At dawn", title: "Pier"},
		"only the text":               {tool: map[string]any{"source_text": "At dawn"}, body: "At dawn", title: "My great video"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			post := newVideoPost(t)
			structured, _ := post.tool(t, mcpToolUpdatePub, test.tool)
			require.NotContains(t, structured, "accounts_not_updated")
			row := post.rows(t, "account-1")[0]
			require.Equal(t, []string{test.body, test.title}, []string{row.Body, row.Title})
			require.Equal(t, test.title, post.rendition(t, "account-1").Title)
		})
	}

	t.Run("with a new list of accounts", func(t *testing.T) {
		t.Parallel()
		post := newVideoPost(t)
		require.NoError(t, post.change(t, PublicationUpdateBody{Title: text("Harbour"), Renditions: []RenditionInput{{SocialAccountID: "account-1"}}}))
		require.Equal(t, "Harbour", post.rows(t, "account-1")[0].Title)
	})
}

func newVideoPost(t *testing.T) *waitingPost {
	t.Helper()
	srv := newMCPTestServer(t)
	_, err := srv.db.ExecContext(t.Context(), "UPDATE social_accounts SET platform = ? WHERE id = 'account-1'", capabilities.ProviderYouTube)
	require.NoError(t, err)
	out := mcpCallOperation(t, srv, "web-token", "edit", mcpToolCreatePub, map[string]any{
		"workspace_id": "ws-1", "content_profile": models.ContentProfileLongVideo, "social_account_ids": []string{"account-1"}, "title": "My great video", "source_text": "At dusk",
	})
	created := mcpStructuredContent(t, out)["post"].(map[string]any)
	post := &waitingPost{mcpTestServer: srv, posts: srv.handler.publicationHandler().publicationApplication(), id: created["id"].(string)}
	require.Equal(t, models.PublicationStatusDraft, post.load(t).Status)
	require.Equal(t, "My great video", post.rows(t, "account-1")[0].Title)
	return post
}
