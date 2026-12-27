package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/dataretention"
	"github.com/openpost/backend/internal/services/organizationguard"
	"github.com/openpost/backend/internal/services/publishingconnections"
	"github.com/openpost/backend/internal/services/tokenmanager"
	"github.com/openpost/backend/internal/services/youtubeprofile"
	"github.com/uptrace/bun"
)

type DisconnectAccountInput struct {
	AccountID string `path:"account_id"`
}

type RevokeAccountGrantInput struct {
	AccountID string `path:"account_id"`
}

func (h *OAuthHandler) DisconnectAccount(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "disconnect-account",
		Method:      http.MethodDelete,
		Path:        "/accounts/{account_id}",
		Summary:     "Disconnect one social destination without revoking its provider grant",
		Tags:        []string{tagAccounts},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.auth)},
		Errors:      []int{403, 404, 409},
	}, func(ctx context.Context, input *DisconnectAccountInput) (*struct{}, error) {
		account, err := h.getEditableAccount(ctx, input.AccountID, middleware.GetUserID(ctx))
		if err != nil {
			return nil, err
		}
		if account.OAuthGrantID == "" && account.PublishingConnectionID == "" {
			return nil, huma.Error409Conflict(lastGrantDestinationMessage)
		}

		err = h.db.RunInTx(ctx, &sql.TxOptions{}, func(txCtx context.Context, tx bun.Tx) error {
			if err := prepareDisconnect(txCtx, tx, account); err != nil {
				return err
			}
			result, err := tx.NewUpdate().Model((*models.SocialAccount)(nil)).
				Set("is_active = ?", false).
				Where("id = ? AND workspace_id = ? AND oauth_grant_id = ? AND is_active = ?", account.ID, account.WorkspaceID, account.OAuthGrantID, true).
				Exec(txCtx)
			if err != nil {
				return err
			}
			updated, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if updated != 1 {
				return sql.ErrNoRows
			}
			if account.Platform == "youtube" {
				return dataretention.RetireYouTubeAccount(txCtx, tx, time.Now().UTC(), account.WorkspaceID, account.ID)
			}
			return dataretention.RequestRemovedAccountPurge(txCtx, tx, time.Now().UTC(), account.WorkspaceID, account.ID, "")
		})
		if errors.Is(err, publishingconnections.ErrForbidden) {
			return nil, huma.Error403Forbidden(err.Error())
		}
		if errors.Is(err, errLastGrantDestination) {
			return nil, huma.Error409Conflict(lastGrantDestinationMessage)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return nil, huma.Error404NotFound("active provider grant not found")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to disconnect account")
		}
		h.purgeRemovedAccountData(ctx, account, time.Now().UTC())

		return nil, nil
	})
}

func prepareDisconnect(ctx context.Context, tx bun.Tx, account models.SocialAccount) error {
	if account.PublishingConnectionID != "" || account.Platform == "youtube" {
		if err := organizationguard.LockWorkspace(ctx, tx, account.WorkspaceID); err != nil {
			return err
		}
	}
	if account.PublishingConnectionID != "" {
		return publishingconnections.PrepareDisconnect(ctx, tx, workspaceActor(ctx, middleware.GetUserID(ctx)), account)
	}
	if err := lockActiveAccountGrant(ctx, tx, account); err != nil {
		return err
	}
	return requireOtherActiveGrantDestination(ctx, tx, account)
}

func requireOtherActiveGrantDestination(ctx context.Context, db bun.IDB, account models.SocialAccount) error {
	activeDestinations, err := db.NewSelect().Model((*models.SocialAccount)(nil)).
		Where("oauth_grant_id = ? AND workspace_id = ? AND is_active = ?", account.OAuthGrantID, account.WorkspaceID, true).
		Count(ctx)
	if err != nil {
		return err
	}
	if activeDestinations <= 1 {
		return errLastGrantDestination
	}
	return nil
}

func lockActiveAccountGrant(ctx context.Context, db bun.IDB, account models.SocialAccount) error {
	var lockedID string
	return db.NewSelect().Model((*models.OAuthGrant)(nil)).Column("id").
		Where("id = ? AND workspace_id = ? AND revoked_at IS NULL", account.OAuthGrantID, account.WorkspaceID).
		For("NO KEY UPDATE").
		Scan(ctx, &lockedID)
}

func (h *OAuthHandler) RevokeAccountGrant(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "revoke-account-grant",
		Method:      http.MethodDelete,
		Path:        "/accounts/{account_id}/grant",
		Summary:     "Revoke a provider grant and disconnect every destination that uses it",
		Tags:        []string{tagAccounts},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.auth)},
		Errors:      []int{403, 404, 502},
	}, func(ctx context.Context, input *RevokeAccountGrantInput) (*struct{}, error) {
		userID := middleware.GetUserID(ctx)
		account, err := h.getEditableAccount(ctx, input.AccountID, userID)
		if err != nil {
			return nil, err
		}
		if account.PublishingConnectionID != "" {
			return nil, huma.Error409Conflict("Disconnect this account or remove its publishing connection.")
		}
		if err := h.revokeProviderAuthorization(ctx, account); err != nil {
			log.Printf("failed to revoke provider authorization account=%s provider=%s: %v", account.ID, account.Platform, err)
			return nil, huma.Error502BadGateway("failed to revoke provider authorization")
		}
		now := time.Now().UTC()
		if err := h.db.RunInTx(ctx, &sql.TxOptions{}, func(txCtx context.Context, tx bun.Tx) error {
			return persistAccountGrantRevocation(txCtx, tx, account, userID, now)
		}); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, huma.Error404NotFound("provider grant not found")
			}
			return nil, huma.Error500InternalServerError("failed to revoke provider grant")
		}
		h.cleanupRevokedYouTubeData(ctx, account, now)
		h.purgeRemovedAccountData(ctx, account, now)
		return nil, nil
	})
}

// Commit local revocation before attempting cleanup. The revoked grant itself
// remains discoverable by the independent hourly retention sweep.
func persistAccountGrantRevocation(ctx context.Context, db bun.IDB, account models.SocialAccount, userID string, now time.Time) error {
	if account.Platform == "youtube" {
		if err := organizationguard.LockWorkspace(ctx, db, account.WorkspaceID); err != nil {
			return err
		}
	}
	var err error
	if account.OAuthGrantID == "" {
		err = revokeLegacyAccountGrant(ctx, db, account)
	} else {
		err = revokeSharedAccountGrant(ctx, db, account, userID, now)
	}
	if err != nil {
		return err
	}
	return dataretention.RequestRemovedAccountPurge(ctx, db, now, account.WorkspaceID, account.ID, account.OAuthGrantID)
}

// purgeRemovedAccountData deletes at once what was read from the accounts
// that were just removed. The removal is already committed with its request,
// so a failure here is finished by the hourly retention sweep.
func (h *OAuthHandler) purgeRemovedAccountData(ctx context.Context, account models.SocialAccount, now time.Time) {
	if err := dataretention.PurgeRemovedAccounts(ctx, h.db, now, account.WorkspaceID); err != nil {
		log.Printf("removed account data purge deferred to the retention sweep account=%s: %v", account.ID, err)
	}
}

func enqueueYouTubeRevocationCleanup(ctx context.Context, db bun.IDB, account models.SocialAccount, now time.Time) error {
	subjectID := account.OAuthGrantID
	if subjectID == "" {
		subjectID = account.ID
	}
	return youtubeprofile.EnqueueRevocationCleanup(ctx, db, subjectID, now)
}

func (h *OAuthHandler) cleanupRevokedYouTubeData(ctx context.Context, account models.SocialAccount, now time.Time) {
	if account.Platform != "youtube" {
		return
	}
	if err := enqueueYouTubeRevocationCleanup(ctx, h.db, account, now); err != nil {
		log.Printf("YouTube cleanup receipt deferred to periodic sweep account=%s", account.ID)
	}
	if err := dataretention.ClearRevokedYouTubeMetadata(ctx, h.db, now, account.WorkspaceID); err != nil {
		log.Printf("YouTube data cleanup deferred to durable retry account=%s", account.ID)
	}
}

func revokeLegacyAccountGrant(ctx context.Context, db bun.IDB, account models.SocialAccount) error {
	_, err := db.NewUpdate().Model((*models.SocialAccount)(nil)).
		Set("is_active = ?", false).
		Set("access_token_encrypted = ?", []byte{}).
		Set("refresh_token_encrypted = ?", []byte{}).
		Set("token_expires_at = NULL").
		Set("error_message = ?", "Provider authorization revoked").
		Where("id = ?", account.ID).
		Exec(ctx)
	if err != nil {
		return err
	}
	return nil
}

func revokeSharedAccountGrant(ctx context.Context, db bun.IDB, account models.SocialAccount, userID string, now time.Time) error {
	result, err := db.NewUpdate().Model((*models.OAuthGrant)(nil)).
		Set("access_token_encrypted = ?", []byte{}).
		Set("refresh_token_encrypted = ?", []byte{}).
		Set("access_token_expires_at = NULL").
		Set("refresh_token_expires_at = NULL").
		Set("token_version = token_version + 1").
		Set("refresh_lease_owner = ''").
		Set("refresh_lease_expires_at = NULL").
		Set("revoked_by_id = ?", userID).
		Set("revocation_reason = ?", "user_revoked").
		Set("revoked_at = ?", now).
		Set("validation_status = ?", "revoked").
		Set("updated_at = ?", now).
		Where("id = ? AND workspace_id = ? AND revoked_at IS NULL", account.OAuthGrantID, account.WorkspaceID).
		Exec(ctx)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		var exists int
		if err := db.NewSelect().Model((*models.OAuthGrant)(nil)).
			ColumnExpr("COUNT(*)").
			Where("id = ? AND workspace_id = ?", account.OAuthGrantID, account.WorkspaceID).
			Scan(ctx, &exists); err != nil {
			return err
		}
		if exists == 0 {
			return sql.ErrNoRows
		}
	}
	if _, err := db.NewUpdate().Model((*models.SocialAccount)(nil)).
		Set("is_active = ?", false).
		Set("error_message = ?", "Provider authorization revoked").
		Where("oauth_grant_id = ? AND workspace_id = ?", account.OAuthGrantID, account.WorkspaceID).
		Exec(ctx); err != nil {
		return err
	}
	return tokenmanager.CancelGrantRefreshJobs(ctx, db, account.OAuthGrantID)
}

func (h *OAuthHandler) revokeProviderAuthorization(ctx context.Context, account models.SocialAccount) error {
	key := platform.AccountProviderKey(account.Platform, account.InstanceURL, account.CapabilityState)
	adapter, _ := h.provider(key)
	revoker, ok := adapter.(platform.AuthorizationRevoker)
	if !ok {
		return nil
	}
	shared, err := h.authorizationUsedElsewhere(ctx, account)
	if err != nil {
		return err
	}
	if shared {
		// PostCC: a provider withdraws a person's authorization as a whole, so
		// revoking here would also disconnect the same person's account wherever
		// else it is connected. This connection's saved credentials are deleted
		// below; the provider's side stays for the connection that still uses it.
		return nil
	}

	accessToken, refreshToken := account.AccessTokenEnc, account.RefreshTokenEnc
	if account.OAuthGrantID != "" {
		var grant models.OAuthGrant
		err := h.db.NewSelect().Model(&grant).
			Column("access_token_encrypted", "refresh_token_encrypted").
			Where("id = ? AND workspace_id = ? AND revoked_at IS NULL", account.OAuthGrantID, account.WorkspaceID).
			Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			// Already revoked: its credentials are gone. Local removal reports a missing grant.
			return nil
		}
		if err != nil {
			return err
		}
		accessToken, refreshToken = grant.AccessTokenEnc, grant.RefreshTokenEnc
	}
	// Only a provider that may still honour the authorization keeps the
	// connection: a broken connection is the one its owner most wants to
	// remove. The access token goes first. The refresh token outlives it, so it
	// follows when the provider reports the access token as no longer valid. A
	// credential that is missing or cannot be read here has nothing to offer the
	// provider, and removing the connection deletes it.
	separate, _ := revoker.(platform.SeparateTokenRevoker)
	for _, encrypted := range [][]byte{accessToken, refreshToken} {
		if len(encrypted) == 0 {
			continue
		}
		credential, err := h.crypto.Decrypt(encrypted)
		if err != nil {
			log.Printf("stored provider authorization is unreadable account=%s provider=%s: %v", account.ID, account.Platform, err)
			continue
		}
		err = revoker.RevokeAuthorization(ctx, credential)
		if err == nil {
			if separate != nil && separate.RevokesTokensSeparately() {
				continue
			}
			return nil
		}
		if errors.Is(err, platform.ErrRevocationRefused) {
			log.Printf("provider authorization is removed here only account=%s provider=%s: %v", account.ID, account.Platform, err)
			return nil
		}
		if !errors.Is(err, platform.ErrAuthorizationAlreadyInvalid) {
			return err
		}
	}
	return nil
}

// authorizationUsedElsewhere reports whether another live connection, in this
// Workspace or any other, holds an authorization from the same person for the
// same provider application.
func (h *OAuthHandler) authorizationUsedElsewhere(ctx context.Context, account models.SocialAccount) (bool, error) {
	var used bool
	// Meta withdraws everything a person granted an app at once, and Facebook
	// Pages and the Instagram accounts linked to them come from the same app.
	meta := account.Platform == "facebook" || account.Platform == "instagram"
	if meta && account.OAuthGrantID == "" {
		// Who authorized it was never recorded, so another Page of the same
		// person cannot be told apart from a stranger's.
		return true, nil
	}
	if account.OAuthGrantID == "" {
		err := h.db.NewRaw(`SELECT EXISTS (
			SELECT 1 FROM social_accounts
			WHERE platform = ? AND account_id = ? AND COALESCE(instance_url, '') = ? AND is_active AND id <> ?)`,
			account.Platform, account.AccountID, account.InstanceURL, account.ID).Scan(ctx, &used)
		return used, err
	}
	err := h.db.NewRaw(`SELECT EXISTS (
		SELECT 1 FROM oauth_grants AS other
		JOIN oauth_grants AS removed
			ON (removed.provider = other.provider OR (? AND other.provider IN ('facebook', 'instagram')))
			AND removed.provider_project_id = other.provider_project_id
			AND removed.provider_subject = other.provider_subject AND removed.instance_url = other.instance_url
		WHERE removed.id = ? AND removed.workspace_id = ? AND other.id <> removed.id
			AND other.revoked_at IS NULL AND other.validation_status <> 'revoked'
			AND EXISTS (SELECT 1 FROM social_accounts AS destination WHERE destination.oauth_grant_id = other.id AND destination.is_active))`,
		meta, account.OAuthGrantID, account.WorkspaceID).Scan(ctx, &used)
	return used, err
}
