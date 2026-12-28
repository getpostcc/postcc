package publisher

import (
	"testing"

	"github.com/openpost/backend/internal/appclient"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/milestones"
	"github.com/openpost/backend/internal/services/milestones/milestonestest"
	"github.com/stretchr/testify/require"
)

func TestTheFirstPublishedPostIsNotedForItsAuthor(t *testing.T) {
	t.Parallel()
	phone := appclient.NewContext(t.Context(), appclient.Client{Platform: appclient.IOS, Version: "1.2.0"})

	refused := newPublisherLifecycleTestServer(t, &fakePublisherAdapter{publishErr: &platform.HTTPError{StatusCode: 400}})
	milestones.Expect(phone, refused.db, "user-1", milestones.Published)
	_ = refused.publishPublication(t)
	require.Equal(t, "ios 1.2.0 ...", milestonestest.Of(t, refused.db, "user-1")["published"])

	accepted := newPublisherLifecycleTestServer(t, &fakePublisherAdapter{externalID: "external-1"})
	milestones.Expect(phone, accepted.db, "user-1", milestones.Published)
	require.NoError(t, accepted.publishPublication(t))
	require.Equal(t, "ios 1.2.0", milestonestest.Of(t, accepted.db, "user-1")["published"])
}
