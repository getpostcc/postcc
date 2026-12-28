package telegram

import (
	"strings"
	"testing"
	"time"

	"github.com/openpost/backend/internal/appclient"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/milestones"
	"github.com/openpost/backend/internal/services/milestones/milestonestest"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

// Telegram's own message completes the connection, so the code it carries says
// who connected the chat.
func TestAConnectedChatIsNotedForThePersonWhoAskedForTheCode(t *testing.T) {
	t.Parallel()
	db := testdb.NewNoFK(t)
	_, err := db.NewInsert().Model(&models.User{ID: "user-1", Email: "ada@example.com", Username: "ada"}).Exec(t.Context())
	require.NoError(t, err)
	now := time.Now().UTC()
	_, err = db.NewInsert().Model(&models.BotConnectionNonce{
		ID: "nonce-1", Provider: "telegram", WorkspaceID: "ws-1", CreatedByUserID: "user-1", NonceHash: strings.Repeat("a", 64), ExpiresAt: now, CreatedAt: now,
	}).Exec(t.Context())
	require.NoError(t, err)
	phone := appclient.NewContext(t.Context(), appclient.Client{Platform: appclient.Android, Version: "1.0.0"})
	milestones.Expect(phone, db, "user-1", milestones.ConnectedAccount)

	service := &Service{db: db}
	service.noteConnected(t.Context(), "another")
	require.Equal(t, "android 1.0.0 ...", milestonestest.Of(t, db, "user-1")["connected_account"])
	service.noteConnected(t.Context(), "nonce-1")
	require.Equal(t, "android 1.0.0", milestonestest.Of(t, db, "user-1")["connected_account"])
}
