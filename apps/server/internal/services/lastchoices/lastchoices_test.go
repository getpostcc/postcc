package lastchoices_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/lastchoices"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

var day = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func seedWorkspace(t *testing.T, db *bun.DB, id string) {
	t.Helper()
	_, err := db.NewInsert().Model(&models.Organization{ID: "organization-" + id, Name: id, CreatedByID: "user-1", CreatedAt: day, UpdatedAt: day}).Exec(t.Context())
	require.NoError(t, err)
	_, err = db.NewInsert().Model(&models.Workspace{ID: id, OrganizationID: "organization-" + id, Name: id, CreatedAt: day}).Exec(t.Context())
	require.NoError(t, err)
}

func seedAccount(t *testing.T, db *bun.DB, workspaceID, id, platform string) {
	t.Helper()
	_, err := db.NewInsert().Model(&models.SocialAccount{
		ID: id, WorkspaceID: workspaceID, Slug: id, Platform: platform, AccountID: "provider-" + id,
		AccountUsername: id, AccessTokenEnc: []byte("encrypted"), IsActive: true, CreatedAt: day,
	}).Exec(t.Context())
	require.NoError(t, err)
}

// seedPost stores one post created on the given day of December with one
// variant per account.
func seedPost(t *testing.T, db *bun.DB, workspaceID, id, status string, dayOfMonth int, settings map[string]map[string]any) {
	t.Helper()
	created := day.AddDate(0, 0, dayOfMonth-1)
	_, err := db.NewInsert().Model(&models.Publication{
		ID: id, WorkspaceID: workspaceID, CreatedByID: "user-1", Title: id, Intent: "post",
		ContentProfile: "short_text", SourceText: id, SourceContent: id, Status: status,
		CreatedAt: created, UpdatedAt: created,
	}).Exec(t.Context())
	require.NoError(t, err)
	for accountID, values := range settings {
		var account models.SocialAccount
		require.NoError(t, db.NewSelect().Model(&account).Where("id = ?", accountID).Scan(t.Context()))
		encoded, err := json.Marshal(values)
		require.NoError(t, err)
		_, err = db.NewInsert().Model(&models.Rendition{
			ID: id + "-" + accountID, PublicationID: id, SocialAccountID: accountID, TargetKey: accountID,
			Platform: account.Platform, Profile: "short_text", SettingsJSON: string(encoded), Status: status,
			CreatedAt: created, UpdatedAt: created,
		}).Exec(t.Context())
		require.NoError(t, err)
	}
}

func byAccount(t *testing.T, accounts []lastchoices.Account) map[string]map[string]any {
	t.Helper()
	out := make(map[string]map[string]any, len(accounts))
	for _, account := range accounts {
		_, duplicate := out[account.SocialAccountID]
		require.False(t, duplicate, "one answer per account")
		out[account.SocialAccountID] = account.Settings
	}
	return out
}

func TestAnAccountStartsFromTheChoicesOfItsLastSentPost(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	seedWorkspace(t, db, "studio")
	seedAccount(t, db, "studio", "youtube-1", "youtube")
	seedAccount(t, db, "studio", "youtube-2", "youtube")

	seedPost(t, db, "studio", "oldest", models.PublicationStatusPublished, 1, map[string]map[string]any{
		"youtube-1": {"privacy": "public", "category_id": "22"},
		"youtube-2": {"privacy": "private", "category_id": "24"},
	})
	seedPost(t, db, "studio", "newer", models.PublicationStatusScheduled, 5, map[string]map[string]any{
		"youtube-1": {
			"privacy": "unlisted", "category_id": "20", "self_declared_made_for_kids": false,
			"title": "Level 12", "description": "New levels", "tags": "puzzle, casual",
			"playlist_id": "PL-levels", "paid_placement": true, "default_language": "en",
			"link": "https://example.test/store", "thumbnail_media_id": "media-1",
		},
	})
	// A draft is not a choice yet, however recent.
	seedPost(t, db, "studio", "draft", models.PublicationStatusDraft, 9, map[string]map[string]any{
		"youtube-1": {"privacy": "public", "category_id": "1"},
	})

	accounts, err := lastchoices.ForWorkspace(t.Context(), db, "studio")
	require.NoError(t, err)
	require.Len(t, accounts, 2)
	require.Equal(t, "youtube-1", accounts[0].SocialAccountID, "ordered by account")
	choices := byAccount(t, accounts)
	require.Equal(t, map[string]any{
		"privacy": "unlisted", "category_id": "20", "self_declared_made_for_kids": false, "default_language": "en",
	}, choices["youtube-1"], "only settings that stay the same between posts carry over")
	require.Equal(t, map[string]any{"privacy": "private", "category_id": "24"}, choices["youtube-2"],
		"an account left out of the newer post keeps the choices of its own last post")
}

func TestTikTokAudienceAndInteractionChoicesNeverCarryOver(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	seedWorkspace(t, db, "studio")
	seedAccount(t, db, "studio", "tiktok-1", "tiktok")
	seedAccount(t, db, "studio", "tiktok-2", "tiktok")
	seedPost(t, db, "studio", "clip", models.PublicationStatusPublished, 3, map[string]map[string]any{
		"tiktok-1": {
			"content_posting_method": "DIRECT_POST", "privacy_level": "PUBLIC_TO_EVERYONE",
			"comment": true, "duet": true, "stitch": true, "brand_organic_toggle": true,
		},
		"tiktok-2": {"privacy_level": "SELF_ONLY", "comment": true},
	})

	accounts, err := lastchoices.ForWorkspace(t.Context(), db, "studio")
	require.NoError(t, err)
	require.Equal(t, map[string]map[string]any{
		"tiktok-1": {"content_posting_method": "DIRECT_POST"},
	}, byAccount(t, accounts), "an account with nothing to carry over is left out")
}

func TestLastChoicesStayInsideTheWorkspaceAndItsConnectedAccounts(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	seedWorkspace(t, db, "studio")
	seedWorkspace(t, db, "other")
	seedAccount(t, db, "studio", "mine", "youtube")
	seedAccount(t, db, "studio", "disconnected", "youtube")
	// An account that publishes through another service keeps no token of its own.
	_, err := db.NewRaw(`INSERT INTO publishing_connections (id, workspace_id, backend, backend_user_id, backend_workspace_id)
		VALUES ('connection-1', 'studio', 'zernio', 'remote-user', 'remote-workspace')`).Exec(t.Context())
	require.NoError(t, err)
	_, err = db.NewRaw(`INSERT INTO social_accounts (id, workspace_id, slug, platform, account_id, access_token_encrypted,
			publishing_connection_id, publishing_backend, backend_account_id)
		VALUES ('through-another-service', 'studio', 'through-another-service', 'youtube', 'provider-remote', ''::bytea,
			'connection-1', 'zernio', 'remote-account')`).Exec(t.Context())
	require.NoError(t, err)
	seedAccount(t, db, "studio", "never-posted", "youtube")
	seedAccount(t, db, "other", "theirs", "youtube")
	seedPost(t, db, "studio", "mine-post", models.PublicationStatusFailed, 2, map[string]map[string]any{
		"mine":                    {"privacy": "private"},
		"disconnected":            {"privacy": "public"},
		"through-another-service": {"privacy": "public"},
	})
	seedPost(t, db, "other", "their-post", models.PublicationStatusPublished, 4, map[string]map[string]any{
		"theirs": {"privacy": "public"},
	})
	_, err = db.NewUpdate().Model((*models.SocialAccount)(nil)).Set("is_active = false").Where("id = ?", "disconnected").Exec(t.Context())
	require.NoError(t, err)

	accounts, err := lastchoices.ForWorkspace(t.Context(), db, "studio")
	require.NoError(t, err)
	require.Equal(t, map[string]map[string]any{"mine": {"privacy": "private"}}, byAccount(t, accounts))

	accounts, err = lastchoices.ForWorkspace(t.Context(), db, "other")
	require.NoError(t, err)
	require.Equal(t, map[string]map[string]any{"theirs": {"privacy": "public"}}, byAccount(t, accounts))
}
