// Command openpost-server-text prints, as JSON, the English text the server
// sends to apps for them to show: the capability catalogue's setting labels,
// option names, help, reasons and notices, and the instance configuration
// settings. scripts/server-text.mjs compares it with the web app's translation
// catalogues to list what a language still shows in English.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"

	"github.com/openpost/backend/internal/capabilities"
	"github.com/openpost/backend/internal/config"
)

type inventory struct {
	// Labels name settings and output formats.
	Labels []string `json:"labels"`
	// Options are the fixed choices of select settings, as stored.
	Options []string `json:"options"`
	// Sentences are help texts, notices and the reasons a setting or format is unavailable.
	Sentences []string `json:"sentences"`
}

func main() {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(collect(capabilities.All(), config.ManagedSettingDefinitions())); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

var languageControls = map[string]bool{"language": true, "language_select": true}

func collect(catalog []capabilities.Capability, instance []config.ManagedSettingDefinition) inventory {
	labels, options, sentences := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, capability := range catalog {
		// Caveats are documentation for integrators; the apps do not show them.
		labels[capability.Label] = true
		sentences[capability.UnavailableReason] = true
		for _, setting := range capability.Settings {
			labels[setting.Label] = true
			// Language pickers name their codes themselves.
			if !languageControls[setting.Control] {
				for _, option := range setting.Options {
					options[option] = true
				}
			}
			sentences[setting.Help] = true
			sentences[setting.UnavailableReason] = true
			sentences[setting.DisabledReason] = true
			sentences[setting.RequiresAnyOfMessage] = true
			for _, rule := range setting.OptionRules {
				sentences[rule.Reason] = true
			}
		}
		// A notice's link labels are phrases of its text; both need the
		// same wording in a translation for the link to survive.
		for _, notice := range capability.Notices {
			sentences[notice.Text] = true
			for _, link := range notice.Links {
				labels[link.Label] = true
			}
		}
	}
	// Instance configuration options arrive with their display names.
	for _, setting := range instance {
		labels[setting.Label] = true
		sentences[setting.Description] = true
		for _, option := range setting.Options {
			labels[option.Label] = true
		}
	}
	return inventory{Labels: sorted(labels), Options: sorted(options), Sentences: sorted(sentences)}
}

func sorted(set map[string]bool) []string {
	values := make([]string, 0, len(set))
	for value := range set {
		if value != "" {
			values = append(values, value)
		}
	}
	slices.Sort(values)
	return values
}
