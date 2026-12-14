package diag

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/simon-lentz/yammm/internal/issuecause"
)

// caused returns an issue of sev whose cause is err.
func caused(sev Severity, message string, err error) Issue {
	b := NewIssue(sev, E_CONTEXT_CANCELLED, message)
	issuecause.Set(b, err)
	return b.Build()
}

// A ResultError unwraps to the cause of every failure its collector saw, so
// errors.Is reads a cause wherever it reads the issue's code: stored, dropped
// past the limit, and merged on from a result that dropped it.
func TestResultError_UnwrapsToEveryFailuresCause(t *testing.T) {
	t.Parallel()
	plain := NewIssue(Fatal, E_INTERNAL, "m").Build()
	// full is a collector of one slot, which a plain Fatal holds.
	full := func() *Collector {
		c := NewCollector(1)
		c.Collect(plain)
		return c
	}
	merged := func(merge func(into *Collector, res Result)) error {
		c := full()
		c.Collect(caused(Fatal, "cancelled", context.Canceled))
		into := NewCollector(NoLimit)
		merge(into, c.Result())
		return into.Err()
	}
	for name, err := range map[string]error{
		"stored": func() error {
			c := NewCollector(NoLimit)
			c.Collect(caused(Fatal, "cancelled", context.Canceled))
			return c.Err()
		}(),
		"dropped on arrival": func() error {
			c := full()
			c.Collect(caused(Fatal, "cancelled", context.Canceled))
			return c.Err()
		}(),
		"evicted": func() error {
			c := NewCollector(1)
			c.Collect(caused(Error, "cancelled", context.Canceled))
			c.Collect(plain)
			return c.Err()
		}(),
		"a cause that wraps the context's error": func() error {
			c := NewCollector(NoLimit)
			c.Collect(caused(Fatal, "cancelled", fmt.Errorf("read x: %w", context.Canceled)))
			return c.Err()
		}(),
		"Merge": merged(func(into *Collector, res Result) { into.Merge(res) }),
		"MergeFunc": merged(func(into *Collector, res Result) {
			into.MergeFunc(res, func(i Issue) Issue { return FromIssue(i).Build() })
		}),
		"MergeRetag": merged(func(into *Collector, res Result) {
			into.MergeRetag(res, func(s Severity, _ Code) (Severity, bool) { return s, true }, func(i Issue) Issue { return i })
		}),
		"the second of two dropped": func() error {
			c := full()
			c.Collect(caused(Fatal, "other", errors.New("other")))
			c.Collect(caused(Fatal, "cancelled", context.Canceled))
			return c.Err()
		}(),
		"two MergeRetags in turn": func() error {
			c := full()
			c.Collect(caused(Fatal, "cancelled", context.Canceled))
			res := c.Result()
			for range 2 {
				into := NewCollector(NoLimit)
				into.MergeRetag(res, func(s Severity, _ Code) (Severity, bool) { return s, true }, func(i Issue) Issue { return i })
				res = into.Result()
			}
			return &ResultError{Result: res}
		}(),
		"a collector that dropped it, then merged a truncated result": func() error {
			c := full()
			c.Collect(caused(Fatal, "cancelled", context.Canceled))
			other := full()
			other.Collect(plain)
			c.Merge(other.Result())
			return c.Err()
		}(),
		"Merge into a full collector": func() error {
			c := NewCollector(NoLimit)
			c.Collect(caused(Fatal, "cancelled", context.Canceled))
			into := full()
			into.Merge(c.Result())
			return into.Err()
		}(),
	} {
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s: errors.Is(err, context.Canceled) = false; err: %v", name, err)
		}
		if !errors.Is(err, E_CONTEXT_CANCELLED) {
			t.Errorf("%s: errors.Is(err, E_CONTEXT_CANCELLED) = false; err: %v", name, err)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: errors.Is(err, context.DeadlineExceeded) = true; err: %v", name, err)
		}
	}
}

// A cause below failure severity, and one whose code a retag drops, is no part
// of the failure, as their codes are not.
func TestResultError_UnwrapsToNoCauseOutsideTheFailure(t *testing.T) {
	t.Parallel()
	failure := NewIssue(Error, E_SYNTAX, "m").Build()
	for name, err := range map[string]error{
		"a stored warning": func() error {
			c := NewCollector(NoLimit)
			c.Collect(failure)
			c.Collect(caused(Warning, "m", context.Canceled))
			return (&ResultError{Result: c.Result()})
		}(),
		"a dropped warning": func() error {
			c := NewCollector(1)
			c.Collect(failure)
			c.Collect(caused(Warning, "m", context.Canceled))
			return c.Err()
		}(),
		"a dropped warning in a result built by hand": func() error {
			c := NewCollector(1)
			c.Collect(failure)
			c.Collect(caused(Warning, "m", context.Canceled))
			return (&ResultError{Result: c.Result()})
		}(),
		"a dropped failure whose code a retag drops": func() error {
			c := NewCollector(1)
			c.Collect(NewIssue(Fatal, E_INTERNAL, "m").Build())
			c.Collect(caused(Fatal, "m", context.Canceled))
			into := NewCollector(NoLimit)
			into.MergeRetag(c.Result(), func(s Severity, code Code) (Severity, bool) { return s, code != E_CONTEXT_CANCELLED },
				func(i Issue) Issue { return i })
			return into.Err()
		}(),
		"a dropped failure whose code a retag drops beside one it keeps": func() error {
			c := NewCollector(1)
			c.Collect(NewIssue(Fatal, E_INTERNAL, "m").Build())
			c.Collect(NewIssue(Fatal, E_INTERNAL, "n").Build())
			c.Collect(caused(Fatal, "m", context.Canceled))
			into := NewCollector(NoLimit)
			into.MergeRetag(c.Result(), func(s Severity, code Code) (Severity, bool) { return s, code != E_CONTEXT_CANCELLED },
				func(i Issue) Issue { return i })
			return into.Err()
		}(),
		"a dropped failure a retag makes a warning": func() error {
			c := NewCollector(1)
			c.Collect(NewIssue(Fatal, E_INTERNAL, "m").Build())
			c.Collect(caused(Fatal, "m", context.Canceled))
			into := NewCollector(NoLimit)
			into.MergeRetag(c.Result(), func(s Severity, code Code) (Severity, bool) {
				if code == E_CONTEXT_CANCELLED {
					return Warning, true
				}
				return s, true
			}, func(i Issue) Issue { return i })
			return into.Err()
		}(),
		"a failure with no cause": func() error {
			c := NewCollector(NoLimit)
			c.Collect(failure)
			return c.Err()
		}(),
	} {
		if errors.Is(err, context.Canceled) {
			t.Errorf("%s: errors.Is(err, context.Canceled) = true; err: %v", name, err)
		}
		if errors.Is(err, E_CONTEXT_CANCELLED) {
			t.Errorf("%s: errors.Is(err, E_CONTEXT_CANCELLED) = true; err: %v", name, err)
		}
	}
}

// A merge into a routed collector keeps a dropped failure's cause beside the
// warnings it hands the route.
func TestCollector_ARoutedMergeKeepsADroppedCause(t *testing.T) {
	t.Parallel()
	c := NewCollector(2)
	c.Collect(NewIssue(Fatal, E_INTERNAL, "m").Build())
	c.Collect(NewIssue(Fatal, E_INTERNAL, "n").Build())
	c.Collect(caused(Fatal, "cancelled", context.Canceled))
	both := NewCollector(NoLimit)
	both.Collect(NewIssue(Warning, E_INVALID_NAME, "w").Build())
	both.Merge(c.Result())
	routed := NewCollector(NoLimit)
	warned := 0
	routed.RouteWarnings(func(Issue) { warned++ })
	routed.Merge(both.Result())
	if err := routed.Err(); !errors.Is(err, context.Canceled) {
		t.Errorf("errors.Is(err, context.Canceled) = false; err: %v", err)
	}
	if warned != 1 {
		t.Errorf("the route received %d warnings, want 1", warned)
	}
}

// Unwrap holds no nil error, which the errors package forbids, for a failure
// with no cause, stored or dropped.
func TestResultError_UnwrapHoldsNoNilError(t *testing.T) {
	t.Parallel()
	c := NewCollector(1)
	for range 2 {
		c.Collect(NewIssue(Fatal, E_INTERNAL, "m").Build())
	}
	c.Collect(caused(Fatal, "cancelled", context.Canceled))
	err := &ResultError{Result: c.Result()}
	if got := err.Unwrap(); len(got) != 1 || !errors.Is(got[0], context.Canceled) {
		t.Errorf("Unwrap() = %v, want the one cause", got)
	}
}
