package handlers

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/providerreadiness"
	"github.com/openpost/backend/internal/services/publicationpoll"
	publicationservice "github.com/openpost/backend/internal/services/publications"
	"github.com/stretchr/testify/require"
)

// newSharedPost is a post on three accounts: one takes the shared text, one has
// its own, and one has the post out already.
func newSharedPost(t *testing.T, scheduled bool, parts ...string) *waitingPost {
	t.Helper()
	srv := newMCPTestServer(t)
	for _, id := range []string{"account-2", "account-3"} {
		_, err := srv.db.NewInsert().Model(&models.SocialAccount{
			ID: id, WorkspaceID: "ws-1", Platform: "x", AccountID: "x-" + id, AccountUsername: id, Slug: "x-" + id,
			AccessTokenEnc: []byte("token"), IsActive: true, CreatedAt: time.Now(),
		}).Exec(t.Context())
		require.NoError(t, err)
	}
	ensurePermissiveProviderReadinessFixture(t, srv.db)
	posts := srv.handler.publicationHandler().publicationApplication()
	later := time.Now().UTC().Add(24 * time.Hour)
	own := RenditionInput{SocialAccountID: "account-2"}
	segments := make([]PublicationSegmentInput, 0, len(parts))
	for _, part := range parts {
		text := part + ", in my words"
		segments = append(segments, PublicationSegmentInput{Body: part})
		own.Segments = append(own.Segments, RenditionSegmentInput{BodyOverride: &text})
	}
	created, err := posts.Create(t.Context(), "user-1", CreatePublicationBody{
		WorkspaceID: "ws-1", ContentProfile: models.ContentProfileThread, ScheduledAt: &later, Segments: segments,
		Renditions: []RenditionInput{{SocialAccountID: "account-1"}, own, {SocialAccountID: "account-3"}},
	})
	require.NoError(t, err)
	if scheduled {
		_, err = posts.Schedule(t.Context(), "user-1", created.ID, created.Revision, providerreadiness.ExecutionIntentProduction)
		require.NoError(t, err)
	}
	post := &waitingPost{mcpTestServer: srv, posts: posts, id: created.ID}
	out := post.rendition(t, "account-3").ID
	_, err = srv.db.ExecContext(t.Context(), "UPDATE renditions SET status = 'published', external_id = 'out-1' WHERE id = ?", out)
	require.NoError(t, err)
	_, err = srv.db.ExecContext(t.Context(), "UPDATE rendition_segments SET status = 'published', external_id = 'out-' || (position + 1) WHERE rendition_id = ?", out)
	require.NoError(t, err)
	return post
}

// edit changes only what all accounts share. It returns why accounts did not
// follow, and in what.
func (p *waitingPost) edit(t *testing.T, input PublicationUpdateBody) map[string]string {
	t.Helper()
	input.ExpectedRevision = p.load(t).Revision
	updated, err := p.posts.updateWithResponse(t.Context(), "user-1", p.id, input)
	require.NoError(t, err)
	missed := map[string]string{}
	for _, account := range updated.AccountsNotUpdated {
		missed[account.SocialAccountID] = account.Reason + ": " + strings.Join(account.Fields, ", ")
		if len(account.Lost) > 0 {
			missed[account.SocialAccountID] += ", lost " + strings.Join(account.Lost, ", ")
		}
	}
	loaded, err := p.posts.Get(t.Context(), "user-1", p.id)
	require.NoError(t, err)
	require.Empty(t, loaded.AccountsNotUpdated, "it is about one edit, not about the post")
	return missed
}

func (p *waitingPost) sharedIDs(t *testing.T) []string {
	t.Helper()
	var ids []string
	require.NoError(t, p.db.NewSelect().Model((*models.PublicationSegment)(nil)).Column("id").Where("publication_id = ?", p.id).Order("position ASC").Scan(t.Context(), &ids))
	return ids
}

// rows are the parts of an account's thread as they are stored, without the
// shared part they belong to or belonged to.
func (p *waitingPost) rows(t *testing.T, account string) []models.RenditionSegment {
	t.Helper()
	var rows []models.RenditionSegment
	require.NoError(t, p.db.NewSelect().Model(&rows).Where("rendition_id = ?", p.rendition(t, account).ID).Order("position ASC").Scan(t.Context()))
	for index := range rows {
		rows[index].PublicationSegmentID, rows[index].PartRemoved = "", false
	}
	return rows
}

func (p *waitingPost) mediaOf(t *testing.T, account string) []string {
	t.Helper()
	var media []string
	require.NoError(t, p.db.NewRaw(`SELECT m.media_id FROM rendition_segment_media AS m JOIN rendition_segments AS s ON s.id = m.rendition_segment_id WHERE s.rendition_id = ? ORDER BY s.position, m.display_order`, p.rendition(t, account).ID).Scan(t.Context(), &media))
	return media
}

func (p *waitingPost) addPhotos(t *testing.T, ids ...string) {
	t.Helper()
	for _, id := range ids {
		_, err := p.db.NewInsert().Model(&models.MediaAttachment{ID: id, WorkspaceID: "ws-1", FileHash: id, FilePath: id + ".jpg", MimeType: "image/jpeg", Width: 1080, Height: 1080, StorageType: "local", AnalysisStatus: "ready", ProcessingStatus: "ready", CreatedAt: time.Now()}).Exec(t.Context())
		require.NoError(t, err)
	}
}

func text(value string) *string { return &value }

func TestSharedTextReachesTheAccounts(t *testing.T) {
	t.Parallel()
	mine := []string{"One, in my words", "Two, in my words"}
	photo := []PublicationMediaInput{{MediaID: "photo-1"}}
	for name, test := range map[string]struct {
		edit func(ids []string) PublicationUpdateBody
		// want is what the account without its own version sends.
		want []string
		// changed are the fields the account with its own text and the one
		// that has the post out already are named for.
		own, out string
	}{
		"parts without their IDs": {
			edit: func([]string) PublicationUpdateBody {
				return PublicationUpdateBody{Segments: []PublicationSegmentInput{{Body: "One, again"}, {Body: "Two, again"}}}
			},
			want: []string{"One, again", "Two, again"}, own: "text", out: "text",
		},
		"parts with their IDs": {
			edit: func(ids []string) PublicationUpdateBody {
				return PublicationUpdateBody{Segments: []PublicationSegmentInput{{ID: ids[0], Body: "One, again"}, {ID: ids[1], Body: "Two"}}}
			},
			want: []string{"One, again", "Two"}, own: "text", out: "text",
		},
		"the source text": {
			edit: func([]string) PublicationUpdateBody { return PublicationUpdateBody{SourceText: text("One, again")} },
			want: []string{"One, again", "Two"}, own: "text", out: "text",
		},
		"another order": {
			edit: func([]string) PublicationUpdateBody {
				return PublicationUpdateBody{Segments: []PublicationSegmentInput{{Body: "Two"}, {Body: "One"}}}
			},
			want: []string{"Two", "One"}, own: "text", out: "text",
		},
		"one more part": {
			edit: func([]string) PublicationUpdateBody {
				return PublicationUpdateBody{Segments: []PublicationSegmentInput{{Body: "Zero"}, {Body: "One"}, {Body: "Two"}}}
			},
			want: []string{"Zero", "One", "Two"}, own: "text", out: "text",
		},
		"one part less": {
			edit: func([]string) PublicationUpdateBody {
				return PublicationUpdateBody{Segments: []PublicationSegmentInput{{Body: "Two"}}}
			},
			want: []string{"Two"}, own: "text", out: "text",
		},
		"new media": {
			edit: func([]string) PublicationUpdateBody {
				return PublicationUpdateBody{Segments: []PublicationSegmentInput{{Body: "One", Media: photo}, {Body: "Two"}}}
			},
			want: []string{"One", "Two"}, out: "media",
		},
		"the title": {
			edit: func([]string) PublicationUpdateBody { return PublicationUpdateBody{Title: text("Harbour")} },
			want: []string{"One", "Two"}, out: "title",
		},
		"the same again": {
			edit: func([]string) PublicationUpdateBody {
				return PublicationUpdateBody{Segments: []PublicationSegmentInput{{Body: "One"}, {Body: "Two"}}}
			},
			want: []string{"One", "Two"},
		},
		"nothing they share": {
			edit: func([]string) PublicationUpdateBody { return PublicationUpdateBody{Audience: text("Sailors")} },
			want: []string{"One", "Two"},
		},
	} {
		for _, scheduled := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, scheduled %t", name, scheduled), func(t *testing.T) {
				t.Parallel()
				post := newSharedPost(t, scheduled, "One", "Two")
				post.addPhotos(t, "photo-1")
				out, outRows := post.rendition(t, "account-3"), post.rows(t, "account-3")

				want := map[string]string{}
				if test.own != "" {
					want["account-2"] = "own_version: " + test.own
				}
				if test.out != "" {
					want["account-3"] = "published: " + test.out
				}
				require.Equal(t, want, post.edit(t, test.edit(post.sharedIDs(t))))
				require.Equal(t, test.want, post.parts(t, "account-1"))
				require.Equal(t, mine, post.parts(t, "account-2"))
				require.Equal(t, test.want[0], post.rendition(t, "account-1").Body)
				require.Equal(t, test.want[0], post.load(t).SourceText)
				require.Equal(t, out, post.rendition(t, "account-3"))
				require.Equal(t, outRows, post.rows(t, "account-3"), "the record of what went out")
				require.Empty(t, post.mediaOf(t, "account-3"))
				if test.out == "media" {
					require.Equal(t, []string{"photo-1"}, post.mediaOf(t, "account-1"))
					require.Equal(t, []string{"photo-1"}, post.mediaOf(t, "account-2"))
				}
				status := models.RenditionStatusDraft
				if scheduled {
					status = models.RenditionStatusScheduled
					require.Len(t, post.jobs(t), 1)
				}
				require.Equal(t, status, post.rendition(t, "account-1").Status)
				require.Equal(t, status, post.rendition(t, "account-2").Status)
			})
		}
	}
}

// Two accounts have something of their own: the one stays apart in just that,
// and takes the rest.
func TestAnAccountKeepsOnlyWhatIsItsOwn(t *testing.T) {
	t.Parallel()
	inherits, apart := true, false
	photo := func(id string) []PublicationMediaInput { return []PublicationMediaInput{{MediaID: id}} }
	parts := func(change ...PublicationSegmentInput) []PublicationSegmentInput { return change }
	poll := map[string]any{
		"question": "What colour?", "duration_seconds": 86400,
		"options":      []any{map[string]any{"id": "1", "text": "Red"}, map[string]any{"id": "2", "text": "Blue"}},
		"destinations": map[string]any{"account-1": map[string]any{"mode": "text"}, "account-3": map[string]any{"mode": "omit"}},
	}
	for name, test := range map[string]struct {
		// before is the account as the composer saves it.
		before func(ids []string) RenditionInput
		shared []PublicationSegmentInput
		edit   PublicationUpdateBody
		// named is set for an edit that gives the parts that stay their IDs.
		named  bool
		missed string
		check  func(t *testing.T, post *waitingPost)
	}{
		"the shared title and text, filled in by the composer": {
			before: func(ids []string) RenditionInput {
				return RenditionInput{Title: "Lights", Description: "One", Segments: []RenditionSegmentInput{
					{PublicationSegmentID: ids[0], Body: "One", Title: "Lights", Description: "One", MediaInherited: &inherits},
					{PublicationSegmentID: ids[1], Body: "Two", MediaInherited: &inherits},
				}}
			},
			edit: PublicationUpdateBody{Title: text("Harbour"), Segments: parts(PublicationSegmentInput{Body: "One, again"}, PublicationSegmentInput{Body: "Two"})},
			check: func(t *testing.T, post *waitingPost) {
				row := post.rows(t, "account-1")[0]
				require.Equal(t, []string{"Harbour", "One, again"}, []string{row.Title, row.Description})
				rendition := post.rendition(t, "account-1")
				require.Equal(t, []string{"Harbour", "One, again"}, []string{rendition.Title, rendition.Description})
			},
		},
		"a title of its own": {
			before: func(ids []string) RenditionInput {
				return RenditionInput{Segments: []RenditionSegmentInput{{PublicationSegmentID: ids[0], TitleOverride: text("Mine")}, {PublicationSegmentID: ids[1]}}}
			},
			edit:   PublicationUpdateBody{Title: text("Harbour"), Segments: parts(PublicationSegmentInput{Body: "One, again"}, PublicationSegmentInput{Body: "Two"})},
			missed: "own_version: title",
			check: func(t *testing.T, post *waitingPost) {
				row := post.rows(t, "account-1")[0]
				require.Equal(t, []string{"One, again", "Mine"}, []string{row.Body, row.Title})
			},
		},
		"a title of its own as a setting": {
			before: func([]string) RenditionInput { return RenditionInput{Settings: map[string]any{"title": "Mine"}} },
			edit:   PublicationUpdateBody{Title: text("Harbour")},
			missed: "own_version: title",
			check: func(t *testing.T, post *waitingPost) {
				require.Contains(t, post.rendition(t, "account-1").SettingsJSON, "Mine")
			},
		},
		"text of its own for one part": {
			before: func(ids []string) RenditionInput {
				return RenditionInput{Segments: []RenditionSegmentInput{{PublicationSegmentID: ids[0]}, {PublicationSegmentID: ids[1], BodyOverride: text("Two, in my words")}}}
			},
			edit:   PublicationUpdateBody{Segments: parts(PublicationSegmentInput{Body: "One, again"}, PublicationSegmentInput{Body: "Two, again"}, PublicationSegmentInput{Body: "Three"})},
			named:  true,
			missed: "own_version: text",
			check: func(t *testing.T, post *waitingPost) {
				require.Equal(t, []string{"One, again", "Two, in my words", "Three"}, post.parts(t, "account-1"))
			},
		},
		"text of its own for a part that goes": {
			before: func(ids []string) RenditionInput {
				return RenditionInput{Segments: []RenditionSegmentInput{{PublicationSegmentID: ids[0]}, {PublicationSegmentID: ids[1], BodyOverride: text("Two, in my words")}}}
			},
			edit:   PublicationUpdateBody{Segments: parts(PublicationSegmentInput{Body: "One, again"})},
			named:  true,
			missed: "own_version: text",
			check: func(t *testing.T, post *waitingPost) {
				require.Equal(t, []string{"One, again", "Two, in my words"}, post.parts(t, "account-1"))
			},
		},
		"media of its own": {
			before: func(ids []string) RenditionInput {
				return RenditionInput{Segments: []RenditionSegmentInput{{PublicationSegmentID: ids[0], MediaInherited: &apart, Media: photo("photo-1")}, {PublicationSegmentID: ids[1]}}}
			},
			edit:   PublicationUpdateBody{Segments: parts(PublicationSegmentInput{Body: "One, again", Media: photo("photo-2")}, PublicationSegmentInput{Body: "Two", Media: photo("photo-2")})},
			missed: "own_version: media",
			check: func(t *testing.T, post *waitingPost) {
				require.Equal(t, []string{"One, again", "Two"}, post.parts(t, "account-1"))
				require.Equal(t, []string{"photo-1", "photo-2"}, post.mediaOf(t, "account-1"))
			},
		},
		"a first comment": {
			before: func(ids []string) RenditionInput {
				return RenditionInput{Segments: []RenditionSegmentInput{{PublicationSegmentID: ids[0]}, {PublicationSegmentID: ids[1]}, {PublicationSegmentID: ids[1], BodyOverride: text("Tickets below"), MediaInherited: &apart}}}
			},
			edit: PublicationUpdateBody{Segments: parts(PublicationSegmentInput{Body: "One, again"}, PublicationSegmentInput{Body: "Two"}, PublicationSegmentInput{Body: "Three", Media: photo("photo-2")})},
			check: func(t *testing.T, post *waitingPost) {
				require.Equal(t, []string{"One, again", "Two", "Three", "Tickets below"}, post.parts(t, "account-1"))
				require.Equal(t, []string{"photo-2"}, post.mediaOf(t, "account-1"))
			},
		},
		"a format of its own": {
			before: func([]string) RenditionInput {
				locked := true
				return RenditionInput{Profile: "thread", OutputProfile: "x.thread", FormatLocked: &locked}
			},
			edit: PublicationUpdateBody{Segments: parts(PublicationSegmentInput{Body: "One"})},
			check: func(t *testing.T, post *waitingPost) {
				rendition := post.rendition(t, "account-1")
				require.True(t, rendition.FormatLocked)
				require.Equal(t, "x.thread", rendition.OutputProfile)
				require.Equal(t, []string{"One"}, post.parts(t, "account-1"))
			},
		},
		"nothing, and media the edit leaves out": {
			shared: parts(PublicationSegmentInput{Body: "One", Description: "At dusk", Media: photo("photo-1")}, PublicationSegmentInput{Body: "Two", Media: photo("photo-2")}),
			edit:   PublicationUpdateBody{Segments: parts(PublicationSegmentInput{Body: "One, again"}, PublicationSegmentInput{Body: "Two, again", Media: []PublicationMediaInput{}})},
			check: func(t *testing.T, post *waitingPost) {
				require.Equal(t, []string{"One, again", "Two, again"}, post.parts(t, "account-1"))
				require.Equal(t, []string{"photo-1"}, post.mediaOf(t, "account-1"))
				require.Equal(t, "At dusk", post.rows(t, "account-1")[0].Description)
			},
		},
		"nothing, and a poll the edit leaves out": {
			shared: parts(PublicationSegmentInput{Body: "One", Settings: map[string]any{publicationpoll.SettingsKey: poll}}, PublicationSegmentInput{Body: "Two"}),
			edit:   PublicationUpdateBody{Segments: parts(PublicationSegmentInput{Body: "Which one?"}, PublicationSegmentInput{Body: "Two"})},
			check: func(t *testing.T, post *waitingPost) {
				require.Equal(t, []string{"Which one?\n\nWhat colour?\n1. Red\n2. Blue", "Two"}, post.parts(t, "account-1"))
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			post := newSharedPost(t, true, "One", "Two")
			post.addPhotos(t, "photo-1", "photo-2")
			ids := post.sharedIDs(t)
			shared := test.shared
			if shared == nil {
				shared = parts(PublicationSegmentInput{Body: "One"}, PublicationSegmentInput{Body: "Two"})
			}
			for index := range shared {
				shared[index].ID = ids[index]
			}
			account := RenditionInput{}
			if test.before != nil {
				account = test.before(ids)
			}
			account.SocialAccountID = "account-1"
			require.NoError(t, post.change(t, PublicationUpdateBody{Title: text("Lights"), Segments: shared, Renditions: []RenditionInput{account, {SocialAccountID: "account-3"}}}))

			if test.named {
				nameParts(test.edit.Segments, ids)
			}
			require.Equal(t, test.missed, post.edit(t, test.edit)["account-1"])
			test.check(t, post)
		})
	}
}

func nameParts(parts []PublicationSegmentInput, ids []string) {
	for index := range min(len(parts), len(ids)) {
		parts[index].ID = ids[index]
	}
}

// Some platforms take a whole thread as one post.
func TestSharedTextReachesAJoinedAccount(t *testing.T) {
	t.Parallel()
	photo := []PublicationMediaInput{{MediaID: "photo-1"}}
	for name, test := range map[string]struct {
		texts   []string
		sources []publicationservice.RenditionSourceOverride
		own     *string
		edit    []PublicationSegmentInput
		want    string
		missed  string
		media   []string
	}{
		"nothing of its own": {
			texts: []string{"One", "Two"},
			edit:  []PublicationSegmentInput{{Body: "One, again"}, {Body: "Two"}, {Body: "Three", Media: photo}},
			want:  "One, again\n\nTwo\n\nThree", media: []string{"photo-1"},
		},
		"a post that becomes a thread": {
			texts: []string{"One"},
			edit:  []PublicationSegmentInput{{Body: "One, again"}, {Body: "Two", Media: photo}},
			want:  "One, again\n\nTwo", media: []string{"photo-1"},
		},
		"a thread that becomes a post": {
			texts: []string{"One", "Two"},
			edit:  []PublicationSegmentInput{{Body: "One, again"}},
			want:  "One, again",
		},
		"its own text for one part": {
			texts:   []string{"One", "Two"},
			sources: []publicationservice.RenditionSourceOverride{{MediaInherited: true}, {BodyOverride: text("Two, in my words"), MediaInherited: true}},
			edit:    []PublicationSegmentInput{{Body: "One, again"}, {Body: "Two, again"}, {Body: "Three"}},
			want:    "One, again\n\nTwo, in my words\n\nThree", missed: "own_version: text",
		},
		"its own text for a part that goes": {
			texts:   []string{"One", "Two"},
			sources: []publicationservice.RenditionSourceOverride{{MediaInherited: true}, {BodyOverride: text("Two, in my words"), MediaInherited: true}},
			edit:    []PublicationSegmentInput{{Body: "One, again"}},
			want:    "One\n\nTwo, in my words", missed: "own_version: text",
		},
		"its own text for the one part that stays": {
			texts:   []string{"One", "Two"},
			sources: []publicationservice.RenditionSourceOverride{{BodyOverride: text("One, in my words"), MediaInherited: true}, {MediaInherited: true}},
			edit:    []PublicationSegmentInput{{Body: "One"}},
			want:    "One, in my words",
		},
		"its own text for all of it": {
			texts: []string{"One", "Two"}, own: text("Both, in my words"),
			edit: []PublicationSegmentInput{{Body: "One, again", Media: photo}, {Body: "Two"}},
			want: "Both, in my words", missed: "own_version: text", media: []string{"photo-1"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			post := newSharedPost(t, false, test.texts...)
			post.addPhotos(t, "photo-1")
			_, err := post.db.ExecContext(t.Context(), "UPDATE social_accounts SET platform = 'linkedin' WHERE id = 'account-1'")
			require.NoError(t, err)
			account := RenditionInput{SocialAccountID: "account-1"}
			ids := post.sharedIDs(t)
			switch {
			case test.sources != nil:
				for index := range test.sources {
					test.sources[index].PublicationSegmentID = ids[index]
				}
				account.Segments = []RenditionSegmentInput{{PublicationSegmentID: ids[0], SourceOverrides: test.sources}}
			case test.own != nil:
				account.Segments = []RenditionSegmentInput{{PublicationSegmentID: ids[0], BodyOverride: test.own}}
			}
			// The account is new on this platform, so its rows are built from nothing.
			require.NoError(t, post.change(t, PublicationUpdateBody{Renditions: []RenditionInput{{SocialAccountID: "account-3"}}}))
			require.NoError(t, post.change(t, PublicationUpdateBody{Renditions: []RenditionInput{account, {SocialAccountID: "account-3"}}}))

			nameParts(test.edit, ids)
			for range 2 {
				require.Equal(t, test.missed, post.edit(t, PublicationUpdateBody{Segments: test.edit})["account-1"])
				require.Equal(t, []string{test.want}, post.parts(t, "account-1"))
				require.Equal(t, test.media, post.mediaOf(t, "account-1"))
				test.missed = "" // The same edit once more changes nothing.
			}
		})
	}
}
