package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/openpost/backend/internal/capabilities"
	"github.com/openpost/backend/internal/deliveryfailure"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/uptrace/bun"
)

func persistAccountCapabilityState(
	ctx context.Context,
	db *bun.DB,
	accountID string,
	result platform.AccountCapabilityResult,
) error {
	if db == nil || strings.TrimSpace(accountID) == "" || len(result.State) == 0 {
		return nil
	}
	// Preference data must survive capability refresh and reconnect. Never
	// persist messaging choice inside capability_state_json; it lives in
	// account_features.
	if _, ok := result.State["messages_enabled"]; ok {
		filtered := make(map[string]string, len(result.State))
		for k, v := range result.State {
			if k == "messages_enabled" {
				continue
			}
			filtered[k] = v
		}
		result.State = filtered
		if len(result.State) == 0 {
			return nil
		}
	}
	encoded, err := json.Marshal(result.State)
	if err != nil {
		return err
	}
	_, err = db.NewUpdate().
		Model((*models.SocialAccount)(nil)).
		Set("capability_state_json = ?", string(encoded)).
		Set("capability_checked_at = ?", time.Now().UTC()).
		Where("id = ?", accountID).
		Exec(ctx)
	return err
}

// refusedCredentialRecorder is the token source that can also remember that a
// platform refused an account's credential.
type refusedCredentialRecorder interface {
	RecordRefusedCredential(ctx context.Context, account *models.SocialAccount) error
}

// recordRefusedCredential marks the account for reconnection when the platform
// answered that its credential is no longer good, so Accounts and the composer
// say so before somebody loses a post to it.
func recordRefusedCredential(ctx context.Context, source AccessTokenSource, account *models.SocialAccount, err error) {
	recorder, ok := source.(refusedCredentialRecorder)
	if !ok || !errors.As(err, new(*platform.HTTPError)) {
		return
	}
	switch deliveryfailure.Classify(err).Kind {
	case deliveryfailure.KindAuthExpired, deliveryfailure.KindReconnectRequired:
	default:
		return
	}
	if recordErr := recorder.RecordRefusedCredential(ctx, account); recordErr != nil {
		log.Printf("refused credential was not recorded account=%s: %v", account.ID, recordErr)
	}
}

func accountLimitProfile(account models.SocialAccount) string {
	if account.Platform != capabilities.ProviderX {
		return ""
	}
	if platform.XStoredCapabilityHasPremiumLimits(account.CapabilityState, account.CapabilityCheckedAt, time.Now().UTC()) {
		return "x-premium"
	}
	return "standard"
}

func standardXPublishingCapabilities() platform.AccountCapabilityResult {
	return platform.XPublishingCapabilities(platform.XSubscriptionTypeUnknown)
}
