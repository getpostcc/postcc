package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/crypto"
	"github.com/stretchr/testify/require"
)

// answeringRevoker answers each credential it is shown and records the order.
type answeringRevoker struct {
	providerAvailabilityAdapter
	answers map[string]error
	asked   []string
	// separate marks a provider whose refresh token outlives a revoked access token.
	separate bool
}

func (a *answeringRevoker) RevokesTokensSeparately() bool { return a.separate }

func (a *answeringRevoker) RevokeAuthorization(_ context.Context, credential string) error {
	a.asked = append(a.asked, credential)
	return a.answers[credential]
}

// A connection whose authorization is already gone at the provider (the owner
// removed the app there, or the tokens expired) must still be removable here.
// Only an answer that leaves the authorization possibly alive keeps the grant.
func TestRemovingAConnectionFollowsWhatTheProviderStillHonours(t *testing.T) {
	t.Parallel()
	gone := fmt.Errorf("youtube token revocation: %w", platform.ErrAuthorizationAlreadyInvalid)
	const unreadable = "unreadable"
	cases := []struct {
		name           string
		stored         []string // access token, refresh token; "" stores none
		revokedEarlier bool
		answers        map[string]error
		separate       bool
		wantStatus     int
		wantAsked      []string
		wantRemoved    bool
	}{
		{
			name:        "the provider honours neither stored credential",
			stored:      []string{"expired-access", "revoked-refresh"},
			answers:     map[string]error{"expired-access": gone, "revoked-refresh": gone},
			wantStatus:  http.StatusNoContent,
			wantAsked:   []string{"expired-access", "revoked-refresh"},
			wantRemoved: true,
		},
		{
			name:        "the access token expired while the authorization is alive",
			stored:      []string{"expired-access", "live-refresh"},
			answers:     map[string]error{"expired-access": gone},
			wantStatus:  http.StatusNoContent,
			wantAsked:   []string{"expired-access", "live-refresh"},
			wantRemoved: true,
		},
		{
			name:        "the access token is still honoured",
			stored:      []string{"live-access", "live-refresh"},
			wantStatus:  http.StatusNoContent,
			wantAsked:   []string{"live-access"},
			wantRemoved: true,
		},
		{
			name:        "each token has to be revoked by itself",
			stored:      []string{"live-access", "live-refresh"},
			separate:    true,
			wantStatus:  http.StatusNoContent,
			wantAsked:   []string{"live-access", "live-refresh"},
			wantRemoved: true,
		},
		{
			name:        "nothing is stored to revoke",
			stored:      []string{"", ""},
			wantStatus:  http.StatusNoContent,
			wantRemoved: true,
		},
		{
			name:        "the stored credentials cannot be read",
			stored:      []string{unreadable, unreadable},
			wantStatus:  http.StatusNoContent,
			wantRemoved: true,
		},
		{
			name:           "the grant was revoked earlier and its account is still listed",
			stored:         []string{"", ""},
			revokedEarlier: true,
			wantStatus:     http.StatusNoContent,
			wantRemoved:    true,
		},
		{
			name:        "the provider refuses because of how our application is set up",
			stored:      []string{"live-access", "live-refresh"},
			answers:     map[string]error{"live-access": fmt.Errorf("pinterest token revocation: %w", platform.ErrRevocationRefused)},
			separate:    true,
			wantStatus:  http.StatusNoContent,
			wantAsked:   []string{"live-access"},
			wantRemoved: true,
		},
		{
			name:       "the provider cannot be reached",
			stored:     []string{"live-access", "live-refresh"},
			answers:    map[string]error{"live-access": errors.New("provider unavailable")},
			wantStatus: http.StatusBadGateway,
			wantAsked:  []string{"live-access"},
		},
	}
	require.Len(t, cases, 9)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := newAnalyticsHandlerTestDB(t, "workspace-1")
			ctx := t.Context()
			_, err := db.NewInsert().Model(&models.WorkspaceMember{WorkspaceID: "workspace-1", UserID: "user-1", Role: models.WorkspaceRoleAdmin}).Exec(ctx)
			require.NoError(t, err)
			encryptor := crypto.NewTokenEncryptor("test-key")
			encrypted := make([][]byte, len(tc.stored))
			for index, credential := range tc.stored {
				switch credential {
				case "":
					encrypted[index] = []byte{}
				case unreadable:
					encrypted[index] = []byte("written with another key")
				default:
					encrypted[index], err = encryptor.Encrypt(credential)
					require.NoError(t, err)
				}
			}
			now := time.Now().UTC()
			grant := models.OAuthGrant{
				ID: "grant-1", WorkspaceID: "workspace-1", Provider: "pinterest", ProviderProjectID: "app",
				ProviderSubject: "owner", AccessTokenEnc: encrypted[0], RefreshTokenEnc: encrypted[1],
				AccessTokenExpiresAt: now.Add(-time.Hour), TokenVersion: 1, ExecutionMode: "oauth2",
				AuthorizationEvidence: `{"source":"test"}`, ValidationStatus: "refresh_failed", CreatedAt: now, UpdatedAt: now,
			}
			if tc.revokedEarlier {
				grant.ValidationStatus, grant.RevokedAt = "revoked", now.Add(-time.Minute)
			}
			_, err = db.NewInsert().Model(&grant).Exec(ctx)
			require.NoError(t, err)
			_, err = db.NewInsert().Model(&models.SocialAccount{
				ID: "account-1", WorkspaceID: "workspace-1", Platform: "pinterest", AccountID: "owner",
				OAuthGrantID: grant.ID, AccessTokenEnc: []byte{}, RefreshTokenEnc: []byte{}, IsActive: true,
			}).Exec(ctx)
			require.NoError(t, err)

			revoker := &answeringRevoker{answers: tc.answers, separate: tc.separate}
			handler := NewOAuthHandler(db, encryptor, map[string]platform.Adapter{"pinterest": revoker}, testAuthenticator{}, false, "https://app.openpost.test")
			e := echo.New()
			api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
			handler.RevokeAccountGrant(api)

			response := oauthSelectionRequest(t, e, http.MethodDelete, "/api/v1/accounts/account-1/grant", nil, true)
			require.Equal(t, tc.wantStatus, response.Code, response.Body.String())
			require.Equal(t, tc.wantAsked, revoker.asked)

			require.NoError(t, db.NewSelect().Model(&grant).WherePK().Scan(ctx))
			var account models.SocialAccount
			require.NoError(t, db.NewSelect().Model(&account).Where("id = ?", "account-1").Scan(ctx))
			if tc.wantRemoved {
				require.Equal(t, "revoked", grant.ValidationStatus)
				require.False(t, grant.RevokedAt.IsZero())
				require.Empty(t, grant.AccessTokenEnc)
				require.Empty(t, grant.RefreshTokenEnc)
				require.False(t, account.IsActive)
				return
			}
			require.True(t, grant.RevokedAt.IsZero())
			require.NotEmpty(t, grant.AccessTokenEnc)
			require.NotEmpty(t, grant.RefreshTokenEnc)
			require.True(t, account.IsActive)
		})
	}
}
