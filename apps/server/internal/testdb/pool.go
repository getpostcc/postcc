package testdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/openpost/backend/internal/database"
	"github.com/stretchr/testify/require"
)

// Cloning the 24 MB schema for every test wrote about 100 GB per run of the
// suite. The clones are therefore kept and handed from test to test:
//
//   - v8base_<schema> is the migrated template of one schema version.
//   - v8pool_<schema>_<slot> are its clones. A test owns a slot through an
//     advisory lock, across all test binaries, and a crash gives it back.
//   - Whoever takes a slot empties it first. A clone whose schema or seed rows
//     a test changed is dropped and cloned again.
//
// The locks live in the database OPENPOST_TEST_POSTGRES_URL names, so everyone
// who shares a server must name the same one.
const (
	templatePrefix = "v8base_"
	poolPrefix     = "v8pool_"
	maxSlots       = 512

	// templateLockClass is the first half of the advisory lock every test binary
	// shares on the template it uses. The second half is schemaKey.
	templateLockClass int32 = 0x76386273

	adminTimeout = time.Minute
)

type databasePool struct {
	admin    string
	schema   string
	key      int32
	template string
	pristine databaseState

	mu   sync.Mutex
	conn *pgx.Conn // holds this process's advisory locks until it exits
	held []int32
}

// databaseState tells whether a clone still has the schema and the seed rows of
// its template. A clone starts with the template's row versions, and every later
// change leaves newer ones.
type databaseState struct {
	Catalog   string            `json:"catalog"`
	Rows      map[string]string `json:"rows"`
	Sequences map[string]int64  `json:"sequences"`
}

var sharedPool = sync.OnceValues(openPool)

func openPool() (*databasePool, error) {
	admin, err := adminURL()
	if err != nil {
		return nil, err
	}
	hash, err := database.SchemaHash()
	if err != nil {
		return nil, fmt.Errorf("hash schema: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		return nil, fmt.Errorf("connect to %s: %w", URLEnv, err)
	}
	p := &databasePool{admin: admin, schema: hash[:12], key: schemaKey(hash[:12]), template: templatePrefix + hash[:12], conn: conn}
	if err := p.openTemplate(ctx); err != nil {
		_ = conn.Close(context.WithoutCancel(ctx))
		return nil, err
	}
	return p, nil
}

func schemaKey(schema string) int32 {
	return int32(crc32.ChecksumIEEE([]byte(schema))) //nolint:gosec // any 32 bits will do for a lock key
}

// openTemplate finds the template of this schema version or builds it.
func (p *databasePool) openTemplate(ctx context.Context) error {
	// Nobody drops a template while a test binary that uses it is alive.
	if _, err := p.conn.Exec(ctx, "SELECT pg_advisory_lock_shared($1, $2)", templateLockClass, p.key); err != nil {
		return fmt.Errorf("lock template: %w", err)
	}
	p.dropAbandoned(ctx)
	if found, err := p.readTemplate(ctx); err != nil || found {
		return err
	}
	// The migration runs once per schema version, not once per test binary.
	if _, err := p.conn.Exec(ctx, "SELECT pg_advisory_lock($1)", templateLockID); err != nil {
		return fmt.Errorf("acquire template advisory lock: %w", err)
	}
	defer func() {
		_, _ = p.conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", templateLockID)
	}()
	if found, err := p.readTemplate(ctx); err != nil || found {
		return err
	}
	p.dropUnused(ctx)
	if err := p.buildTemplate(ctx); err != nil {
		return err
	}
	found, err := p.readTemplate(ctx)
	if err == nil && !found {
		err = fmt.Errorf("template database %s disappeared", p.template)
	}
	return err
}

// readTemplate loads the state that buildTemplate left as a comment.
func (p *databasePool) readTemplate(ctx context.Context) (bool, error) {
	var state string
	err := p.conn.QueryRow(ctx, "SELECT coalesce(shobj_description(oid, 'pg_database'), '') FROM pg_database WHERE datname = $1", p.template).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("find template database: %w", err)
	}
	if err := json.Unmarshal([]byte(state), &p.pristine); err != nil {
		return false, fmt.Errorf("read state of template database %s: %w", p.template, err)
	}
	return true, nil
}

func (p *databasePool) buildTemplate(ctx context.Context) (err error) {
	name := fmt.Sprintf("v8tpl_build_%d", os.Getpid())
	if err := dropDatabase(ctx, p.admin, name); err != nil {
		return err
	}
	if err := execAdmin(ctx, p.admin, fmt.Sprintf("CREATE DATABASE %s TEMPLATE template0", quoted(name))); err != nil {
		return fmt.Errorf("create template database: %w", err)
	}
	defer func() {
		if err != nil {
			_ = dropDatabase(context.WithoutCancel(ctx), p.admin, name)
		}
	}()
	templateURL, err := urlForDatabase(p.admin, name)
	if err != nil {
		return err
	}
	db, err := database.Open(templateURL, "migrate")
	if err != nil {
		return err
	}
	// CREATE DATABASE ... TEMPLATE and ALTER DATABASE RENAME refuse open sessions.
	if err := errors.Join(database.Migrate(ctx, db), db.Close()); err != nil {
		return fmt.Errorf("migrate template database: %w", err)
	}
	conn, err := pgx.Connect(ctx, templateURL)
	if err != nil {
		return err
	}
	state, stateErr := readState(ctx, conn, nil)
	if err := errors.Join(stateErr, conn.Close(ctx)); err != nil {
		return fmt.Errorf("read template state: %w", err)
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		return err
	}
	comment := strings.ReplaceAll(string(encoded), "'", "''")
	if err := execAdmin(ctx, p.admin, fmt.Sprintf("COMMENT ON DATABASE %s IS '%s'", quoted(name), comment)); err != nil {
		return fmt.Errorf("record template state: %w", err)
	}
	if err := execAdmin(ctx, p.admin, fmt.Sprintf("ALTER DATABASE %s RENAME TO %s", quoted(name), quoted(p.template))); err != nil {
		return fmt.Errorf("publish template database: %w", err)
	}
	return nil
}

// dropAbandoned removes the databases of test binaries that were killed before
// their cleanup ran.
func (p *databasePool) dropAbandoned(ctx context.Context) {
	names, err := p.databases(ctx, "v8t")
	if err != nil {
		return
	}
	for _, name := range names {
		if abandoned(name) {
			_ = dropDatabase(ctx, p.admin, name)
		}
	}
}

// dropUnused removes the template and clones of every other schema version that
// no running test binary uses.
func (p *databasePool) dropUnused(ctx context.Context) {
	names, err := p.databases(ctx, templatePrefix)
	if err != nil {
		return
	}
	for _, name := range names {
		if schema := strings.TrimPrefix(name, templatePrefix); schema != p.schema {
			p.dropSchema(ctx, schema)
		}
	}
}

func (p *databasePool) dropSchema(ctx context.Context, schema string) {
	key := schemaKey(schema)
	var unused bool
	if err := p.conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1, $2)", templateLockClass, key).Scan(&unused); err != nil || !unused {
		return
	}
	defer func() {
		_, _ = p.conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1, $2)", templateLockClass, key)
	}()
	clones, err := p.databases(ctx, poolPrefix+schema+"_")
	if err != nil {
		return
	}
	for _, name := range append(clones, templatePrefix+schema) {
		_ = dropDatabase(ctx, p.admin, name)
	}
}

func (p *databasePool) databases(ctx context.Context, prefix string) ([]string, error) {
	rows, err := p.conn.Query(ctx, "SELECT datname FROM pg_database WHERE starts_with(datname, $1)", prefix)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// take gives the test an empty migrated database until it ends.
func (p *databasePool) take(t testing.TB) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
	defer cancel()
	slot, err := p.lockSlot(ctx)
	require.NoError(t, err, "take a test database")
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
		defer cancel()
		if err := p.giveBack(ctx, slot); err != nil {
			t.Errorf("give back test database %s: %v", p.clone(slot), err)
		}
	})
	require.NoError(t, p.prepare(ctx, slot), "prepare test database %s", p.clone(slot))
	databaseURL, err := urlForDatabase(p.admin, p.clone(slot))
	require.NoError(t, err)
	return databaseURL
}

func (p *databasePool) clone(slot int32) string {
	return fmt.Sprintf("%s%s_%d", poolPrefix, p.schema, slot)
}

func (p *databasePool) lockSlot(ctx context.Context) (int32, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	// A session gets a lock it already holds again, so its own slots are skipped.
	var slot int32
	err := p.conn.QueryRow(ctx, `
		SELECT slot FROM generate_series(1, $1::int) AS slot
		WHERE CASE WHEN slot = ANY($2::int[]) THEN false ELSE pg_try_advisory_lock($3::int, slot) END
		LIMIT 1`, maxSlots, append([]int32{}, p.held...), p.key).Scan(&slot)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("all %d test databases are in use", maxSlots)
	}
	if err != nil {
		return 0, err
	}
	p.held = append(p.held, slot)
	return slot, nil
}

// giveBack frees the slot. A database that a leaked handle can still reach is
// dropped, so that nothing writes into the next test.
func (p *databasePool) giveBack(ctx context.Context, slot int32) error {
	name := p.clone(slot)
	var dropErr error
	if !p.sessionsEnd(ctx, name) {
		dropErr = dropDatabase(ctx, p.admin, name)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	_, err := p.conn.Exec(ctx, "SELECT pg_advisory_unlock($1, $2)", p.key, slot)
	p.held = slices.DeleteFunc(p.held, func(held int32) bool { return held == slot })
	return errors.Join(dropErr, err)
}

func (p *databasePool) sessionsEnd(ctx context.Context, name string) bool {
	for attempt := range 25 {
		var open int
		p.mu.Lock()
		err := p.conn.QueryRow(ctx, "SELECT count(*) FROM pg_stat_activity WHERE datname = $1 AND backend_type = 'client backend'", name).Scan(&open)
		p.mu.Unlock()
		if err != nil {
			return false
		}
		if open == 0 {
			return true
		}
		time.Sleep(time.Duration(1+attempt) * time.Millisecond)
	}
	return false
}

// prepare empties the slot's database, or clones it when there is none or the
// last test changed more than rows.
func (p *databasePool) prepare(ctx context.Context, slot int32) error {
	name := p.clone(slot)
	if p.empty(ctx, name) == nil {
		return nil
	}
	if err := dropDatabase(ctx, p.admin, name); err != nil {
		return err
	}
	return cloneDatabase(ctx, p.admin, name, p.template)
}

var errChanged = errors.New("schema or seed rows changed")

func (p *databasePool) empty(ctx context.Context, name string) error {
	databaseURL, err := urlForDatabase(p.admin, name)
	if err != nil {
		return err
	}
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	// Only a killed test binary leaves sessions behind.
	if _, err := conn.Exec(ctx, "SELECT pg_terminate_backend(pid, 5000) FROM pg_stat_activity WHERE datname = current_database() AND pid <> pg_backend_pid() AND backend_type = 'client backend'"); err != nil {
		return err
	}
	state, err := readState(ctx, conn, slices.Collect(maps.Keys(p.pristine.Rows)))
	if err != nil {
		return err
	}
	if state.Catalog != p.pristine.Catalog || !maps.Equal(state.Rows, p.pristine.Rows) {
		return errChanged
	}
	written, err := tablesWithPages(ctx, conn)
	if err != nil {
		return err
	}
	// The replica role skips foreign keys and triggers.
	statements := []string{"BEGIN", "SET LOCAL session_replication_role = replica"}
	for _, table := range written {
		if _, seeded := p.pristine.Rows[table]; !seeded {
			statements = append(statements, "DELETE FROM "+table)
		}
	}
	for sequence := range state.Sequences {
		if last, seeded := p.pristine.Sequences[sequence]; seeded {
			statements = append(statements, fmt.Sprintf("SELECT setval('%s', %d)", sequence, last))
		} else {
			statements = append(statements, fmt.Sprintf("SELECT setval(seqrelid, seqstart, false) FROM pg_sequence WHERE seqrelid = '%s'::regclass", sequence))
		}
	}
	_, err = conn.PgConn().Exec(ctx, strings.Join(append(statements, "COMMIT"), ";")).ReadAll()
	return err
}

// catalogState covers everything DDL can change in one database. Temporary
// schemas stay behind after a session used a temporary table.
const catalogState = `
	SELECT concat_ws(' ',
		(SELECT count(*) || ':' || sum(xmin::text::bigint) FROM pg_class),
		(SELECT count(*) || ':' || sum(xmin::text::bigint) FROM pg_attribute),
		(SELECT count(*) || ':' || sum(xmin::text::bigint) FROM pg_attrdef),
		(SELECT count(*) || ':' || sum(xmin::text::bigint) FROM pg_constraint),
		(SELECT count(*) || ':' || sum(xmin::text::bigint) FROM pg_index),
		(SELECT count(*) || ':' || sum(xmin::text::bigint) FROM pg_trigger),
		(SELECT count(*) || ':' || sum(xmin::text::bigint) FROM pg_proc),
		(SELECT count(*) || ':' || sum(xmin::text::bigint) FROM pg_type),
		(SELECT count(*) || ':' || sum(xmin::text::bigint) FROM pg_rewrite),
		(SELECT count(*) || ':' || sum(xmin::text::bigint) FROM pg_policy),
		(SELECT count(*) || ':' || sum(xmin::text::bigint) FROM pg_sequence),
		(SELECT count(*) || ':' || sum(xmin::text::bigint) FROM pg_extension),
		(SELECT count(*) || ':' || sum(xmin::text::bigint) FROM pg_event_trigger),
		(SELECT count(*) || ':' || sum(xmin::text::bigint) FROM pg_statistic_ext),
		(SELECT count(*) || ':' || sum(xmin::text::bigint) FROM pg_default_acl),
		(SELECT count(*) || ':' || sum(xmin::text::bigint) FROM pg_namespace WHERE nspname !~ '^pg_(toast_)?temp_'),
		(SELECT count(*) FROM pg_db_role_setting WHERE setdatabase = (SELECT oid FROM pg_database WHERE datname = current_database())))`

// readState reads the state of the connected database. Without seeded it looks
// for the tables that have rows, which is how a template is described.
func readState(ctx context.Context, conn *pgx.Conn, seeded []string) (databaseState, error) {
	state := databaseState{Rows: map[string]string{}, Sequences: map[string]int64{}}
	if err := conn.QueryRow(ctx, catalogState).Scan(&state.Catalog); err != nil {
		return state, err
	}
	template := seeded == nil
	if template {
		var err error
		if seeded, err = tablesWithPages(ctx, conn); err != nil {
			return state, err
		}
	}
	for _, table := range seeded {
		var count int64
		var versions string
		if err := conn.QueryRow(ctx, "SELECT count(*), coalesce(sum(xmin::text::bigint), 0)::text FROM "+table).Scan(&count, &versions); err != nil {
			return state, err
		}
		if count > 0 || !template {
			state.Rows[table] = fmt.Sprintf("%d:%s", count, versions)
		}
	}
	rows, err := conn.Query(ctx, "SELECT seqrelid::regclass::text, pg_sequence_last_value(seqrelid) FROM pg_sequence WHERE pg_sequence_last_value(seqrelid) IS NOT NULL")
	if err != nil {
		return state, err
	}
	var name string
	var last int64
	_, err = pgx.ForEachRow(rows, []any{&name, &last}, func() error {
		state.Sequences[name] = last
		return nil
	})
	return state, err
}

func tablesWithPages(ctx context.Context, conn *pgx.Conn) ([]string, error) {
	rows, err := conn.Query(ctx, `
		SELECT format('%I.%I', nspname, relname)
		FROM pg_class JOIN pg_namespace ON pg_namespace.oid = relnamespace
		WHERE relkind = 'r' AND nspname <> 'information_schema' AND nspname !~ '^pg_' AND pg_relation_size(pg_class.oid) > 0
		ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
