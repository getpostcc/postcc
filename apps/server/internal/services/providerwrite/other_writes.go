package providerwrite

import (
	"context"
	"fmt"
	"time"

	"github.com/openpost/backend/internal/platform"
)

// otherWrites lists what the other operations did on the same provider account
// since then. It looks in every workspace: an account can be connected in
// several.
func (c *Control) otherWrites(ctx context.Context, since time.Time) ([]platform.OtherWrite, error) {
	var rows []struct {
		SubmissionState   string    `bun:"submission_state"`
		ProviderReference string    `bun:"provider_reference"`
		ExternalID        string    `bun:"external_id"`
		SameWords         bool      `bun:"same_words"`
		UpdatedAt         time.Time `bun:"updated_at"`
	}
	if err := c.service.db.NewSelect().TableExpr("provider_write_attempts AS attempt").
		Join("JOIN social_accounts AS account ON account.id = attempt.social_account_id").
		Join("JOIN social_accounts AS own ON own.id = ? AND own.platform = account.platform AND own.account_id = account.account_id", c.attempt.SocialAccountID).
		Join("LEFT JOIN renditions AS rendition ON rendition.id = attempt.rendition_id").
		Join("LEFT JOIN renditions AS own_rendition ON own_rendition.id = ?", c.attempt.RenditionID).
		ColumnExpr("attempt.submission_state, attempt.provider_reference, attempt.external_id, attempt.updated_at").
		ColumnExpr("COALESCE(btrim(rendition.body, E' \\t\\r\\n') = btrim(own_rendition.body, E' \\t\\r\\n'), TRUE) AS same_words").
		Where("attempt.provider = ? AND attempt.operation_id <> ?", c.attempt.Provider, c.attempt.OperationID).
		Where("attempt.updated_at >= ?", since.UTC()).
		Scan(ctx, &rows); err != nil {
		return nil, fmt.Errorf("load the other writes to the provider account: %w", err)
	}
	writes := make([]platform.OtherWrite, len(rows))
	for index, row := range rows {
		writes[index] = platform.OtherWrite{
			State: platform.PublishSubmissionState(row.SubmissionState), ProviderReference: row.ProviderReference,
			ExternalID: row.ExternalID, SameWords: row.SameWords, UpdatedAt: row.UpdatedAt,
		}
	}
	return writes, nil
}
