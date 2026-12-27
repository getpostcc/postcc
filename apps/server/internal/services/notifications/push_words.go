package notifications

import (
	_ "embed"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
)

// PostCC: what a push says, in every language the app is offered in
// (userlanguage). Topics without a sentence of their own are told by their
// name, "topic.<id>". A test holds that no language misses a text.
//
//go:embed push_text.json
var pushTextFile []byte

type pushText map[string]string

var loadPushText = sync.OnceValue(func() map[string]pushText {
	languages := map[string]pushText{}
	if err := json.Unmarshal(pushTextFile, &languages); err != nil {
		return map[string]pushText{}
	}
	return languages
})

func pushTextFor(language string) pushText {
	languages := loadPushText()
	if words, found := languages[language]; found {
		return words
	}
	return languages["en"]
}

// of returns the title and body of a push.
func (words pushText) of(topic string, facts pushFacts) (title, body string) {
	platforms := strings.Join(facts.Providers, words["separator"])
	fill := strings.NewReplacer("{platforms}", platforms, "{count}", strconv.Itoa(facts.Count))
	if facts.Incomplete {
		return words["incomplete"], platforms
	}
	if facts.Late {
		return words["late"], fill.Replace(words["late_on"])
	}
	switch topic {
	case TypePostPublished:
		return words["published"], platforms
	case TypePublishFailed:
		if platforms == "" {
			return words["failed"], ""
		}
		return words["failed"], fill.Replace(words["failed_on"])
	case TypeAccountNeedsAttention:
		if facts.AtRisk {
			return fill.Replace(words["reconnect"]), words["reconnect_risk"]
		}
		return fill.Replace(words["reconnect"]), words["reconnect_paused"]
	case TypeNewEngagement:
		return fill.Replace(words[engagementTextKey(facts)]), platforms
	}
	return words["topic."+topic], platforms
}

func engagementTextKey(facts pushFacts) string {
	switch facts.Activity {
	case "comment", "mention", "review":
		if facts.Count == 1 {
			return facts.Activity
		}
		return facts.Activity + "s"
	}
	return "activity"
}
