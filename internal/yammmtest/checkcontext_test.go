package yammmtest

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckContext_AnswersWithItsParentBeforeTheChosenCall(t *testing.T) {
	t.Parallel()

	parent, cancel := context.WithCancel(t.Context())
	cancel()
	ctx := NewCheckContext(parent, 0)
	require.ErrorIs(t, ctx.Err(), context.Canceled)
	assert.Equal(t, int64(1), ctx.Checks())
}

type recordsErrors struct {
	testing.TB
	errors int
}

func (r *recordsErrors) Helper()               {}
func (r *recordsErrors) Errorf(string, ...any) { r.errors++ }

func TestAssertCancelledCallsUnwrap_FailsACallThatLosesTheError(t *testing.T) {
	t.Parallel()
	plain := errors.New("stopped")
	for name, c := range map[string]struct {
		call func(ctx context.Context) error
		want int
	}{
		"keeps it": {func(ctx context.Context) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			return ctx.Err()
		}, 0},
		"loses it at the second check": {func(ctx context.Context) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if ctx.Err() != nil {
				return plain
			}
			return nil
		}, 1},
		"loses it at every check": {func(ctx context.Context) error {
			if ctx.Err() != nil {
				return plain
			}
			return nil
		}, 2},
		"reads every cancellation as both errors": {func(ctx context.Context) error {
			if ctx.Err() != nil {
				return errors.Join(context.Canceled, context.DeadlineExceeded)
			}
			return nil
		}, 2},
		"reads as cancelled when it is not": {func(ctx context.Context) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			return context.Canceled
		}, 1},
		"never checks": {func(context.Context) error { return nil }, 2},
	} {
		tb := &recordsErrors{TB: t}
		AssertCancelledCallsUnwrap(tb, c.call)
		assert.Equal(t, c.want, tb.errors, name)
	}
}
