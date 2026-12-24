// Package database opens OpenPost's PostgreSQL database and owns its schema.
package database

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
)

// poolConfig sizes the connection pool for one process role. pgx has no
// per-read deadline, so a long index build or backfill in the migrate and
// maintenance roles is bounded only by the caller's context, and web or worker
// requests by their own request and job deadlines.
type poolConfig struct {
	MaxOpenConnections    int
	MaxIdleConnections    int
	ConnectionMaxLifetime time.Duration
	ConnectionMaxIdleTime time.Duration
}

// limited keeps the pool within a budget for the whole process. Web and worker
// processes hold one more connection for LISTEN, outside this pool.
func (c poolConfig) limited(role string, limit int) poolConfig {
	if limit <= 0 {
		return c
	}
	switch normalizeRole(role) {
	case "migrate", "maintenance":
	default:
		limit--
	}
	c.MaxOpenConnections = max(1, min(c.MaxOpenConnections, limit))
	c.MaxIdleConnections = min(c.MaxIdleConnections, c.MaxOpenConnections)
	return c
}

func poolConfigForRole(role string) poolConfig {
	config := poolConfig{
		MaxOpenConnections:    20,
		ConnectionMaxLifetime: 30 * time.Minute,
		ConnectionMaxIdleTime: 30 * time.Minute,
	}
	switch normalizeRole(role) {
	case "web":
		config.MaxOpenConnections = 16
	case "worker":
		config.MaxOpenConnections = 8
	case "migrate", "maintenance":
		config.MaxOpenConnections = 2
	}
	// Keep every connection a burst opened. A page load fires about a dozen
	// requests at once; an idle cap below the open cap closes the extra
	// connections as each request ends, so the next page load pays a fresh
	// backend, authentication and cold catalog caches on every connection.
	config.MaxIdleConnections = config.MaxOpenConnections
	return config
}

func normalizeRole(role string) string {
	return strings.ToLower(strings.TrimSpace(role))
}

var (
	errDatabaseURLRequired = errors.New("OPENPOST_DATABASE_URL is required")
	errInvalidDatabaseURL  = errors.New("parse OPENPOST_DATABASE_URL: invalid PostgreSQL connection string")
)

// parseConnConfig parses a PostgreSQL URL or keyword/value string and pins the
// session time zone to UTC. Parse errors never echo the input, which carries
// the password.
func parseConnConfig(dsn string) (*pgx.ConnConfig, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, errDatabaseURLRequired
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, errInvalidDatabaseURL
	}
	config.RuntimeParams["timezone"] = "UTC"
	// Bun writes the values into the statement, so nearly every statement text
	// is new. Preparing each one, as pgx does unless told otherwise, costs a
	// second round trip and never pays off.
	config.DefaultQueryExecMode = pgx.QueryExecModeExec
	return config, nil
}

// scanTimesInUTC makes the connection return timestamptz values in UTC. pgx
// otherwise converts them to the process zone, so a host whose TZ is not UTC
// would see local offsets in responses, cursors and calendar fields.
func scanTimesInUTC(_ context.Context, conn *pgx.Conn) error {
	conn.TypeMap().RegisterType(&pgtype.Type{
		Name: "timestamptz", OID: pgtype.TimestamptzOID,
		Codec: &pgtype.TimestamptzCodec{ScanLocation: time.UTC},
	})
	return nil
}

// Open returns the Bun handle for a process role, backed by pgx through its
// database/sql adapter. The connection is opened lazily.
func Open(dsn, role string) (*bun.DB, error) {
	return OpenLimited(dsn, role, 0)
}

// OpenLimited is Open for a database that allows the process only so many
// connections, such as one behind a hosted connection pooler. maxConnections
// covers the whole process, its LISTEN connection included; zero keeps the
// role's budget. Work beyond the limit waits for a free connection.
func OpenLimited(dsn, role string, maxConnections int) (*bun.DB, error) {
	connConfig, err := parseConnConfig(dsn)
	if err != nil {
		return nil, err
	}
	pool := poolConfigForRole(role).limited(role, maxConnections)
	log.Printf(
		"PostgreSQL connection pool configured: role=%s max_open=%d max_idle=%d max_lifetime=%s max_idle_time=%s",
		normalizeRole(role),
		pool.MaxOpenConnections,
		pool.MaxIdleConnections,
		pool.ConnectionMaxLifetime,
		pool.ConnectionMaxIdleTime,
	)
	sqldb := sql.OpenDB(&patientConnector{
		Connector: stdlib.GetConnector(*connConfig, stdlib.OptionAfterConnect(scanTimesInUTC)),
		patience:  connectPatience,
	})
	sqldb.SetMaxOpenConns(pool.MaxOpenConnections)
	sqldb.SetMaxIdleConns(pool.MaxIdleConnections)
	sqldb.SetConnMaxLifetime(pool.ConnectionMaxLifetime)
	sqldb.SetConnMaxIdleTime(pool.ConnectionMaxIdleTime)
	return bun.NewDB(sqldb, pgdialect.New()).WithQueryHook(newPoolObserverHook(log.Printf)).WithQueryHook(outageHook{}), nil
}

// OpenPool returns a native pgx pool for work that database/sql cannot carry,
// such as LISTEN/NOTIFY and COPY. It uses the role's connection budget and the
// same session settings as Open; the caller closes it.
func OpenPool(ctx context.Context, dsn, role string) (*pgxpool.Pool, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, errDatabaseURLRequired
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errInvalidDatabaseURL
	}
	config.ConnConfig.RuntimeParams["timezone"] = "UTC"
	config.AfterConnect = scanTimesInUTC
	pool := poolConfigForRole(role)
	config.MaxConns = int32(pool.MaxOpenConnections) //nolint:gosec // Role budgets are small constants.
	config.MaxConnLifetime = pool.ConnectionMaxLifetime
	config.MaxConnIdleTime = pool.ConnectionMaxIdleTime
	return pgxpool.NewWithConfig(ctx, config)
}
