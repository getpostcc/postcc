package handlers

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// savesWithoutTheMark are the ways in for a client that does not know the mark.
var savesWithoutTheMark = map[string]func(*testing.T, *sentThread, []map[string]any) any{
	"the variants tool": func(t *testing.T, thread *sentThread, variants []map[string]any) any {
		structured, message := thread.tool(t, mcpToolPubRenditions, map[string]any{"variants": variants})
		require.Contains(t, message, "Text of a removed segment came back without part_removed: x @second.")
		return structured["accounts_not_updated"]
	},
	"the variants tool with key": func(t *testing.T, thread *sentThread, variants []map[string]any) any {
		structured, message := thread.tool(t, mcpToolPubRenditions, map[string]any{"variants": variants, "idempotency_key": "variants-1"})
		require.Contains(t, message, "Text of a removed segment came back without part_removed: x @second.")
		return structured["accounts_not_updated"]
	},
	"the whole post": func(t *testing.T, thread *sentThread, variants []map[string]any) any {
		var body PublicationUpdateBody
		encoded, err := json.Marshal(map[string]any{"renditions": variants, "expected_revision": thread.load(t).Revision})
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(encoded, &body))
		for index, id := range thread.sharedIDs(t) {
			body.Segments = append(body.Segments, PublicationSegmentInput{ID: id, Body: []string{"Two", "Three"}[index]})
		}
		body.Segments[0].Settings = thread.sharedSettings(t, 0)
		updated, err := thread.posts.updateWithResponse(t.Context(), "user-1", thread.id, body)
		require.NoError(t, err)
		encoded, err = json.Marshal(updated.AccountsNotUpdated)
		require.NoError(t, err)
		var named any
		require.NoError(t, json.Unmarshal(encoded, &named))
		return named
	},
}

func (s *sentThread) sharedSettings(t *testing.T, part int) map[string]any {
	t.Helper()
	post, err := s.posts.Get(t.Context(), "user-1", s.id)
	require.NoError(t, err)
	return post.Segments[part].Settings
}

// Without the mark, the text would go out with the poll or the card of the part
// beside it.
func TestKeptTextSentBackWithoutItsMarkGetsItAgain(t *testing.T) {
	t.Parallel()
	for way, save := range savesWithoutTheMark {
		for name, choice := range choices() {
			for _, mine := range []string{"One, mine", "One, mine, in other words"} {
				t.Run(way+"/"+name+"/"+mine, func(t *testing.T) {
					t.Parallel()
					thread := newSentThread(t, map[string]error{})
					thread.own(t, 1, choice.settings, text("One, mine"), text("Two, mine"), text(""))
					require.Equal(t, map[string]string{"account-2": "own_version: text"}, thread.edit(t, bodies("Two", "Three")))
					variants := thread.read(t, "part_removed")
					rows := variants[1]["segments"].([]map[string]any)
					require.Equal(t, "One, mine", rows[0]["body_override"])
					rows[0]["body_override"] = mine
					require.Equal(t, []any{map[string]any{
						"social_account_id": "account-2", "target_key": "x", "platform": "x", "username": "second", "reason": "own_version", "fields": []any{"text"},
					}}, save(t, thread, variants))
					require.Equal(t, true, thread.read(t)[1]["segments"].([]map[string]any)[0]["part_removed"])
					require.Equal(t, map[string]string{"account-2": "own_version: text"}, thread.edit(t, bodies("Two", "Three, again")))
					require.Empty(t, thread.issues(t))
					thread.send(t)
					require.Equal(t, []string{mine, "Two, mine" + choice.below, "Three, again"}, thread.platform.asked["x-2"])
					require.Equal(t, []string{"", choice.with, ""}, thread.platform.with["x-2"])
					require.Equal(t, []string{"Two" + choice.below, "Three, again"}, thread.platform.asked["x-1"])
				})
			}
		}
	}
}

// An account that keeps its rows takes only new text. A mark that is missing is
// no other change.
func TestAThreadOutInPartTakesTextWithoutTheMark(t *testing.T) {
	t.Parallel()
	thread := newSentThread(t, map[string]error{"x-1 One": errRefused, "x-2 Three, mine": errRefused})
	thread.own(t, -1, nil, text(""), text("Two, mine"), text("Three, mine"))
	require.Equal(t, map[string]string{"account-2": "own_version: text"}, thread.edit(t, bodies("One", "Three")))
	thread.send(t)
	require.Equal(t, []string{"One", "Two, mine", "Three, mine"}, thread.platform.asked["x-2"])
	clear(thread.platform.answers)
	require.NoError(t, thread.retry(t, "account-1"))
	variants := thread.read(t, "part_removed")
	rows := variants[1]["segments"].([]map[string]any)
	rows[2]["body_override"] = "Three, repaired"
	structured, _ := thread.tool(t, mcpToolPubRenditions, map[string]any{"variants": variants})
	require.Len(t, structured["accounts_not_updated"], 1)
	require.Equal(t, true, thread.read(t)[1]["segments"].([]map[string]any)[1]["part_removed"])
	thread.send(t)
	require.NoError(t, thread.retry(t, "account-2"))
	thread.send(t)
	require.Equal(t, []string{"One", "Two, mine", "Three, mine", "Three, repaired"}, thread.platform.asked["x-2"])
}

// A client can still say that kept text is now the account's text for a part.
func TestAClientCanTakeTheMarkAway(t *testing.T) {
	t.Parallel()
	thread := newSentThread(t, map[string]error{})
	choice := choices()["text poll"]
	thread.own(t, 1, choice.settings, text("One, mine"), text("Two, mine"), text(""))
	thread.edit(t, bodies("Two", "Three"))
	variants := thread.read(t)
	rows := variants[1]["segments"].([]map[string]any)
	rows[0]["part_removed"] = false
	variants[1]["segments"] = slices.Delete(rows, 1, 2)
	structured, _ := thread.tool(t, mcpToolPubRenditions, map[string]any{"variants": variants})
	require.NotContains(t, structured, "accounts_not_updated")
	thread.send(t)
	require.Equal(t, []string{"One, mine" + choice.below, "Three"}, thread.platform.asked["x-2"])
}

// Rows are "part text"; "*" after the part is part_removed: true and "!" is
// false. A row without text takes the shared one.
func TestWhichRowsGetTheirMarkBack(t *testing.T) {
	t.Parallel()
	cut := func(row string) (part, body string, removed *bool) {
		part, body, _ = strings.Cut(row, " ")
		if strings.HasSuffix(part, "*") || strings.HasSuffix(part, "!") {
			removed = new(strings.HasSuffix(part, "*"))
		}
		return strings.TrimRight(part, "*!"), body, removed
	}
	for name, test := range map[string]struct {
		stored, sent []string
		// marked are the places of the rows that count as kept text then.
		marked []int
		// silent is true when the answer has nothing to name.
		silent bool
	}{
		"as it was read":                      {stored: []string{"b* Kept", "b", "c"}, sent: []string{"b Kept", "b", "c"}, marked: []int{0}},
		"in other words":                      {stored: []string{"b* Kept", "b", "c"}, sent: []string{"b Other", "b", "c"}, marked: []int{0}},
		"with a comment":                      {stored: []string{"b* Kept", "b", "c"}, sent: []string{"b Other", "b", "c", "b Comment"}, marked: []int{0}},
		"with one more row above the part":    {stored: []string{"b* Kept", "b", "c"}, sent: []string{"b New", "b Other", "b", "c"}, marked: []int{0, 1}},
		"below the last part":                 {stored: []string{"b", "c", "c* Kept"}, sent: []string{"b", "c", "c Other"}, marked: []int{2}},
		"on both sides":                       {stored: []string{"b* One", "b Two", "b* Three", "c"}, sent: []string{"b 1", "b Two", "b 3", "c"}, marked: []int{0, 2}},
		"every text is new":                   {stored: []string{"b* One", "b Two", "c Three"}, sent: []string{"b 1", "b 2", "c 3"}, marked: []int{0}},
		"where the account sends no part":     {stored: []string{"b", "c* Kept"}, sent: []string{"b", "c Kept"}, marked: []int{1}},
		"no part, other words":                {stored: []string{"b", "c* Kept"}, sent: []string{"b", "c Other"}, marked: []int{1}},
		"no part, and now the shared text":    {stored: []string{"b", "c* Kept"}, sent: []string{"b", "c Shared"}, silent: true},
		"without part IDs":                    {stored: []string{"b", "c* Kept"}, sent: []string{" ", " Kept"}, marked: []int{1}},
		"hung on another part":                {stored: []string{"b", "c* Kept", "c"}, sent: []string{"b", "b Kept", "c"}, marked: []int{1}},
		"one of two":                          {stored: []string{"b* One", "b* Two", "b"}, sent: []string{"b* One", "b Two", "b"}, marked: []int{0, 1}},
		"marked in other words":               {stored: []string{"b* Kept", "b", "c"}, sent: []string{"b* Other", "b", "c"}, marked: []int{0}, silent: true},
		"taken out":                           {stored: []string{"b* Kept", "b", "c"}, sent: []string{"b", "c"}, silent: true},
		"taken out, and the part rewritten":   {stored: []string{"b* Kept", "b", "c"}, sent: []string{"b Mine", "c"}, silent: true},
		"taken out for a comment":             {stored: []string{"b* Kept", "b", "c"}, sent: []string{"b Mine", "c", "b Comment"}, silent: true},
		"now the account's text for the part": {stored: []string{"b* Kept", "b", "c"}, sent: []string{"b Kept", "c"}},
		"said to be the text for the part":    {stored: []string{"b* Kept", "b", "c"}, sent: []string{"b! Kept", "b", "c"}, silent: true},
		"the text for a new part":             {stored: []string{"b* Kept", "b"}, sent: []string{"b", "c Kept"}, silent: true},
		"nothing kept":                        {stored: []string{"b Mine", "c", "b Comment"}, sent: []string{"b Comment", "b Mine", "c"}, silent: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var stored []RenditionSegmentResponse
			for _, row := range test.stored {
				part, body, removed := cut(row)
				segment := RenditionSegmentResponse{PublicationSegmentID: part, Body: body, PartRemoved: removed != nil}
				if body != "" {
					segment.BodyOverride = &body
				}
				stored = append(stored, segment)
			}
			var sent []RenditionSegmentInput
			for _, row := range test.sent {
				part, body, removed := cut(row)
				segment := RenditionSegmentInput{PublicationSegmentID: part, PartRemoved: removed, Body: body}
				if body != "" && body != "Shared" {
					segment.BodyOverride = &body
				}
				sent = append(sent, segment)
			}
			rows, unsaid := withKeptMarks(sent, []PublicationSegmentInput{{ID: "b", Body: "Shared"}, {ID: "c", Body: "Shared"}}, stored)
			var marked []int
			for place, row := range rows {
				if row.Kept() {
					marked = append(marked, place)
				}
			}
			require.Equal(t, test.marked, marked)
			require.Equal(t, !test.silent, unsaid)
		})
	}
}
