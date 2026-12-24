package diagnostic_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResultError_IsReadsTheCodesOfTheFailuresSeen(t *testing.T) {
	t.Parallel()
	arrive := []diagnostic.Issue{
		build(diagnostic.Error, schema.E_SYNTAX, "stored"),
		build(diagnostic.Fatal, schema.E_UNKNOWN_TYPE, "stored"),
		build(diagnostic.Error, schema.E_DUPLICATE_TYPE, "dropped"),
		build(diagnostic.Warning, snapshot.W_SNAPSHOT_UNRESOLVED_REQUIRED, "dropped"),
	}
	c := diagnostic.NewCollector(2)
	c.CollectAll(arrive)
	for name, err := range map[string]error{
		"Collector.Err":                     c.Err(),
		"a tag":                             fmt.Errorf("schema_load: %w", c.Err()),
		"a hand-built error":                &diagnostic.ResultError{Result: c.Result()},
		"one that stores a warning as well": &diagnostic.ResultError{Result: collected(diagnostic.NoLimit, arrive...)},
	} {
		require.ErrorIs(t, err, schema.E_SYNTAX, name)
		require.ErrorIs(t, err, schema.E_UNKNOWN_TYPE, name)
		require.ErrorIs(t, err, schema.E_DUPLICATE_TYPE, name)
		require.NotErrorIs(t, err, snapshot.W_SNAPSHOT_UNRESOLVED_REQUIRED, name)
		require.NotErrorIs(t, err, diagnostic.E_INTERNAL, name)
		require.NotErrorIs(t, err, diagnostic.Code{}, name)
		require.NotErrorIs(t, err, errors.New("E_SYNTAX"), name)
	}
}

func TestResultError_IsFoundThroughAWrapAndAJoin(t *testing.T) {
	t.Parallel()
	c := diagnostic.NewCollector(diagnostic.NoLimit)
	c.Collect(syntaxError().Build())
	want, other := c.Err(), errors.New("another")
	for name, err := range map[string]error{
		"a tag":           fmt.Errorf("outer: %w", fmt.Errorf("inner: %w", want)),
		"a join":          errors.Join(other, want),
		"a tag on a join": fmt.Errorf("op: %w", errors.Join(want, other)),
	} {
		got, ok := errors.AsType[*diagnostic.ResultError](err)
		require.True(t, ok, name)
		assert.Same(t, want, got, name)
		require.ErrorIs(t, err, schema.E_SYNTAX, name)
	}
}

// cancelled builds an issue whose cause is err.
func cancelled(sev diagnostic.Severity, err error) diagnostic.Issue {
	return diagnostic.NewIssue(sev, diagnostic.E_CONTEXT_CANCELLED, "cancelled").WithCause(err).Build()
}

// errOf returns the error of a collector of the given limit that collected issues in order.
func errOf(limit int, issues ...diagnostic.Issue) error {
	c := diagnostic.NewCollector(limit)
	c.CollectAll(issues)
	return c.Err()
}

// errAfter returns the error of a collector merge filled.
func errAfter(limit int, merge func(c *diagnostic.Collector)) error {
	c := diagnostic.NewCollector(limit)
	merge(c)
	return c.Err()
}

func TestResultError_UnwrapsToTheCauseOfEachFailureSeen(t *testing.T) {
	t.Parallel()
	plain, cause := build(diagnostic.Fatal, diagnostic.E_INTERNAL, "m"), cancelled(diagnostic.Fatal, context.Canceled)
	wrapped, other := fmt.Errorf("read x: %w", context.Canceled), errors.New("other")
	dropped := collected(1, plain, cause)
	beside := diagnostic.NewCollector(diagnostic.NoLimit)
	beside.CollectAll(named("w1"))
	beside.Merge(collected(2, plain, plain, cause))
	for _, row := range []struct {
		name string
		err  error
		want []error
	}{
		{"stored", errOf(diagnostic.NoLimit, plain, cause), []error{context.Canceled}},
		{"two stored", errOf(diagnostic.NoLimit, cause, cancelled(diagnostic.Fatal, other)), []error{context.Canceled, other}},
		{"dropped on arrival", errOf(1, plain, cause), []error{context.Canceled}},
		{"evicted", errOf(1, cancelled(diagnostic.Error, context.Canceled), plain), []error{context.Canceled}},
		{"a cause that wraps the context's error", errOf(diagnostic.NoLimit, cancelled(diagnostic.Fatal, wrapped)), []error{wrapped}},
		{"one stored and two dropped", errOf(1, cancelled(diagnostic.Fatal, other), cause, plain, cancelled(diagnostic.Fatal, wrapped)), []error{other, context.Canceled, wrapped}},
		{"Merge", errAfter(diagnostic.NoLimit, func(c *diagnostic.Collector) { c.Merge(dropped) }), []error{context.Canceled}},
		{"MergeFunc", errAfter(diagnostic.NoLimit, func(c *diagnostic.Collector) { c.MergeFunc(dropped, sameIssue) }), []error{context.Canceled}},
		{"MergeRetag, twice", errAfter(diagnostic.NoLimit, func(c *diagnostic.Collector) {
			relay := diagnostic.NewCollector(diagnostic.NoLimit)
			relay.MergeRetag(dropped, sameSeverity, sameIssue)
			c.MergeRetag(relay.Result(), sameSeverity, sameIssue)
		}), []error{context.Canceled}},
		{"Merge into a full collector", errAfter(1, func(c *diagnostic.Collector) {
			c.Collect(plain)
			c.Merge(collected(diagnostic.NoLimit, cause))
		}), []error{context.Canceled}},
		{"a drop, then a merge that drops another", errAfter(1, func(c *diagnostic.Collector) {
			c.CollectAll([]diagnostic.Issue{plain, cause})
			c.Merge(collected(1, plain, plain))
		}), []error{context.Canceled}},
		{"a routed merge", errAfter(diagnostic.NoLimit, func(c *diagnostic.Collector) {
			c.RouteWarnings(nil)
			c.Merge(beside.Result())
		}), []error{context.Canceled}},
	} {
		var re *diagnostic.ResultError
		require.ErrorAs(t, row.err, &re, row.name)
		assert.Equal(t, row.want, re.Unwrap(), row.name)
		require.ErrorIs(t, row.err, diagnostic.E_CONTEXT_CANCELLED, row.name)
		require.NotErrorIs(t, row.err, context.DeadlineExceeded, row.name)
	}
}

func TestResultError_UnwrapsToNoCauseOutsideTheFailures(t *testing.T) {
	t.Parallel()
	plain, warning := build(diagnostic.Fatal, diagnostic.E_INTERNAL, "m"), cancelled(diagnostic.Warning, context.Canceled)
	cause := cancelled(diagnostic.Fatal, context.Canceled)
	withoutCancelled := func(sev diagnostic.Severity, code diagnostic.Code) (diagnostic.Severity, bool) {
		return sev, code != diagnostic.E_CONTEXT_CANCELLED
	}
	for name, err := range map[string]error{
		"no cause":          errOf(diagnostic.NoLimit, plain),
		"a stored warning":  &diagnostic.ResultError{Result: collected(diagnostic.NoLimit, plain, warning)},
		"a dropped warning": errOf(1, plain, warning),
		"a dropped warning in a hand-built error": &diagnostic.ResultError{Result: collected(1, plain, warning)},
		"a dropped failure a retag leaves out": errAfter(diagnostic.NoLimit, func(c *diagnostic.Collector) {
			c.MergeRetag(collected(1, plain, cause), withoutCancelled, sameIssue)
		}),
		"a dropped failure a retag leaves out beside one it keeps": errAfter(diagnostic.NoLimit, func(c *diagnostic.Collector) {
			c.MergeRetag(collected(1, plain, plain, cause), withoutCancelled, sameIssue)
		}),
		"a dropped failure a retag makes a warning": errAfter(diagnostic.NoLimit, func(c *diagnostic.Collector) {
			c.MergeRetag(collected(1, plain, cause), func(sev diagnostic.Severity, code diagnostic.Code) (diagnostic.Severity, bool) {
				if code == diagnostic.E_CONTEXT_CANCELLED {
					return diagnostic.Warning, true
				}
				return sev, true
			}, sameIssue)
		}),
	} {
		var re *diagnostic.ResultError
		require.ErrorAs(t, err, &re, name)
		assert.Empty(t, re.Unwrap(), name)
		require.NotErrorIs(t, err, diagnostic.E_CONTEXT_CANCELLED, name)
	}
}

func TestResultError_LogValue(t *testing.T) {
	t.Parallel()
	counts := func(failures, warnings int) slog.Attr {
		return slog.Group("counts", slog.Int("errors", failures), slog.Int("warnings", warnings))
	}
	code := slog.String("code", "E_SYNTAX")
	warning, fatal := build(diagnostic.Warning, diagnostic.E_INTERNAL, "a warning"), build(diagnostic.Fatal, schema.E_SYNTAX, "a failure")
	type row struct {
		res  diagnostic.Result
		want []slog.Attr // without the issues
	}
	rows := map[string]row{
		"a warning before the failure": {collected(diagnostic.NoLimit, warning, fatal), []slog.Attr{code, counts(1, 1)}},
		"no failure":                   {collected(diagnostic.NoLimit, warning), []slog.Attr{counts(0, 1)}},
		"a truncated result": {
			collected(2, warning, fatal, warning, warning),
			[]slog.Attr{code, counts(1, 3), slog.Bool("limit_reached", true), slog.Int("dropped", 2)},
		},
	}
	for name, c := range logCases() {
		rows[name] = row{collected(diagnostic.NoLimit, c.issue), []slog.Attr{code, counts(1, 0)}}
	}
	for name, row := range rows {
		err := &diagnostic.ResultError{Result: row.res}
		attrs := err.LogValue().Group()
		last := len(attrs) - 1
		assertSameValue(t, slog.GroupValue(row.want...), slog.GroupValue(attrs[:last]...), name)
		assert.Equal(t, "issues", attrs[last].Key, name)

		// Each issue is logged as it is alone.
		var want []any
		for issue := range row.res.Issues() {
			want = append(want, logged(t, issue))
		}
		assert.Equal(t, want, logged(t, err).(map[string]any)["issues"], name)
	}
	assertSameValue(t, slog.GroupValue(), (*diagnostic.ResultError)(nil).LogValue(), "a nil receiver")

	// slog reads no LogValuer through a wrap, so a wrapped failure logs its text.
	err := fmt.Errorf("schema_load: %w", errOf(diagnostic.NoLimit, syntaxError().Build()))
	assert.Equal(t, "schema_load: 1 error(s)\n  E_SYNTAX: m", logged(t, err))
}
