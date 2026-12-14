package yammmtest

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// CheckContext is a context that counts its Err calls and reports
// [context.Canceled] from a chosen call on. It puts a cancellation at an exact
// check of the code under test, and its Done channel never reports it.
type CheckContext struct {
	context.Context //nolint:containedctx // a decorator holds the context it wraps
	cancelAt        int64
	checks          atomic.Int64
}

// NewCheckContext returns a context that cancels from its cancelAt-th Err call
// on. A cancelAt of zero never cancels.
func NewCheckContext(parent context.Context, cancelAt int64) *CheckContext {
	return &CheckContext{Context: parent, cancelAt: cancelAt}
}

// Err reports [context.Canceled] once the count reaches the chosen call.
func (c *CheckContext) Err() error {
	if n := c.checks.Add(1); c.cancelAt > 0 && n >= c.cancelAt {
		return context.Canceled
	}
	return c.Context.Err() //nolint:wrapcheck // the wrapped context's own answer is the contract
}

// Checks returns the number of Err calls so far.
func (c *CheckContext) Checks() int64 { return c.checks.Load() }

// CountChecks returns the number of Err calls run makes on a context that never
// cancels. Each call from 1 to that number is a point a test can cancel at.
func CountChecks(parent context.Context, run func(ctx context.Context)) int64 {
	probe := NewCheckContext(parent, 0)
	run(probe) //nolint:contextcheck // probe wraps parent
	return probe.Checks()
}

// AssertCancelledCallsUnwrap cancels call at each context check it makes, then
// runs it past a deadline, and asserts that its error matches the context's. It
// fails tb when call makes no check.
func AssertCancelledCallsUnwrap(tb testing.TB, call func(ctx context.Context) error) {
	tb.Helper()
	parent := tb.Context()
	var clean error
	checks := CountChecks(parent, func(ctx context.Context) { clean = call(ctx) })
	if checks == 0 {
		tb.Errorf("the call makes no context check; it returned %v", clean)
	}
	if errors.Is(clean, context.Canceled) {
		tb.Errorf("the call reads as cancelled when nothing cancels it: %v", clean)
	}
	for at := int64(1); at <= checks; at++ {
		err := call(NewCheckContext(parent, at))
		if !errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			tb.Errorf("cancelled at check %d of %d: the error does not read as context.Canceled alone: %v", at, checks, err)
		}
	}
	expired, cancel := context.WithDeadline(parent, time.Unix(1, 0))
	defer cancel()
	if err := call(expired); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		tb.Errorf("past a deadline: the error does not read as context.DeadlineExceeded alone: %v", err)
	}
}
