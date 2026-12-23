package database

import (
	"context"
	"database/sql/driver"
	"errors"
	"io"
	"log"
	"net"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/uptrace/bun"
)

const (
	// connectPatience is how long a new connection keeps trying while the
	// server refuses it. A connection pooler that is full or a server that
	// restarts usually takes connections again within seconds.
	connectPatience   = 10 * time.Second
	connectMinBackoff = 100 * time.Millisecond
	connectMaxBackoff = time.Second
)

// refusalLogInterval keeps a burst of refused connections to one log line.
const refusalLogInterval = 5 * time.Second

// patientConnector retries refused connections. Nothing has been sent when a
// connection fails to open, so waiting is safe for writes as well as reads.
type patientConnector struct {
	driver.Connector
	patience   time.Duration
	lastLogged atomic.Int64
}

func (c *patientConnector) Connect(ctx context.Context) (driver.Conn, error) {
	deadline := time.Now().Add(c.patience)
	backoff := connectMinBackoff
	for {
		conn, err := c.Connector.Connect(ctx)
		if err == nil || ctx.Err() != nil || !refusedForNow(err) || time.Now().Add(backoff).After(deadline) {
			return conn, err
		}
		c.logRefusal(err)
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, err
		case <-timer.C:
		}
		backoff = min(backoff*2, connectMaxBackoff)
	}
}

// logRefusal names the reason only: the full error carries the address and
// the user name.
func (c *patientConnector) logRefusal(err error) {
	now := time.Now().UnixNano()
	last := c.lastLogged.Load()
	if now-last < int64(refusalLogInterval) || !c.lastLogged.CompareAndSwap(last, now) {
		return
	}
	reason := "unreachable"
	var refusal *pgconn.PgError
	if errors.As(err, &refusal) {
		reason = refusal.Code + " " + refusal.Message
	}
	log.Printf("PostgreSQL refused a connection, trying again: %s", reason)
}

// refusedForNow reports a connection failure that can pass by itself: the
// server cannot be reached, has no free connection, or is starting or
// stopping. A wrong password or database name does not.
func refusedForNow(err error) bool {
	var refusal *pgconn.PgError
	if !errors.As(err, &refusal) {
		return true
	}
	return endsConnection(refusal) || strings.Contains(refusal.Message, "EMAXCONN")
}

// endsConnection reports the server codes for a lost or refused connection:
// class 08 (connection exception), class 53 (out of connections or memory)
// and 57P01 to 57P03 (shutting down, crashed, starting up).
func endsConnection(err *pgconn.PgError) bool {
	switch err.Code {
	case "57P01", "57P02", "57P03":
		return true
	}
	return strings.HasPrefix(err.Code, "08") || strings.HasPrefix(err.Code, "53")
}

// IsUnavailable reports that a statement failed because the database could
// not be reached or closed the connection, not because of the statement.
func IsUnavailable(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var connect *pgconn.ConnectError
	if errors.As(err, &connect) || errors.Is(err, driver.ErrBadConn) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	var refusal *pgconn.PgError
	if errors.As(err, &refusal) {
		return endsConnection(refusal)
	}
	var network net.Error
	return errors.As(err, &network)
}

type outageKey struct{}

// WatchOutage returns a context that remembers whether a statement run with it
// failed because the database was unavailable. Handlers report their own
// message and drop the cause, so the request keeps it here.
func WatchOutage(ctx context.Context) (watched context.Context, unavailable func() bool) {
	seen := new(atomic.Bool)
	return context.WithValue(ctx, outageKey{}, seen), seen.Load
}

// outageHook records an outage for the request that ran the statement.
type outageHook struct{}

func (outageHook) BeforeQuery(ctx context.Context, _ *bun.QueryEvent) context.Context { return ctx }

func (outageHook) AfterQuery(ctx context.Context, event *bun.QueryEvent) {
	if event.Err == nil || !IsUnavailable(event.Err) {
		return
	}
	if seen, ok := ctx.Value(outageKey{}).(*atomic.Bool); ok {
		seen.Store(true)
	}
}
