package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/posttext"
	"github.com/openpost/backend/internal/services/publicationauth"
	"github.com/openpost/backend/internal/services/publicationlink"
	"github.com/openpost/backend/internal/services/publicationsource"
	renditionservice "github.com/openpost/backend/internal/services/renditions"
	"github.com/openpost/backend/internal/textcards"
	"github.com/uptrace/bun"
)

const (
	failedDestinationTakesTextOnly = "Nothing was saved. The account this post failed on can take new text now, but not new media, new settings, a time of its own or a longer or shorter thread. Choose a new time for the post, or take that account out of it."
	begunDestinationTakesTextOnly  = "Nothing was saved. Part of this thread is already out on one account. That account can still take new text for the parts that are not out, but not new media, new settings or a longer or shorter thread. Take that account out of the post to save the other changes."
	unclearDestinationStays        = "Nothing was saved. It is not clear whether this post went out on one of its accounts. That account has to stay in the post, with all parts of the thread."
)

var errDestinationTrialDone = errors.New("destination trial done")

// writtenSettings is the text that is stored with the settings: the title or
// caption some platforms take as one, and who a text mentions.
var writtenSettings = []string{"title", "description", "video_description", posttext.SettingsKey, publicationsource.CaptionMentionsKey}

// storedDestination is what one destination of a post would send.
type storedDestination struct {
	rendition models.Rendition
	segments  []models.RenditionSegment
	media     map[string][]models.RenditionSegmentMedia
}

// stayingDestinations are the unpublished destinations of a post that keep
// their rows through an edit. The rows say what is out already, so the rest
// can go out below it. Built anew, they would send all of it again.
type stayingDestinations struct {
	// begun are the ones something was sent to.
	begun map[string]begunDestination
	// failed is true while the post keeps its plan: the ones that failed wait
	// for their author to send them again.
	failed bool
}

type begunDestination struct {
	// parts is how many parts of the thread its row may not lose.
	parts int
	// unclear is true when nobody can say whether the last one sent arrived.
	unclear bool
}

// stayingDestinationsTx has to run before an edit changes the parts of the post.
func stayingDestinationsTx(ctx context.Context, tx bun.Tx, publicationID string, failed bool) (stayingDestinations, error) {
	stays := stayingDestinations{begun: map[string]begunDestination{}, failed: failed}
	unclear, err := unclearDestinations(ctx, tx, publicationID)
	if err != nil {
		return stays, err
	}
	destinations, err := countPartsTx(ctx, tx, publicationID)
	if err != nil {
		return stays, err
	}
	for _, destination := range destinations {
		switch {
		case unclear[destination.ID]:
			stays.begun[destination.ID] = begunDestination{parts: destination.Parts, unclear: true}
		case destination.Sent > 0:
			stays.begun[destination.ID] = begunDestination{parts: destination.Sent}
		}
	}
	return stays, nil
}

type destinationParts struct {
	ID          string
	Parts, Sent int
}

func countPartsTx(ctx context.Context, tx bun.Tx, publicationID string) ([]destinationParts, error) {
	var destinations []destinationParts
	err := tx.NewSelect().TableExpr("renditions AS rendition").
		Join("LEFT JOIN rendition_segments AS part ON part.rendition_id = rendition.id").
		ColumnExpr("rendition.id, count(part.id) AS parts, count(part.id) FILTER (WHERE part.status = ?) AS sent", models.RenditionStatusPublished).
		Where("rendition.publication_id = ? AND rendition.status <> ?", publicationID, models.RenditionStatusPublished).
		GroupExpr("rendition.id").Scan(ctx, &destinations)
	return destinations, err
}

func (s stayingDestinations) keeps(rendition models.Rendition) bool {
	_, begun := s.begun[rendition.ID]
	return begun || s.waitsForAuthor(rendition)
}

func (s stayingDestinations) waitsForAuthor(rendition models.Rendition) bool {
	return s.failed && rendition.Status == models.RenditionStatusFailed
}

func (s stayingDestinations) rejectRemovingUnclear(renditionIDs []string) error {
	if slices.ContainsFunc(renditionIDs, func(id string) bool { return s.begun[id].unclear }) {
		return huma.Error409Conflict(unclearDestinationStays)
	}
	return nil
}

// requirePartsTx refuses an edit that took away a part which is out, or may be,
// on a destination that is still in the post. The rest would lose its place
// below it.
func (s stayingDestinations) requirePartsTx(ctx context.Context, tx bun.Tx, publicationID string) error {
	if len(s.begun) == 0 {
		return nil
	}
	destinations, err := countPartsTx(ctx, tx, publicationID)
	if err != nil {
		return err
	}
	for _, destination := range destinations {
		switch before := s.begun[destination.ID]; {
		case before.unclear && destination.Parts < before.parts:
			return huma.Error409Conflict(unclearDestinationStays)
		case !before.unclear && destination.Sent < before.parts:
			return huma.Error400BadRequest(begunDestinationTakesTextOnly)
		}
	}
	return nil
}

// editStayingDestinationsTx gives an edit to the destinations that keep their
// rows. Only the text of what is not out yet is written over. A change to
// anything else is refused: left out without a word, the old content would go
// out later. It reports whether there was one to edit.
func (h *PublicationHandler) editStayingDestinationsTx(
	ctx context.Context,
	tx bun.Tx,
	publication *models.Publication,
	segmentInputs []PublicationSegmentInput,
	renditionInputs []RenditionInput,
	accounts map[string]models.SocialAccount,
	stays stayingDestinations,
) (bool, error) {
	stored, err := loadDestinationsTx(ctx, tx, publication.ID, accounts)
	if err != nil {
		return false, err
	}
	inputs, staying, err := stays.editable(stored, renditionInputs, accounts)
	if err != nil || len(inputs) == 0 {
		return false, err
	}
	if err := preserveRenditionMentionInputs(ctx, tx, publication.ID, inputs, accounts); err != nil {
		return false, err
	}
	edited, err := h.tryDestinationsTx(ctx, tx, publication, segmentInputs, inputs, accounts, staying)
	if err != nil {
		return false, err
	}
	sources, err := publicationSegmentSettingsTx(ctx, tx, publication.ID)
	if err != nil {
		return false, err
	}
	for identity, before := range staying {
		after := edited[identity]
		if !sameBesidesText(before, after, sources) {
			return false, stays.takesTextOnly(before.rendition)
		}
		if err := writeDestinationTextTx(ctx, tx, before, after); err != nil {
			return false, err
		}
		if stays.waitsForAuthor(before.rendition) {
			continue
		}
		// It goes on with the rest of the post, like one that is built anew.
		if _, err := tx.NewUpdate().Model(&after.rendition).
			Column("schedule_override", "status", "error_message", "error_kind", "error_code", "error_action", "error_http_status", "error_retryable", "error_retry_at").
			Where("id = ?", before.rendition.ID).Exec(ctx); err != nil {
			return false, err
		}
	}
	return true, nil
}

// editable picks the inputs for destinations that keep their rows. One that is
// unclear stays as it is, because nothing is sent to it any more.
func (s stayingDestinations) editable(
	stored map[renditionservice.TargetIdentity]storedDestination,
	inputs []RenditionInput,
	accounts map[string]models.SocialAccount,
) ([]RenditionInput, map[renditionservice.TargetIdentity]storedDestination, error) {
	var editable []RenditionInput
	staying := map[renditionservice.TargetIdentity]storedDestination{}
	for _, input := range inputs {
		target, err := normalizeRenditionTargetKey(accounts[input.SocialAccountID], input.TargetKey, input.Settings)
		if err != nil {
			return nil, nil, huma.Error400BadRequest(err.Error())
		}
		identity := renditionservice.NewTargetIdentity(input.SocialAccountID, target)
		destination, found := stored[identity]
		if !found || !s.keeps(destination.rendition) || s.begun[destination.rendition.ID].unclear {
			continue
		}
		if s.waitsForAuthor(destination.rendition) {
			if takesNewTime(input, destination.rendition) {
				return nil, nil, huma.Error400BadRequest(failedDestinationTakesTextOnly)
			}
			// Its own time has passed, and nothing is planned for it now.
			input.ScheduleOverride = nil
		}
		input.Segments = slices.Clone(input.Segments)
		editable = append(editable, input)
		staying[identity] = destination
	}
	return editable, staying, nil
}

func (s stayingDestinations) takesTextOnly(rendition models.Rendition) error {
	if _, begun := s.begun[rendition.ID]; begun {
		return huma.Error400BadRequest(begunDestinationTakesTextOnly)
	}
	return huma.Error400BadRequest(failedDestinationTakesTextOnly)
}

func takesNewTime(input RenditionInput, rendition models.Rendition) bool {
	at := input.ScheduleOverride
	return at != nil && at.After(time.Now()) && !at.Equal(rendition.ScheduleOverride)
}

// tryDestinationsTx writes the inputs like any other destination, in place of
// the rows that stay, and rolls that back. What it returns shows what they come
// to once inheritance, links and polls are resolved.
func (h *PublicationHandler) tryDestinationsTx(
	ctx context.Context,
	tx bun.Tx,
	publication *models.Publication,
	segmentInputs []PublicationSegmentInput,
	inputs []RenditionInput,
	accounts map[string]models.SocialAccount,
	staying map[renditionservice.TargetIdentity]storedDestination,
) (map[renditionservice.TargetIdentity]storedDestination, error) {
	positions := make(map[renditionservice.TargetIdentity]int, len(staying))
	replaced := make([]string, 0, len(staying))
	for identity, destination := range staying {
		positions[identity] = destination.rendition.Position
		replaced = append(replaced, destination.rendition.ID)
	}
	var tried map[renditionservice.TargetIdentity]storedDestination
	err := tx.RunInTx(ctx, nil, func(ctx context.Context, trial bun.Tx) error {
		if err := renditionservice.DeleteRowsTx(ctx, trial, replaced); err != nil {
			return err
		}
		segments, loadedInputs, err := h.loadCanonicalSegmentInputsWithDB(ctx, trial, publication.ID)
		if err != nil {
			return err
		}
		if segmentInputs == nil {
			segmentInputs = loadedInputs
		}
		if err := h.insertRenditions(ctx, trial, publication, segments, segmentInputs, inputs, nil, accounts, positions); err != nil {
			return err
		}
		if tried, err = loadDestinationsTx(ctx, trial, publication.ID, accounts); err != nil {
			return err
		}
		return errDestinationTrialDone
	})
	if !errors.Is(err, errDestinationTrialDone) {
		return nil, err
	}
	return tried, nil
}

func loadDestinationsTx(ctx context.Context, tx bun.Tx, publicationID string, accounts map[string]models.SocialAccount) (map[renditionservice.TargetIdentity]storedDestination, error) {
	var renditions []models.Rendition
	if err := tx.NewSelect().Model(&renditions).Where("publication_id = ?", publicationID).Scan(ctx); err != nil {
		return nil, err
	}
	var segments []models.RenditionSegment
	if err := tx.NewSelect().Model(&segments).
		Where("rendition_id IN (SELECT id FROM renditions WHERE publication_id = ?)", publicationID).
		Order("position ASC").Scan(ctx); err != nil {
		return nil, err
	}
	var media []models.RenditionSegmentMedia
	if err := tx.NewSelect().Model(&media).
		Where("rendition_segment_id IN (SELECT s.id FROM rendition_segments AS s JOIN renditions AS r ON r.id = s.rendition_id WHERE r.publication_id = ?)", publicationID).
		Where("role <> ?", textcards.MediaRole).
		Order("display_order ASC").Scan(ctx); err != nil {
		return nil, err
	}
	destinations := make(map[renditionservice.TargetIdentity]storedDestination, len(renditions))
	for _, rendition := range renditions {
		destination := storedDestination{rendition: rendition, media: map[string][]models.RenditionSegmentMedia{}}
		for _, segment := range segments {
			if segment.RenditionID != rendition.ID {
				continue
			}
			destination.segments = append(destination.segments, segment)
			for _, item := range media {
				if item.RenditionSegmentID == segment.ID {
					destination.media[segment.ID] = append(destination.media[segment.ID], item)
				}
			}
		}
		target := publicationauth.RenditionTargetKey(rendition, accounts[rendition.SocialAccountID])
		destinations[renditionservice.NewTargetIdentity(rendition.SocialAccountID, target)] = destination
	}
	return destinations, nil
}

func publicationSegmentSettingsTx(ctx context.Context, tx bun.Tx, publicationID string) (map[string]map[string]any, error) {
	var segments []models.PublicationSegment
	if err := tx.NewSelect().Model(&segments).Column("id", "settings_json").Where("publication_id = ?", publicationID).Scan(ctx); err != nil {
		return nil, err
	}
	settings := make(map[string]map[string]any, len(segments))
	for _, segment := range segments {
		settings[segment.ID] = storedSettings(segment.SettingsJSON)
	}
	return settings, nil
}

// sameBesidesText takes the settings of the shared parts, which say whether an
// account's link follows from its text.
func sameBesidesText(before, after storedDestination, sources map[string]map[string]any) bool {
	besidesText := func(segment models.RenditionSegment) map[string]any {
		settings := storedSettings(segment.SettingsJSON)
		if !segment.PartRemoved {
			settings = publicationlink.AuthoredDestinationSettings(sources[segment.PublicationSegmentID], before.rendition.SocialAccountID, settings)
		}
		return withoutWritten(settings)
	}
	if before.rendition.OutputProfile != after.rendition.OutputProfile ||
		!reflect.DeepEqual(withoutWritten(storedSettings(before.rendition.SettingsJSON)), withoutWritten(storedSettings(after.rendition.SettingsJSON))) {
		return false
	}
	return slices.EqualFunc(before.segments, after.segments, func(left, right models.RenditionSegment) bool {
		return left.PublicationSegmentID == right.PublicationSegmentID && left.PartRemoved == right.PartRemoved &&
			reflect.DeepEqual(besidesText(left), besidesText(right)) &&
			slices.EqualFunc(before.media[left.ID], after.media[right.ID], func(left, right models.RenditionSegmentMedia) bool {
				return left.MediaID == right.MediaID && left.Role == right.Role && left.AltText == right.AltText &&
					left.ThumbnailTimestampMS == right.ThumbnailTimestampMS &&
					reflect.DeepEqual(storedSettings(left.SettingsJSON), storedSettings(right.SettingsJSON))
			})
	})
}

// storedSettings takes what is stored as null for what is not there.
func storedSettings(stored string) map[string]any {
	var settings map[string]any
	_ = json.Unmarshal([]byte(stored), &settings)
	maps.DeleteFunc(settings, func(_ string, value any) bool { return value == nil })
	if settings == nil {
		settings = map[string]any{}
	}
	return settings
}

func withoutWritten(settings map[string]any) map[string]any {
	maps.DeleteFunc(settings, func(key string, _ any) bool { return slices.Contains(writtenSettings, key) })
	return settings
}

// writeDestinationTextTx leaves the parts of a thread that are out already as
// they went out.
func writeDestinationTextTx(ctx context.Context, tx bun.Tx, stored, edited storedDestination) error {
	for index, segment := range stored.segments {
		if segment.Status == models.RenditionStatusPublished {
			continue
		}
		next := edited.segments[index]
		next.ID = segment.ID
		if _, err := tx.NewUpdate().Model(&next).
			Column("body", "title", "description", "url", "body_override", "title_override", "description_override", "url_override", "source_overrides_json", "settings_json").
			WherePK().Exec(ctx); err != nil {
			return err
		}
	}
	if len(stored.segments) > 0 && stored.segments[0].Status == models.RenditionStatusPublished {
		return nil
	}
	rendition := edited.rendition
	rendition.ID = stored.rendition.ID
	_, err := tx.NewUpdate().Model(&rendition).Column("body", "title", "description", "settings_json").WherePK().Exec(ctx)
	return err
}
