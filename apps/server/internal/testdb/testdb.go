// Package testdb gives each test its own migrated PostgreSQL database.
//
// OPENPOST_TEST_POSTGRES_URL names a server and a role that can create
// databases. One template database is migrated per schema version. Its clones
// are emptied and handed from test to test, see databasePool.
package testdb

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/openpost/backend/internal/database"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// URLEnv names the server tests run against.
const URLEnv = "OPENPOST_TEST_POSTGRES_URL"

// maxOpenConnections bounds each test database so parallel packages stay
// within the server's max_connections.
const maxOpenConnections = 8

// templateLockID serializes one-time schema template creation across all
// parallel `go test` package binaries.
const templateLockID int64 = 0x6f7074625f74706c

var (
	databaseSequence atomic.Int64

	// Databases without a schema are named v8test_<pid>_<n>, and in-flight
	// template builds v8tpl_build_<pid>.
	ownedDatabaseName = regexp.MustCompile(`^v8(?:test|tpl_build)_(\d+)(?:_\d+)?$`)
)

// New returns an isolated database with the full schema and foreign keys
// enforced. Its rows are gone when the test ends.
func New(t testing.TB) *bun.DB {
	t.Helper()
	return Open(t, NewURL(t))
}

// NewNoFK returns an isolated migrated database whose sessions run with
// session_replication_role=replica, so fixtures can seed rows without their
// parents. That setting also skips ordinary triggers.
func NewNoFK(t testing.TB) *bun.DB {
	t.Helper()
	return Open(t, withParam(t, NewURL(t), "session_replication_role", "replica"))
}

// NewURL creates an isolated migrated database and returns its URL. Use it
// with Open when a test needs several handles to one database.
func NewURL(t testing.TB) string {
	t.Helper()
	pool, err := sharedPool()
	require.NoError(t, err, "build the migrated template database")
	return pool.take(t)
}

// NewEmptyURL creates an isolated database without any schema and returns its
// URL, for tests of the migration runner itself.
func NewEmptyURL(t testing.TB) string {
	t.Helper()
	admin := AdminURL(t)
	name := fmt.Sprintf("v8test_%d_%d", os.Getpid(), databaseSequence.Add(1))
	require.NoError(t, cloneDatabase(context.Background(), admin, name, "template0"), "create test database")
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
		defer cancel()
		if err := dropDatabase(ctx, admin, name); err != nil {
			t.Errorf("drop test database %s: %v", name, err)
		}
	})
	databaseURL, err := urlForDatabase(admin, name)
	require.NoError(t, err)
	return databaseURL
}

// Open opens a handle on a test database URL with the "all" role budget. It is
// closed when the test ends.
func Open(t testing.TB, rawURL string) *bun.DB {
	t.Helper()
	db, err := database.Open(rawURL, "all")
	require.NoError(t, err)
	db.SetMaxOpenConns(maxOpenConnections)
	db.SetMaxIdleConns(2)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// AdminURL returns OPENPOST_TEST_POSTGRES_URL and fails the test when it is
// not set.
func AdminURL(t testing.TB) string {
	t.Helper()
	adminURL, err := adminURL()
	if err != nil {
		t.Fatal(err)
	}
	return adminURL
}

func adminURL() (string, error) {
	value := os.Getenv(URLEnv)
	if value == "" {
		return "", fmt.Errorf("%s is required: set it to a PostgreSQL URL whose role can create databases, for example postgres://openpost:openpost@127.0.0.1:5432/openpost?sslmode=disable", URLEnv)
	}
	return value, nil
}

func cloneDatabase(ctx context.Context, admin, name, template string) error {
	statement := fmt.Sprintf("CREATE DATABASE %s TEMPLATE %s", quoted(name), quoted(template))
	var err error
	for attempt := range 20 {
		if err = execAdmin(ctx, admin, statement); err == nil || !isTemplateBusyErr(err) {
			break
		}
		time.Sleep(time.Duration(25+attempt*15) * time.Millisecond)
	}
	return err
}

func isTemplateBusyErr(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "55006"
}

// abandoned reports whether the process on this host that created the database
// has exited.
func abandoned(name string) bool {
	match := ownedDatabaseName.FindStringSubmatch(name)
	if match == nil {
		return false
	}
	pid, err := strconv.Atoi(match[1])
	return err == nil && !processAlive(pid)
}

func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func dropDatabase(ctx context.Context, admin, name string) error {
	return execAdmin(ctx, admin, fmt.Sprintf("DROP DATABASE IF EXISTS %s WITH (FORCE)", quoted(name)))
}

func execAdmin(ctx context.Context, admin, statement string) error {
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		return fmt.Errorf("connect to %s: %w", URLEnv, err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	_, err = conn.Exec(ctx, statement)
	return err
}

func quoted(name string) string {
	return pgx.Identifier{name}.Sanitize()
}

func urlForDatabase(admin, name string) (string, error) {
	parsed, err := url.Parse(admin)
	if err != nil || parsed.Scheme == "" {
		return "", fmt.Errorf("%s must be a postgres:// URL", URLEnv)
	}
	parsed.Path = "/" + name
	return parsed.String(), nil
}

func withParam(t testing.TB, rawURL, key, value string) string {
	t.Helper()
	parsed, err := url.Parse(rawURL)
	require.NoError(t, err)
	query := parsed.Query()
	query.Set(key, value)
	parsed.RawQuery = query.Encode()
	return parsed.String()
}
