package dataretention

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/openpost/backend/internal/jobregistry"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/accountavatar"
	"github.com/openpost/backend/internal/services/organizationguard"
	"github.com/uptrace/bun"
)

// PostCC: removing an account deletes what was read from it. Upstream does
// this for YouTube only, because YouTube's policy asks for it; Meta's platform
// terms ask the same, and one rule for every platform is the one a person can
// be told in a sentence.
//
// Deleted: statistics, growth suggestions, imported posts, comments, messages,
// bot events, the cached account photo and the old credential copies on the
// account row. Kept: the Workspace's own posts and their publishing record
// (the account's name, the links to what was published), comment and message
// operations a member performed, and the account's settings, so a reconnect
// finds them again.
//
// YouTube accounts keep their own, stricter path in youtube.go.

// removedAccountRepurgeWindow is how long after a removal the purge keeps
// running. A read that started before the removal can still write its page
// afterwards; nothing starts a new read for a removed account.
const removedAccountRepurgeWindow = time.Hour

// RequestRemovedAccountPurge records, in the removal's own transaction, that
// the removed accounts' fetched data must go: the named account and, with a
// grant, every account that grant connected. Only removed accounts qualify.
func RequestRemovedAccountPurge(ctx context.Context, db bun.IDB, now time.Time, workspaceID, accountID, grantID string) error {
	_, err := db.NewRaw(`
		INSERT INTO account_data_removals (social_account_id, workspace_id, requested_at)
		SELECT id, workspace_id, ? FROM social_accounts
		WHERE workspace_id = ? AND platform <> 'youtube' AND NOT is_active
			AND (id = ? OR (? <> '' AND oauth_grant_id = ?))
		ON CONFLICT (social_account_id) DO UPDATE SET requested_at = EXCLUDED.requested_at, purged_at = NULL`,
		now, workspaceID, accountID, grantID, grantID,
	).Exec(ctx)
	if err != nil {
		return fmt.Errorf("record removed account purge: %w", err)
	}
	return nil
}

// PurgeRemovedAccounts deletes the fetched data of removed accounts, in one
// Workspace or, with an empty Workspace, on the whole instance. It is safe to
// repeat: the removal handler runs it at once and the hourly retention sweep
// runs it again.
func PurgeRemovedAccounts(ctx context.Context, db bun.IDB, now time.Time, workspaceID string) error {
	// A reconnected account owes nothing: what it reads from now on is current.
	forget := `DELETE FROM account_data_removals AS removal USING social_accounts AS account
		WHERE account.id = removal.social_account_id AND account.is_active AND (? = '' OR removal.workspace_id = ?)`
	if _, err := db.NewRaw(forget, workspaceID, workspaceID).Exec(ctx); err != nil {
		return fmt.Errorf("forget reconnected account removals: %w", err)
	}
	// A removal that did not come through the account page (a publishing
	// connection that was removed, or one from before this table) is found here.
	adopt := `INSERT INTO account_data_removals (social_account_id, workspace_id, requested_at)
		SELECT id, workspace_id, ? FROM social_accounts
		WHERE NOT is_active AND platform <> 'youtube' AND (? = '' OR workspace_id = ?)
		ON CONFLICT (social_account_id) DO NOTHING`
	if _, err := db.NewRaw(adopt, now, workspaceID, workspaceID).Exec(ctx); err != nil {
		return fmt.Errorf("adopt removed accounts: %w", err)
	}
	var due []models.AccountDataRemoval
	query := db.NewSelect().Model(&due).
		Where("purged_at IS NULL OR purged_at < requested_at + make_interval(secs => ?)", removedAccountRepurgeWindow.Seconds()).
		Order("requested_at", "social_account_id")
	if workspaceID != "" {
		query = query.Where("workspace_id = ?", workspaceID)
	}
	if err := query.Scan(ctx); err != nil {
		return fmt.Errorf("find removed accounts to purge: %w", err)
	}
	var result error
	for _, removal := range due {
		// One account that cannot be purged must not keep the others' data.
		if err := purgeRemovedAccount(ctx, db, now, removal); err != nil {
			result = errors.Join(result, fmt.Errorf("purge removed account %s: %w", removal.SocialAccountID, err))
		}
	}
	return result
}

func purgeRemovedAccount(ctx context.Context, db bun.IDB, now time.Time, removal models.AccountDataRemoval) error {
	return organizationguard.WithWorkspace(ctx, db, removal.WorkspaceID, func(ctx context.Context, tx bun.IDB) error {
		// The row lock orders this against a reconnect, which turns the account
		// back on: whichever commits first, an active account keeps its data.
		var account models.SocialAccount
		err := tx.NewSelect().Model(&account).
			Where("id = ? AND workspace_id = ? AND platform <> 'youtube' AND NOT is_active", removal.SocialAccountID, removal.WorkspaceID).
			For("NO KEY UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := purgeAccountMessages(ctx, tx, account); err != nil {
			return err
		}
		if err := purgeAccountCommentDigests(ctx, tx, account); err != nil {
			return err
		}
		if err := purgeComments(ctx, tx, "", now, account.WorkspaceID, account.ID); err != nil {
			return err
		}
		for _, table := range []string{
			"analytics_account_snapshots", "analytics_rendition_snapshots", "analytics_sync_states",
			"growth_recommendations", "growth_sync_states", "imported_posts", "bot_ingress_events",
		} {
			if _, err := tx.NewDelete().Table(table).
				Where("workspace_id = ? AND social_account_id = ?", account.WorkspaceID, account.ID).Exec(ctx); err != nil {
				return fmt.Errorf("purge %s: %w", table, err)
			}
		}
		if err := clearImportCursors(ctx, tx, now, "", account.WorkspaceID, account.ID); err != nil {
			return err
		}
		if err := clearRemovedAccountRow(ctx, tx, account); err != nil {
			return err
		}
		_, err = tx.NewUpdate().Model((*models.AccountDataRemoval)(nil)).Set("purged_at = ?", now).
			Where("social_account_id = ? AND requested_at = ?", removal.SocialAccountID, removal.RequestedAt).Exec(ctx)
		return err
	})
}

// purgeAccountMessages deletes the account's conversations with their
// messages, reactions and send receipts, and the reading positions and
// provider events that would bring them back.
func purgeAccountMessages(ctx context.Context, tx bun.IDB, account models.SocialAccount) error {
	conversations := tx.NewSelect().Model((*models.Conversation)(nil)).Column("id").
		Where("workspace_id = ? AND social_account_id = ?", account.WorkspaceID, account.ID)
	links := tx.NewSelect().Model((*models.Conversation)(nil)).
		ColumnExpr("? || id", "/inbox/messages?conversation=").Where("id IN (?)", conversations)
	// Notifications copy the sender's name and the start of the message. Keep
	// the notification and its read state without that copy.
	if _, err := tx.NewUpdate().Model((*models.UserNotification)(nil)).
		Set("payload_json = '{}'").Set("body = ''").
		Where("workspace_id = ? AND href IN (?)", account.WorkspaceID, links).Exec(ctx); err != nil {
		return fmt.Errorf("clear message notification cache: %w", err)
	}
	if _, err := tx.NewDelete().Table("user_notification_digest_items").
		Where("workspace_id = ? AND href IN (?)", account.WorkspaceID, links).Exec(ctx); err != nil {
		return fmt.Errorf("purge message digest items: %w", err)
	}
	if _, err := tx.NewDelete().Model((*models.Conversation)(nil)).
		Where("workspace_id = ? AND social_account_id = ?", account.WorkspaceID, account.ID).Exec(ctx); err != nil {
		return fmt.Errorf("purge conversations: %w", err)
	}
	for _, table := range []string{
		"provider_message_tombstones", "provider_conversation_tombstones",
		"message_event_checkpoints", "messaging_sync_states",
	} {
		if _, err := tx.NewDelete().Table(table).Where("social_account_id = ?", account.ID).Exec(ctx); err != nil {
			return fmt.Errorf("purge %s: %w", table, err)
		}
	}
	if _, err := tx.NewDelete().Table("provider_inbox_receipts").Where("account_id = ?", account.ID).Exec(ctx); err != nil {
		return fmt.Errorf("purge provider inbox receipts: %w", err)
	}
	return nil
}

// purgeAccountCommentDigests drops the pending and sent email digest lines
// about the account's comments. purgeComments clears the notifications.
func purgeAccountCommentDigests(ctx context.Context, tx bun.IDB, account models.SocialAccount) error {
	links := tx.NewSelect().Model((*models.EngagementItem)(nil)).
		ColumnExpr("? || id", "/inbox/engagement?item=").
		Where("workspace_id = ? AND social_account_id = ?", account.WorkspaceID, account.ID)
	if _, err := tx.NewDelete().Table("user_notification_digest_items").
		Where("workspace_id = ? AND href IN (?)", account.WorkspaceID, links).Exec(ctx); err != nil {
		return fmt.Errorf("purge comment digest items: %w", err)
	}
	return nil
}

// clearRemovedAccountRow keeps the row, which the Workspace's posts point at,
// with its name. The cached photo and the old credential copies go.
func clearRemovedAccountRow(ctx context.Context, tx bun.IDB, account models.SocialAccount) error {
	if _, err := tx.NewUpdate().Model((*models.SocialAccount)(nil)).
		Set("account_avatar_url = ''").Set("profile_fetched_at = NULL").
		Set("access_token_encrypted = ?", []byte{}).Set("refresh_token_encrypted = ?", []byte{}).Set("token_expires_at = NULL").
		Where("id = ? AND workspace_id = ? AND NOT is_active", account.ID, account.WorkspaceID).Exec(ctx); err != nil {
		return fmt.Errorf("clear removed account profile: %w", err)
	}
	if !accountavatar.IsCached(account.AccountAvatarURL) {
		return nil
	}
	_, err := jobregistry.EnqueueStorageDeletes(ctx, tx, []string{filepath.Base(account.AccountAvatarURL)})
	return err
}
