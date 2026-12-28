package publisher

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"github.com/openpost/backend/internal/capabilities"
	"github.com/openpost/backend/internal/deliveryfailure"
	"github.com/openpost/backend/internal/jobregistry"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/notifications"
	"github.com/openpost/backend/internal/services/platformquota"
	"github.com/openpost/backend/internal/services/providerwrite"
	"github.com/openpost/backend/internal/settingx"
	"github.com/openpost/backend/internal/textutil"
	"github.com/uptrace/bun"
)

// A platform takes covers, caption files and playlist entries only once it has
// the post. When it does not take one, the post counts as published and says
// what is missing. A job of its own adds it later. That job talks to
// platform.ExtrasAdder, which cannot create a post, so nothing on this path can
// publish anything twice.

const (
	// extrasFirstRetry leaves the platform a moment before the first new try.
	extrasFirstRetry = 30 * time.Second
	// A person may ask for three tries an hour for one destination. Everybody on
	// the server shares the platform's daily quota.
	extrasAsksAllowed = 3
	extrasAsksWindow  = time.Hour
	// extrasWaitFor bounds waiting for a day with enough quota. After that it
	// is left to a person.
	extrasWaitFor = 7 * 24 * time.Hour
)

// ErrExtrasAskedTooOften refuses one more try that a person asks for.
var ErrExtrasAskedTooOften = errors.New("adding what is missing was tried three times in the last hour; try again later")

// extrasQuotaWait says until when adding extras has to wait on this platform.
// It is zero when there is quota for them.
func extrasQuotaWait(ctx context.Context, db bun.IDB, provider string, now time.Time) (time.Time, error) {
	if provider != capabilities.ProviderYouTube {
		return time.Time{}, nil
	}
	return platformquota.ExtrasWaitUntil(ctx, db, now)
}

// extraSettings are the settings each extra needs to be added later.
var extraSettings = map[string][]string{
	platform.ExtraThumbnail: {"thumbnail_media_id", "cover_media_id"},
	platform.ExtraCaption:   {"caption_media_id", "caption_language"},
	platform.ExtraPlaylist:  {"playlist_id"},
}

type extrasJobPayload struct {
	RenditionID string `json:"rendition_id"`
}

// leaveOutExtra decides about an extra that failed while its post goes out.
// The post stands without it, unless a new access token may be all it takes:
// withFreshToken then repeats the step with one.
func (t *mediaUploadTarget) leaveOutExtra(err error) bool {
	return !t.refreshable || t.refreshed || !isExpiredTokenError(err)
}

// noteExtras records with the upload's checkpoint what the platform did not
// take, and forgets what it took after all.
func noteExtras(ctx context.Context, tx bun.Tx, target *mediaUploadTarget, state platform.ResumableMediaUploadState) error {
	if len(state.Extras) == 0 {
		return nil
	}
	settings, err := settingx.DecodePersisted[any](target.rendition.SettingsJSON, "rendition upload settings")
	if err != nil {
		return err
	}
	return updateMissingExtras(ctx, tx, target.rendition.ID, func(_ *models.Rendition, missing []models.MissingExtra) []models.MissingExtra {
		for _, outcome := range state.Extras {
			missing = slices.DeleteFunc(missing, func(item models.MissingExtra) bool { return item.Extra == outcome.Extra })
			if outcome.Err == nil {
				continue
			}
			needed := maps.Clone(settings)
			maps.DeleteFunc(needed, func(key string, _ any) bool { return !slices.Contains(extraSettings[outcome.Extra], key) })
			reason, _ := deliveryfailure.MissingExtraReason(outcome.Err)
			missing = append(missing, models.MissingExtra{
				Extra: outcome.Extra, Reason: reason, PostID: state.ProviderMediaID, Settings: needed,
			})
		}
		return missing
	})
}

// updateMissingExtras changes the list under the rendition's row lock.
func updateMissingExtras(ctx context.Context, tx bun.IDB, renditionID string, change func(*models.Rendition, []models.MissingExtra) []models.MissingExtra) error {
	var rendition models.Rendition
	if err := tx.NewSelect().Model(&rendition).Where("id = ?", renditionID).For("NO KEY UPDATE").Scan(ctx); err != nil {
		return fmt.Errorf("loading missing extras: %w", err)
	}
	rendition.MissingExtras = change(&rendition, rendition.MissingExtras)
	if _, err := tx.NewUpdate().Model(&rendition).Column("missing_extras").WherePK().Exec(ctx); err != nil {
		return fmt.Errorf("saving missing extras: %w", err)
	}
	return nil
}

// addMissingExtrasLater runs in the transaction that marks a post published.
// The job tries again what may work without a person and tells the author about
// the rest.
func addMissingExtrasLater(ctx context.Context, tx bun.Tx, renditionID, postID string, now time.Time) error {
	exists, err := tx.NewSelect().Model((*models.Rendition)(nil)).
		Where("id = ? AND missing_extras IS NOT NULL", renditionID).Exists(ctx)
	if err != nil || !exists {
		return err
	}
	left := 0
	if err := updateMissingExtras(ctx, tx, renditionID, func(_ *models.Rendition, missing []models.MissingExtra) []models.MissingExtra {
		// An earlier upload of this destination may have left its own list.
		missing = slices.DeleteFunc(missing, func(item models.MissingExtra) bool { return item.PostID != postID })
		for index := range missing {
			switch missing[index].Reason {
			// A long upload can outlive its access token; the job gets a new one.
			case deliveryfailure.ExtraBusy, deliveryfailure.ExtraReconnect, deliveryfailure.ExtraDailyQuota:
				missing[index].AddingSince = now
			}
		}
		left = len(missing)
		return missing
	}); err != nil || left == 0 {
		return err
	}
	_, err = enqueueExtras(ctx, tx, renditionID, now.Add(extrasFirstRetry))
	return err
}

// notifyMissingExtras tells the author once nothing is tried any more by
// itself. Many posts go out while nobody is looking.
func (s *Service) notifyMissingExtras(ctx context.Context, publication *models.Publication, rendition *models.Rendition, postID string) error {
	if s.notifications == nil || publication.CreatedByID == "" {
		return nil
	}
	var account models.SocialAccount
	if err := s.db.NewSelect().Model(&account).Where("id = ?", rendition.SocialAccountID).Scan(ctx); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	outcome, err := notifications.NewMissingExtrasOutcome(publication.CreatedByID, publication.WorkspaceID, publication.ID,
		rendition.ID, postID, rendition.Platform, notifications.DestinationLabel(rendition.Platform, account))
	if err != nil {
		return err
	}
	return s.notifications.Record(ctx, outcome)
}

func enqueueExtras(ctx context.Context, tx bun.Tx, renditionID string, runAt time.Time) (string, error) {
	// A try that is already waiting or running adds this as well.
	job, _, err := jobregistry.Enqueue(ctx, tx, jobregistry.Spec{
		Type: jobregistry.TypeRenditionExtras, Payload: mustPublisherJSON(extrasJobPayload{RenditionID: renditionID}),
		RunAt: runAt, Coalesce: true,
	})
	if err != nil {
		return "", err
	}
	return job.ID, nil
}

// lockExtrasJob locks the try that is waiting or running, if there is one that
// still looks at what people ask for. The worker locks its job before the
// rendition, so everybody else does too.
func lockExtrasJob(ctx context.Context, tx bun.Tx, renditionID string) (*models.Job, error) {
	job := new(models.Job)
	err := tx.NewSelect().Model(job).
		Where("type = ? AND scope_id = ?", jobregistry.TypeRenditionExtras, renditionID).
		Where("dedupe_key <> '' AND status IN (?)", bun.List([]string{jobregistry.StatusPending, jobregistry.StatusProcessing})).
		For("UPDATE").Scan(ctx)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("loading the waiting extras job: %w", err)
	}
	return job, nil
}

// QueueMissingExtras adds what is missing from a published post, because
// somebody asked for it. It returns no job when nothing is missing. A try that
// already waits keeps its time and its count: the platform may have asked for
// that time.
func QueueMissingExtras(ctx context.Context, tx bun.Tx, renditionID string, now time.Time) (string, error) {
	active, err := lockExtrasJob(ctx, tx, renditionID)
	if err != nil {
		return "", err
	}
	missing, tooOften := false, false
	runAt := now
	// Without a job nothing is being added, whatever the list says.
	idle := func(item models.MissingExtra) bool { return active.ID == "" || item.AddingSince.IsZero() }
	var waitErr error
	if err := updateMissingExtras(ctx, tx, renditionID, func(rendition *models.Rendition, items []models.MissingExtra) []models.MissingExtra {
		if rendition.Status != models.RenditionStatusPublished {
			return items
		}
		missing = len(items) > 0
		if !slices.ContainsFunc(items, idle) {
			return items
		}
		asked := recentAsks(items, now)
		if tooOften = len(asked) >= extrasAsksAllowed; tooOften {
			return items
		}
		var wait time.Time
		if wait, waitErr = extrasQuotaWait(ctx, tx, rendition.Platform, now); waitErr != nil {
			return items
		}
		if !wait.IsZero() {
			runAt = wait
		}
		asked = append(asked, now.UTC())
		for index := range items {
			if idle(items[index]) {
				items[index].AddingSince = now.UTC()
				items[index].WaitsUntil = wait
			}
			items[index].Asked = asked
		}
		return items
	}); err != nil || waitErr != nil || !missing {
		return "", errors.Join(err, waitErr)
	}
	if tooOften {
		return "", ErrExtrasAskedTooOften
	}
	if active.ID != "" {
		return active.ID, nil
	}
	return enqueueExtras(ctx, tx, renditionID, runAt)
}

// recentAsks lists when people asked for the tries that still count. Every
// extra of a destination keeps the same list.
func recentAsks(items []models.MissingExtra, now time.Time) []time.Time {
	var asked []time.Time
	for _, item := range items {
		if len(item.Asked) > len(asked) {
			asked = item.Asked
		}
	}
	return slices.DeleteFunc(slices.Clone(asked), func(at time.Time) bool { return !at.After(now.Add(-extrasAsksWindow)) })
}

// extrasRun is what one run of the job has done so far.
type extrasRun struct {
	// tried holds the AddingSince each extra had when it was tried. A later one
	// means that somebody asked again.
	tried map[string]time.Time
	// next is what still waits for a try.
	next []models.MissingExtra
	// again is a failure that may pass, so the worker runs the job once more.
	again error
	// left is the platform's ID of the post when something is left to a person.
	left string
	// until is when the rest goes on, if the platform's daily quota is used up.
	until time.Time
}

func (r *extrasRun) waits(item models.MissingExtra) bool {
	since, tried := r.tried[item.Extra]
	return !item.AddingSince.IsZero() && (!tried || !since.Equal(item.AddingSince))
}

// HandleRenditionExtrasJob adds to a published post what its platform did not
// take at first. It never sends the post.
func (s *Service) HandleRenditionExtrasJob(ctx context.Context, jobPayload string) error {
	var payload extrasJobPayload
	if err := json.Unmarshal([]byte(jobPayload), &payload); err != nil {
		return err
	}
	var rendition models.Rendition
	if err := s.db.NewSelect().Model(&rendition).Where("id = ?", payload.RenditionID).Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if rendition.Status != models.RenditionStatusPublished || len(rendition.MissingExtras) == 0 {
		return nil
	}
	var publication models.Publication
	if err := s.db.NewSelect().Model(&publication).Where("id = ?", rendition.PublicationID).Scan(ctx); err != nil {
		return err
	}
	run, err := s.startExtrasRun(ctx, &rendition)
	if err != nil {
		return err
	}
	// Somebody may ask for one more while the others are being added.
	for {
		outcomes, err := s.addExtras(ctx, &publication, &rendition, run.next)
		if err != nil {
			return err
		}
		if err := s.settleMissingExtras(ctx, rendition.ID, outcomes, run); err != nil {
			return err
		}
		if len(run.next) == 0 {
			break
		}
	}
	if run.again != nil || run.left == "" || !run.until.IsZero() {
		return run.again
	}
	return s.notifyMissingExtras(ctx, &publication, &rendition, run.left)
}

// startExtrasRun lists what waits for a try, unless all of it has to wait for
// the platform's next day.
func (s *Service) startExtrasRun(ctx context.Context, rendition *models.Rendition) (*extrasRun, error) {
	until, err := extrasQuotaWait(ctx, s.db, rendition.Platform, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	run := &extrasRun{tried: map[string]time.Time{}, until: until}
	for _, item := range rendition.MissingExtras {
		if run.until.IsZero() && run.waits(item) {
			run.next = append(run.next, item)
		}
	}
	return run, nil
}

// addExtras tries each extra once. Only a run that has to stop is an error.
func (s *Service) addExtras(ctx context.Context, publication *models.Publication, rendition *models.Rendition, items []models.MissingExtra) (map[string]error, error) {
	outcomes := make(map[string]error, len(items))
	if len(items) == 0 {
		return outcomes, nil
	}
	target, adder, targetErr := s.extrasTarget(ctx, publication, rendition)
	for _, item := range items {
		err := targetErr
		if err == nil {
			err = s.addMissingExtra(ctx, target, adder, item)
		}
		if ctx.Err() != nil {
			return nil, errors.Join(ctx.Err(), err)
		}
		outcomes[item.Extra] = err
	}
	return outcomes, nil
}

// settleMissingExtras stores how the tries ended. One that may pass is left to
// the worker's next run, until the last one. Under the same lock it looks for
// what people asked for in the meantime. When nothing is left to do the job
// gives up its place, so that somebody who asks from now on gets a new one.
// What has to wait for the platform's next day gets a new job for that day.
func (s *Service) settleMissingExtras(ctx context.Context, renditionID string, outcomes map[string]error, run *extrasRun) error {
	last := lastTry(ctx, jobregistry.TypeRenditionExtras)
	now := time.Now().UTC()
	return s.fencedTx(ctx, func(ctx context.Context, tx bun.Tx) error {
		for _, item := range run.next {
			run.tried[item.Extra] = item.AddingSince
		}
		run.next, run.left = nil, ""
		if err := run.noteSpentQuota(ctx, tx, outcomes, now); err != nil {
			return err
		}
		waiting := false
		if err := updateMissingExtras(ctx, tx, renditionID, func(_ *models.Rendition, missing []models.MissingExtra) []models.MissingExtra {
			kept := missing[:0]
			for _, item := range missing {
				outcome, tried := outcomes[item.Extra]
				if tried && outcome == nil {
					continue
				}
				if tried {
					run.noteFailure(&item, outcome, last)
				}
				run.planNext(&item, now)
				waiting = waiting || !item.WaitsUntil.IsZero()
				run.left = item.PostID
				kept = append(kept, item)
			}
			return kept
		}); err != nil || len(run.next) > 0 || run.again != nil {
			return err
		}
		if !waiting {
			run.until = time.Time{}
		}
		return giveUpExtrasJob(ctx, tx, renditionID, run.until)
	})
}

// giveUpExtrasJob ends the running job's claim on the destination, and leaves
// what waits to a new one.
func giveUpExtrasJob(ctx context.Context, tx bun.Tx, renditionID string, until time.Time) error {
	execution, _ := providerwrite.JobExecutionFromContext(ctx)
	_, err := tx.NewUpdate().Model((*models.Job)(nil)).Set("dedupe_key = ''").Where("id = ?", execution.ID).Exec(ctx)
	if err != nil || until.IsZero() {
		return err
	}
	_, err = enqueueExtras(ctx, tx, renditionID, until)
	return err
}

// noteFailure keeps why one try failed and whether it is worth another.
func (r *extrasRun) noteFailure(item *models.MissingExtra, outcome error, last bool) {
	reason, passes := deliveryfailure.MissingExtraReason(outcome)
	item.Reason = reason
	switch {
	case reason == deliveryfailure.ExtraDailyQuota:
		// It waits for the platform's next day, see planNext.
	case passes && !last:
		r.again = outcome
	default:
		item.AddingSince = time.Time{}
	}
}

// planNext decides what happens to an extra that is still missing.
func (r *extrasRun) planNext(item *models.MissingExtra, now time.Time) {
	item.WaitsUntil = time.Time{}
	switch {
	case !r.until.IsZero() && !item.AddingSince.IsZero():
		if now.Sub(item.AddingSince) > extrasWaitFor {
			item.AddingSince, item.Reason = time.Time{}, deliveryfailure.ExtraDailyQuota
			return
		}
		item.WaitsUntil = r.until
	case r.waits(*item):
		r.next = append(r.next, *item)
	}
}

// noteSpentQuota believes the platform when it says that the day's quota is
// used up, whatever was counted here.
func (r *extrasRun) noteSpentQuota(ctx context.Context, tx bun.Tx, outcomes map[string]error, now time.Time) error {
	for _, outcome := range outcomes {
		if outcome == nil {
			continue
		}
		if reason, _ := deliveryfailure.MissingExtraReason(outcome); reason != deliveryfailure.ExtraDailyQuota {
			continue
		}
		if err := platformquota.MarkYouTubeSpent(ctx, tx, now); err != nil {
			return err
		}
		r.until = platformquota.ExtrasGoOn(now)
	}
	return nil
}

// lastTry reports whether a failure of the running job is final.
func lastTry(ctx context.Context, jobType string) bool {
	execution, ok := providerwrite.JobExecutionFromContext(ctx)
	definition, known := jobregistry.Lookup(jobType)
	return !ok || !known || execution.Attempt+1 >= definition.DefaultMaxAttempts
}

func (s *Service) extrasTarget(ctx context.Context, publication *models.Publication, rendition *models.Rendition) (*deliveryTarget, platform.ExtrasAdder, error) {
	if err := entitlements.MayFinish(ctx, s.db, publication.WorkspaceID); err != nil {
		return nil, nil, err
	}
	account := new(models.SocialAccount)
	if err := s.db.NewSelect().Model(account).
		Where("id = ? AND workspace_id = ? AND is_active = ?", rendition.SocialAccountID, publication.WorkspaceID, true).
		Scan(ctx); errors.Is(err, sql.ErrNoRows) {
		return nil, nil, &credentialError{operation: "account is disconnected", cause: err}
	} else if err != nil {
		return nil, nil, err
	}
	target := &deliveryTarget{publication: publication, rendition: rendition, account: account, refreshable: true}
	var err error
	if target.provider, target.providerKey, err = s.nativeProvider(account); err != nil {
		return nil, nil, err
	}
	adder, ok := target.provider.(platform.ExtrasAdder)
	if !ok || account.PublishingConnectionID != "" {
		return nil, nil, fmt.Errorf("%s cannot add to a published post", target.providerKey)
	}
	if target.token, err = s.tm.GetValidAccessToken(ctx, account.ID); err != nil {
		return nil, nil, &credentialError{operation: "auth error", cause: err}
	}
	return target, adder, nil
}

func (s *Service) addMissingExtra(ctx context.Context, target *deliveryTarget, adder platform.ExtrasAdder, item models.MissingExtra) error {
	return s.withFreshToken(ctx, target, func(token string, _ bool) error {
		req := platform.UploadMediaRequest{
			Profile: target.rendition.Profile, OutputProfile: target.rendition.OutputProfile, Settings: item.Settings,
			BeforeWrite: func(ctx context.Context) error {
				return providerwrite.RequireCurrentJobExecution(ctx, s.db, "")
			},
		}
		closeReaders, err := s.attachRelatedMedia(ctx, target.publication.WorkspaceID, item.Settings, &req)
		if err != nil {
			return err
		}
		defer closeReaders()
		return adder.AddExtra(ctx, token, item.PostID, item.Extra, req)
	})
}

// attachRelatedMedia opens the cover and the caption file the settings name.
func (s *Service) attachRelatedMedia(ctx context.Context, workspaceID string, settings map[string]any, req *platform.UploadMediaRequest) (func(), error) {
	readers := make([]io.ReadCloser, 0, 2)
	closeReaders := func() {
		for _, reader := range readers {
			_ = reader.Close()
		}
	}
	thumbnailID := textutil.FirstNonEmptyRaw(settingStringPublisher(settings, "thumbnail_media_id"), settingStringPublisher(settings, "cover_media_id"))
	thumbnail, thumbnailReader, err := s.openSettingMedia(ctx, workspaceID, "thumbnail", thumbnailID, true)
	if err != nil {
		return nil, err
	}
	if thumbnail != nil {
		readers = append(readers, thumbnailReader)
		req.ThumbnailMimeType = thumbnail.MimeType
		req.ThumbnailFilename = textutil.FirstNonEmptyRaw(thumbnail.OriginalFilename, filepath.Base(thumbnail.FilePath))
		req.ThumbnailSize = thumbnail.Size
		req.ThumbnailReader = thumbnailReader
	}
	caption, captionReader, err := s.openSettingMedia(ctx, workspaceID, "caption", settingStringPublisher(settings, "caption_media_id"), false)
	if err != nil {
		closeReaders()
		return nil, err
	}
	if caption != nil {
		readers = append(readers, captionReader)
		req.CaptionMimeType = caption.MimeType
		req.CaptionFilename = textutil.FirstNonEmptyRaw(caption.OriginalFilename, filepath.Base(caption.FilePath))
		req.CaptionSize = caption.Size
		req.CaptionReader = captionReader
	}
	return closeReaders, nil
}
