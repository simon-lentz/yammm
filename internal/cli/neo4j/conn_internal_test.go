package neo4j

import (
	"context"
	"io"
	"testing"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadSession(t *testing.T) {
	t.Parallel()
	assert.Equal(t, neo4j.SessionConfig{DatabaseName: "analytics", AccessMode: neo4j.AccessModeRead}, readSession("analytics"))
}

// losing is a driver and its one session, whose connection drops while a query runs or its result is read.
type losing struct {
	neo4j.Driver
	neo4j.Session
	tx       losingTx
	returned error // the work's answer to the driver
}

func (l *losing) NewSession(context.Context, neo4j.SessionConfig) neo4j.Session { return l }
func (l *losing) Close(context.Context) error                                   { return nil }

func (l *losing) ExecuteRead(_ context.Context, work neo4j.ManagedTransactionWork, _ ...func(*neo4j.TransactionConfig)) (any, error) {
	_, l.returned = work(l.tx)
	return nil, l.returned
}

type losingTx struct {
	neo4j.ManagedTransaction
	neo4j.Result
	atRun bool
}

func (tx losingTx) Err() error                                       { return &neo4j.ConnectivityError{Inner: io.EOF} }
func (tx losingTx) Next(context.Context) bool                        { return false }
func (tx losingTx) NextRecord(context.Context, **neo4j.Record) bool  { return false }
func (tx losingTx) Collect(context.Context) ([]*neo4j.Record, error) { return nil, tx.Err() }

func (tx losingTx) Run(context.Context, string, map[string]any) (neo4j.Result, error) {
	if tx.atRun {
		return nil, tx.Err()
	}
	return tx, nil
}

func TestRunQuery_LetsTheDriverRunALostQueryAgain(t *testing.T) {
	t.Parallel()
	for _, atRun := range []bool{true, false} {
		l := &losing{tx: losingTx{atRun: atRun}}
		_, err := runQuery(t.Context(), l, "neo4j", "RETURN 1")
		require.EqualError(t, err, "execute query: ConnectivityError: EOF")
		assert.True(t, neo4j.IsRetryable(l.returned), "the driver gives up on %v", l.returned)
	}
}
