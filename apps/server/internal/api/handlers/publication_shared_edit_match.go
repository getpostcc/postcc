package handlers

import (
	"context"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/posttext"
	publicationservice "github.com/openpost/backend/internal/services/publications"
	"github.com/openpost/backend/internal/services/publicationsource"
	"github.com/uptrace/bun"
)

const partsNeedTheirIDs = "Nothing was saved. This edit adds or takes out parts of the thread and rewords others, so it is not clear which part keeps its pictures, its settings or the text an account has of its own. Send the ID of every part that stays; the post lists them under segments. To put new parts in the place of old ones, take the old ones out first, in an edit of its own."

// matchSharedPartsTx says which stored part each part of the edit is, and what
// stays as it is because the edit leaves it out. An edit without destinations
// that could mean one part as well as another is refused if there is something
// to lose.
func (h *PublicationHandler) matchSharedPartsTx(ctx context.Context, tx bun.Tx, publication *models.Publication, input *PublicationUpdateBody, edit sharedEdit, stays stayingDestinations) error {
	if len(input.Segments) == 0 {
		return nil
	}
	sharedOnly := input.Renditions == nil
	stored := edit.before
	if !sharedOnly {
		var err error
		if stored, err = h.sharedPostTx(ctx, tx, publication); err != nil {
			return err
		}
	}
	match := matchSharedParts(input.Segments, stored.parts, !sharedOnly)
	if sharedOnly {
		if match.unsure(func(part PublicationSegmentInput) bool { return edit.hasMoreThanText(part, stays) }) {
			return huma.Error400BadRequest(partsNeedTheirIDs)
		}
		match.inOrder()
	}
	input.Segments = match.withIDs()
	if sharedOnly {
		keepLeftOut(input.Segments, stored.parts)
	}
	if input.SourceText == nil {
		input.SourceText = &input.Segments[0].Body
	}
	return nil
}

// partMatch holds which stored part each given one stands for.
type partMatch struct {
	given, stored []PublicationSegmentInput
	// places are where the given parts stand among the stored ones, or -1.
	places []int
}

// matchSharedParts finds the stored part each given one stands for: by its ID,
// else by its text, else by its place between two parts that are known. An edit
// through the API often names no IDs. Taken for a new post, it would leave the
// accounts without the parts they had.
func matchSharedParts(given, stored []PublicationSegmentInput, named bool) partMatch {
	match := partMatch{given: slices.Clone(given), stored: stored, places: make([]int, len(given))}
	for index := range match.given {
		id := strings.TrimSpace(match.given[index].ID)
		match.places[index] = slices.IndexFunc(stored, func(part PublicationSegmentInput) bool { return id != "" && part.ID == id })
		if at := match.places[index]; slices.Contains(match.places[:index], at) {
			match.places[index] = -1
		}
		if match.places[index] < 0 && !named {
			// It names no part of this post, and nothing in the edit refers to it.
			match.given[index].ID = ""
		}
	}
	match.byText()
	match.byPlace()
	return match
}

func (m partMatch) withIDs() []PublicationSegmentInput {
	for index, at := range m.places {
		if at >= 0 {
			m.given[index].ID = m.stored[at].ID
		}
	}
	return m.given
}

// open are the given parts that nothing is known about yet.
func (m partMatch) open(index int) bool { return m.places[index] < 0 && m.given[index].ID == "" }

// free are the stored parts that no given one stands for yet.
func (m partMatch) free(at int) bool { return !slices.Contains(m.places, at) }

// byText pairs the parts with the same words. If there are more of them on one
// side, the words do not say which one is meant.
func (m partMatch) byText() {
	for _, part := range m.given {
		var given, stored []int
		for index := range m.given {
			if m.open(index) && m.given[index].Body == part.Body {
				given = append(given, index)
			}
		}
		for at := range m.stored {
			if m.free(at) && m.stored[at].Body == part.Body {
				stored = append(stored, at)
			}
		}
		if len(given) == len(stored) {
			for count, index := range given {
				m.places[index] = stored[count]
			}
		}
	}
}

// byPlace pairs the parts between two known ones, or between one and an end of
// the thread, if there are as many of them as there were.
func (m partMatch) byPlace() {
	for start := 0; start < len(m.given); start++ {
		if !m.open(start) {
			continue
		}
		end := start
		for end < len(m.given) && m.open(end) {
			end++
		}
		before, after := -1, len(m.stored)
		if start > 0 {
			before = m.places[start-1]
		}
		if end < len(m.given) {
			after = m.places[end]
		}
		known := (start == 0 || before >= 0) && after >= 0
		for at := before + 1; at < after; at++ {
			known = known && m.free(at)
		}
		if known && after-before-1 == end-start {
			for index := start; index < end; index++ {
				m.places[index] = before + 1 + index - start
			}
		}
		start = end
	}
}

// inOrder pairs what is left over. It is a guess, for parts with nothing to lose.
func (m partMatch) inOrder() {
	for at := range m.stored {
		if index := slices.Index(m.places, -1); index >= 0 && m.free(at) {
			m.places[index] = at
		}
	}
}

// unsure reports whether a part of the edit could stand for a stored one that
// has something to lose. If one side has no parts left over, the others are
// simply new or gone.
func (m partMatch) unsure(losesSomething func(PublicationSegmentInput) bool) bool {
	if !slices.Contains(m.places, -1) {
		return false
	}
	for at, part := range m.stored {
		if m.free(at) && losesSomething(part) {
			return true
		}
	}
	return false
}

// hasMoreThanText reports whether a shared part has something besides its text,
// or an account has something of its own for it. Mentions and tracked links
// follow the text on their own.
func (e sharedEdit) hasMoreThanText(part PublicationSegmentInput, stays stayingDestinations) bool {
	if len(part.Media) > 0 || part.Description != "" || part.URL != "" || part.Title != "" && part.Title != e.before.title || hasSettings(part.Settings) {
		return true
	}
	return slices.ContainsFunc(e.destinations, func(destination storedDestination) bool {
		if destination.rendition.Status == models.RenditionStatusPublished {
			return false
		}
		follower := accountFollower{edit: e, destination: destination}
		return stays.begun[destination.rendition.ID].unclear || follower.hasOwn(part)
	})
}

// hasOwn reports whether the account has an own version of a part, or sent it.
func (f *accountFollower) hasOwn(part PublicationSegmentInput) bool {
	rows := f.destination.segments
	if len(rows) == 0 {
		return false
	}
	if publicationsource.HasSourceOverrides(rows[0].SourceOverridesJSON) {
		return slices.ContainsFunc(readRenditionSourceOverrides(rows[0].SourceOverridesJSON), func(source publicationservice.RenditionSourceOverride) bool {
			return source.PublicationSegmentID == part.ID && (source.BodyOverride != nil || !source.MediaInherited)
		})
	}
	if len(rows) == 1 && len(f.edit.before.parts) > 1 {
		return false // What it has of its own is for the whole thread.
	}
	return slices.ContainsFunc(f.thread(rows).parts, func(row models.RenditionSegment) bool {
		if row.PartRemoved || row.PublicationSegmentID != part.ID {
			return false
		}
		_, title := f.title(row.TitleOverride, part, part)
		_, description := f.description(row.DescriptionOverride, part, part)
		_, link := followed(row.URLOverride, sharedValue{part.URL, part.URL})
		return row.Status == models.RenditionStatusPublished || f.ownBody(row) != nil || !row.MediaInherited ||
			!title || !description || !link || hasSettings(f.settings(row))
	})
}

func hasSettings(settings map[string]any) bool {
	for key, value := range settings {
		if key != posttext.SettingsKey && key != publicationsource.TrackedLinksKey && value != nil && value != "" && value != false {
			return true
		}
	}
	return false
}
