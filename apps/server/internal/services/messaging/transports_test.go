package messaging

import (
	"context"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/stretchr/testify/require"
)

// planGate refuses one account although its owner turned messages on.
type planGate struct {
	refused string
	asked   []string
}

func (g *planGate) IsEffectiveEnabled(_ context.Context, accountID, _ string) (bool, error) {
	g.asked = append(g.asked, accountID)
	return accountID != g.refused, nil
}

// The search repeats every few seconds: an account that already streams must
// not be read again, and one whose messages are off must not start.
func TestOnlyAccountsThatNeedAStreamAreRead(t *testing.T) {
	t.Parallel()
	s, db, _, _ := messagingFixture(t)
	gate := &planGate{refused: "not-in-plan"}
	s.SetFeatureGate(gate)
	for _, id := range []string{"streaming", "new", "not-in-plan", "never-asked", "messages-off", "disconnected"} {
		account := models.SocialAccount{ID: id, WorkspaceID: "workspace", Platform: "mastodon", AccountID: id, Slug: id, AccessTokenEnc: []byte("token"), IsActive: true}
		_, err := db.NewInsert().Model(&account).Exec(t.Context())
		require.NoError(t, err)
		if id == "never-asked" {
			continue
		}
		choice := models.AccountFeature{WorkspaceID: "workspace", SocialAccountID: id, Feature: "messaging", Enabled: true}
		_, err = db.NewInsert().Model(&choice).Exec(t.Context())
		require.NoError(t, err)
	}
	_, err := db.NewUpdate().Model((*models.AccountFeature)(nil)).Set("enabled = FALSE").Where("social_account_id = ?", "messages-off").Exec(t.Context())
	require.NoError(t, err)
	_, err = db.NewUpdate().Model((*models.SocialAccount)(nil)).Set("is_active = FALSE").Where("id = ?", "disconnected").Exec(t.Context())
	require.NoError(t, err)
	ids := func(open ...string) []string {
		accounts, err := s.accountsWithoutStream(t.Context(), open)
		require.NoError(t, err)
		found := make([]string, 0, len(accounts))
		for _, account := range accounts {
			require.NotEmpty(t, account.AccessTokenEnc, "the stream needs the whole account")
			found = append(found, account.ID)
		}
		return found
	}
	require.ElementsMatch(t, []string{"streaming", "new"}, ids())
	require.Equal(t, []string{"new"}, ids("streaming"))
	require.Empty(t, ids("streaming", "new"))
	require.NotContains(t, gate.asked, "never-asked", "an account without messages costs nothing")
	require.NotContains(t, gate.asked, "messages-off")
}

func TestAnOpenStreamEndsWithItsPermission(t *testing.T) {
	t.Parallel()
	s, db, account, _ := messagingFixture(t)
	gate := &planGate{}
	s.SetFeatureGate(gate)
	now := time.Now()
	s.now = func() time.Time { return now }
	choice := models.AccountFeature{WorkspaceID: "workspace", SocialAccountID: account.ID, Feature: "messaging", Enabled: true}
	_, err := db.NewInsert().Model(&choice).Exec(t.Context())
	require.NoError(t, err)
	eligible := s.streamEligibility(account)
	allowed := func() bool {
		ok, err := eligible(t.Context())
		require.NoError(t, err)
		return ok
	}

	require.True(t, allowed())
	now = now.Add(20 * time.Second)
	require.True(t, allowed())
	require.Len(t, gate.asked, 1, "a renewal does not read the whole account again")

	gate.refused = account.ID
	now = now.Add(streamGateInterval)
	require.False(t, allowed(), "a plan without messages ends the stream")
	gate.refused = ""
	require.True(t, allowed())

	_, err = db.NewUpdate().Model((*models.AccountFeature)(nil)).Set("enabled = FALSE").Where("social_account_id = ?", account.ID).Exec(t.Context())
	require.NoError(t, err)
	now = now.Add(20 * time.Second)
	require.False(t, allowed(), "turning messages off ends it at the next renewal")
}
