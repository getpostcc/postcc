package settingx

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStringReadsAListOneValuePerLine(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		value any
		want  string
	}{
		"text":            {" yarn sort, rope puzzle ", "yarn sort, rope puzzle"},
		"decoded list":    {[]any{"yarn sort", " rope puzzle "}, "yarn sort\nrope puzzle"},
		"list of strings": {[]string{"one", "two"}, "one\ntwo"},
		"one value":       {[]any{"en"}, "en"},
		"empty list":      {[]any{}, ""},
		"number":          {float64(3), "3"},
		"null":            {nil, ""},
		"list of objects": {[]any{map[string]any{"a": "b"}}, "[map[a:b]]"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, test.want, String(map[string]any{"key": test.value}, "key"))
		})
	}
}
