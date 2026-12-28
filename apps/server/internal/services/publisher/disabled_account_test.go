package publisher

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/disabledaccounts"
	"github.com/openpost/backend/internal/services/disabledaccounts/disabledtest"
	"github.com/stretchr/testify/require"
)

func ownedByUser1(t *testing.T, srv *publisherLifecycleTestServer) {
	t.Helper()
	_, err := srv.db.NewInsert().Model(&models.OrganizationMember{
		OrganizationID: "org-1", UserID: "user-1", Role: models.OrganizationRoleOwner,
	}).Exec(t.Context())
	require.NoError(t, err)
}

// The owner's account was disabled after the post was planned. Its time comes:
// it is held, not sent and not failed. When the account is turned on again
// nothing goes out by itself; the person chooses a new time.
func TestAScheduledPostIsHeldWhileItsOwnerIsDisabled(t *testing.T) {
	t.Parallel()
	adapter := &fakePublisherAdapter{externalID: "remote-post"}
	srv := newPublisherLifecycleTestServer(t, adapter)
	setPostStatus(t, srv, models.PublicationStatusScheduled, models.RenditionStatusScheduled)
	ownedByUser1(t, srv)
	disabledtest.Set(t, srv.db, "user-1", true)

	require.NoError(t, srv.publishPublication(t), "the job is done, so nothing starts it again")
	require.Zero(t, adapter.publishCalls)
	publication, rendition := lifecyclePost(t, srv)
	require.Equal(t, models.PublicationStatusScheduled, publication.Status)
	require.WithinDuration(t, time.Now(), publication.HeldAt, time.Minute)
	require.Equal(t, models.RenditionStatusScheduled, rendition.Status)
	require.Empty(t, rendition.ErrorMessage)

	disabledtest.Set(t, srv.db, "user-1", false)
	pending, err := srv.db.NewSelect().Model((*models.Job)(nil)).Where("status = 'pending'").Count(t.Context())
	require.NoError(t, err)
	require.Zero(t, pending)
	require.Zero(t, adapter.publishCalls)

	// Given a new time, or with one still ahead, it goes out once.
	require.NoError(t, srv.publishPublication(t))
	require.Equal(t, 1, adapter.publishCalls)
}

// What somebody sent the moment before is refused at the write itself.
func TestAPostSentNowFromADisabledOwnerSaysWhy(t *testing.T) {
	t.Parallel()
	adapter := &fakePublisherAdapter{externalID: "remote-post"}
	srv := newPublisherLifecycleTestServer(t, adapter)
	ownedByUser1(t, srv)
	disabledtest.Set(t, srv.db, "user-1", true)

	_ = srv.publishPublication(t)

	require.Nil(t, adapter.lastRequest, "the platform is asked for nothing")
	_, rendition := lifecyclePost(t, srv)
	require.Equal(t, models.RenditionStatusFailed, rendition.Status)
	require.Equal(t, disabledaccounts.Code, rendition.ErrorCode)
	require.Equal(t, disabledaccounts.SendMessage, rendition.ErrorMessage)
}
