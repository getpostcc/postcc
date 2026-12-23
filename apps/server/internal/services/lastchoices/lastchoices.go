// Package lastchoices reads what each connected account chose on its previous
// post, so the next post can start from the same audience and placement.
//
// Nothing is stored for this: the answer comes from the account's most recent
// post that was sent or scheduled. Drafts do not count, because a half-filled
// draft is not a choice yet. Which settings carry over is decided by
// capabilities.LastChoiceSettings.
package lastchoices

import (
	"context"
	"encoding/json"

	"github.com/openpost/backend/internal/capabilities"
	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
)

// Account holds the settings one connected account chose last time.
type Account struct {
	SocialAccountID string
	Settings        map[string]any
}

// committedStatuses are the states a post reaches only after someone pressed
// publish or schedule.
var committedStatuses = []string{
	models.PublicationStatusScheduled,
	models.PublicationStatusPublishing,
	models.PublicationStatusPublished,
	models.PublicationStatusFailed,
}

// ForWorkspace returns the previous choices of the Workspace's connected
// accounts, ordered by account ID. Accounts with nothing to carry over are
// left out. Accounts that publish through another service are left out too:
// that service has its own settings.
func ForWorkspace(ctx context.Context, db bun.IDB, workspaceID string) ([]Account, error) {
	var rows []struct {
		AccountID    string `bun:"account_id"`
		Platform     string `bun:"platform"`
		SettingsJSON string `bun:"settings_json"`
	}
	err := db.NewRaw(`
		SELECT account.id AS account_id, account.platform, last.settings_json::text AS settings_json
		FROM social_accounts AS account
		CROSS JOIN LATERAL (
			SELECT rendition.settings_json
			FROM renditions AS rendition
			JOIN publications AS publication ON publication.id = rendition.publication_id
			WHERE rendition.social_account_id = account.id
				AND publication.workspace_id = account.workspace_id
				AND publication.status IN (?)
			ORDER BY publication.created_at DESC, publication.id DESC
			LIMIT 1
		) AS last
		WHERE account.workspace_id = ?
			AND account.is_active
			AND account.publishing_backend = ''
		ORDER BY account.id`, bun.List(committedStatuses), workspaceID).Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	accounts := make([]Account, 0, len(rows))
	for _, row := range rows {
		keys := capabilities.LastChoiceSettings(row.Platform)
		if len(keys) == 0 {
			continue
		}
		var stored map[string]any
		if err := json.Unmarshal([]byte(row.SettingsJSON), &stored); err != nil {
			// One unreadable row must not hide the other accounts' choices.
			continue
		}
		kept := make(map[string]any, len(keys))
		for _, key := range keys {
			// Each of these settings is one option or a switch; any other
			// shape is not a value a new post could start from.
			switch value := stored[key].(type) {
			case string:
				if value != "" {
					kept[key] = value
				}
			case bool:
				kept[key] = value
			}
		}
		if len(kept) > 0 {
			accounts = append(accounts, Account{SocialAccountID: row.AccountID, Settings: kept})
		}
	}
	return accounts, nil
}
