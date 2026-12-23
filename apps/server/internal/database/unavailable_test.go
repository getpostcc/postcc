package database

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

// refusingConnector refuses with each error in turn, then connects.
type refusingConnector struct {
	driver.Connector
	refusals []error
	calls    int
}

func (c *refusingConnector) Connect(context.Context) (driver.Conn, error) {
	c.calls++
	if c.calls <= len(c.refusals) {
		return nil, c.refusals[c.calls-1]
	}
	return nil, nil
}

func TestARefusedConnectionIsTriedAgain(t *testing.T) {
	poolerFull := &pgconn.PgError{Code: "XX000", Message: "(EMAXCONNSESSION) max clients reached in session mode"}
	starting := &pgconn.PgError{Code: "57P03", Message: "the database system is starting up"}
	refusing := &refusingConnector{refusals: []error{poolerFull, starting, io.ErrUnexpectedEOF}}
	_, err := (&patientConnector{Connector: refusing, patience: 5 * time.Second}).Connect(t.Context())
	require.NoError(t, err)
	require.Equal(t, 4, refusing.calls)

	wrongPassword := &refusingConnector{refusals: []error{&pgconn.PgError{Code: "28P01"}}}
	_, err = (&patientConnector{Connector: wrongPassword, patience: 5 * time.Second}).Connect(t.Context())
	require.Error(t, err)
	require.Equal(t, 1, wrongPassword.calls, "waiting does not mend a wrong password")

	away := &refusingConnector{refusals: make([]error, 100)}
	for i := range away.refusals {
		away.refusals[i] = starting
	}
	started := time.Now()
	_, err = (&patientConnector{Connector: away, patience: 300 * time.Millisecond}).Connect(t.Context())
	require.ErrorIs(t, err, starting)
	require.Less(t, time.Since(started), time.Second, "it gives up in the end")

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	away.calls = 0
	_, err = (&patientConnector{Connector: away, patience: time.Minute}).Connect(ctx)
	require.Error(t, err)
	require.Equal(t, 1, away.calls, "it stops with the request")
}

func TestIsUnavailableTellsAnOutageFromAFailedStatement(t *testing.T) {
	for _, err := range []error{
		&pgconn.PgError{Code: "57P01"}, &pgconn.PgError{Code: "53300"}, &pgconn.PgError{Code: "08006"},
		driver.ErrBadConn, fmt.Errorf("read: %w", io.ErrUnexpectedEOF),
	} {
		require.True(t, IsUnavailable(err), "%v", err)
	}
	for _, err := range []error{
		nil, &pgconn.PgError{Code: "23505"}, &pgconn.PgError{Code: "57014"},
		context.Canceled, fmt.Errorf("query: %w", context.DeadlineExceeded), errors.New("no rows"),
	} {
		require.False(t, IsUnavailable(err), "%v", err)
	}
}
