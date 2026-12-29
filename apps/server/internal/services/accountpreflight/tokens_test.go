package accountpreflight

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/crypto"
	"github.com/openpost/backend/internal/services/notifications"
	"github.com/openpost/backend/internal/services/tokenmanager"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// validatingNetwork wants every token checked. It knows the tokens it takes.
type validatingNetwork struct {
	platform.Adapter
	takes      map[string]bool
	down       error
	refreshErr error
	asked      []string
}

func (n *validatingNetwork) ValidateAccessToken(_ context.Context, token string) error {
	n.asked = append(n.asked, token)
	if n.down != nil {
		return n.down
	}
	if !n.takes[token] {
		return &platform.HTTPError{StatusCode: http.StatusUnauthorized}
	}
	return nil
}

func (*validatingNetwork) RefreshCapability() platform.RefreshCapability {
	return platform.RefreshCapability{Supported: true, CredentialSource: platform.RefreshCredentialRefreshToken}
}

func (n *validatingNetwork) RefreshToken(_ context.Context, input platform.RefreshTokenInput) (*platform.TokenResult, error) {
	if n.refreshErr != nil {
		return nil, n.refreshErr
	}
	n.takes["new-"+input.RefreshToken] = true
	return &platform.TokenResult{AccessToken: "new-" + input.RefreshToken, RefreshToken: input.RefreshToken, ExpiresIn: 14400}, nil
}

// tokenCheck is one server with Twitch accounts nobody has planned a post for.
type tokenCheck struct {
	db      *bun.DB
	service *Service
	network *validatingNetwork
	now     time.Time
}

func newTokenCheck(t *testing.T, accounts ...string) *tokenCheck {
	t.Helper()
	db := preflightTestDB(t)
	now := time.Now().UTC()
	encryptor := crypto.NewTokenEncryptor("validate-secret")
	for _, row := range []any{
		&models.User{ID: "user-1", Email: "user-1@example.test"},
		&models.Organization{ID: "org-1", Name: "Org", CreatedByID: "user-1"},
		&models.Workspace{ID: "workspace-1", OrganizationID: "org-1", Name: "Launch"},
		&models.WorkspaceMember{WorkspaceID: "workspace-1", UserID: "user-1", Role: models.WorkspaceRoleAdmin, Status: models.WorkspaceMemberStatusActive},
	} {
		_, err := db.NewInsert().Model(row).Exec(t.Context())
		require.NoError(t, err)
	}
	check := &tokenCheck{db: db, now: now, network: &validatingNetwork{takes: map[string]bool{}}}
	for index, name := range accounts {
		access, err := encryptor.Encrypt("access-" + name)
		require.NoError(t, err)
		refresh, err := encryptor.Encrypt("refresh-" + name)
		require.NoError(t, err)
		_, err = db.NewInsert().Model(&models.OAuthGrant{
			ID: "grant-" + name, WorkspaceID: "workspace-1", Provider: "twitch", ProviderSubject: name, ConsentedByID: "user-1",
			AccessTokenEnc: access, RefreshTokenEnc: refresh, AccessTokenExpiresAt: now.Add(48 * time.Hour),
			TokenVersion: 1, ValidationStatus: "valid", ValidatedAt: now,
		}).Exec(t.Context())
		require.NoError(t, err)
		_, err = db.NewInsert().Model(&models.SocialAccount{
			ID: name, WorkspaceID: "workspace-1", Slug: name, Platform: "twitch", AccountID: name, AccountUsername: name,
			OAuthGrantID: "grant-" + name, CapabilityState: "{}", AccessTokenEnc: []byte{}, IsActive: true, CreatedAt: now,
			PreflightCheckedAt: now.Add(-2*time.Hour + time.Duration(index)*time.Minute), PreflightSuccessAt: now.Add(-2 * time.Hour),
		}).Exec(t.Context())
		require.NoError(t, err)
		check.network.takes["access-"+name] = true
	}
	notices := notifications.NewService(db, notifications.Options{})
	manager := tokenmanager.NewTokenManager(db, encryptor)
	manager.SetNotifications(notices)
	manager.SetProvider("twitch", check.network)
	check.service = NewService(db, manager, notices)
	check.service.SetProvider("twitch", check.network)
	check.service.now = func() time.Time { return check.now }
	return check
}

// run lets the job run once and returns the tokens the network was asked about.
func (c *tokenCheck) run(t *testing.T) []string {
	t.Helper()
	c.network.asked = nil
	require.NoError(t, c.service.HandleJob(t.Context(), JobType))
	return c.network.asked
}

func (c *tokenCheck) account(t *testing.T, name string) models.SocialAccount {
	t.Helper()
	var account models.SocialAccount
	require.NoError(t, c.db.NewSelect().Model(&account).Where("id = ?", name).Scan(t.Context()))
	return account
}

func (c *tokenCheck) set(t *testing.T, name, column string, value any) {
	t.Helper()
	_, err := c.db.NewUpdate().Model((*models.SocialAccount)(nil)).Set("? = ?", bun.Ident(column), value).Where("id = ?", name).Exec(t.Context())
	require.NoError(t, err)
}

func TestEveryTokenIsValidatedWithinTheHour(t *testing.T) {
	t.Parallel()
	check := newTokenCheck(t, "ana", "ben", "cut-off", "broken")
	check.set(t, "cut-off", "is_active", false)
	check.set(t, "broken", "preflight_failure", "auth_expired")

	require.Equal(t, []string{"access-ana", "access-ben"}, check.run(t), "only accounts that work, the longest unasked first")
	last := check.now
	for range 12 {
		// The next run comes 15 minutes after the last one ended.
		check.now = check.now.Add(15*time.Minute + 20*time.Second)
		if asked := check.run(t); len(asked) > 0 {
			require.Equal(t, []string{"access-ana", "access-ben"}, asked)
			require.LessOrEqual(t, check.now.Sub(last), time.Hour)
			last = check.now
		}
	}
	require.LessOrEqual(t, check.now.Sub(last), time.Hour)
	require.Greater(t, check.now.Sub(check.account(t, "cut-off").PreflightCheckedAt), 4*time.Hour)
}

func TestNoTokenIsLeftOutHoweverManyThereAre(t *testing.T) {
	t.Parallel()
	names := make([]string, accountsPerRun+5)
	for index := range names {
		names[index] = fmt.Sprintf("channel-%03d", index)
	}
	require.Len(t, newTokenCheck(t, names...).run(t), len(names))
}

func TestARefusedTokenIsRenewedOrTheAccountHasToBeReconnected(t *testing.T) {
	t.Parallel()
	check := newTokenCheck(t, "ana")
	check.network.takes = map[string]bool{}

	// The network cannot renew it now, which is no reason to reconnect.
	for _, down := range []error{
		&platform.TransportError{Kind: platform.TransportFailureConnection},
		&platform.HTTPError{StatusCode: http.StatusServiceUnavailable},
		&platform.HTTPError{StatusCode: http.StatusTooManyRequests},
	} {
		check.network.refreshErr = fmt.Errorf("twitch token refresh: %w", down)
		require.Len(t, check.run(t), 1)
		require.Equal(t, "unknown", check.account(t, "ana").PreflightFailure)
		requirePreflightNotifications(t, check.db, "user-1", 0, "nothing is known yet")
		check.now = check.now.Add(15 * time.Minute)
	}

	check.network.refreshErr = nil
	require.Equal(t, []string{"access-ana"}, check.run(t), "a check without an answer is repeated at the next run")
	require.Empty(t, check.account(t, "ana").PreflightFailure)
	check.now = check.now.Add(45 * time.Minute)
	require.Equal(t, []string{"new-refresh-ana"}, check.run(t))

	// The streamer took the permission away.
	check.network.takes = map[string]bool{}
	check.network.refreshErr = fmt.Errorf("twitch token refresh: %w", &platform.HTTPError{StatusCode: http.StatusBadRequest})
	check.now = check.now.Add(45 * time.Minute)
	require.Len(t, check.run(t), 1)
	account := check.account(t, "ana")
	require.Equal(t, "authentication", account.PreflightFailure)
	require.EqualValues(t, 1, account.CredentialFailureGeneration)
	requirePreflightNotifications(t, check.db, "user-1", 1, "one break, one message")
	check.now = check.now.Add(time.Hour)
	require.Empty(t, check.run(t), "a token that is no longer used is not asked about")
}

func TestANetworkThatIsDownIsNotAskedAboutEveryAccount(t *testing.T) {
	t.Parallel()
	check := newTokenCheck(t, "ana", "ben", "eve")
	check.network.down = &platform.TransportError{Kind: platform.TransportFailureTimeout}
	for _, first := range []string{"access-ana", "access-ben", "access-eve"} {
		require.Equal(t, []string{first}, check.run(t))
		check.now = check.now.Add(15 * time.Minute)
	}
	check.network.down = nil
	require.Len(t, check.run(t), 3)
}
