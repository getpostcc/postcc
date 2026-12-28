package publicationsource

import (
	"testing"

	"github.com/openpost/backend/internal/models"
	"github.com/stretchr/testify/require"
)

func TestOnlyOneRowStandsForAPart(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		rows []Row
		want []bool
	}{
		"no rows":                  {want: []bool{}},
		"one row for each part":    {rows: []Row{{Part: "a"}, {Part: "b"}}, want: []bool{true, true}},
		"a first comment":          {rows: []Row{{Part: "a"}, {Part: "b"}, {Part: "a"}}, want: []bool{true, true, false}},
		"text kept above the part": {rows: []Row{{Part: "a", Removed: true}, {Part: "a"}, {Part: "b"}}, want: []bool{false, true, true}},
		"text kept below the part": {rows: []Row{{Part: "a"}, {Part: "b"}, {Part: "b", Removed: true}}, want: []bool{true, true, false}},
		"only kept text":           {rows: []Row{{Part: "a", Removed: true}, {Part: "a", Removed: true}}, want: []bool{false, false}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, test.want, StandForPart(test.rows))
		})
	}
}

func TestOnlyTheRowOfAPartTakesItsPollAndLinkCard(t *testing.T) {
	t.Parallel()
	parts := []models.PublicationSegment{
		{ID: "a", Body: "One", SettingsJSON: `{"poll":{"question":"Which?"},"link":{"destinations":{"account-1":{"mode":"custom","url":"https://example.com"}}},"mentions":{"version":1}}`},
		{ID: "b", Body: "Two"},
	}
	sources := Sources([]Row{{Part: "a", Removed: true}, {Part: "a"}, {Part: "b"}, {Part: "a"}}, parts)
	require.Equal(t, []models.PublicationSegment{{ID: "a"}}, sources[0], "kept text takes nothing, and is no thread in one post")
	require.Equal(t, parts, sources[1])
	require.Equal(t, parts, sources[2])
	comment := sources[3]
	require.JSONEq(t, `{"link":{"destinations":null},"mentions":{"version":1}}`, comment[0].SettingsJSON)
	require.Equal(t, "One", comment[0].Body)
	require.Equal(t, parts[1], comment[1])
	require.Contains(t, parts[0].SettingsJSON, "Which?", "the parts themselves stay as they are")
}
