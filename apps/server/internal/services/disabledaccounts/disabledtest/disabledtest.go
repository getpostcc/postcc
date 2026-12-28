// Package disabledtest turns accounts off and on in tests, the way the back
// office does.
package disabledtest

import (
	"testing"

	"github.com/openpost/backend/internal/models"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// Reason is the one the accounts are turned off for.
const Reason = "abuse"

// Set turns the account off, or on again.
func Set(t testing.TB, db bun.IDB, userID string, disabled bool) {
	t.Helper()
	update := db.NewUpdate().Model((*models.User)(nil)).Where("id = ?", userID)
	if disabled {
		update = update.Set("disabled_at = now(), disabled_reason = ?", Reason)
	} else {
		update = update.Set("disabled_at = NULL, disabled_reason = NULL")
	}
	_, err := update.Exec(t.Context())
	require.NoError(t, err)
}
