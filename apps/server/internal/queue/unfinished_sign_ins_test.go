package queue

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

// A sign-in that nobody finished holds what the provider told about the person.
// It goes even when nobody signs in afterwards.
func TestTheHourlyCleanupForgetsUnfinishedSignIns(t *testing.T) {
	t.Parallel()
	db := testdb.NewNoFK(t)
	now := time.Now().UTC()
	for id, expires := range map[string]time.Time{"over": now.Add(-time.Minute), "open": now.Add(time.Minute)} {
		_, err := db.NewInsert().Model(&models.OIDCAuthRequest{
			ID: id, ProviderID: "apple", StateHash: id, Intent: models.OIDCIntentLogin, ProvidedName: "Ada Lovelace", PKCEVerifierEnc: []byte("sealed"), ExpiresAt: expires, CreatedAt: now,
		}).Exec(t.Context())
		require.NoError(t, err)
		_, err = db.NewInsert().Model(&models.OIDCNativeHandoff{
			ID: id, CodeHash: id, UserID: "user-1", Purpose: "login", TokenEncrypted: []byte("sealed"), AppChallenge: "challenge", ExpiresAt: expires, CreatedAt: now,
		}).Exec(t.Context())
		require.NoError(t, err)
	}

	(&BackgroundWorker{db: db, workerID: "test"}).pruneFinishedJobs(t.Context())

	for _, model := range []any{(*models.OIDCAuthRequest)(nil), (*models.OIDCNativeHandoff)(nil)} {
		var left []string
		require.NoError(t, db.NewSelect().Model(model).Column("id").Scan(t.Context(), &left))
		require.Equal(t, []string{"open"}, left)
	}
}
