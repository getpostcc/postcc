package testdb

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

// slotForTest takes a slot the way take does, without its cleanup, so a test can
// hand the same database from one user to the next.
func slotForTest(t *testing.T) (*databasePool, int32) {
	t.Helper()
	pool, err := sharedPool()
	require.NoError(t, err)
	slot, err := pool.lockSlot(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.giveBack(context.Background(), slot)) })
	require.NoError(t, pool.prepare(t.Context(), slot))
	return pool, slot
}

func execIn(t *testing.T, pool *databasePool, slot int32, statement string) {
	t.Helper()
	conn := connect(t, pool, slot)
	_, err := conn.Exec(t.Context(), statement)
	require.NoError(t, err)
	require.NoError(t, conn.Close(t.Context()))
}

func connect(t *testing.T, pool *databasePool, slot int32) *pgx.Conn {
	t.Helper()
	databaseURL, err := urlForDatabase(pool.admin, pool.clone(slot))
	require.NoError(t, err)
	conn, err := pgx.Connect(t.Context(), databaseURL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func number(t *testing.T, pool *databasePool, slot int32, query string) int64 {
	t.Helper()
	conn := connect(t, pool, slot)
	var value int64
	require.NoError(t, conn.QueryRow(t.Context(), query).Scan(&value))
	require.NoError(t, conn.Close(t.Context()))
	return value
}

const databaseID = "SELECT oid::bigint FROM pg_database WHERE datname = current_database()"

func TestTheNextTestGetsTheSameDatabaseEmpty(t *testing.T) {
	pool, slot := slotForTest(t)
	first := number(t, pool, slot, databaseID)
	migrations := number(t, pool, slot, "SELECT count(*) FROM schema_versions")
	require.Positive(t, migrations)
	execIn(t, pool, slot, `
		SET session_replication_role = replica;
		INSERT INTO users (id, email, password_hash) VALUES ('user-1', 'left@example.com', 'x');
		SELECT nextval('tracked_link_events_id_seq'), nextval('tracked_link_events_id_seq')`)

	require.NoError(t, pool.prepare(t.Context(), slot))

	require.Equal(t, first, number(t, pool, slot, databaseID), "a database with only new rows is kept")
	require.Zero(t, number(t, pool, slot, "SELECT count(*) FROM users"))
	require.Equal(t, migrations, number(t, pool, slot, "SELECT count(*) FROM schema_versions"))
	require.Equal(t, int64(1), number(t, pool, slot, "SELECT nextval('tracked_link_events_id_seq')"))
}

func TestAChangedSchemaOrSeedRowGetsAFreshClone(t *testing.T) {
	for name, change := range map[string]string{
		"dropped table":          "DROP TABLE tracked_link_events CASCADE",
		"new column":             "ALTER TABLE users ADD COLUMN left_behind text",
		"dropped column default": "ALTER TABLE users ALTER COLUMN created_at DROP DEFAULT",
		"new function":           "CREATE FUNCTION left_behind() RETURNS int LANGUAGE sql AS 'SELECT 1'",
		"database setting":       "DO $$ BEGIN EXECUTE format('ALTER DATABASE %I SET work_mem = ''1MB''', current_database()); END $$",
		"missing seed row":       "DELETE FROM schema_versions WHERE version = (SELECT max(version) FROM schema_versions)",
		"changed seed row":       "UPDATE schema_versions SET version = version WHERE version = (SELECT max(version) FROM schema_versions)",
	} {
		t.Run(name, func(t *testing.T) {
			pool, slot := slotForTest(t)
			first := number(t, pool, slot, databaseID)
			execIn(t, pool, slot, change)

			require.NoError(t, pool.prepare(t.Context(), slot))

			require.NotEqual(t, first, number(t, pool, slot, databaseID))
			conn := connect(t, pool, slot)
			state, err := readState(t.Context(), conn, []string{"public.schema_versions"})
			require.NoError(t, err)
			require.Equal(t, pool.pristine.Catalog, state.Catalog)
			require.Equal(t, pool.pristine.Rows, state.Rows)
		})
	}
}

func TestADatabaseAForgottenHandleCanReachIsDropped(t *testing.T) {
	pool, err := sharedPool()
	require.NoError(t, err)
	slot, err := pool.lockSlot(t.Context())
	require.NoError(t, err)
	require.NoError(t, pool.prepare(t.Context(), slot))
	forgotten := connect(t, pool, slot)

	require.NoError(t, pool.giveBack(t.Context(), slot))

	require.Error(t, forgotten.Ping(t.Context()))
}

func TestOneProcessNeverGetsASlotTwice(t *testing.T) {
	pool, first := slotForTest(t)
	_, second := slotForTest(t)
	require.NotEqual(t, first, second)
	require.NotEqual(t, pool.clone(first), pool.clone(second))
}

// Two checkouts with different migrations can share a server. One used to drop
// the template the other was still cloning.
func TestATemplateInUseByAnotherSchemaVersionStays(t *testing.T) {
	pool, err := sharedPool()
	require.NoError(t, err)
	// A pool of its own: dropping must not run on the shared connection's locks.
	conn, err := pgx.Connect(t.Context(), pool.admin)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	cleaner := &databasePool{admin: pool.admin, schema: pool.schema, key: pool.key, template: pool.template, conn: conn}

	const other = "0therversion"
	require.NoError(t, cloneDatabase(t.Context(), pool.admin, templatePrefix+other, "template0"))
	t.Cleanup(func() { require.NoError(t, dropDatabase(context.Background(), pool.admin, templatePrefix+other)) })
	user, err := pgx.Connect(t.Context(), pool.admin)
	require.NoError(t, err)
	t.Cleanup(func() { _ = user.Close(context.Background()) })
	_, err = user.Exec(t.Context(), "SELECT pg_advisory_lock_shared($1, $2)", templateLockClass, schemaKey(other))
	require.NoError(t, err)

	cleaner.dropSchema(t.Context(), other)
	kept, err := cleaner.databases(t.Context(), templatePrefix+other)
	require.NoError(t, err)
	require.Len(t, kept, 1)

	require.NoError(t, user.Close(t.Context()))
	require.Eventually(t, func() bool {
		cleaner.dropSchema(t.Context(), other)
		left, err := cleaner.databases(t.Context(), templatePrefix+other)
		return err == nil && len(left) == 0
	}, 5*time.Second, 10*time.Millisecond)
}

// A test binary that is killed never runs its cleanup.
func TestDatabasesOfKilledTestBinariesAreDropped(t *testing.T) {
	pool, err := sharedPool()
	require.NoError(t, err)
	exited := exec.Command("true")
	require.NoError(t, exited.Run())
	left := fmt.Sprintf("v8test_%d_1", exited.Process.Pid)
	mine := fmt.Sprintf("v8test_%d_%d", os.Getpid(), databaseSequence.Add(1))
	for _, name := range []string{left, mine} {
		require.NoError(t, cloneDatabase(t.Context(), pool.admin, name, "template0"))
		t.Cleanup(func() { require.NoError(t, dropDatabase(context.Background(), pool.admin, name)) })
	}

	pool.dropAbandoned(t.Context())

	gone, err := pool.databases(t.Context(), left)
	require.NoError(t, err)
	require.Empty(t, gone)
	kept, err := pool.databases(t.Context(), mine)
	require.NoError(t, err)
	require.Len(t, kept, 1)
}
