package publisher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openpost/backend/internal/deliveryfailure"
	"github.com/openpost/backend/internal/jobregistry"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/crypto"
	"github.com/openpost/backend/internal/services/disabledaccounts/disabledtest"
	"github.com/openpost/backend/internal/services/notifications"
	"github.com/openpost/backend/internal/services/tokenmanager"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// videoPlatform takes the video and answers for each extra from refuse.
type videoPlatform struct {
	fakePublisherAdapter
	videos   atomic.Int32
	refuse   map[string]error
	added    []string
	covers   []string
	addCalls int
	// onAdd runs while an extra is on its way.
	onAdd func()
}

func (f *videoPlatform) UploadMediaResumable(_ context.Context, _, _ string, req platform.UploadMediaRequest, state platform.ResumableMediaUploadState, checkpoint platform.MediaUploadCheckpoint) (string, error) {
	if state.ProviderMediaID == "" {
		state.ProviderMediaID = fmt.Sprintf("video-%d", f.videos.Add(1))
		state.Status, state.RetryClassification = platform.MediaUploadUploaded, platform.MediaRetryReconcile
		if err := checkpoint(state); err != nil {
			return "", err
		}
	}
	for _, extra := range []string{platform.ExtraThumbnail, platform.ExtraPlaylist, platform.ExtraCaption} {
		err := f.refuse[extra]
		if err != nil && !req.LeaveOutExtra(err) {
			return "", err
		}
		state.Extras = append(state.Extras, platform.ExtraOutcome{Extra: extra, Err: err})
	}
	return state.ProviderMediaID, checkpoint(state)
}

func (f *videoPlatform) AddExtra(ctx context.Context, _, postID, extra string, req platform.UploadMediaRequest) error {
	f.addCalls++
	if err := req.BeforeWrite(ctx); err != nil {
		return err
	}
	if f.onAdd != nil {
		f.onAdd()
	}
	if err := f.refuse[extra]; err != nil {
		return err
	}
	f.added = append(f.added, postID+":"+extra)
	f.covers = append(f.covers, req.ThumbnailFilename)
	return nil
}

func newExtrasFixture(t *testing.T, adapter *videoPlatform) *mediaFixture {
	t.Helper()
	srv := newMediaFixture(t, "youtube", "video", `{"privacy":"private","category_id":"22","playlist_id":"list-1","thumbnail_media_id":"cover"}`,
		models.MediaAttachment{ID: "video", FilePath: "uploads/video.mp4", MimeType: "video/mp4"})
	encryptor := crypto.NewTokenEncryptor("test-secret-key")
	token, err := encryptor.Encrypt("access-token")
	require.NoError(t, err)
	for _, row := range []any{
		&models.User{ID: "user-1", Email: "author@example.com"},
		&models.Organization{ID: "org-1", Name: "Author", CreatedByID: "user-1"},
		&models.MediaAttachment{ID: "cover", WorkspaceID: "ws-1", FilePath: "uploads/cover.jpg", OriginalFilename: "cover.jpg", MimeType: "image/jpeg", FileHash: "hash-cover", Size: int64(len(srv.storage.body)), ProcessingStatus: "ready"},
		&models.OAuthGrant{ID: "grant-1", WorkspaceID: "ws-1", Provider: "youtube", AccessTokenEnc: token, ValidationStatus: "valid"},
	} {
		_, err := srv.db.NewInsert().Model(row).Exec(t.Context())
		require.NoError(t, err)
	}
	_, err = srv.db.NewUpdate().Model((*models.SocialAccount)(nil)).Set("oauth_grant_id = 'grant-1'").Where("id = 'account-1'").Exec(t.Context())
	require.NoError(t, err)
	_, err = srv.db.NewUpdate().Model((*models.Workspace)(nil)).Set("organization_id = 'org-1'").Where("id = 'ws-1'").Exec(t.Context())
	require.NoError(t, err)
	srv.service.SetNotificationService(notifications.NewService(srv.db))
	srv.service.tm = tokenmanager.NewTokenManager(srv.db, encryptor)
	srv.service.tm.SetProvider("youtube", adapter)
	srv.service.SetProvider("youtube", adapter)
	return srv
}

// publishVideo uploads and completes the post the way a publish job does.
func (f *mediaFixture) publishVideo(t *testing.T, adapter *videoPlatform) models.Rendition {
	t.Helper()
	videoID, err := f.upload(t, adapter)
	require.NoError(t, err)
	require.NoError(t, f.service.completeRendition(t.Context(), &f.publication, &f.rendition, videoID, "https://www.youtube.com/watch?v="+videoID, time.Now().UTC()))
	return f.stored(t)
}

func (f *mediaFixture) stored(t *testing.T) models.Rendition {
	t.Helper()
	var rendition models.Rendition
	require.NoError(t, f.db.NewSelect().Model(&rendition).Where("id = ?", f.rendition.ID).Scan(t.Context()))
	return rendition
}

func (f *mediaFixture) extrasJobs(t *testing.T) []models.Job {
	t.Helper()
	var jobs []models.Job
	require.NoError(t, f.db.NewSelect().Model(&jobs).Where("type = ?", jobregistry.TypeRenditionExtras).Order("created_at").Scan(t.Context()))
	return jobs
}

// runExtras runs the one active job as the worker would on its given try.
func (f *mediaFixture) runExtras(t *testing.T, attempt int) error {
	t.Helper()
	job := new(models.Job)
	require.NoError(t, f.db.NewSelect().Model(job).Where("type = ? AND status = 'pending'", jobregistry.TypeRenditionExtras).Scan(t.Context()))
	now := time.Now().UTC()
	_, err := f.db.NewUpdate().Model(job).Set("status = 'processing', locked_at = ?, attempts = ?", now, attempt).WherePK().Exec(t.Context())
	require.NoError(t, err)
	runErr := f.service.HandleRenditionExtrasJob(WithJobExecution(t.Context(), job.ID, attempt, now, job.LeaseGeneration), job.Payload)
	if f.beforeDone != nil {
		f.beforeDone()
	}
	status := "completed"
	if runErr != nil {
		status = "pending"
	}
	_, err = f.db.NewUpdate().Model(job).Set("status = ?, locked_at = NULL", status).WherePK().Exec(t.Context())
	require.NoError(t, err)
	return runErr
}

func (f *mediaFixture) notices(t *testing.T) []models.UserNotification {
	t.Helper()
	var notices []models.UserNotification
	require.NoError(t, f.db.NewSelect().Model(&notices).Where("payload_json->>'kind' = 'post_missing_extras'").Scan(t.Context()))
	return notices
}

// press asks for what is missing, as the app, the API and MCP do.
func (f *mediaFixture) press(t *testing.T, now time.Time) (id string, err error) {
	t.Helper()
	err = f.db.RunInTx(t.Context(), nil, func(ctx context.Context, tx bun.Tx) (err error) {
		id, err = QueueMissingExtras(ctx, tx, f.rendition.ID, now)
		return err
	})
	return id, err
}

func reasons(rendition models.Rendition) map[string]string {
	found := map[string]string{}
	for _, item := range rendition.MissingExtras {
		found[item.Extra] = item.Reason
	}
	return found
}

func TestAPublishedVideoSaysWhatItMissesAndGetsItLater(t *testing.T) {
	t.Parallel()
	busy := &platform.HTTPError{StatusCode: http.StatusServiceUnavailable}
	adapter := &videoPlatform{refuse: map[string]error{platform.ExtraThumbnail: busy, platform.ExtraPlaylist: &platform.HTTPError{StatusCode: http.StatusNotFound}}}
	srv := newExtrasFixture(t, adapter)

	published := srv.publishVideo(t, adapter)
	require.Equal(t, models.RenditionStatusPublished, published.Status)
	require.Empty(t, published.ErrorCode, "nothing failed")
	require.Empty(t, published.ErrorMessage)
	require.Equal(t, map[string]string{"thumbnail": deliveryfailure.ExtraBusy, "playlist": deliveryfailure.ExtraNotFound}, reasons(published))

	// The cover may work by itself; a playlist that is gone needs a person.
	jobs := srv.extrasJobs(t)
	require.Len(t, jobs, 1)
	require.True(t, jobs[0].RunAt.After(time.Now()))
	require.Error(t, srv.runExtras(t, 0), "the worker tries again")
	require.Equal(t, map[string]string{"thumbnail": deliveryfailure.ExtraBusy, "playlist": deliveryfailure.ExtraNotFound}, reasons(srv.stored(t)))
	require.Empty(t, adapter.added)
	require.Empty(t, srv.notices(t), "nobody is asked while PostCC still tries")

	delete(adapter.refuse, platform.ExtraThumbnail)
	require.NoError(t, srv.runExtras(t, 1))
	notices := srv.notices(t)
	require.Len(t, notices, 1, "the playlist is left to the author")
	require.Equal(t, "Post published, but something is missing", notices[0].Title)
	require.Contains(t, notices[0].Href, "/publications/"+srv.publication.ID)
	require.Equal(t, []string{"video-1:thumbnail"}, adapter.added)
	require.Equal(t, []string{"cover.jpg"}, adapter.covers)
	require.Equal(t, map[string]string{"playlist": deliveryfailure.ExtraNotFound}, reasons(srv.stored(t)))
	require.EqualValues(t, 1, adapter.videos.Load(), "the video is sent once")
	require.Zero(t, adapter.publishCalls, "adding never publishes")
}

func TestTryingByItselfEndsAndLeavesItToThePerson(t *testing.T) {
	t.Parallel()
	adapter := &videoPlatform{refuse: map[string]error{platform.ExtraCaption: &platform.HTTPError{StatusCode: http.StatusBadGateway}}}
	srv := newExtrasFixture(t, adapter)
	require.False(t, srv.publishVideo(t, adapter).MissingExtras[0].AddingSince.IsZero())

	definition, _ := jobregistry.Lookup(jobregistry.TypeRenditionExtras)
	require.NoError(t, srv.runExtras(t, definition.DefaultMaxAttempts-1))
	last := srv.stored(t)
	require.Equal(t, models.RenditionStatusPublished, last.Status)
	require.Equal(t, map[string]string{"caption": deliveryfailure.ExtraBusy}, reasons(last))
	require.True(t, last.MissingExtras[0].AddingSince.IsZero(), "nobody is trying any more, so the app offers the button")
}

func TestAPersonAddsWhatIsMissingAsOftenAsNeeded(t *testing.T) {
	t.Parallel()
	adapter := &videoPlatform{refuse: map[string]error{
		platform.ExtraThumbnail: &platform.HTTPError{StatusCode: http.StatusForbidden, Code: platform.YouTubeThumbnailVerificationCode},
	}}
	srv := newExtrasFixture(t, adapter)
	require.Equal(t, map[string]string{"thumbnail": deliveryfailure.ExtraVerifyPhone}, reasons(srv.publishVideo(t, adapter)))
	require.NoError(t, srv.runExtras(t, 0))
	require.Len(t, srv.notices(t), 1, "only the owner can verify the phone number")
	require.Equal(t, 0, adapter.addCalls)

	press := func() string {
		id, err := srv.press(t, time.Now())
		require.NoError(t, err)
		return id
	}
	first := press()
	require.NotEmpty(t, first)
	require.Equal(t, first, press(), "pressing twice runs it once")
	require.Len(t, srv.extrasJobs(t), 2)
	require.NoError(t, srv.runExtras(t, 0), "a refusal ends the try")
	still := srv.stored(t)
	require.Equal(t, map[string]string{"thumbnail": deliveryfailure.ExtraVerifyPhone}, reasons(still))
	require.True(t, still.MissingExtras[0].AddingSince.IsZero())
	require.Len(t, srv.notices(t), 1, "one post is one notice")

	delete(adapter.refuse, platform.ExtraThumbnail)
	require.NotEmpty(t, press())
	require.NoError(t, srv.runExtras(t, 0))
	require.Empty(t, srv.stored(t).MissingExtras)
	require.Empty(t, press(), "nothing is missing any more")
	require.EqualValues(t, 1, adapter.videos.Load())
}

// Everybody on the server shares YouTube's daily quota.
func TestAPersonMayAskThreeTimesAnHour(t *testing.T) {
	t.Parallel()
	adapter := &videoPlatform{refuse: map[string]error{platform.ExtraCaption: &platform.HTTPError{StatusCode: http.StatusBadRequest}}}
	srv := newExtrasFixture(t, adapter)
	srv.publishVideo(t, adapter)
	require.NoError(t, srv.runExtras(t, 0))
	start := time.Now()
	for ask := range 3 {
		_, err := srv.press(t, start.Add(time.Duration(ask)*time.Minute))
		require.NoError(t, err)
		require.NoError(t, srv.runExtras(t, 0))
	}
	_, err := srv.press(t, start.Add(59*time.Minute))
	require.ErrorIs(t, err, ErrExtrasAskedTooOften)
	require.Equal(t, 3, adapter.addCalls)
	require.True(t, srv.stored(t).MissingExtras[0].AddingSince.IsZero(), "nothing is being added")

	_, err = srv.press(t, start.Add(61*time.Minute))
	require.NoError(t, err, "the first one is more than an hour ago")
	require.NoError(t, srv.runExtras(t, 0))
	require.Equal(t, 4, adapter.addCalls)
}

// Asking does not hurry a try that waits, and does not start its count again.
func TestAskingLeavesAWaitingTryAlone(t *testing.T) {
	t.Parallel()
	adapter := &videoPlatform{refuse: map[string]error{
		platform.ExtraCaption:  &platform.HTTPError{StatusCode: http.StatusServiceUnavailable},
		platform.ExtraPlaylist: &platform.HTTPError{StatusCode: http.StatusNotFound},
	}}
	srv := newExtrasFixture(t, adapter)
	srv.publishVideo(t, adapter)
	require.Error(t, srv.runExtras(t, 4))
	later := time.Now().Add(40 * time.Minute).UTC().Truncate(time.Microsecond)
	_, err := srv.db.NewUpdate().Model((*models.Job)(nil)).Set("run_at = ?", later).Where("type = ?", jobregistry.TypeRenditionExtras).Exec(t.Context())
	require.NoError(t, err)

	first, err := srv.press(t, time.Now())
	require.NoError(t, err)
	for range 5 {
		again, err := srv.press(t, time.Now())
		require.NoError(t, err, "there is nothing new to ask for")
		require.Equal(t, first, again)
	}
	jobs := srv.extrasJobs(t)
	require.Len(t, jobs, 1)
	require.Equal(t, first, jobs[0].ID)
	require.True(t, later.Equal(jobs[0].RunAt))
	require.Equal(t, 4, jobs[0].Attempts)
	require.Equal(t, 1, adapter.addCalls)

	delete(adapter.refuse, platform.ExtraCaption)
	delete(adapter.refuse, platform.ExtraPlaylist)
	require.NoError(t, srv.runExtras(t, 5))
	require.Empty(t, srv.stored(t).MissingExtras, "the waiting try adds what was asked for as well")
}

// Somebody can ask for one more while another one is being added. It is never
// left on "adding" with nobody at work.
func TestAskingWhileOneIsBeingAdded(t *testing.T) {
	t.Parallel()
	for name, atWork := range map[string]bool{"during the try": true, "after the last look": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			adapter := &videoPlatform{refuse: map[string]error{
				platform.ExtraCaption:  &platform.HTTPError{StatusCode: http.StatusServiceUnavailable},
				platform.ExtraPlaylist: &platform.HTTPError{StatusCode: http.StatusNotFound},
			}}
			srv := newExtrasFixture(t, adapter)
			srv.publishVideo(t, adapter)
			delete(adapter.refuse, platform.ExtraCaption)
			delete(adapter.refuse, platform.ExtraPlaylist)
			ask := func() {
				_, err := srv.press(t, time.Now())
				require.NoError(t, err)
			}
			if atWork {
				adapter.onAdd = func() { adapter.onAdd = nil; ask() }
				require.NoError(t, srv.runExtras(t, 0))
				require.Len(t, srv.extrasJobs(t), 1, "the running job does it")
			} else {
				srv.beforeDone = ask
				require.NoError(t, srv.runExtras(t, 0))
				require.Len(t, srv.extrasJobs(t), 2, "the finished job makes room for a new one")
				srv.beforeDone = nil
				require.NoError(t, srv.runExtras(t, 0))
			}
			require.Empty(t, srv.stored(t).MissingExtras)
			require.ElementsMatch(t, []string{"video-1:caption", "video-1:playlist"}, adapter.added, "each is added once")
		})
	}
}

// The cover is in PostCC's own storage. YouTube did not refuse it.
func TestACoverPostCCCannotReadIsNotARefusal(t *testing.T) {
	t.Parallel()
	adapter := &videoPlatform{refuse: map[string]error{platform.ExtraThumbnail: &platform.HTTPError{StatusCode: http.StatusBadGateway}}}
	srv := newExtrasFixture(t, adapter)
	srv.publishVideo(t, adapter)
	delete(adapter.refuse, platform.ExtraThumbnail)
	srv.storage.openErr = errors.New("the bucket answered 403 access denied")
	require.Error(t, srv.runExtras(t, 0), "the worker tries again")
	still := srv.stored(t)
	require.Equal(t, map[string]string{"thumbnail": deliveryfailure.ExtraBusy}, reasons(still))
	require.False(t, still.MissingExtras[0].AddingSince.IsZero())
	require.Zero(t, adapter.addCalls)

	srv.storage.openErr = nil
	require.NoError(t, srv.runExtras(t, 1))
	require.Empty(t, srv.stored(t).MissingExtras)
}

func TestARemovedAccountKeepsTheVideoAndAsksToReconnect(t *testing.T) {
	t.Parallel()
	adapter := &videoPlatform{refuse: map[string]error{platform.ExtraThumbnail: &platform.HTTPError{StatusCode: http.StatusBadGateway}}}
	srv := newExtrasFixture(t, adapter)
	srv.publishVideo(t, adapter)
	_, err := srv.db.NewUpdate().Model((*models.SocialAccount)(nil)).Set("is_active = false").Where("id = 'account-1'").Exec(t.Context())
	require.NoError(t, err)
	require.NoError(t, srv.runExtras(t, 0))
	require.Equal(t, map[string]string{"thumbnail": deliveryfailure.ExtraReconnect}, reasons(srv.stored(t)))
}

// A cover that is still to come is left out while the owner is disabled.
func TestADisabledOwnerGetsNothingAddedToTheVideo(t *testing.T) {
	t.Parallel()
	adapter := &videoPlatform{refuse: map[string]error{platform.ExtraThumbnail: &platform.HTTPError{StatusCode: http.StatusBadGateway}}}
	srv := newExtrasFixture(t, adapter)
	srv.publishVideo(t, adapter)
	delete(adapter.refuse, platform.ExtraThumbnail)
	_, err := srv.db.NewInsert().Model(&models.OrganizationMember{OrganizationID: "org-1", UserID: "user-1", Role: models.OrganizationRoleOwner}).Exec(t.Context())
	require.NoError(t, err)

	disabledtest.Set(t, srv.db, "user-1", true)
	require.Error(t, srv.runExtras(t, 0))
	require.Zero(t, adapter.addCalls)
	require.Equal(t, map[string]string{"thumbnail": deliveryfailure.ExtraBusy}, reasons(srv.stored(t)))

	disabledtest.Set(t, srv.db, "user-1", false)
	require.NoError(t, srv.runExtras(t, 1))
	require.Empty(t, srv.stored(t).MissingExtras)
}

// A replaced video starts with a list of its own.
func TestWhatAnEarlierVideoMissedIsForgotten(t *testing.T) {
	t.Parallel()
	adapter := &videoPlatform{}
	srv := newExtrasFixture(t, adapter)
	old, err := json.Marshal([]models.MissingExtra{{Extra: "caption", Reason: "busy", PostID: "video-0"}})
	require.NoError(t, err)
	_, err = srv.db.ExecContext(t.Context(), "UPDATE renditions SET missing_extras = ?::jsonb", string(old))
	require.NoError(t, err)
	require.Empty(t, srv.publishVideo(t, adapter).MissingExtras)
	require.Empty(t, srv.extrasJobs(t))
}
