package yammmtest

import (
	"context"
	"errors"
	"testing"
)

func TestCheckContext_AnswersWithItsParentBeforeTheChosenCall(t *testing.T) {
	t.Parallel()

	parent, cancel := context.WithCancel(t.Context())
	cancel()
	ctx := NewCheckContext(parent, 0)
	if err := ctx.Err(); !errors.Is(err, context.Canceled) {
		t.Errorf("Err() over a cancelled parent = %v, want %v", err, context.Canceled)
	}
	if got := ctx.Checks(); got != 1 {
		t.Errorf("Checks() = %d, want 1", got)
	}
}

// recordsErrors records Errorf instead of failing the test.
type recordsErrors struct {
	testing.TB
	errors int
}

func (r *recordsErrors) Helper()               {}
func (r *recordsErrors) Errorf(string, ...any) { r.errors++ }

// The assertion fails a call that loses the context's error at one check, reads
// another context's error, or never checks, and passes one that keeps it.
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
		if tb.errors != c.want {
			t.Errorf("a call that %s drew %d errors, want %d", name, tb.errors, c.want)
		}
	}
}
