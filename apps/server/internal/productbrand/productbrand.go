// Package productbrand names this distribution.
//
// PostCC is a modified version of OpenPost (AGPL-3.0-only). The name here
// is what the app shows by default; an organization can still set its own name
// and logo in Settings. Technical identifiers such as OPENPOST_* environment
// variables, the Go module path and package names keep their upstream names so
// upstream changes keep merging cleanly. See NOTICE.md at the repository root.
package productbrand

import "strings"

const (
	// Name is the product name shown where no organization branding applies.
	Name = "PostCC"
	// UpstreamName is the project this distribution is derived from.
	UpstreamName = "OpenPost"
	// UpstreamSource is where the upstream source code is published.
	UpstreamSource = "https://github.com/getopenpost/openpost"
)

// Text names this product in text people read. Lower-case machine identifiers
// such as openpost_session keep their upstream spelling, because that is what
// the server really uses.
func Text(text string) string {
	if !strings.Contains(text, UpstreamName) {
		return text
	}
	text = strings.ReplaceAll(text, "an "+UpstreamName, "a "+Name)
	text = strings.ReplaceAll(text, "An "+UpstreamName, "A "+Name)
	text = strings.ReplaceAll(text, UpstreamName+" Hosted", Name)
	return strings.ReplaceAll(text, UpstreamName, Name)
}
