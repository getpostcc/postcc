package handlers

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/posttext"
	"github.com/openpost/backend/internal/services/publicationlink"
	"github.com/openpost/backend/internal/services/publicationpoll"
	publicationservice "github.com/openpost/backend/internal/services/publications"
	"github.com/openpost/backend/internal/services/publicationsource"
	"github.com/uptrace/bun"
)

// sharedPost is what every account of a post takes unless it has its own.
type sharedPost struct {
	title string
	parts []PublicationSegmentInput
}

// sharedEdit is an edit that names no destinations: only what all accounts
// share changes, and the accounts have to follow it.
type sharedEdit struct {
	before, after sharedPost
	destinations  []storedDestination
	accounts      map[string]models.SocialAccount
}

func (h *PublicationHandler) sharedPostTx(ctx context.Context, tx bun.Tx, publication *models.Publication) (sharedPost, error) {
	_, parts, err := h.loadCanonicalSegmentInputsWithDB(ctx, tx, publication.ID)
	return sharedPost{title: publication.Title, parts: parts}, err
}

// startSharedEditTx has to run before the edit changes the post.
func (h *PublicationHandler) startSharedEditTx(ctx context.Context, tx bun.Tx, publication *models.Publication) (sharedEdit, error) {
	edit := sharedEdit{accounts: map[string]models.SocialAccount{}}
	var err error
	if edit.before, err = h.sharedPostTx(ctx, tx, publication); err != nil {
		return edit, err
	}
	// An account that is not connected right now keeps its place in the post, so
	// it follows like the others.
	var accounts []models.SocialAccount
	if err := tx.NewSelect().Model(&accounts).
		Where("id IN (SELECT social_account_id FROM renditions WHERE publication_id = ?)", publication.ID).
		Scan(ctx); err != nil {
		return edit, err
	}
	for _, account := range accounts {
		edit.accounts[account.ID] = account
	}
	stored, err := loadDestinationsTx(ctx, tx, publication.ID, edit.accounts)
	if err != nil {
		return edit, err
	}
	edit.destinations = slices.SortedFunc(maps.Values(stored), func(left, right storedDestination) int {
		if left.rendition.Position != right.rendition.Position {
			return left.rendition.Position - right.rendition.Position
		}
		return strings.Compare(left.rendition.ID, right.rendition.ID)
	})
	return edit, nil
}

// followSharedEditTx gives the accounts what the edit changed, the way the
// composer saves them: an account takes the shared version of everything it has
// no own version of. It returns the accounts a change did not reach.
func (h *PublicationHandler) followSharedEditTx(
	ctx context.Context,
	tx bun.Tx,
	publication *models.Publication,
	edit sharedEdit,
	stays stayingDestinations,
	now time.Time,
) ([]publicationservice.AccountNotUpdated, error) {
	var err error
	if edit.after, err = h.sharedPostTx(ctx, tx, publication); err != nil {
		return nil, err
	}
	changed := edit.changed()
	if len(changed) == 0 || len(edit.destinations) == 0 || len(edit.before.parts) == 0 {
		return nil, nil
	}
	inputs := make([]RenditionInput, 0, len(edit.destinations))
	var missed []publicationservice.AccountNotUpdated
	for _, destination := range edit.destinations {
		rendition, account := destination.rendition, edit.accounts[destination.rendition.SocialAccountID]
		input := RenditionInput{SocialAccountID: account.ID, TargetKey: rendition.TargetKey, Settings: storedSettings(rendition.SettingsJSON)}
		reason, fields, lost := publicationservice.NotUpdatedPublished, changed, sharedFields(nil)
		if stays.begun[rendition.ID].unclear {
			reason = publicationservice.NotUpdatedUnclear
		} else if rendition.Status != models.RenditionStatusPublished {
			input = edit.formatOf(rendition, input)
			follower := accountFollower{edit: edit, destination: destination, joins: func() bool {
				return h.resolveRenditionCapability(ctx, tx, publication, account, input, edit.after.parts).SegmentStrategy == "join"
			}}
			input, reason, fields = follower.follow(input, now)
			lost = follower.lost
		}
		inputs = append(inputs, input)
		if len(fields) > 0 {
			missed = append(missed, publicationservice.AccountNotUpdated{
				SocialAccountID: account.ID, TargetKey: rendition.TargetKey, Platform: rendition.Platform,
				Username: account.AccountUsername, Reason: reason, Fields: fields.sorted(publicationservice.NotUpdatedFields), Lost: lost.sorted(publicationservice.LostFields),
			})
		}
	}
	if err := h.replaceAllPublicationRenditions(ctx, tx, publication, nil, inputs, edit.accounts, stays); err != nil {
		return nil, err
	}
	return missed, edit.keepPassedTimesTx(ctx, tx, publication.ID, now)
}

// formatOf lets an account's automatic format follow the new shape of the post.
func (e sharedEdit) formatOf(rendition models.Rendition, input RenditionInput) RenditionInput {
	locked := rendition.FormatLocked
	input.FormatLocked, input.Profile = &locked, rendition.Profile
	if locked || !e.reshaped() {
		input.OutputProfile = rendition.OutputProfile
	}
	return input
}

// keepPassedTimesTx puts back the times of accounts that wait although their own
// time has passed. An edit of the shared text plans nothing anew.
func (e sharedEdit) keepPassedTimesTx(ctx context.Context, tx bun.Tx, publicationID string, now time.Time) error {
	for _, destination := range e.destinations {
		at := destination.rendition.ScheduleOverride
		if at.IsZero() || at.After(now) || destination.rendition.Status == models.RenditionStatusPublished {
			continue
		}
		if _, err := tx.NewUpdate().Model((*models.Rendition)(nil)).Set("schedule_override = ?", at).
			Where("publication_id = ? AND social_account_id = ? AND target_key = ?", publicationID, destination.rendition.SocialAccountID, destination.rendition.TargetKey).
			Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

// sharedFields are the parts of a post an account can miss, by the names the
// response gives them.
type sharedFields map[string]bool

func (f sharedFields) sorted(all []string) []string {
	return slices.DeleteFunc(slices.Clone(all), func(field string) bool { return !f[field] })
}

func (f sharedFields) add(others sharedFields) { maps.Copy(f, others) }

func (f sharedFields) miss(field string, missed bool) {
	if missed {
		f[field] = true
	}
}

func (p sharedPost) part(id string) (PublicationSegmentInput, bool) {
	index := slices.IndexFunc(p.parts, func(part PublicationSegmentInput) bool { return part.ID == id })
	if index < 0 {
		return PublicationSegmentInput{}, false
	}
	return p.parts[index], true
}

func (p sharedPost) titleOf(part PublicationSegmentInput) string {
	return publicationFirstNonEmpty(part.Title, p.title)
}

func (p sharedPost) joinedBody() string {
	bodies := make([]string, 0, len(p.parts))
	for _, part := range p.parts {
		if body := strings.TrimSpace(part.Body); body != "" {
			bodies = append(bodies, body)
		}
	}
	return strings.Join(bodies, "\n\n")
}

func (p sharedPost) media() []PublicationMediaInput {
	var media []PublicationMediaInput
	for _, part := range p.parts {
		media = append(media, part.Media...)
	}
	return uniqueJoinedMedia(media)
}

func (p sharedPost) ids() []string {
	ids := make([]string, len(p.parts))
	for index, part := range p.parts {
		ids[index] = part.ID
	}
	return ids
}

// changedPart names what changed in one part of the thread. A part that is new
// or gone changes the text.
func (e sharedEdit) changedPart(id string) sharedFields {
	before, was := e.before.part(id)
	after, is := e.after.part(id)
	if was != is {
		return sharedFields{publicationservice.NotUpdatedText: true}
	}
	fields := sharedFields{}
	for field, same := range map[string]bool{
		publicationservice.NotUpdatedText:        before.Body == after.Body,
		publicationservice.NotUpdatedTitle:       e.before.titleOf(before) == e.after.titleOf(after),
		publicationservice.NotUpdatedDescription: before.Description == after.Description,
		publicationservice.NotUpdatedLink:        before.URL == after.URL,
		publicationservice.NotUpdatedMedia:       publicationMediaInputsEqual(before.Media, after.Media),
		publicationservice.NotUpdatedSettings:    mustJSON(before.Settings) == mustJSON(after.Settings),
	} {
		if !same {
			fields[field] = true
		}
	}
	return fields
}

func (e sharedEdit) changed() sharedFields {
	fields := sharedFields{}
	for _, id := range append(e.before.ids(), e.after.ids()...) {
		fields.add(e.changedPart(id))
	}
	if !slices.Equal(e.before.ids(), e.after.ids()) {
		fields[publicationservice.NotUpdatedText] = true
	}
	return fields
}

// reshaped reports whether the post got other media or another number of parts,
// which decide the format on a platform.
func (e sharedEdit) reshaped() bool {
	return len(e.before.parts) != len(e.after.parts) || e.changed()[publicationservice.NotUpdatedMedia]
}

// reordered reports whether the parts that stay come in another order.
func (e sharedEdit) reordered() bool {
	staying := func(ids []string, other sharedPost) []string {
		return slices.DeleteFunc(ids, func(id string) bool { _, stays := other.part(id); return !stays })
	}
	return !slices.Equal(staying(e.before.ids(), e.after), staying(e.after.ids(), e.before))
}

func (e sharedEdit) newParts() []string {
	return slices.DeleteFunc(e.after.ids(), func(id string) bool { _, was := e.before.part(id); return was })
}

// accountFollower works out what one account of the post sends after the edit.
type accountFollower struct {
	edit        sharedEdit
	destination storedDestination
	// joins reports whether the account now takes the whole thread as one post.
	joins  func() bool
	missed sharedFields
	// sent is true when the edit changed a part that is out on the account.
	sent bool
	// lost is what went with a part that is gone, although the account keeps
	// its own text for it.
	lost sharedFields
}

func (f *accountFollower) follow(input RenditionInput, now time.Time) (RenditionInput, string, sharedFields) {
	f.missed, f.lost = sharedFields{}, sharedFields{}
	rendition, before, after := f.destination.rendition, f.edit.before.parts[0], f.edit.after.parts[0]
	if at := rendition.ScheduleOverride; at.After(now) {
		input.ScheduleOverride = &at
	}
	// The account's title and description repeat the first part unless they are
	// its own.
	if title, _ := f.title(&rendition.Title, before, after); *title != f.edit.after.titleOf(after) {
		input.Title = *title
	}
	if description, _ := f.description(&rendition.Description, before, after); *description != after.Description {
		input.Description = *description
	}
	input.Segments = f.rows()
	f.followSettings(input.Settings, before, after, f.missed)
	if f.sent {
		return input, publicationservice.NotUpdatedPartlyPublished, f.missed
	}
	return input, publicationservice.NotUpdatedOwnVersion, f.missed
}

func (f *accountFollower) rows() []RenditionSegmentInput {
	stored := f.destination.segments
	if len(stored) == 0 {
		return nil
	}
	if publicationsource.HasSourceOverrides(stored[0].SourceOverridesJSON) || len(stored) == 1 && len(f.edit.before.parts) > 1 && !stored[0].PartRemoved {
		return f.withComments([]RenditionSegmentInput{f.joinedRow(stored[0])}, stored[1:])
	}
	thread := f.thread(stored)
	if thread.follows && len(thread.parts) == 1 && len(f.edit.after.parts) > 1 && f.joins() {
		return f.withComments([]RenditionSegmentInput{f.joinRow(thread.parts[0])}, thread.comments)
	}
	rows := make([]RenditionSegmentInput, 0, len(stored))
	for _, row := range thread.parts {
		if thread.extra[row.ID] {
			rows = append(rows, f.beside([]models.RenditionSegment{row})...)
			continue
		}
		rows = append(rows, f.ownOrFollowing([]models.RenditionSegment{row}, f.missed)...)
	}
	if thread.follows {
		rows = f.inSharedOrder(rows)
	} else {
		f.missed.miss(publicationservice.NotUpdatedText, f.edit.reordered() || len(f.edit.newParts()) > 0)
	}
	return f.withComments(rows, thread.comments)
}

// withComments puts the first comment below the account's thread. Where the part
// it hung on is gone, it hangs on another one, but never stands for that part.
func (f *accountFollower) withComments(rows []RenditionSegmentInput, stored []models.RenditionSegment) []RenditionSegmentInput {
	for _, comment := range f.beside(stored) {
		kept := comment.Kept() && !slices.ContainsFunc(rows, func(row RenditionSegmentInput) bool {
			return !row.Kept() && row.PublicationSegmentID == comment.PublicationSegmentID
		})
		comment.PartRemoved = &kept
		rows = append(rows, comment)
	}
	return rows
}

// beside is for rows that hang on a part without standing for it. An edit of
// that part takes nothing from them.
func (f *accountFollower) beside(stored []models.RenditionSegment) []RenditionSegmentInput {
	lost := maps.Clone(f.lost)
	rows := f.ownOrFollowing(stored, sharedFields{})
	f.lost = lost
	return rows
}

// accountThread is what one account sends of a post.
type accountThread struct {
	// parts are all rows but the first comment.
	parts, comments []models.RenditionSegment
	// extra are the parts that the account put beside a shared one.
	extra map[string]bool
	// follows reports whether the account has the same parts as the shared
	// thread and shares the text of at least one.
	follows bool
}

// thread tells the account's parts from its first comment, which is what hangs
// on a part without standing for it and has no other part below.
func (f *accountFollower) thread(stored []models.RenditionSegment) accountThread {
	stands := publicationsource.StandForPart(publicationsource.StoredRows(stored))
	end := len(stored)
	for end > 0 && !stands[end-1] && !stored[end-1].PartRemoved {
		end--
	}
	thread := accountThread{parts: stored[:end], comments: stored[end:], extra: map[string]bool{}}
	var ids []string
	for place, row := range thread.parts {
		if !stands[place] {
			thread.extra[row.ID] = !row.PartRemoved
			continue
		}
		ids = append(ids, row.PublicationSegmentID)
		thread.follows = thread.follows || f.ownBody(row) == nil
	}
	thread.follows = thread.follows && slices.Equal(ids, f.edit.before.ids())
	return thread
}

// inSharedOrder adds the parts the edit added.
func (f *accountFollower) inSharedOrder(rows []RenditionSegmentInput) []RenditionSegmentInput {
	for _, id := range f.edit.newParts() {
		inherits := true
		rows = append(rows, RenditionSegmentInput{PublicationSegmentID: id, MediaInherited: &inherits})
	}
	order := f.edit.after.ids()
	slices.SortStableFunc(rows, func(left, right RenditionSegmentInput) int {
		return slices.Index(order, left.PublicationSegmentID) - slices.Index(order, right.PublicationSegmentID)
	})
	return rows
}

// ownOrFollowing leaves out the parts that are gone. The account's own text for
// one of them stays: it was written for this account, and only its author can
// say what becomes of it.
func (f *accountFollower) ownOrFollowing(stored []models.RenditionSegment, missed sharedFields) []RenditionSegmentInput {
	rows := make([]RenditionSegmentInput, 0, len(stored))
	for _, row := range stored {
		before, _ := f.edit.before.part(row.PublicationSegmentID)
		after, is := f.edit.after.part(row.PublicationSegmentID)
		changed := f.edit.changedPart(row.PublicationSegmentID)
		own := f.ownBody(row)
		sent := row.Status == models.RenditionStatusPublished
		switch {
		case row.PartRemoved:
			missed.miss(publicationservice.NotUpdatedText, true)
			f.sent = f.sent || sent
			rows = append(rows, f.asStored(row))
			continue
		case sent:
			missed.add(changed)
			f.sent = f.sent || len(changed) > 0
			next := f.asStored(row)
			if !is {
				next = f.asSent(row)
			}
			rows = append(rows, next)
			continue
		case !is && own == nil:
			continue
		case !is:
			missed.add(changed)
			rows = append(rows, f.withoutPart(row, before))
			continue
		}
		next := f.shell(row, before, after, missed)
		next.BodyOverride = own
		missed.miss(publicationservice.NotUpdatedText, own != nil && changed[publicationservice.NotUpdatedText])
		inherits := row.MediaInherited
		next.MediaInherited = &inherits
		if !inherits {
			next.Media = f.media(row)
			missed.miss(publicationservice.NotUpdatedMedia, changed[publicationservice.NotUpdatedMedia])
		}
		rows = append(rows, next)
	}
	return rows
}

// shell is a row without its text and media.
func (f *accountFollower) shell(row models.RenditionSegment, before, after PublicationSegmentInput, missed sharedFields) RenditionSegmentInput {
	next := RenditionSegmentInput{PublicationSegmentID: after.ID, Settings: f.settings(row)}
	var follows bool
	next.TitleOverride, follows = f.title(row.TitleOverride, before, after)
	missed.miss(publicationservice.NotUpdatedTitle, !follows && f.edit.before.titleOf(before) != f.edit.after.titleOf(after))
	next.DescriptionOverride, follows = f.description(row.DescriptionOverride, before, after)
	missed.miss(publicationservice.NotUpdatedDescription, !follows && before.Description != after.Description)
	next.URLOverride, follows = followed(row.URLOverride, sharedValue{before.URL, after.URL})
	missed.miss(publicationservice.NotUpdatedLink, !follows && before.URL != after.URL)
	f.followSettings(next.Settings, before, after, missed)
	return next
}

// asStored keeps a row whole.
func (f *accountFollower) asStored(row models.RenditionSegment) RenditionSegmentInput {
	inherits := false
	settings := f.settings(row)
	if row.PartRemoved {
		settings = storedSettings(row.SettingsJSON)
	}
	return RenditionSegmentInput{
		PublicationSegmentID: f.edit.nearestPart(row.PublicationSegmentID), PartRemoved: &row.PartRemoved, Settings: settings,
		BodyOverride: firstBody(row), TitleOverride: &row.Title,
		DescriptionOverride: &row.Description, URLOverride: &row.URL,
		MediaInherited: &inherits, Media: f.media(row),
	}
}

// asSent keeps what is out of a part that is gone, with the poll or the link
// card it went out with.
func (f *accountFollower) asSent(row models.RenditionSegment) RenditionSegmentInput {
	row.PartRemoved, row.BodyOverride = true, &row.Body
	return f.asStored(row)
}

// withoutPart keeps the account's own text for a part that is gone. The part's
// poll went with it, and so did a link card that is not the text's own.
func (f *accountFollower) withoutPart(row models.RenditionSegment, part PublicationSegmentInput) RenditionSegmentInput {
	next := f.asStored(row)
	next.PartRemoved = new(true)
	f.losePoll(part)
	account := f.destination.rendition.SocialAccountID
	link, err := publicationlink.Decode(part.Settings)
	if err != nil || link == nil || link.Destinations[account].Mode == publicationlink.ModeLegacy {
		return next
	}
	next.Settings, _ = publicationlink.ResolveEffective(
		map[string]any{publicationlink.SettingsKey: publicationlink.Draft{}}, account, f.destination.rendition.Platform,
		*next.BodyOverride, storedSettings(f.destination.rendition.SettingsJSON), next.Settings, len(next.Media),
	)
	card := strings.TrimSpace(link.Destinations[account].URL)
	if link.Destinations[account].Mode == publicationlink.ModeCustom && next.Settings["url"] != card && next.Settings["link_url"] != card {
		f.lost[publicationservice.LostLinkCard] = true
	}
	return next
}

func (f *accountFollower) losePoll(part PublicationSegmentInput) {
	poll, err := publicationpoll.Decode(part.Settings)
	if err != nil || poll == nil {
		return
	}
	switch poll.Destinations[f.destination.rendition.SocialAccountID].Mode {
	case publicationpoll.ModeNative, publicationpoll.ModeText, publicationpoll.ModeCustom:
		f.lost[publicationservice.LostPoll] = true
	case publicationpoll.ModeOmit, publicationpoll.ModeLegacy:
	}
}

func firstBody(row models.RenditionSegment) *string {
	if row.BodyOverride != nil {
		return row.BodyOverride
	}
	return &row.Body
}

// joinedRow is the one post an account makes of the whole thread.
func (f *accountFollower) joinedRow(row models.RenditionSegment) RenditionSegmentInput {
	after := f.edit.after.parts
	next := f.shell(row, f.edit.before.parts[0], after[0], f.missed)
	sources := readRenditionSourceOverrides(row.SourceOverridesJSON)
	if len(sources) == 0 {
		changed := f.edit.changed()
		next.BodyOverride = row.BodyOverride
		f.missed.miss(publicationservice.NotUpdatedText, row.BodyOverride != nil && changed[publicationservice.NotUpdatedText])
		if row.MediaInherited || publicationMediaInputsEqual(f.media(row), f.edit.before.media()) {
			next.Media = f.edit.after.media()
			return next
		}
		inherits := false
		next.MediaInherited, next.Media = &inherits, f.media(row)
		f.missed.miss(publicationservice.NotUpdatedMedia, changed[publicationservice.NotUpdatedMedia])
		return next
	}
	kept := make([]publicationservice.RenditionSourceOverride, len(after))
	for index, part := range after {
		kept[index] = publicationservice.RenditionSourceOverride{PublicationSegmentID: part.ID, MediaInherited: true}
	}
	for _, source := range sources {
		changed := f.edit.changedPart(source.PublicationSegmentID)
		ownText, ownMedia := source.BodyOverride != nil, !source.MediaInherited
		f.missed.miss(publicationservice.NotUpdatedText, ownText && changed[publicationservice.NotUpdatedText])
		f.missed.miss(publicationservice.NotUpdatedMedia, ownMedia && changed[publicationservice.NotUpdatedMedia])
		index := slices.IndexFunc(after, func(part PublicationSegmentInput) bool { return part.ID == source.PublicationSegmentID })
		switch {
		case index >= 0:
			kept[index] = source
		case ownText:
			before, _ := f.edit.before.part(source.PublicationSegmentID)
			f.losePoll(before)
			next := f.asStored(row)
			next.BodyOverride = f.joinedOwnBody(row)
			return next
		}
	}
	if len(kept) > 1 {
		next.SourceOverrides = kept
		return next
	}
	next.BodyOverride, next.MediaInherited, next.Media = kept[0].BodyOverride, &kept[0].MediaInherited, kept[0].Media
	if kept[0].Mentions != nil {
		next.Settings[posttext.SettingsKey] = kept[0].Mentions
	}
	return next
}

// joinedOwnBody is the text of the whole post without the polls in it, which
// come back with the parts that are left.
func (f *accountFollower) joinedOwnBody(row models.RenditionSegment) *string {
	parts := make([]models.PublicationSegment, len(f.edit.before.parts))
	for index, part := range f.edit.before.parts {
		parts[index] = models.PublicationSegment{ID: part.ID, Body: part.Body}
	}
	body := publicationsource.JoinedSourceBody(parts, row.SourceOverridesJSON, nil)
	return &body
}

// joinRow is for an account that had the post and now takes the whole thread as
// one post. Media of its own stay with the first part.
func (f *accountFollower) joinRow(row models.RenditionSegment) RenditionSegmentInput {
	next := f.ownOrFollowing([]models.RenditionSegment{row}, f.missed)[0]
	for _, part := range f.edit.after.parts {
		source := publicationservice.RenditionSourceOverride{PublicationSegmentID: part.ID, MediaInherited: true}
		if part.ID == next.PublicationSegmentID && !row.MediaInherited {
			source.MediaInherited, source.Media = false, next.Media
		}
		next.SourceOverrides = append(next.SourceOverrides, source)
	}
	next.Media, next.MediaInherited = nil, nil
	return next
}

// nearestPart is where a row goes whose part is gone: below the part before it.
func (e sharedEdit) nearestPart(id string) string {
	nearest := e.after.parts[0].ID
	for _, part := range e.before.parts {
		if _, is := e.after.part(part.ID); is {
			nearest = part.ID
		}
		if part.ID == id {
			break
		}
	}
	return nearest
}

// ownBody is the text the account has instead of the shared one. Older rows can
// have their own text without saying so.
func (f *accountFollower) ownBody(row models.RenditionSegment) *string {
	shared, _ := f.edit.before.part(row.PublicationSegmentID)
	if row.BodyOverride == nil && shared.Settings[publicationpoll.SettingsKey] == nil && row.Body != shared.Body {
		return &row.Body
	}
	return row.BodyOverride
}

type sharedValue struct{ before, after string }

// followed takes the new shared value where the account has the old one. The
// composer fills in some values for every account from the shared ones, so the
// same words are not an own version.
func followed(own *string, shared ...sharedValue) (*string, bool) {
	if own == nil {
		return nil, true
	}
	for _, value := range shared {
		if *own == value.before && value.before != "" {
			return &value.after, true
		}
	}
	return own, false
}

func (f *accountFollower) title(own *string, before, after PublicationSegmentInput) (*string, bool) {
	return followed(own, sharedValue{f.edit.before.titleOf(before), f.edit.after.titleOf(after)})
}

func (f *accountFollower) description(own *string, before, after PublicationSegmentInput) (*string, bool) {
	return followed(own, sharedValue{before.Description, after.Description}, sharedValue{before.Body, after.Body},
		sharedValue{f.edit.before.joinedBody(), f.edit.after.joinedBody()})
}

// followSettings does the same for the title and description some platforms take
// as settings.
func (f *accountFollower) followSettings(settings map[string]any, before, after PublicationSegmentInput, missed sharedFields) {
	for _, key := range []string{"title", "description", "video_description"} {
		value, _ := settings[key].(string)
		if value == "" {
			continue
		}
		field, follow, same := publicationservice.NotUpdatedDescription, f.description, before.Description == after.Description
		if key == "title" {
			field, follow, same = publicationservice.NotUpdatedTitle, f.title, f.edit.before.titleOf(before) == f.edit.after.titleOf(after)
		}
		next, follows := follow(&value, before, after)
		if follows && f.captionField() != key {
			settings[key] = *next
			continue
		}
		missed.miss(field, !same)
	}
}

// captionField is the setting whose text has mentions of its own.
func (f *accountFollower) captionField() string {
	if len(f.destination.segments) == 0 {
		return ""
	}
	caption, err := publicationsource.ReadCaptionMentions(storedSettings(f.destination.segments[0].SettingsJSON))
	if err != nil || caption == nil {
		return ""
	}
	return caption.Field
}

// settings are the account's own settings of a row, without the ones that
// follow from a shared poll or link.
func (f *accountFollower) settings(row models.RenditionSegment) map[string]any {
	accountID := f.destination.rendition.SocialAccountID
	shared, _ := f.edit.before.part(row.PublicationSegmentID)
	settings := publicationlink.AuthoredDestinationSettings(shared.Settings, accountID, storedSettings(row.SettingsJSON))
	if !publicationsource.HasSourceOverrides(row.SourceOverridesJSON) && len(f.destination.segments) > 1 {
		return publicationpoll.AuthoredDestinationSettings(shared.Settings, accountID, settings)
	}
	for _, part := range f.edit.before.parts {
		settings = publicationpoll.AuthoredDestinationSettings(part.Settings, accountID, settings)
	}
	return settings
}

func (f *accountFollower) media(row models.RenditionSegment) []PublicationMediaInput {
	stored := f.destination.media[row.ID]
	media := make([]PublicationMediaInput, len(stored))
	for index, item := range stored {
		media[index] = PublicationMediaInput{MediaID: item.MediaID, Role: item.Role, AltText: item.AltText, ThumbnailTimestampMS: item.ThumbnailTimestampMS}
		_ = json.Unmarshal([]byte(item.SettingsJSON), &media[index].Settings)
	}
	return media
}

// keepLeftOut fills in what a part of an edit without destinations says nothing
// about. Without that, new words for a part would take its pictures away.
func keepLeftOut(matched, stored []PublicationSegmentInput) {
	for index := range matched {
		input := &matched[index]
		at := slices.IndexFunc(stored, func(part PublicationSegmentInput) bool { return part.ID == input.ID })
		if at < 0 {
			continue
		}
		part := stored[at]
		for _, words := range []struct {
			field string
			given *string
			had   string
		}{{"title", &input.Title, part.Title}, {"description", &input.Description, part.Description}, {"url", &input.URL, part.URL}} {
			if *words.given == "" && !slices.Contains(input.Emptied, words.field) {
				*words.given = words.had
			}
		}
		if input.Media == nil {
			input.Media = part.Media
		}
		if input.Settings == nil {
			// Mentions and tracked links follow the text on their own.
			input.Settings = maps.Clone(part.Settings)
			delete(input.Settings, posttext.SettingsKey)
			delete(input.Settings, publicationsource.TrackedLinksKey)
		}
	}
}

// followTitleTx gives a new title to the parts that have a copy of the old one.
// A post made from a text and a title has one on its first part, and that is
// what a video goes out with. It has to run before the edit changes the post.
func followTitleTx(ctx context.Context, tx bun.Tx, publication *models.Publication, input *PublicationUpdateBody) error {
	if input.Title == nil || publication.Title == "" || *input.Title == publication.Title {
		return nil
	}
	for index := range input.Segments {
		if input.Segments[index].Title == publication.Title {
			input.Segments[index].Title = *input.Title
		}
	}
	if len(input.Segments) > 0 {
		return nil
	}
	_, err := tx.NewUpdate().Model((*models.PublicationSegment)(nil)).Set("title = ?", *input.Title).
		Where("publication_id = ? AND title = ?", publication.ID, publication.Title).Exec(ctx)
	return err
}

// keepPublishedPartsTx moves what is published off the parts an edit takes out
// of the post. The record of what went out stays whole.
func keepPublishedPartsTx(ctx context.Context, tx bun.Tx, publicationID string, before []models.PublicationSegment, kept []string) error {
	nearest := kept[0]
	for _, part := range before {
		if slices.Contains(kept, part.ID) {
			nearest = part.ID
			continue
		}
		if _, err := tx.NewUpdate().Model((*models.RenditionSegment)(nil)).Set("publication_segment_id = ?", nearest).Set("part_removed = true").
			Where("publication_segment_id = ?", part.ID).
			Where("rendition_id IN (SELECT id FROM renditions WHERE publication_id = ? AND status = ?)", publicationID, models.RenditionStatusPublished).
			Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}
