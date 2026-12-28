package handlers

import (
	"cmp"
	"strings"
)

// cliTitlesAreMeant follows the name of command lines that send a title only
// when the person gave one.
const cliTitlesAreMeant = "explicit-title"

// titleMadeUpByOldCLI reports whether the title of an edit is only the first
// line of its new text, put there by a command line that did so whenever no
// title was given. It would replace the title a video goes out with.
func titleMadeUpByOldCLI(userAgent string, edit PublicationUpdateBody) bool {
	if edit.Title == nil || edit.SourceText == nil ||
		!strings.HasPrefix(userAgent, openPostCLIClientID+"/") || strings.Contains(userAgent, cliTitlesAreMeant) {
		return false
	}
	return *edit.Title == cmp.Or(firstContentLine(*edit.SourceText), "Untitled post")
}
