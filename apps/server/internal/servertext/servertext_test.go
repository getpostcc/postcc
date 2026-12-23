package servertext

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
)

// The web app's catalogues are the ones people edit. The server's copies have
// to say the same, and every pattern has to work in Go's regular expressions
// as it does in the browser's.
func TestCataloguesMatchTheWebAppAndCompile(t *testing.T) {
	source := filepath.Join("..", "..", "..", "web", "src", "lib", "server-text")
	names, err := filepath.Glob(filepath.Join(source, "*.json"))
	require.NoError(t, err)
	require.NotEmpty(t, names)
	for _, name := range names {
		web, err := os.ReadFile(name)
		require.NoError(t, err)
		copied, err := files.ReadFile(filepath.Base(name))
		require.NoError(t, err, "run `bun scripts/postcc/sync-server-text.mjs`")
		require.Equal(t, string(web), string(copied), "run `bun scripts/postcc/sync-server-text.mjs`")

		var file struct {
			Patterns [][2]string `json:"patterns"`
		}
		require.NoError(t, json.Unmarshal(copied, &file))
		for _, entry := range file.Patterns {
			_, err := regexp.Compile(entry[0])
			require.NoError(t, err, entry[0])
		}
	}
}

func TestTranslatePutsServerTextInTheReadersLanguage(t *testing.T) {
	require.True(t, Has("zh"))
	require.False(t, Has("de"))

	require.Equal(t, "公开范围", Translate("zh", "Privacy"))
	// A sentence built around a setting name translates the name too.
	require.Equal(t, "请选择分类", Translate("zh", "Category is required"))
	require.Equal(t, "本月还能发 2 条（共 10 条）。", Translate("zh", "2 of 10 posts are left this month."))

	// Unknown text and languages without a catalogue keep the English.
	require.Equal(t, "Something nobody translated", Translate("zh", "Something nobody translated"))
	require.Equal(t, "Privacy", Translate("de", "Privacy"))
	require.Equal(t, "Privacy", Translate("", "Privacy"))
}
