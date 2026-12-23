// Package servertext puts text the server writes in English into a reader's
// language. The web app does the same when it shows that text; this package is
// for what leaves the server already written, such as email.
//
// PostCC: the catalogues are copies of apps/web/src/lib/server-text/*.json,
// which are the files to edit. `bun scripts/postcc/sync-server-text.mjs`
// refreshes the copies and a test fails while they differ. See
// docs/development/server-text.md.
package servertext

import (
	"embed"
	"encoding/json"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

//go:embed *.json
var files embed.FS

type catalogue struct {
	text     map[string]string
	patterns []pattern
}

type pattern struct {
	match *regexp.Regexp
	text  string
}

// group finds {1}, {2}… in a pattern's translation.
var group = regexp.MustCompile(`\{(\d)\}`)

var (
	loadOnce   sync.Once
	catalogues map[string]catalogue
)

func load() {
	catalogues = map[string]catalogue{}
	entries, err := files.ReadDir(".")
	if err != nil {
		return
	}
	for _, entry := range entries {
		raw, err := files.ReadFile(entry.Name())
		if err != nil {
			continue
		}
		var file struct {
			Text     map[string]string `json:"text"`
			Patterns [][2]string       `json:"patterns"`
		}
		if err := json.Unmarshal(raw, &file); err != nil {
			continue
		}
		loaded := catalogue{text: file.Text}
		for _, entry := range file.Patterns {
			// The catalogue's test holds that every pattern compiles here as
			// it does in the browser.
			match, err := regexp.Compile(entry[0])
			if err != nil {
				continue
			}
			loaded.patterns = append(loaded.patterns, pattern{match: match, text: entry[1]})
		}
		catalogues[strings.TrimSuffix(entry.Name(), path.Ext(entry.Name()))] = loaded
	}
}

// Has reports whether language has a catalogue.
func Has(language string) bool {
	loadOnce.Do(load)
	_, found := catalogues[language]
	return found
}

// Translate returns text in language, or text unchanged when the language has
// no catalogue or the catalogue does not know the text.
func Translate(language, text string) string {
	loadOnce.Do(load)
	loaded, found := catalogues[language]
	if !found || text == "" {
		return text
	}
	return loaded.translate(text)
}

func (c catalogue) translate(text string) string {
	if exact, found := c.text[text]; found {
		return exact
	}
	for _, candidate := range c.patterns {
		groups := candidate.match.FindStringSubmatch(text)
		if groups == nil {
			continue
		}
		// A captured part, such as a setting's name, is translated first when
		// the catalogue has it.
		return group.ReplaceAllStringFunc(candidate.text, func(reference string) string {
			index, _ := strconv.Atoi(reference[1:2])
			if index >= len(groups) {
				return ""
			}
			return c.translate(groups[index])
		})
	}
	return text
}
