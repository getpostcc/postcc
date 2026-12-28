package providerwrite

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/uptrace/bun"
)

// tidying names the writes that need no plan: they take something back or
// mark it, and put nothing new in front of anybody. Every other write sends,
// so a kind that is added later needs a plan until it is listed here.
var tidying = map[string]bool{
	"unrepost":            true,
	"review_delete_reply": true,
	"engagement_hide":     true,
	"engagement_delete":   true,
	"engagement_like":     true,
	"engagement_unlike":   true,
	"comment_hide":        true,
	"comment_delete":      true,
}

// finishWithin is how long a post that began while a plan ran is still
// finished after the plan ended.
const finishWithin = 24 * time.Hour

// requirePlan refuses a write that sends something while no plan is running.
// It is asked in the transaction that commits the write to being sent, so no
// way in can go around it. A post of which a part already went out is
// finished: half a thread is worse than one post more than was paid for. A
// disabled account stops at once, also halfway.
func requirePlan(ctx context.Context, tx bun.Tx, attempt *models.ProviderWriteAttempt, now time.Time) error {
	if tidying[attempt.Operation] {
		return nil
	}
	refusal := entitlements.MayPublish(ctx, tx, attempt.WorkspaceID)
	var required *entitlements.PlanRequiredError
	if !errors.As(refusal, &required) || required.AccountDisabled || attempt.PublicationID == "" {
		return refusal
	}
	begun, err := tx.NewSelect().Model((*models.ProviderWriteAttempt)(nil)).
		Where("publication_id = ? AND id <> ?", attempt.PublicationID, attempt.ID).
		Where("status IN (?)", bun.List([]string{StatusAccepted, StatusSending, StatusAmbiguous})).
		Where("sending_started_at > ?", now.Add(-finishWithin)).
		Exists(ctx)
	if err != nil {
		return fmt.Errorf("checking whether the post has begun: %w", err)
	}
	if begun {
		return nil
	}
	return refusal
}
