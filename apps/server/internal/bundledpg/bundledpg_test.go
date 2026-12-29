//go:build unix

package bundledpg

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/openpost/backend/internal/database"
)

const runPrefix = "openpost-pg-test-"

// The servers keep their sockets outside their data directories, where
// t.TempDir does not remove them. Every run therefore has one directory of its
// own for both, named after its process: it is removed at the end, and the next
// run removes what a run that was cut off left behind.
func TestMain(m *testing.M) {
	os.Exit(runInOwnDirectory(m, "/tmp"))
}

func runInOwnDirectory(m *testing.M, parent string) int {
	if err := removeAbandonedRuns(parent); err != nil {
		log.Printf("Remove what earlier test runs left in %s: %v", parent, err)
	}
	// Short enough for a socket path, unlike the system directory on macOS.
	dir := filepath.Join(parent, runPrefix+strconv.Itoa(os.Getpid()))
	if err := os.Mkdir(dir, 0o700); err != nil {
		log.Print(err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := os.Setenv("TMPDIR", dir); err != nil {
		log.Print(err)
		return 1
	}
	return m.Run()
}

// removeAbandonedRuns removes the directories of runs whose process is gone.
func removeAbandonedRuns(parent string) error {
	dirs, err := filepath.Glob(filepath.Join(parent, runPrefix+"*"))
	if err != nil {
		return err
	}
	var failed error
	for _, dir := range dirs {
		pid, err := strconv.Atoi(strings.TrimPrefix(filepath.Base(dir), runPrefix))
		if err != nil || pid <= 0 || !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			continue
		}
		failed = errors.Join(failed, os.RemoveAll(dir))
	}
	return failed
}

func TestRemoveAbandonedRunsKeepsRunningOnes(t *testing.T) {
	parent := t.TempDir()
	// Above the largest process ID that Linux and macOS give out.
	abandoned := filepath.Join(parent, runPrefix+"99999999")
	running := filepath.Join(parent, runPrefix+strconv.Itoa(os.Getpid()))
	unrelated := filepath.Join(parent, runPrefix+"notes")
	for _, dir := range []string{abandoned, running, unrelated} {
		if err := os.MkdirAll(filepath.Join(dir, "postgres"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := removeAbandonedRuns(parent); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(abandoned); !os.IsNotExist(err) {
		t.Fatalf("the abandoned run is still there: %v", err)
	}
	for _, dir := range []string{running, unrelated} {
		if _, err := os.Stat(dir); err != nil {
			t.Fatal(err)
		}
	}
}

// An instance backup restore drops the populated schema and recreates every
// schema version in one transaction. That holds a lock on every table and
// index at once, which must fit the bundled server's lock table.
func TestRestoreShapedTransactionFitsTheLockTable(t *testing.T) {
	if !Available() {
		t.Skip("PostgreSQL server programs are not on PATH")
	}
	ctx := context.Background()
	server, err := Start(ctx, filepath.Join(t.TempDir(), "postgres"), t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	db, err := database.Open(server.URL(), "migrate")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	versions, err := database.SchemaVersions()
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, server.URL())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "DROP SCHEMA public CASCADE; CREATE SCHEMA public"); err != nil {
		t.Fatal(err)
	}
	if err := database.ApplySchemaTx(ctx, tx, versions); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestStartInitializesRestartsAndRefusesSecondOwner(t *testing.T) {
	if !Available() {
		t.Skip("PostgreSQL server programs are not on PATH")
	}
	ctx := context.Background()
	dataDir := filepath.Join(t.TempDir(), "postgres")

	server, err := Start(ctx, dataDir, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Start(ctx, dataDir, t.Logf); err == nil {
		t.Fatal("a second Start on the same directory succeeded")
	}
	// /data can be a Docker Desktop, SMB or NFS share that cannot hold Unix
	// sockets, so the server never listens inside its data directory.
	if sockets, _ := filepath.Glob(filepath.Join(dataDir, ".s.PGSQL.*")); len(sockets) > 0 {
		t.Fatalf("the data directory holds sockets: %v", sockets)
	}
	// Another data directory runs its own server beside this one.
	other, err := Start(ctx, filepath.Join(t.TempDir(), "postgres"), t.Logf)
	if err != nil {
		t.Fatalf("a second data directory could not start: %v", err)
	}
	query(t, other.URL(), "SELECT 1")
	other.Stop()
	query(t, server.URL(), "CREATE TABLE kept (value text); INSERT INTO kept VALUES ('survives restart'); CREATE EXTENSION citext; CREATE EXTENSION pg_trgm; CREATE EXTENSION unaccent")
	server.Stop()
	if _, err := os.Stat(filepath.Join(dataDir, "data", "postmaster.pid")); !os.IsNotExist(err) {
		t.Fatalf("postmaster.pid after stop: %v", err)
	}

	restarted, err := Start(ctx, dataDir, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Stop()
	conn, err := pgx.Connect(ctx, restarted.URL())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var value, encoding, listen string
	if err := conn.QueryRow(ctx, "SELECT value, pg_encoding_to_char(encoding), current_setting('listen_addresses') FROM kept, pg_database WHERE datname = current_database()").Scan(&value, &encoding, &listen); err != nil {
		t.Fatal(err)
	}
	if value != "survives restart" || encoding != "UTF8" || listen != "" {
		t.Fatalf("value=%q encoding=%q listen_addresses=%q", value, encoding, listen)
	}
}

func TestAttachUsesTheRunningServerOnly(t *testing.T) {
	if !Available() {
		t.Skip("PostgreSQL server programs are not on PATH")
	}
	ctx := context.Background()
	dataDir := filepath.Join(t.TempDir(), "postgres")
	if _, err := Attach(ctx, dataDir); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("Attach before any server = %v, want ErrNotRunning", err)
	}

	server, err := Start(ctx, dataDir, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Start(ctx, dataDir, t.Logf); !errors.Is(err, ErrInUse) {
		t.Fatalf("second Start = %v, want ErrInUse", err)
	}
	url, err := Attach(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	query(t, url, "CREATE TABLE attached (value text); INSERT INTO attached VALUES ('written beside the server')")
	query(t, server.URL(), "SELECT value FROM attached")

	server.Stop()
	if _, err := Attach(ctx, dataDir); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("Attach after Stop = %v, want ErrNotRunning", err)
	}
}

func query(t *testing.T, url, sql string) {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(context.Background(), sql); err != nil {
		t.Fatal(err)
	}
}
