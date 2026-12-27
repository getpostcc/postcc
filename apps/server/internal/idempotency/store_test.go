package idempotency

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

type testResult struct {
	ID string `json:"id"`
}

func newStoreTestDB(t *testing.T) *bun.DB {
	t.Helper()
	db := testdb.New(t)
	_, err := db.ExecContext(t.Context(), `CREATE TABLE effects (id TEXT PRIMARY KEY)`)
	require.NoError(t, err)
	return db
}

func requestFor(key string) Request {
	return Request{
		PrincipalID: "token:token-1",
		WorkspaceID: "workspace-1",
		OperationID: "create-publication",
		Key:         key,
		RequestHash: "hash-a",
		HTTPStatus:  201,
		ExpiresAt:   time.Now().UTC().Add(time.Hour),
	}
}

func TestExecuteReplaysTheOriginalResultWithoutRepeatingTheMutation(t *testing.T) {
	t.Parallel()
	db := newStoreTestDB(t)
	mutations := 0
	execute := func(ctx context.Context, tx bun.Tx) (testResult, error) {
		mutations++
		id := fmt.Sprintf("publication-%d", mutations)
		_, err := tx.ExecContext(ctx, "INSERT INTO effects (id) VALUES (?)", id)
		return testResult{ID: id}, err
	}

	first, err := Execute(t.Context(), db, requestFor("event-1"), execute)
	require.NoError(t, err)
	require.False(t, first.Replayed)
	require.Equal(t, testResult{ID: "publication-1"}, first.Value)

	replay, err := Execute(t.Context(), db, requestFor("event-1"), execute)
	require.NoError(t, err)
	require.True(t, replay.Replayed)
	require.Equal(t, first.Value, replay.Value)
	require.Equal(t, 1, mutations)
}

func TestExecuteRejectsKeyReuseWithDifferentInput(t *testing.T) {
	t.Parallel()
	db := newStoreTestDB(t)
	_, err := Execute(t.Context(), db, requestFor("event-2"), func(context.Context, bun.Tx) (testResult, error) {
		return testResult{ID: "publication-1"}, nil
	})
	require.NoError(t, err)

	changed := requestFor("event-2")
	changed.RequestHash = "hash-b"
	_, err = Execute(t.Context(), db, changed, func(context.Context, bun.Tx) (testResult, error) {
		return testResult{ID: "publication-2"}, nil
	})
	require.ErrorIs(t, err, ErrConflict)
}

func TestExecuteRollsBackTheClaimAndMutationTogether(t *testing.T) {
	t.Parallel()
	db := newStoreTestDB(t)
	request := requestFor("event-3")
	_, err := Execute(t.Context(), db, request, func(ctx context.Context, tx bun.Tx) (testResult, error) {
		_, insertErr := tx.ExecContext(ctx, "INSERT INTO effects (id) VALUES ('rolled-back')")
		require.NoError(t, insertErr)
		return testResult{}, errors.New("mutation failed")
	})
	require.EqualError(t, err, "mutation failed")

	result, err := Execute(t.Context(), db, request, func(ctx context.Context, tx bun.Tx) (testResult, error) {
		_, insertErr := tx.ExecContext(ctx, "INSERT INTO effects (id) VALUES ('committed')")
		return testResult{ID: "committed"}, insertErr
	})
	require.NoError(t, err)
	require.False(t, result.Replayed)

	var count int
	require.NoError(t, db.NewRaw("SELECT COUNT(*) FROM effects").Scan(t.Context(), &count))
	require.Equal(t, 1, count)
}

func TestExecuteScopesKeysByPrincipalWorkspaceAndOperation(t *testing.T) {
	t.Parallel()
	db := newStoreTestDB(t)
	requests := []Request{
		requestFor("shared-key"),
		requestFor("shared-key"),
		requestFor("shared-key"),
		requestFor("shared-key"),
	}
	requests[1].PrincipalID = "token:token-2"
	requests[2].WorkspaceID = "workspace-2"
	requests[3].OperationID = "publish-publication"
	for index, request := range requests {
		result, err := Execute(t.Context(), db, request, func(context.Context, bun.Tx) (testResult, error) {
			return testResult{ID: fmt.Sprintf("publication-%d", index+1)}, nil
		})
		require.NoError(t, err)
		require.False(t, result.Replayed)
		require.Equal(t, fmt.Sprintf("publication-%d", index+1), result.Value.ID)
	}
}

func TestExecuteSerializesConcurrentDuplicates(t *testing.T) {
	t.Parallel()
	db := newStoreTestDB(t)
	start := make(chan struct{})
	results := make([]Result[testResult], 2)
	errorsByCall := make([]error, 2)
	var mutationCount atomic.Int32
	var wait sync.WaitGroup
	for index := range results {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			results[index], errorsByCall[index] = Execute(t.Context(), db, requestFor("concurrent"), func(context.Context, bun.Tx) (testResult, error) {
				mutationCount.Add(1)
				return testResult{ID: "publication-only"}, nil
			})
		}()
	}
	close(start)
	wait.Wait()

	require.NoError(t, errorsByCall[0])
	require.NoError(t, errorsByCall[1])
	require.Equal(t, int32(1), mutationCount.Load())
	require.Equal(t, results[0].Value, results[1].Value)
	require.NotEqual(t, results[0].Replayed, results[1].Replayed)
}

func TestExecuteTakesOverAnExpiredRecord(t *testing.T) {
	t.Parallel()
	db := newStoreTestDB(t)
	mutations := 0
	execute := func(context.Context, bun.Tx) (testResult, error) {
		mutations++
		return testResult{ID: fmt.Sprintf("publication-%d", mutations)}, nil
	}
	_, err := Execute(t.Context(), db, requestFor("event-1"), execute)
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), "UPDATE idempotency_records SET expires_at = now() - interval '1 minute'")
	require.NoError(t, err)

	// An expired key runs again, even with different input, and stores the new result.
	request := requestFor("event-1")
	request.RequestHash = "hash-b"
	second, err := Execute(t.Context(), db, request, execute)
	require.NoError(t, err)
	require.False(t, second.Replayed)
	require.Equal(t, testResult{ID: "publication-2"}, second.Value)
	replay, err := Execute(t.Context(), db, request, execute)
	require.NoError(t, err)
	require.True(t, replay.Replayed)
	require.Equal(t, second.Value, replay.Value)
	require.Equal(t, 2, mutations)
	var count int
	require.NoError(t, db.NewRaw("SELECT count(*) FROM idempotency_records").Scan(t.Context(), &count))
	require.Equal(t, 1, count)
}

func TestPruneExpiredKeepsRecordsThatCanStillBeReplayed(t *testing.T) {
	t.Parallel()
	db := newStoreTestDB(t)
	execute := func(context.Context, bun.Tx) (testResult, error) { return testResult{ID: "publication-1"}, nil }
	live := requestFor("live")
	live.ExpiresAt = time.Now().Add(30 * 24 * time.Hour)
	for _, request := range []Request{requestFor("old"), live} {
		_, err := Execute(t.Context(), db, request, execute)
		require.NoError(t, err)
	}
	pruned, err := PruneExpired(t.Context(), db, time.Now().Add(29*24*time.Hour))
	require.NoError(t, err)
	require.Equal(t, int64(1), pruned)
	replay, err := Execute(t.Context(), db, live, execute)
	require.NoError(t, err)
	require.True(t, replay.Replayed)
}

func TestForgetUserDeletesEverythingKeptForThePerson(t *testing.T) {
	t.Parallel()
	db := newStoreTestDB(t)
	for _, statement := range []string{
		"INSERT INTO users (id, email, username) VALUES ('user-1', 'one@example.com', 'one'), ('user-2', 'two@example.com', 'two')",
		"INSERT INTO user_sessions (id, user_id, expires_at) VALUES ('session-1', 'user-1', now()), ('session-2', 'user-2', now())",
		"INSERT INTO api_tokens (id, user_id, name, token_hash, token_prefix, scope) VALUES ('token-1', 'user-1', 'a', 'hash-1', 'op_1', 'mcp:full'), ('token-2', 'user-2', 'b', 'hash-2', 'op_2', 'mcp:full')",
	} {
		_, err := db.ExecContext(t.Context(), statement)
		require.NoError(t, err)
	}
	keep := []string{"app:user-2", "user:user-2", "session:session-2", "token:token-2"}
	for _, principal := range append([]string{"app:user-1", "user:user-1", "session:session-1", "token:token-1"}, keep...) {
		request := requestFor("event-1")
		request.PrincipalID = principal
		_, err := Execute(t.Context(), db, request, func(context.Context, bun.Tx) (testResult, error) { return testResult{ID: principal}, nil })
		require.NoError(t, err)
	}
	require.NoError(t, ForgetUser(t.Context(), db, "user-1"))
	var left []string
	require.NoError(t, db.NewSelect().Model((*record)(nil)).Column("principal_id").Scan(t.Context(), &left))
	require.ElementsMatch(t, keep, left)
}

func TestForgetResourceKeepsTheKeyAndDropsTheAnswer(t *testing.T) {
	t.Parallel()
	db := newStoreTestDB(t)
	runs := 0
	execute := func(context.Context, bun.Tx) (testResult, error) { runs++; return testResult{ID: "publication-1"}, nil }
	gone, other := requestFor("gone"), requestFor("other")
	gone.ResourceID, other.ResourceID = "publication-1", "publication-2"
	elsewhere := gone
	elsewhere.WorkspaceID = "workspace-2"
	for _, request := range []Request{gone, other, elsewhere} {
		_, err := Execute(t.Context(), db, request, execute)
		require.NoError(t, err)
	}
	require.NoError(t, ForgetResource(t.Context(), db, gone.WorkspaceID, "publication-1"))
	require.ErrorIs(t, ForgetResource(t.Context(), db, gone.WorkspaceID, " "), ErrInvalid)

	_, err := Execute(t.Context(), db, gone, execute)
	require.ErrorIs(t, err, ErrDeleted)
	_, found, err := Replay[testResult](t.Context(), db, gone)
	require.True(t, found)
	require.ErrorIs(t, err, ErrDeleted)
	changed := gone
	changed.RequestHash = "another request"
	_, err = Execute(t.Context(), db, changed, execute)
	require.ErrorIs(t, err, ErrConflict)
	for _, request := range []Request{other, elsewhere} {
		replay, err := Execute(t.Context(), db, request, execute)
		require.NoError(t, err)
		require.True(t, replay.Replayed)
	}
	require.Equal(t, 3, runs)
}
