// Package idempotency commits an HTTP mutation and its replay record in one
// database transaction. Callers supply the mutation so this package never owns
// domain authorization, validation, or resource state.
package idempotency

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/uptrace/bun"
)

const (
	stateProcessing = "processing"
	stateCompleted  = "completed"
	defaultTTL      = 24 * time.Hour
	maxKeyLength    = 200
)

var (
	ErrConflict   = errors.New("idempotency key was already used with a different request")
	ErrInProgress = errors.New("idempotent request is still in progress")
	ErrInvalid    = errors.New("invalid idempotency request")
	// ErrDeleted answers a repeated request whose result was deleted since.
	ErrDeleted = errors.New("what this request made was deleted")
)

type Request struct {
	PrincipalID string
	WorkspaceID string
	OperationID string
	Key         string
	RequestHash string
	HTTPStatus  int
	ResourceID  string
	JobID       string
	ExpiresAt   time.Time
}

type Result[T any] struct {
	Value      T
	HTTPStatus int
	Replayed   bool
}

type record struct {
	bun.BaseModel `bun:"table:idempotency_records"`

	ID             string    `bun:",pk"`
	PrincipalID    string    `bun:"principal_id,notnull"`
	WorkspaceID    string    `bun:"workspace_id,notnull"`
	OperationID    string    `bun:"operation_id,notnull"`
	IdempotencyKey string    `bun:"idempotency_key,notnull"`
	RequestHash    string    `bun:"request_hash,notnull"`
	State          string    `bun:",notnull"`
	HTTPStatus     int       `bun:"http_status,notnull"`
	ResponseJSON   string    `bun:"response_json,notnull"`
	ResourceID     string    `bun:"resource_id,notnull"`
	JobID          string    `bun:"job_id,notnull"`
	ExpiresAt      time.Time `bun:"expires_at,notnull"`
	CreatedAt      time.Time `bun:"created_at,notnull"`
	CompletedAt    time.Time `bun:"completed_at,nullzero"`
}

// ForgetUser deletes the answers kept for a person's repeated requests, in every
// workspace: they hold the texts of posts. It runs while the person's sessions
// and tokens still exist, because their requests are kept under those.
func ForgetUser(ctx context.Context, db bun.IDB, userID string) error {
	_, err := db.NewRaw(`DELETE FROM idempotency_records WHERE principal_id IN (
		SELECT 'app:' || ?0 UNION ALL SELECT 'user:' || ?0
		UNION ALL SELECT 'session:' || id FROM user_sessions WHERE user_id = ?0
		UNION ALL SELECT 'token:' || id FROM api_tokens WHERE user_id = ?0)`, userID).Exec(ctx)
	if err != nil {
		return fmt.Errorf("delete a person's replay records: %w", err)
	}
	return nil
}

// ForgetResource empties the answers kept about a resource that is being
// deleted and keeps their keys: a repeated request must neither read what is
// gone nor make it a second time. It runs after the resource is locked.
func ForgetResource(ctx context.Context, db bun.IDB, workspaceID, resourceID string) error {
	if strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(resourceID) == "" {
		return ErrInvalid
	}
	_, err := db.NewUpdate().Model((*record)(nil)).Set("response_json = ''").
		Where("workspace_id = ? AND resource_id = ? AND state = ?", workspaceID, resourceID, stateCompleted).Exec(ctx)
	if err != nil {
		return fmt.Errorf("empty the replay records of a deleted resource: %w", err)
	}
	return nil
}

func Hash(value any) (string, error) {
	normalized, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("normalize idempotent request: %w", err)
	}
	digest := sha256.Sum256(normalized)
	return fmt.Sprintf("%x", digest[:]), nil
}

func Replay[T any](ctx context.Context, db *bun.DB, request Request) (Result[T], bool, error) {
	var zero Result[T]
	request = normalize(request)
	if err := validateRequest(request, db); err != nil {
		return zero, false, err
	}
	var existing record
	err := db.NewSelect().Model(&existing).
		Where("principal_id = ?", request.PrincipalID).
		Where("workspace_id = ?", request.WorkspaceID).
		Where("operation_id = ?", request.OperationID).
		Where("idempotency_key = ?", request.Key).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return zero, false, nil
	}
	if err != nil {
		return zero, false, fmt.Errorf("load idempotency replay: %w", err)
	}
	if !existing.ExpiresAt.After(time.Now().UTC()) {
		return zero, false, nil
	}
	result, err := replayClaim[T](existing, request)
	return result, true, err
}

func Execute[T any](
	ctx context.Context,
	db *bun.DB,
	request Request,
	mutation func(context.Context, bun.Tx) (T, error),
) (Result[T], error) {
	return ExecuteWithIdentity(ctx, db, request, mutation, nil)
}

func ExecuteWithIdentity[T any](
	ctx context.Context,
	db *bun.DB,
	request Request,
	mutation func(context.Context, bun.Tx) (T, error),
	identity func(T) (resourceID string, jobID string),
) (Result[T], error) {
	return ExecuteWithTxRunner(ctx, db, request, func(runCtx context.Context, fn func(context.Context, bun.Tx) error) error {
		return db.RunInTx(runCtx, &sql.TxOptions{}, fn)
	}, mutation, identity)
}

// ExecuteWithTxRunner commits the idempotency record and mutation using a
// caller-supplied transaction runner (for example, a serializable retry loop).
func ExecuteWithTxRunner[T any](
	ctx context.Context,
	db *bun.DB,
	request Request,
	runTx func(context.Context, func(context.Context, bun.Tx) error) error,
	mutation func(context.Context, bun.Tx) (T, error),
	identity func(T) (resourceID string, jobID string),
) (Result[T], error) {
	var zero Result[T]
	request = normalize(request)
	if err := validateRequest(request, db); err != nil || mutation == nil || runTx == nil {
		if err != nil {
			return zero, err
		}
		return zero, ErrInvalid
	}

	var result Result[T]
	err := runTx(ctx, func(txCtx context.Context, tx bun.Tx) error {
		transactionResult, err := executeTransaction(txCtx, tx, request, mutation, identity)
		result = transactionResult
		return err
	})
	if err != nil {
		return zero, err
	}
	return result, nil
}

func executeTransaction[T any](
	ctx context.Context,
	tx bun.Tx,
	request Request,
	mutation func(context.Context, bun.Tx) (T, error),
	identity func(T) (resourceID string, jobID string),
) (Result[T], error) {
	claimed, existing, err := claim(ctx, tx, request, time.Now().UTC())
	if err != nil {
		return Result[T]{}, err
	}
	if !claimed {
		return replayClaim[T](existing, request)
	}

	value, err := mutation(ctx, tx)
	if err != nil {
		return Result[T]{}, err
	}
	responseJSON, err := json.Marshal(value)
	if err != nil {
		return Result[T]{}, fmt.Errorf("encode idempotent response: %w", err)
	}
	resourceID, jobID := resultIdentity(request, value, identity)
	if err := completeRecord(ctx, tx, request, string(responseJSON), resourceID, jobID); err != nil {
		return Result[T]{}, err
	}
	return Result[T]{Value: value, HTTPStatus: request.HTTPStatus}, nil
}

func replayClaim[T any](existing record, request Request) (Result[T], error) {
	if existing.RequestHash != request.RequestHash {
		return Result[T]{}, ErrConflict
	}
	if existing.State != stateCompleted {
		return Result[T]{}, ErrInProgress
	}
	if existing.ResponseJSON == "" {
		return Result[T]{}, ErrDeleted
	}
	var value T
	if err := json.Unmarshal([]byte(existing.ResponseJSON), &value); err != nil {
		return Result[T]{}, fmt.Errorf("decode stored idempotent response: %w", err)
	}
	return Result[T]{Value: value, HTTPStatus: existing.HTTPStatus, Replayed: true}, nil
}

func resultIdentity[T any](
	request Request,
	value T,
	identity func(T) (resourceID string, jobID string),
) (string, string) {
	resourceID, jobID := request.ResourceID, request.JobID
	if identity == nil {
		return resourceID, jobID
	}
	identifiedResourceID, identifiedJobID := identity(value)
	if identifiedResourceID = strings.TrimSpace(identifiedResourceID); identifiedResourceID != "" {
		resourceID = identifiedResourceID
	}
	if identifiedJobID = strings.TrimSpace(identifiedJobID); identifiedJobID != "" {
		jobID = identifiedJobID
	}
	return resourceID, jobID
}

func completeRecord(
	ctx context.Context,
	tx bun.Tx,
	request Request,
	responseJSON string,
	resourceID string,
	jobID string,
) error {
	update, err := tx.NewUpdate().
		Model((*record)(nil)).
		Set("state = ?", stateCompleted).
		Set("http_status = ?", request.HTTPStatus).
		Set("response_json = ?", responseJSON).
		Set("resource_id = ?", resourceID).
		Set("job_id = ?", jobID).
		Set("completed_at = ?", time.Now().UTC()).
		Where("principal_id = ?", request.PrincipalID).
		Where("workspace_id = ?", request.WorkspaceID).
		Where("operation_id = ?", request.OperationID).
		Where("idempotency_key = ?", request.Key).
		Where("state = ?", stateProcessing).
		Exec(ctx)
	if err != nil {
		return fmt.Errorf("finish idempotency record: %w", err)
	}
	rows, err := update.RowsAffected()
	if err != nil {
		return fmt.Errorf("check idempotency record completion: %w", err)
	}
	if rows != 1 {
		return errors.New("idempotency record was not completed")
	}
	return nil
}

// claim inserts a processing record, or takes over an expired one in the
// same statement. No returned row means a live record holds the key.
func claim(ctx context.Context, tx bun.Tx, request Request, now time.Time) (bool, record, error) {
	item := record{
		ID: uuid.NewString(), PrincipalID: request.PrincipalID, WorkspaceID: request.WorkspaceID,
		OperationID: request.OperationID, IdempotencyKey: request.Key, RequestHash: request.RequestHash,
		State: stateProcessing, ResponseJSON: "", ResourceID: "", JobID: "",
		ExpiresAt: request.ExpiresAt, CreatedAt: now,
	}
	var claimedID string
	err := tx.NewInsert().Model(&item).
		On("CONFLICT (principal_id, workspace_id, operation_id, idempotency_key) DO UPDATE").
		Set("id = EXCLUDED.id").
		Set("request_hash = EXCLUDED.request_hash").
		Set("state = EXCLUDED.state").
		Set("http_status = EXCLUDED.http_status").
		Set("response_json = EXCLUDED.response_json").
		Set("resource_id = EXCLUDED.resource_id").
		Set("job_id = EXCLUDED.job_id").
		Set("expires_at = EXCLUDED.expires_at").
		Set("created_at = EXCLUDED.created_at").
		Set("completed_at = NULL").
		Where("?TableAlias.expires_at <= ?", now).
		Returning("id").
		Scan(ctx, &claimedID)
	if err == nil {
		return true, record{}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, record{}, fmt.Errorf("claim idempotency key: %w", err)
	}
	var existing record
	err = tx.NewSelect().Model(&existing).
		Where("principal_id = ?", request.PrincipalID).
		Where("workspace_id = ?", request.WorkspaceID).
		Where("operation_id = ?", request.OperationID).
		Where("idempotency_key = ?", request.Key).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return false, record{}, ErrInProgress
	}
	if err != nil {
		return false, record{}, fmt.Errorf("load idempotency record: %w", err)
	}
	return false, existing, nil
}

// PruneExpired removes records nobody can replay any more. They hold the stored
// answers, which quote posts.
func PruneExpired(ctx context.Context, db bun.IDB, now time.Time) (int64, error) {
	result, err := db.NewDelete().Model((*record)(nil)).Where("expires_at <= ?", now.UTC()).Exec(ctx)
	if err != nil {
		return 0, fmt.Errorf("prune idempotency records: %w", err)
	}
	return result.RowsAffected()
}

func normalize(request Request) Request {
	request.PrincipalID = strings.TrimSpace(request.PrincipalID)
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	request.OperationID = strings.TrimSpace(request.OperationID)
	request.Key = strings.TrimSpace(request.Key)
	request.RequestHash = strings.TrimSpace(request.RequestHash)
	request.ResourceID = strings.TrimSpace(request.ResourceID)
	request.JobID = strings.TrimSpace(request.JobID)
	if request.HTTPStatus == 0 {
		request.HTTPStatus = 200
	}
	if request.ExpiresAt.IsZero() {
		request.ExpiresAt = time.Now().UTC().Add(defaultTTL)
	} else {
		request.ExpiresAt = request.ExpiresAt.UTC()
	}
	return request
}

func validateRequest(request Request, db *bun.DB) error {
	if db == nil || request.PrincipalID == "" || request.WorkspaceID == "" ||
		request.OperationID == "" || request.Key == "" || request.RequestHash == "" {
		return ErrInvalid
	}
	if len(request.Key) > maxKeyLength {
		return fmt.Errorf("%w: idempotency key exceeds %d characters", ErrInvalid, maxKeyLength)
	}
	if !request.ExpiresAt.After(time.Now().UTC()) {
		return fmt.Errorf("%w: expiry must be in the future", ErrInvalid)
	}
	return nil
}
