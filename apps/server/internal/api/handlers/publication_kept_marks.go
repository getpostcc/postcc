package handlers

import (
	"fmt"
	"maps"
	"slices"

	"github.com/danielgtaylor/huma/v2"

	"github.com/openpost/backend/internal/models"
	publicationservice "github.com/openpost/backend/internal/services/publications"
	"github.com/openpost/backend/internal/services/publicationsource"
)

// Only part_removed tells text an account keeps of a removed part from the text
// of the part it hangs on. A client that does not know the field, or an
// assistant that leaves it out, would give that text the poll and the link card
// of the part, and nobody would hear of it. Such text gets its mark back before
// the save, and the answer names the account. Refusing the save instead would
// leave these clients with a post they cannot change.

// restoreKeptMarks returns the inputs with the marks that were left out, and
// the accounts they were left out for. segments are the shared parts of the
// same edit, if it has any.
func restoreKeptMarks(
	inputs []RenditionInput,
	segments []PublicationSegmentInput,
	before PublicationResponse,
	accounts map[string]models.SocialAccount,
	stays stayingDestinations,
) ([]RenditionInput, []publicationservice.AccountNotUpdated, error) {
	if segments == nil {
		for _, part := range before.Segments {
			segments = append(segments, PublicationSegmentInput{ID: part.ID, Body: part.Body})
		}
	}
	inputs = slices.Clone(inputs)
	var unsaid []publicationservice.AccountNotUpdated
	for index, input := range inputs {
		account := accounts[input.SocialAccountID]
		target, err := normalizeRenditionTargetKey(account, input.TargetKey, input.Settings)
		if err != nil {
			return nil, nil, huma.Error400BadRequest(err.Error())
		}
		at := slices.IndexFunc(before.Renditions, func(stored RenditionResponse) bool {
			return stored.SocialAccountID == input.SocialAccountID && stored.TargetKey == target
		})
		if at < 0 {
			continue
		}
		stored := before.Renditions[at]
		// These keep the rows they have, whatever is sent.
		if stored.Status == models.RenditionStatusPublished || stays.begun[stored.ID].unclear {
			continue
		}
		rows, missing := withKeptMarks(input.Segments, segments, stored.Segments)
		if !missing {
			continue
		}
		inputs[index].Segments = rows
		unsaid = append(unsaid, publicationservice.AccountNotUpdated{
			SocialAccountID: account.ID, TargetKey: stored.TargetKey, Platform: stored.Platform, Username: account.AccountUsername,
			Reason: publicationservice.NotUpdatedOwnVersion, Fields: []string{publicationservice.NotUpdatedText},
		})
	}
	return inputs, unsaid, nil
}

// withKeptMarks marks the rows of one account that are kept text and came back
// without a word on that. It reports whether there were any.
func withKeptMarks(rows []RenditionSegmentInput, shared []PublicationSegmentInput, stored []RenditionSegmentResponse) ([]RenditionSegmentInput, bool) {
	if !slices.ContainsFunc(stored, func(row RenditionSegmentResponse) bool { return row.PartRemoved }) {
		return rows, false
	}
	parts, own := sentParts(rows, shared)
	was := sameKeptText(own, parts, stored)
	// Who says it for one row says it for all.
	if !slices.ContainsFunc(rows, func(row RenditionSegmentInput) bool { return row.PartRemoved != nil }) {
		maps.Copy(was, rewordedKeptText(own, parts, stored, was))
	}
	stood, stands := map[string]bool{}, map[string]bool{}
	for _, row := range stored {
		stood[row.PublicationSegmentID] = stood[row.PublicationSegmentID] || !row.PartRemoved
	}
	for place, row := range rows {
		if _, kept := was[place]; !row.Kept() && (!kept || row.PartRemoved != nil) {
			stands[parts[place]] = true
		}
	}
	marked, unsaid := slices.Clone(rows), false
	for place, at := range was {
		if rows[place].PartRemoved != nil {
			continue
		}
		// The only row left on a part is the account's text for it, unless the
		// account sent none for that part before.
		here := parts[place] == stored[at].PublicationSegmentID
		if stands[parts[place]] || here && !stood[parts[place]] {
			marked[place].PartRemoved, unsaid = new(true), true
		}
		unsaid = unsaid || here
	}
	return marked, unsaid
}

// sentParts are the IDs of the shared parts the rows hang on, and the text of
// each row, or nil where it takes the shared one. A row that names no part goes
// by its place.
func sentParts(rows []RenditionSegmentInput, shared []PublicationSegmentInput) ([]string, []*string) {
	parts, own := make([]string, len(rows)), make([]*string, len(rows))
	for place, row := range rows {
		at := slices.IndexFunc(shared, func(part PublicationSegmentInput) bool { return part.ID != "" && part.ID == row.PublicationSegmentID })
		if at < 0 {
			at = place
		}
		parts[place] = fmt.Sprint("new ", place)
		var body string
		if at < len(shared) {
			parts[place], body = publicationFirstNonEmpty(shared[at].ID, parts[place]), shared[at].Body
		}
		// Rows of one joined output are no kept text either.
		if len(row.SourceOverrides) == 0 {
			own[place], _ = renditionTextOverride(row.BodyOverride, row.Body, body)
		}
	}
	return parts, own
}

// sameKeptText finds stored kept text among the rows by its words, first where
// it was and then on another part. It maps the sent row to the stored one.
func sameKeptText(own []*string, parts []string, stored []RenditionSegmentResponse) map[int]int {
	was := map[int]int{}
	for _, here := range []bool{true, false} {
		for at, old := range stored {
			if !old.PartRemoved || slices.Contains(slices.Collect(maps.Values(was)), at) {
				continue
			}
			for place, body := range own {
				_, taken := was[place]
				if !taken && body != nil && *body != "" && *body == storedText(old) && (!here || parts[place] == old.PublicationSegmentID) {
					was[place] = at
					break
				}
			}
		}
	}
	return was
}

// rewordedKeptText finds kept text that came back in other words, by where it
// stands: above or below the row that stands for the part.
func rewordedKeptText(own []*string, parts []string, stored []RenditionSegmentResponse, was map[int]int) map[int]int {
	storedParts, storedRows := make([]string, len(stored)), make([]publicationsource.Row, len(stored))
	for at, row := range stored {
		storedParts[at] = row.PublicationSegmentID
		storedRows[at] = publicationsource.Row{Part: row.PublicationSegmentID, Removed: row.PartRemoved}
	}
	stands := publicationsource.StandForPart(storedRows)
	found := slices.Collect(maps.Values(was))
	sent, reworded := sideBySide(parts), map[int]int{}
	for run, old := range sideBySide(storedParts) {
		above, standing, below := aroundStanding(old, stands, func(at int) bool {
			return stored[at].PartRemoved && !slices.Contains(found, at)
		})
		open := slices.DeleteFunc(slices.Clone(sent[run]), func(place int) bool {
			_, taken := was[place]
			// Kept text always comes with its words.
			return taken || standing < 0 && own[place] == nil
		})
		if standing >= 0 && len(open) > 0 {
			stand := slices.IndexFunc(open, func(place int) bool { return own[place] == nil || *own[place] == storedText(stored[standing]) })
			if stand < 0 {
				stand = min(len(above), len(open)-1)
			}
			pairInOrder(reworded, open[stand+1:], below)
			// None of the rows above it may stand for the part in its place.
			for len(above) > 0 && len(above) < stand {
				above = append(above, above[len(above)-1])
			}
			open = open[:stand]
		}
		pairInOrder(reworded, open, above)
	}
	return reworded
}

// aroundStanding splits the kept rows of one run by the row that stands for the
// part, or -1 where none does.
func aroundStanding(rows []int, stands []bool, kept func(int) bool) (above []int, standing int, below []int) {
	standing = -1
	for _, at := range rows {
		switch {
		case stands[at]:
			standing = at
		case !kept(at):
		case standing < 0:
			above = append(above, at)
		default:
			below = append(below, at)
		}
	}
	return above, standing, below
}

func pairInOrder(pairs map[int]int, places, stored []int) {
	for index, at := range stored[:min(len(stored), len(places))] {
		pairs[places[index]] = at
	}
}

// A run is rows side by side on one part. An account can have more than one of
// them on a part: its first comment stands below the whole thread.
type run struct {
	part string
	nth  int
}

func sideBySide(parts []string) map[run][]int {
	runs, seen := map[run][]int{}, map[string]int{}
	for place, part := range parts {
		if place == 0 || parts[place-1] != part {
			seen[part]++
		}
		at := run{part, seen[part]}
		runs[at] = append(runs[at], place)
	}
	return runs
}

func storedText(row RenditionSegmentResponse) string {
	if row.BodyOverride != nil {
		return *row.BodyOverride
	}
	return row.Body
}
