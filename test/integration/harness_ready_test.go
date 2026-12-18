//go:build neo4j_integration

package integration

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	neo4jdriver "github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// scriptedDriver answers each VerifyConnectivity call through verify.
type scriptedDriver struct {
	neo4jdriver.Driver
	verify func(ctx context.Context, attempt int) error
	calls  int
}

func (d *scriptedDriver) VerifyConnectivity(ctx context.Context) error {
	d.calls++
	return d.verify(ctx, d.calls)
}

func TestAwaitReachable_RetriesAndReportsTheLastRefusal(t *testing.T) {
	t.Parallel()

	refused := errors.New("connection refused")
	for _, tc := range []struct {
		name    string
		timeout time.Duration
		verify  func(ctx context.Context, attempt int) error
		calls   int
		want    error
	}{
		{"the driver answers", time.Hour, func(_ context.Context, attempt int) error {
			if attempt < 3 {
				return refused
			}
			return nil
		}, 3, nil},
		{"the context ends during the wait", 1500 * time.Millisecond, func(context.Context, int) error {
			return refused
		}, 2, refused},
		{"the context ends during an attempt", 1500 * time.Millisecond, func(ctx context.Context, attempt int) error {
			if attempt == 1 {
				return refused
			}
			<-ctx.Done()
			return ctx.Err()
		}, 2, refused},
		{"readyTimeout passes", 2 * readyTimeout, func(context.Context, int) error {
			return refused
		}, int(readyTimeout/time.Second) + 1, refused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), tc.timeout)
				defer cancel()
				d := &scriptedDriver{verify: tc.verify}
				require.ErrorIs(t, awaitReachable(ctx, d), tc.want)
				assert.Equal(t, tc.calls, d.calls)
			})
		})
	}
}
