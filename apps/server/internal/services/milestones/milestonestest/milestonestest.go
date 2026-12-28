// Package milestonestest reads the noted steps of a person in tests.
package milestonestest

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// Of returns a person's steps with the client they were noted for, such as
// "ios 1.2.0". A step that was asked for and not reached yet ends with "...".
func Of(t testing.TB, db bun.IDB, userID string) map[string]string {
	t.Helper()
	var rows []struct {
		Step   string `bun:"step"`
		Client string `bun:"client"`
	}
	require.NoError(t, db.NewRaw(`
		SELECT step, btrim(client || ' ' || app_version) || CASE WHEN reached_at IS NULL THEN ' ...' ELSE '' END AS client
		FROM user_milestones WHERE user_id = ?`, userID).Scan(t.Context(), &rows))
	steps := make(map[string]string, len(rows))
	for _, row := range rows {
		steps[row.Step] = row.Client
	}
	return steps
}
