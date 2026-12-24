package diagnostic_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/schema"
)

func TestResult_TheZeroResultHoldsNothing(t *testing.T) {
	t.Parallel()
	var res diagnostic.Result
	assert.Zero(t, res.Len())
	assert.Empty(t, messages(res.Issues()))
	assert.False(t, res.LimitReached())
	assert.Zero(t, res.DroppedCount())
	assert.Empty(t, res.TruncationNote())
	assert.False(t, res.HasFatal())
	assert.False(t, res.HasWarnings())
	assert.False(t, res.HasCode(schema.E_SYNTAX))
	assert.Equal(t, diagnostic.SeverityCounts{}, res.SeverityCounts())
	assert.Equal(t, map[diagnostic.Code]int{}, res.CodeCounts(diagnostic.Error))
	assert.Equal(t, "OK", res.String())
}

func TestResult_ReadsBySeverity(t *testing.T) {
	t.Parallel()
	res := collected(diagnostic.NoLimit, named("h1 i1 w1 e1 f1")...)
	assert.Equal(t, 5, res.Len())
	assert.Equal(t, diagnostic.SeverityCounts{Fatal: 1, Errors: 1, Warnings: 1, Info: 1, Hints: 1}, res.SeverityCounts())
	assert.Equal(t, []string{"f1", "e1", "w1", "i1", "h1"}, messages(res.Issues()))
	assert.Equal(t, []string{"f1", "e1"}, messages(res.Errors()))
	for sev, want := range map[diagnostic.Severity]string{
		diagnostic.Fatal: "f1", diagnostic.Error: "e1", diagnostic.Warning: "w1", diagnostic.Info: "i1", diagnostic.Hint: "h1",
	} {
		assert.Equal(t, []string{want}, messages(res.BySeverity(sev)), "%s", sev)
	}

	for arrive, want := range map[string][2]bool{"f1": {true, false}, "w1": {false, true}, "e1 i1 h1": {false, false}} {
		res := collected(diagnostic.NoLimit, named(arrive)...)
		assert.Equal(t, want, [2]bool{res.HasFatal(), res.HasWarnings()}, arrive)
	}
	assert.True(t, collected(1, named("e1 w1")...).HasWarnings(), "a dropped warning")
}

func TestResult_AnIteratorStopsWhenItsLoopDoes(t *testing.T) {
	t.Parallel()
	res := collected(diagnostic.NoLimit, named("e1 e2 e3")...)
	for name, all := range map[string]func(func(diagnostic.Issue) bool){
		"Issues": res.Issues(), "Errors": res.Errors(), "BySeverity": res.BySeverity(diagnostic.Error),
	} {
		var got []string
		for issue := range all {
			got = append(got, issue.Message())
			if len(got) == 2 {
				break
			}
		}
		assert.Equal(t, []string{"e1", "e2"}, got, name)
	}
}

// HasCode reads the stored issues, and CodeCounts every issue seen.
func TestResult_ReadsByCode(t *testing.T) {
	t.Parallel()
	res := collected(3,
		build(diagnostic.Error, schema.E_SYNTAX, "kept"),
		build(diagnostic.Warning, schema.E_SYNTAX, "kept"),
		build(diagnostic.Warning, schema.E_UNKNOWN_TYPE, "kept"),
		build(diagnostic.Warning, schema.E_SYNTAX, "dropped"),
		build(diagnostic.Warning, snapshot.W_SNAPSHOT_UNRESOLVED_REQUIRED, "dropped"),
	)
	assert.True(t, res.HasCode(schema.E_SYNTAX))
	assert.True(t, res.HasCode(schema.E_UNKNOWN_TYPE))
	assert.False(t, res.HasCode(snapshot.W_SNAPSHOT_UNRESOLVED_REQUIRED))
	assert.Equal(t, map[diagnostic.Code]int{schema.E_SYNTAX: 1}, res.CodeCounts(diagnostic.Error))
	assert.Equal(t, map[diagnostic.Code]int{}, res.CodeCounts(diagnostic.Hint))

	warnings := map[diagnostic.Code]int{schema.E_SYNTAX: 2, schema.E_UNKNOWN_TYPE: 1, snapshot.W_SNAPSHOT_UNRESOLVED_REQUIRED: 1}
	counts := res.CodeCounts(diagnostic.Warning)
	assert.Equal(t, warnings, counts)
	counts[schema.E_SYNTAX] = 99
	assert.Equal(t, warnings, res.CodeCounts(diagnostic.Warning), "a caller's write reached the result")
}

// The note names no limit, so it reads the same in a collector of another one.
func TestResult_TruncationNote(t *testing.T) {
	t.Parallel()
	const want = "2 more issue(s) dropped at an issue limit; resolve issues and re-run to see the rest"
	res := collected(1, named("e1 e2 e3")...)
	assert.Equal(t, want, res.TruncationNote())
	assert.Empty(t, collected(3, named("e1 e2 e3")...).TruncationNote())
	for _, limit := range []int{diagnostic.NoLimit, 50} {
		c := diagnostic.NewCollector(limit)
		c.Merge(res)
		assert.Equal(t, want, c.Result().TruncationNote())
	}
}

func TestResult_String(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		limit  int
		arrive string
		want   string
	}{
		{diagnostic.NoLimit, "", "OK"},
		{diagnostic.NoLimit, "e1", "1 error(s)\n  E_INTERNAL: e1"},
		{diagnostic.NoLimit, "f1", "1 error(s)\n  E_INTERNAL: f1"},
		{diagnostic.NoLimit, "w1 i1", "OK, 1 warning(s), 1 info\n  E_INTERNAL: w1\n  E_INTERNAL: i1"},
		{
			diagnostic.NoLimit, "h2 h1 i1 w2 w1 e1 f1",
			"2 error(s), 2 warning(s), 1 info, 2 hint(s)\n  E_INTERNAL: f1\n  E_INTERNAL: e1\n  E_INTERNAL: w1\n  E_INTERNAL: w2\n" +
				"  E_INTERNAL: i1\n  E_INTERNAL: h1\n  E_INTERNAL: h2",
		},
		{1, "w1 w2", "OK, 2 warning(s) [limit reached, 1 dropped]\n  E_INTERNAL: w1"},
		{1, "e1 e2 e3", "3 error(s) [limit reached, 2 dropped]\n  E_INTERNAL: e1"},
	} {
		res := collected(row.limit, named(row.arrive)...)
		assert.Equal(t, row.want, res.String())
		assert.Equal(t, row.want, (&diagnostic.ResultError{Result: res}).Error())
	}

	// A merge can leave out the issue its source stored and count the one it dropped.
	c := diagnostic.NewCollector(diagnostic.NoLimit)
	c.MergeRetag(collected(1, build(diagnostic.Fatal, diagnostic.E_INTERNAL, "stored"), build(diagnostic.Error, schema.E_SYNTAX, "dropped")),
		func(sev diagnostic.Severity, code diagnostic.Code) (diagnostic.Severity, bool) {
			return sev, code == schema.E_SYNTAX
		}, sameIssue)
	assert.Equal(t, "1 error(s) [limit reached, 1 dropped]", c.Result().String())

	assert.Equal(t, "1 error(s)\n  E_SYNTAX: a␊b␛[31m", collected(diagnostic.NoLimit, build(diagnostic.Error, schema.E_SYNTAX, "a\nb\x1b[31m")).String())
}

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

func TestResult_LogValue(t *testing.T) {
	t.Parallel()
	warning := build(diagnostic.Warning, schema.W_ANNOTATION_SHADOWED, "a warning")
	failed := build(diagnostic.Error, schema.E_SYNTAX, "a failure")
	fatal := build(diagnostic.Fatal, diagnostic.E_INTERNAL, "a fault\nin two lines")
	counts := func(failures, warnings int, more ...any) slog.Attr {
		return slog.Group("counts", append([]any{slog.Int("errors", failures), slog.Int("warnings", warnings)}, more...)...)
	}
	sample := func(messages ...string) slog.Attr {
		return slog.Any("sample", append([]string{}, messages...))
	}
	const shadowed = "W_ANNOTATION_SHADOWED: a warning"

	for name, c := range map[string]struct {
		res  diagnostic.Result
		want []slog.Attr
	}{
		// slog leaves an empty group out, so a Result with no issue has no "codes".
		"no issue": {diagnostic.Result{}, []slog.Attr{counts(0, 0), sample()}},
		"the most severe first, each on one line": {
			collected(diagnostic.NoLimit, warning, failed, fatal),
			[]slog.Attr{
				counts(2, 1),
				slog.Group("codes", slog.Int("E_INTERNAL", 1), slog.Int("E_SYNTAX", 1), slog.Int("W_ANNOTATION_SHADOWED", 1)),
				sample("E_INTERNAL: a fault␊in two lines", "E_SYNTAX: a failure", shadowed),
			},
		},
		"in stored order within a severity": {
			collected(
				diagnostic.NoLimit,
				warning,
				diagnostic.NewIssue(diagnostic.Error, schema.E_SYNTAX, "on line nine").WithSpan(spanAt(9, 1)).Build(),
				diagnostic.NewIssue(diagnostic.Error, schema.E_SYNTAX, "on line two").WithSpan(spanAt(2, 1)).Build(),
			),
			[]slog.Attr{
				counts(2, 1),
				slog.Group("codes", slog.Int("E_SYNTAX", 2), slog.Int("W_ANNOTATION_SHADOWED", 1)),
				sample("E_SYNTAX: on line two", "E_SYNTAX: on line nine", shadowed),
			},
		},
		"at most five messages": {
			collected(diagnostic.NoLimit, slices.Repeat([]diagnostic.Issue{warning}, 9)...),
			[]slog.Attr{counts(0, 9), slog.Group("codes", slog.Int("W_ANNOTATION_SHADOWED", 9)), sample(shadowed, shadowed, shadowed, shadowed, shadowed)},
		},
		"a dropped issue counts": {
			collected(1, failed, warning, warning),
			[]slog.Attr{
				counts(1, 2),
				slog.Bool("limit_reached", true),
				slog.Int("dropped", 2),
				slog.Group("codes", slog.Int("E_SYNTAX", 1), slog.Int("W_ANNOTATION_SHADOWED", 2)),
				sample("E_SYNTAX: a failure"),
			},
		},
		"one code at two severities, below a warning": {
			collected(
				diagnostic.NoLimit,
				build(diagnostic.Hint, schema.W_ANNOTATION_SHADOWED, "a hint"),
				build(diagnostic.Info, schema.W_ANNOTATION_SHADOWED, "a remark"),
			),
			[]slog.Attr{
				counts(0, 0, slog.Int("info", 1), slog.Int("hints", 1)),
				slog.Group("codes", slog.Int("W_ANNOTATION_SHADOWED", 2)),
				sample("W_ANNOTATION_SHADOWED: a remark", "W_ANNOTATION_SHADOWED: a hint"),
			},
		},
	} {
		got := c.res.LogValue().Group()
		// slog compares two values of kind Any with ==, which a slice does not have.
		last := len(got) - 1
		assertSameValue(t, slog.GroupValue(c.want[:last]...), slog.GroupValue(got[:last]...), name)
		assert.Equal(t, c.want[last].Key, got[last].Key, name)
		assert.Equal(t, c.want[last].Value.Any(), got[last].Value.Any(), name)
	}

	assert.Equal(t, map[string]any{
		"counts": map[string]any{"errors": 0.0, "warnings": 1.0},
		"codes":  map[string]any{"W_ANNOTATION_SHADOWED": 1.0},
		"sample": []any{shadowed},
	}, logged(t, collected(diagnostic.NoLimit, warning)))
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
