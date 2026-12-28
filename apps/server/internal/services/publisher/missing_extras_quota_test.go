package publisher

import (
	"net/http"
	"testing"
	"time"

	"github.com/openpost/backend/internal/deliveryfailure"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/platformquota"
	"github.com/stretchr/testify/require"
)

// used counts units against YouTube's current day.
func (f *mediaFixture) used(t *testing.T, units int) {
	t.Helper()
	require.NoError(t, platformquota.CountYouTube(t.Context(), f.db, units, time.Now()))
}

// nextYouTubeDay moves what was counted to yesterday.
func (f *mediaFixture) nextYouTubeDay(t *testing.T) {
	t.Helper()
	_, err := f.db.NewRaw("UPDATE platform_quota_days SET day = day - 1").Exec(t.Context())
	require.NoError(t, err)
}

// waitingJob is the one job that is left, which goes on after YouTube's midnight.
func (f *mediaFixture) waitingJob(t *testing.T) models.Job {
	t.Helper()
	var waiting []models.Job
	for _, job := range f.extrasJobs(t) {
		if job.Status == "pending" {
			waiting = append(waiting, job)
		}
	}
	require.Len(t, waiting, 1)
	require.WithinDuration(t, platformquota.ExtrasGoOn(time.Now()), waiting[0].RunAt, time.Second)
	return waiting[0]
}

func TestAddingByItselfWaitsForYouTubesNextDayFromFourFifths(t *testing.T) {
	t.Parallel()
	adapter := &videoPlatform{refuse: map[string]error{platform.ExtraThumbnail: &platform.HTTPError{StatusCode: http.StatusServiceUnavailable}}}
	srv := newExtrasFixture(t, adapter)
	srv.publishVideo(t, adapter)
	clear(adapter.refuse)
	srv.used(t, platformquota.DefaultYouTubeUnits*4/5)

	require.NoError(t, srv.runExtras(t, 0), "waiting is not a failed try")
	require.Zero(t, adapter.addCalls, "YouTube is asked for nothing")
	job := srv.waitingJob(t)
	item := srv.stored(t).MissingExtras[0]
	require.False(t, item.AddingSince.IsZero(), "nobody has to do anything")
	require.WithinDuration(t, job.RunAt, item.WaitsUntil, time.Second)
	require.Empty(t, srv.notices(t))

	srv.nextYouTubeDay(t)
	require.NoError(t, srv.runExtras(t, 0))
	require.Equal(t, []string{"video-1:thumbnail"}, adapter.added)
	require.Empty(t, srv.stored(t).MissingExtras)
	require.EqualValues(t, 1, adapter.videos.Load(), "the video is sent once")
}

func TestAddingGoesOnBelowFourFifths(t *testing.T) {
	t.Parallel()
	adapter := &videoPlatform{refuse: map[string]error{platform.ExtraThumbnail: &platform.HTTPError{StatusCode: http.StatusServiceUnavailable}}}
	srv := newExtrasFixture(t, adapter)
	srv.publishVideo(t, adapter)
	clear(adapter.refuse)
	srv.used(t, platformquota.DefaultYouTubeUnits*4/5-1)

	require.NoError(t, srv.runExtras(t, 0))
	require.Equal(t, []string{"video-1:thumbnail"}, adapter.added)
}

func TestAskingAlsoWaitsForYouTubesNextDay(t *testing.T) {
	t.Parallel()
	adapter := &videoPlatform{refuse: map[string]error{platform.ExtraPlaylist: &platform.HTTPError{StatusCode: http.StatusNotFound}}}
	srv := newExtrasFixture(t, adapter)
	srv.publishVideo(t, adapter)
	require.NoError(t, srv.runExtras(t, 0))
	require.Len(t, srv.notices(t), 1)
	clear(adapter.refuse)
	srv.used(t, platformquota.DefaultYouTubeUnits)

	id, err := srv.press(t, time.Now())
	require.NoError(t, err)
	job := srv.waitingJob(t)
	require.Equal(t, id, job.ID)
	require.WithinDuration(t, job.RunAt, srv.stored(t).MissingExtras[0].WaitsUntil, time.Second)

	// Asking again changes nothing about a try that waits.
	again, err := srv.press(t, time.Now())
	require.NoError(t, err)
	require.Equal(t, id, again)
	require.Equal(t, job.RunAt, srv.waitingJob(t).RunAt)

	srv.nextYouTubeDay(t)
	require.NoError(t, srv.runExtras(t, 0))
	require.Empty(t, srv.stored(t).MissingExtras)
	require.Equal(t, []string{"video-1:playlist"}, adapter.added)
}

// What was counted here can be too low, so YouTube's own word stops adding for
// everybody. It does not go on for ever.
func TestYouTubesWordThatTheDayIsSpentMakesAddingWait(t *testing.T) {
	t.Parallel()
	spent := &platform.HTTPError{StatusCode: http.StatusForbidden, Code: platform.YouTubeDailyQuotaCode}
	adapter := &videoPlatform{refuse: map[string]error{platform.ExtraThumbnail: spent, platform.ExtraCaption: &platform.HTTPError{StatusCode: http.StatusNotFound}}}
	srv := newExtrasFixture(t, adapter)
	srv.publishVideo(t, adapter)

	require.NoError(t, srv.runExtras(t, 0))
	require.Equal(t, 1, adapter.addCalls)
	srv.waitingJob(t)
	require.Empty(t, srv.notices(t), "the captions are told about once the cover is settled")
	until, err := platformquota.ExtrasWaitUntil(t.Context(), srv.db, time.Now())
	require.NoError(t, err)
	require.False(t, until.IsZero(), "other videos wait as well")

	_, err = srv.db.NewRaw(`UPDATE renditions SET missing_extras = (SELECT jsonb_agg(CASE WHEN jsonb_exists(item, 'adding_since') THEN jsonb_set(item, '{adding_since}', to_jsonb(now() - interval '8 days')) ELSE item END) FROM jsonb_array_elements(missing_extras) AS item)`).Exec(t.Context())
	require.NoError(t, err)
	require.NoError(t, srv.runExtras(t, 0))
	require.Equal(t, map[string]string{"thumbnail": deliveryfailure.ExtraDailyQuota, "caption": deliveryfailure.ExtraNotFound}, reasons(srv.stored(t)))
	for _, item := range srv.stored(t).MissingExtras {
		require.True(t, item.AddingSince.IsZero(), item.Extra)
	}
	require.Len(t, srv.notices(t), 1)
}
