package publicationsource

import (
	"encoding/json"
	"maps"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/publicationlink"
	"github.com/openpost/backend/internal/services/publicationpoll"
)

// Row is what says which shared part one of an account's rows stands for.
type Row struct {
	Part string
	// Removed marks text the account keeps of a part that is gone. Part then
	// only says where the row stands.
	Removed bool
}

// StoredRows are the Rows of what one account has stored.
func StoredRows(segments []models.RenditionSegment) []Row {
	rows := make([]Row, len(segments))
	for place, segment := range segments {
		rows[place] = Row{Part: segment.PublicationSegmentID, Removed: segment.PartRemoved}
	}
	return rows
}

// StandForPart tells which rows stand for the shared part they hang on: the
// first one without a mark. Others without a mark are a first comment, or more
// text the account put there.
func StandForPart(rows []Row) []bool {
	seen := map[string]bool{}
	parts := make([]bool, len(rows))
	for place, row := range rows {
		if row.Removed || seen[row.Part] {
			continue
		}
		seen[row.Part], parts[place] = true, true
	}
	return parts
}

// Sources says for each row what it takes from the shared parts. The row that
// stands for a part takes everything. Another one takes neither the poll nor the
// link card, which go out once, with the part itself. Kept text of a part that
// is gone takes nothing: it gets the part it hangs on empty, and is never the
// whole thread in one post.
func Sources(rows []Row, parts []models.PublicationSegment) [][]models.PublicationSegment {
	var beside []models.PublicationSegment
	sources := make([][]models.PublicationSegment, len(rows))
	for place, stands := range StandForPart(rows) {
		switch {
		case rows[place].Removed:
			sources[place] = []models.PublicationSegment{{ID: rows[place].Part}}
		case stands:
			sources[place] = parts
		default:
			if beside == nil {
				beside = besideParts(parts)
			}
			sources[place] = beside
		}
	}
	return sources
}

// besideParts are the shared parts without their polls and link cards.
func besideParts(parts []models.PublicationSegment) []models.PublicationSegment {
	beside := make([]models.PublicationSegment, len(parts))
	for place, part := range parts {
		var settings map[string]any
		if json.Unmarshal([]byte(part.SettingsJSON), &settings) == nil && settings != nil {
			settings = maps.Clone(settings)
			delete(settings, publicationpoll.SettingsKey)
			if settings[publicationlink.SettingsKey] != nil {
				settings[publicationlink.SettingsKey] = publicationlink.Draft{}
			}
			if encoded, err := json.Marshal(settings); err == nil {
				part.SettingsJSON = string(encoded)
			}
		}
		beside[place] = part
	}
	return beside
}
