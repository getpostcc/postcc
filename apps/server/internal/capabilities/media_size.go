package capabilities

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// MediaTooLarge says how large a file is, how much its destination takes and
// what to do instead. The parameters let an app write the same in its reader's
// language.
func MediaTooLarge(provider, mimeType string, size, limit int64) (string, map[string]any) {
	parameters := map[string]any{"size_bytes": size, "max_size_bytes": limit}
	kind, noun := "image", "Image"
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(mimeType)), "video/") {
		kind, noun = "video", "Video"
	}
	parameters["media_kind"] = kind
	advice := "Choose a smaller file."
	if kind == "video" && postsWithoutMedia(provider) {
		parameters["link_instead"] = true
		advice = "Choose a smaller file, or remove the video and put a YouTube link in the text."
	}
	return fmt.Sprintf("%s is %s; this account takes at most %s. %s",
		noun, decimalSize(size, math.Ceil), decimalSize(limit, math.Floor), advice), parameters
}

// postsWithoutMedia reports whether provider takes a post that is only text.
func postsWithoutMedia(provider string) bool {
	for _, capability := range All() {
		if capability.Provider == provider && capability.Media.MinCount == 0 && capability.TextLimit > 0 {
			return true
		}
	}
	return false
}

// decimalSize writes bytes as phones do, in steps of 1000. A size is rounded
// up and a limit down, so a file just over the limit never reads as equal to it.
func decimalSize(bytes int64, round func(float64) float64) string {
	value, unit := float64(bytes)/1e6, "MB"
	if value >= 1000 {
		value, unit = value/1000, "GB"
	}
	return strconv.FormatFloat(round(value*10)/10, 'f', -1, 64) + " " + unit
}
