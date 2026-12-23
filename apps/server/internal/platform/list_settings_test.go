package platform

import (
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

// The publish page stores a list as comma-separated text, assistants and API
// clients as an array. Both have to reach the platform as separate values.
func TestListSettingsReachThePlatformValueByValue(t *testing.T) {
	t.Parallel()
	want := []string{"yarn sort", "color sort puzzle", "rope puzzle"}
	for name, tags := range map[string]any{
		"array": []any{"yarn sort", "color sort puzzle", "rope puzzle"},
		"text":  "yarn sort, color sort puzzle, rope puzzle",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			request, err := prepareYouTubeUpload(UploadMediaRequest{
				MimeType:     "video/mp4",
				Size:         1,
				OpenReaderAt: func(int64) (io.ReadCloser, error) { return nil, io.EOF },
				Settings:     map[string]any{"title": "Yarn", "privacy": "unlisted", "category_id": "20", "tags": tags},
			})
			require.NoError(t, err)
			require.Equal(t, want, request.Snippet.Tags)
			require.Equal(t, want, peertubeUploadTags(map[string]any{"tags": tags}))
			require.Equal(t, want, separatedSettingValues(map[string]any{"languages": tags}, "languages"))
		})
	}
	labels := buildBlueskySelfLabels(map[string]any{"self_labels": []any{"sexual", "nudity"}})
	require.Equal(t, []map[string]string{{"val": "sexual"}, {"val": "nudity"}}, labels)
}
