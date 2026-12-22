package diagnostic_test

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/schema"
)

// named builds one issue for each word of names. A word's first letter is its severity's.
func named(names string) []diagnostic.Issue {
	letters := map[byte]diagnostic.Severity{'f': diagnostic.Fatal, 'e': diagnostic.Error, 'w': diagnostic.Warning, 'i': diagnostic.Info, 'h': diagnostic.Hint}
	var out []diagnostic.Issue
	for name := range strings.FieldsSeq(names) {
		out = append(out, build(letters[name[0]], diagnostic.E_INTERNAL, name))
	}
	return out
}

func storedNames(res diagnostic.Result) string { return strings.Join(messages(res.Issues()), " ") }

// entries holds each way a collector takes in issues, in the order given.
func entries() map[string]func(c *diagnostic.Collector, issues []diagnostic.Issue) {
	whole := func(issues []diagnostic.Issue) diagnostic.Result { return collected(diagnostic.NoLimit, issues...) }
	return map[string]func(c *diagnostic.Collector, issues []diagnostic.Issue){
		"Collect": func(c *diagnostic.Collector, issues []diagnostic.Issue) {
			for _, issue := range issues {
				c.Collect(issue)
			}
		},
		"CollectAll": (*diagnostic.Collector).CollectAll,
		"Merge":      func(c *diagnostic.Collector, issues []diagnostic.Issue) { c.Merge(whole(issues)) },
		"Merge of each issue alone": func(c *diagnostic.Collector, issues []diagnostic.Issue) {
			for _, issue := range issues {
				c.Merge(collected(diagnostic.NoLimit, issue))
			}
		},
		"Merge of a merged result": func(c *diagnostic.Collector, issues []diagnostic.Issue) {
			relay := diagnostic.NewCollector(diagnostic.NoLimit)
			relay.Merge(whole(issues))
			c.Merge(relay.Result())
		},
		"MergeFunc": func(c *diagnostic.Collector, issues []diagnostic.Issue) { c.MergeFunc(whole(issues), sameIssue) },
		"MergeRetag": func(c *diagnostic.Collector, issues []diagnostic.Issue) {
			c.MergeRetag(whole(issues), sameSeverity, sameIssue)
		},
	}
}

func codeCounts(res diagnostic.Result) map[diagnostic.Severity]map[diagnostic.Code]int {
	out := make(map[diagnostic.Severity]map[diagnostic.Code]int)
	for _, sev := range severities() {
		if counts := res.CodeCounts(sev); len(counts) > 0 {
			out[sev] = counts
		}
	}
	return out
}

func TestNewCollector_PanicsOnANegativeLimit(t *testing.T) {
	t.Parallel()
	for _, limit := range []int{-1, math.MinInt} {
		assert.PanicsWithValue(t, fmt.Sprintf("diagnostic.NewCollector: negative limit %d", limit), func() { diagnostic.NewCollector(limit) })
	}
}

// Among equals the earliest stays, and the arrival order of a merged result is the order its issues were collected in.
func TestCollector_ALimitKeepsTheMostSevere(t *testing.T) {
	t.Parallel()
	type row struct {
		limit        int
		arrive, keep string
	}
	rows := []row{
		{diagnostic.NoLimit, "w1 e1 w2", "e1 w1 w2"},
		{3, "w1 e1 w2", "e1 w1 w2"},
		{3, "w1 w2 w3 w4 w5 e1", "e1 w1 w2"},
		{3, "w3 w2 w1 e1 e2", "e1 e2 w3"},
		{2, "w1 w2 e1 e2 f1", "f1 e1"},
		{2, "h1 i1 w1 e1 f1", "f1 e1"},
		{2, "i1 w1 e1 e2 f1", "f1 e1"},
		{2, "e1 w1 w2", "e1 w1"},
		{2, "e2 e1 e3", "e1 e2"},
	}
	// Every pair of severities, where the issue held stays unless the second is more severe.
	letters := "fewih"
	for held := range letters {
		for second := range letters {
			first, next := string(letters[held])+"1", string(letters[second])+"2"
			keep := first
			if second < held {
				keep = next
			}
			rows = append(rows, row{1, first + " " + next, keep})
		}
	}
	for _, row := range rows {
		arriving := named(row.arrive)
		seen := collected(diagnostic.NoLimit, arriving...)
		for name, enter := range entries() {
			c := diagnostic.NewCollector(row.limit)
			enter(c, arriving)
			res, where := c.Result(), fmt.Sprintf("%s of %q under limit %d", name, row.arrive, row.limit)
			assert.Equal(t, row.keep, storedNames(res), where)
			assert.Equal(t, len(arriving)-res.Len(), res.DroppedCount(), where)
			assert.Equal(t, res.DroppedCount() > 0, res.LimitReached(), where)
			assert.Equal(t, seen.SeverityCounts(), res.SeverityCounts(), where)
			assert.Equal(t, codeCounts(seen), codeCounts(res), where)
		}
	}
}

func TestCollector_PanicsOnTheZeroIssue(t *testing.T) {
	t.Parallel()
	toZero := func(diagnostic.Issue) diagnostic.Issue { return diagnostic.Issue{} }
	res := collected(diagnostic.NoLimit, named("e1")...)
	for entry, enter := range map[string]func(c *diagnostic.Collector){
		"Collect":    func(c *diagnostic.Collector) { c.Collect(diagnostic.Issue{}) },
		"CollectAll": func(c *diagnostic.Collector) { c.CollectAll(append(named("e1"), diagnostic.Issue{})) },
		"MergeFunc":  func(c *diagnostic.Collector) { c.MergeFunc(res, toZero) },
		"MergeRetag": func(c *diagnostic.Collector) { c.MergeRetag(res, sameSeverity, toZero) },
	} {
		c := diagnostic.NewCollector(diagnostic.NoLimit)
		assert.PanicsWithValue(t, "diagnostic.Collector."+entry+": zero-value Issue", func() { enter(c) })
		assert.Zero(t, c.Result().Len(), "%s stores nothing first", entry)
	}
}

func TestCollector_CountsTheFailuresItSaw(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		arrive string
		want   int
	}{{"", 0}, {"w1 i1 h1", 0}, {"e1", 1}, {"f1", 1}, {"w1 e1 f1 e2", 3}} {
		for _, limit := range []int{diagnostic.NoLimit, 1} {
			c := diagnostic.NewCollector(limit)
			c.CollectAll(named(row.arrive))
			assert.Equal(t, row.want, c.ErrorCount(), "%q under limit %d", row.arrive, limit)
			assert.Equal(t, row.want > 0, c.HasErrors(), "%q under limit %d", row.arrive, limit)
			assert.Equal(t, row.want > 0, c.Err() != nil, "%q under limit %d", row.arrive, limit)
		}
	}
}

// What a merged result dropped is counted, is never stored, and marks the merge truncated.
func TestCollector_MergeAddsTheDropsOfEachResult(t *testing.T) {
	t.Parallel()
	res := collected(1,
		build(diagnostic.Error, schema.E_SYNTAX, "kept"),
		build(diagnostic.Error, schema.E_UNKNOWN_TYPE, "dropped"),
		build(diagnostic.Warning, snapshot.W_SNAPSHOT_UNRESOLVED_REQUIRED, "dropped"))
	for name, merge := range map[string]func(c *diagnostic.Collector){
		"Merge":      func(c *diagnostic.Collector) { c.Merge(res) },
		"MergeFunc":  func(c *diagnostic.Collector) { c.MergeFunc(res, sameIssue) },
		"MergeRetag": func(c *diagnostic.Collector) { c.MergeRetag(res, sameSeverity, sameIssue) },
	} {
		c := diagnostic.NewCollector(diagnostic.NoLimit)
		c.Collect(build(diagnostic.Error, schema.E_SYNTAX, "own"))
		merge(c)
		merge(c)
		c.Merge(diagnostic.Result{}) // which dropped nothing
		got := c.Result()
		assert.Equal(t, "kept kept own", storedNames(got), name)
		assert.True(t, got.LimitReached(), name)
		assert.Equal(t, 4, got.DroppedCount(), name)
		assert.Equal(t, diagnostic.SeverityCounts{Errors: 5, Warnings: 2}, got.SeverityCounts(), name)
		assert.Equal(t, map[diagnostic.Severity]map[diagnostic.Code]int{
			diagnostic.Error:   {schema.E_SYNTAX: 3, schema.E_UNKNOWN_TYPE: 2},
			diagnostic.Warning: {snapshot.W_SNAPSHOT_UNRESOLVED_REQUIRED: 2},
		}, codeCounts(got), name)
	}
}

// fn runs outside the collector's lock, so it may use the collector.
func TestCollector_MergeFuncStoresWhatFnBuilds(t *testing.T) {
	t.Parallel()
	c := diagnostic.NewCollector(diagnostic.NoLimit)
	c.MergeFunc(collected(2, named("e1 e2 e3")...), func(issue diagnostic.Issue) diagnostic.Issue {
		return diagnostic.FromIssue(issue).WithDetail(diagnostic.DetailKeyInstanceIndex, strconv.Itoa(c.Result().Len())).Build()
	})
	res := c.Result()
	assert.Equal(t, "e1 e2", storedNames(res))
	assert.Equal(t, 1, res.DroppedCount())
	assert.Equal(t, diagnostic.SeverityCounts{Errors: 3}, res.SeverityCounts())
	for issue := range res.Issues() {
		assert.Equal(t, details(diagnostic.DetailKeyInstanceIndex, "0"), issue.Details(), issue.Message())
	}
}

func TestCollector_MergeFuncPanicsWhenFnChangesTheSeverityOrCode(t *testing.T) {
	t.Parallel()
	res := collected(diagnostic.NoLimit, build(diagnostic.Error, schema.E_SYNTAX, "m"))
	for _, row := range []struct {
		built diagnostic.Issue
		want  string
	}{
		{build(diagnostic.Warning, schema.E_SYNTAX, "m"), "error E_SYNTAX -> warning E_SYNTAX"},
		{build(diagnostic.Error, instance.E_TYPE_MISMATCH, "m"), "error E_SYNTAX -> error E_TYPE_MISMATCH"},
	} {
		assert.PanicsWithValue(t,
			"diagnostic.Collector.MergeFunc: fn changed an issue's severity or code ("+row.want+"); rebuild with FromIssue",
			func() {
				diagnostic.NewCollector(diagnostic.NoLimit).MergeFunc(res, func(diagnostic.Issue) diagnostic.Issue { return row.built })
			})
	}
}

// retagTo rebuilds each issue at sev.
func retagTo(sev diagnostic.Severity) func(diagnostic.Issue) diagnostic.Issue {
	return func(issue diagnostic.Issue) diagnostic.Issue { return build(sev, issue.Code(), issue.Message()) }
}

func TestCollector_MergeRetagStoresAndCountsAtTheDeclaredSeverity(t *testing.T) {
	t.Parallel()
	for sev, counts := range map[diagnostic.Severity]diagnostic.SeverityCounts{
		diagnostic.Fatal:   {Fatal: 3},
		diagnostic.Error:   {Errors: 3},
		diagnostic.Warning: {Warnings: 3},
		diagnostic.Info:    {Info: 3},
		diagnostic.Hint:    {Hints: 3},
	} {
		// The source holds two of the three errors it saw.
		c := diagnostic.NewCollector(diagnostic.NoLimit)
		c.MergeRetag(collected(2, named("e1 e2 e3")...),
			func(diagnostic.Severity, diagnostic.Code) (diagnostic.Severity, bool) { return sev, true }, retagTo(sev))
		res := c.Result()
		assert.Equal(t, []string{"e1", "e2"}, messages(res.BySeverity(sev)), "%s", sev)
		assert.Equal(t, 2, res.Len(), "%s", sev)
		assert.Equal(t, 1, res.DroppedCount(), "%s", sev)
		assert.Equal(t, counts, res.SeverityCounts(), "%s", sev)
		assert.Equal(t, map[diagnostic.Severity]map[diagnostic.Code]int{sev: {diagnostic.E_INTERNAL: 3}}, codeCounts(res), "%s", sev)
	}
}

// A merge that leaves out every issue its source dropped is not truncated.
func TestCollector_MergeRetagJudgesEachSeverityAndCodeAlone(t *testing.T) {
	t.Parallel()
	type pair struct {
		sev  diagnostic.Severity
		code diagnostic.Code
	}
	res := collected(2,
		build(diagnostic.Fatal, diagnostic.E_INTERNAL, "fatal"),
		build(diagnostic.Error, schema.E_SYNTAX, "kept"),
		build(diagnostic.Error, schema.E_SYNTAX, "dropped"),
		build(diagnostic.Warning, schema.E_SYNTAX, "dropped"),
		build(diagnostic.Error, instance.E_TYPE_MISMATCH, "dropped"),
	)
	for _, row := range []struct {
		name    string
		to      map[pair]diagnostic.Severity
		stored  string
		dropped int
		codes   map[diagnostic.Severity]map[diagnostic.Code]int
	}{
		{
			"one code at two severities",
			map[pair]diagnostic.Severity{{diagnostic.Error, schema.E_SYNTAX}: diagnostic.Warning, {diagnostic.Warning, schema.E_SYNTAX}: diagnostic.Hint},
			"kept", 2,
			map[diagnostic.Severity]map[diagnostic.Code]int{diagnostic.Warning: {schema.E_SYNTAX: 2}, diagnostic.Hint: {schema.E_SYNTAX: 1}},
		},
		{
			"two codes at one severity",
			map[pair]diagnostic.Severity{{diagnostic.Fatal, diagnostic.E_INTERNAL}: diagnostic.Error, {diagnostic.Error, instance.E_TYPE_MISMATCH}: diagnostic.Error},
			"fatal", 1,
			map[diagnostic.Severity]map[diagnostic.Code]int{diagnostic.Error: {diagnostic.E_INTERNAL: 1, instance.E_TYPE_MISMATCH: 1}},
		},
		{
			"no code the source dropped",
			map[pair]diagnostic.Severity{{diagnostic.Fatal, diagnostic.E_INTERNAL}: diagnostic.Fatal},
			"fatal", 0,
			map[diagnostic.Severity]map[diagnostic.Code]int{diagnostic.Fatal: {diagnostic.E_INTERNAL: 1}},
		},
		{"nothing", nil, "", 0, map[diagnostic.Severity]map[diagnostic.Code]int{}},
	} {
		c := diagnostic.NewCollector(diagnostic.NoLimit)
		// A pair left out needs no severity: retag answers 0 for it.
		c.MergeRetag(res,
			func(sev diagnostic.Severity, code diagnostic.Code) (diagnostic.Severity, bool) {
				to, keep := row.to[pair{sev, code}]
				return to, keep
			},
			func(issue diagnostic.Issue) diagnostic.Issue {
				_ = c.Result() // fn may use the collector
				return retagTo(row.to[pair{issue.Severity(), issue.Code()}])(issue)
			})
		got := c.Result()
		assert.Equal(t, row.stored, storedNames(got), row.name)
		assert.Equal(t, row.dropped, got.DroppedCount(), row.name)
		assert.Equal(t, row.dropped > 0, got.LimitReached(), row.name)
		assert.Equal(t, row.codes, codeCounts(got), row.name)
	}
}

func TestCollector_MergeRetagAsksOnceForEachSeverityAndCodeInOrder(t *testing.T) {
	t.Parallel()
	var mixed []diagnostic.Issue
	for _, code := range []diagnostic.Code{schema.E_SYNTAX, instance.E_TYPE_MISMATCH, diagnostic.E_INTERNAL, schema.E_UNKNOWN_TYPE} {
		for _, sev := range []diagnostic.Severity{diagnostic.Warning, diagnostic.Error, diagnostic.Warning} {
			mixed = append(mixed, build(sev, code, "m"))
		}
	}
	var asked []string
	diagnostic.NewCollector(diagnostic.NoLimit).MergeRetag(collected(1, mixed...),
		func(sev diagnostic.Severity, code diagnostic.Code) (diagnostic.Severity, bool) {
			asked = append(asked, sev.String()+" "+code.String())
			return sev, true
		}, sameIssue)
	assert.Equal(t, []string{
		"error E_INTERNAL", "error E_SYNTAX", "error E_TYPE_MISMATCH", "error E_UNKNOWN_TYPE",
		"warning E_INTERNAL", "warning E_SYNTAX", "warning E_TYPE_MISMATCH", "warning E_UNKNOWN_TYPE",
	}, asked)
}

func TestCollector_MergeRetagPanics(t *testing.T) {
	t.Parallel()
	// The source stores its E_INTERNAL error and only counts the E_SYNTAX one.
	res := collected(1, build(diagnostic.Error, diagnostic.E_INTERNAL, "m"), build(diagnostic.Error, schema.E_SYNTAX, "m"))
	to := func(sev diagnostic.Severity) func(diagnostic.Severity, diagnostic.Code) (diagnostic.Severity, bool) {
		return func(diagnostic.Severity, diagnostic.Code) (diagnostic.Severity, bool) { return sev, true }
	}
	for _, row := range []struct {
		name  string
		retag func(diagnostic.Severity, diagnostic.Code) (diagnostic.Severity, bool)
		fn    func(diagnostic.Issue) diagnostic.Issue
		want  string
	}{
		{"the zero severity", to(0), sameIssue, "retag declared invalid severity 0 for error E_INTERNAL"},
		{"a severity past Hint", to(diagnostic.Hint + 1), sameIssue, "retag declared invalid severity 6 for error E_INTERNAL"},
		{"an invalid severity for a code the source only counted", func(sev diagnostic.Severity, code diagnostic.Code) (diagnostic.Severity, bool) {
			if code == schema.E_SYNTAX {
				return 0, true
			}
			return sev, true
		}, sameIssue, "retag declared invalid severity 0 for error E_SYNTAX"},
		{"fn keeps the old severity", to(diagnostic.Warning), sameIssue, "fn built error E_INTERNAL where retag declared warning E_INTERNAL"},
		{"fn changes the code", sameSeverity, func(diagnostic.Issue) diagnostic.Issue { return build(diagnostic.Error, schema.E_SYNTAX, "m") }, "fn built error E_SYNTAX where retag declared error E_INTERNAL"},
	} {
		assert.PanicsWithValue(t, "diagnostic.Collector.MergeRetag: "+row.want, func() {
			diagnostic.NewCollector(diagnostic.NoLimit).MergeRetag(res, row.retag, row.fn)
		}, row.name)
	}
}

func TestCollector_AResultAndAnErrorAreSnapshots(t *testing.T) {
	t.Parallel()
	c := diagnostic.NewCollector(diagnostic.NoLimit)
	c.Collect(build(diagnostic.Error, schema.E_SYNTAX, "first"))
	res, err := c.Result(), c.Err()
	assert.Equal(t, res, c.Result())

	c.Collect(build(diagnostic.Error, schema.E_UNKNOWN_TYPE, "second"))
	c.Collect(build(diagnostic.Error, schema.E_SYNTAX, "third"))
	for _, early := range []diagnostic.Result{res, failure(t, err)} {
		assert.Equal(t, "first", storedNames(early))
		assert.Equal(t, map[diagnostic.Severity]map[diagnostic.Code]int{diagnostic.Error: {schema.E_SYNTAX: 1}}, codeCounts(early))
	}
	assert.Equal(t, "first third second", storedNames(c.Result()))
	assert.Equal(t, map[diagnostic.Severity]map[diagnostic.Code]int{diagnostic.Error: {schema.E_SYNTAX: 2, schema.E_UNKNOWN_TYPE: 1}}, codeCounts(c.Result()))
}

// rankedIssue returns an issue whose every field holds its higher value, but for the one named lowered.
func rankedIssue(hasSpan bool, lowered string) diagnostic.Issue {
	pick := func(field string) string {
		if field == lowered {
			return "a"
		}
		return "b"
	}
	line := func(field string) int {
		if field == lowered {
			return 1
		}
		return 2
	}
	severity, code := diagnostic.Warning, schema.E_UNKNOWN_TYPE
	if lowered == "severity" {
		severity = diagnostic.Error
	}
	if lowered == "code" {
		code = schema.E_SYNTAX
	}
	b := diagnostic.NewIssue(severity, code, pick("message")).
		WithHint(pick("hint")).
		WithPath(pick("source name"), pick("path")).
		WithDetail(pick("detail key"), pick("detail value")).
		WithRelated(diagnostic.RelatedInfo{
			Span:       spanAt(line("related span"), 1),
			SourceName: pick("related source name"),
			Path:       pick("related path"),
			Message:    pick("related message"),
		})
	if hasSpan {
		b.WithSpan(spanAt(line("span"), 1))
	}
	if lowered != "detail count" {
		b.WithDetail("z", pick("second detail"))
	}
	if lowered != "related count" {
		b.WithRelated(diagnostic.RelatedInfo{Message: pick("second related")})
	}
	return b.Build()
}

// Each issue sorts before the next by one field, and after it by every field that ranks lower.
func TestCollector_AResultRanksEveryFieldOfAnIssue(t *testing.T) {
	t.Parallel()
	last := []string{
		"detail key", "detail value", "detail count", "second detail",
		"related span", "related source name", "related path", "related message", "related count", "second related", "no field",
	}
	var ordered []diagnostic.Issue
	for _, field := range append([]string{"span", "code", "severity", "message", "hint", "source name", "path"}, last...) {
		ordered = append(ordered, rankedIssue(true, field))
	}
	for _, field := range append([]string{"source name", "path", "code", "severity", "message", "hint"}, last...) {
		ordered = append(ordered, rankedIssue(false, field))
	}
	for i, a := range ordered {
		for j, b := range ordered[i+1:] {
			want := []diagnostic.Issue{a, b}
			assert.Equal(t, want, slices.Collect(collected(diagnostic.NoLimit, a, b).Issues()), "issues %d and %d", i, i+1+j)
			assert.Equal(t, want, slices.Collect(collected(diagnostic.NoLimit, b, a).Issues()), "issues %d and %d, reversed", i, i+1+j)
		}
	}
}

func TestCollector_ConcurrentUse(t *testing.T) {
	t.Parallel()
	c := diagnostic.NewCollector(diagnostic.NoLimit)
	var all []diagnostic.Issue
	var wg sync.WaitGroup
	for name, enter := range entries() {
		var own []diagnostic.Issue
		for i := range 50 {
			own = append(own, build(diagnostic.Error, diagnostic.E_INTERNAL, fmt.Sprintf("%s %d", name, i)))
		}
		all = append(all, own...)
		wg.Go(func() {
			for chunk := range slices.Chunk(own, 5) {
				enter(c, chunk)
			}
		})
		wg.Go(func() {
			for range 20 {
				_, _, _, _ = c.Result(), c.Err(), c.ErrorCount(), c.HasErrors()
			}
		})
	}
	wg.Wait()
	assert.Equal(t, messages(collected(diagnostic.NoLimit, all...).Issues()), messages(c.Result().Issues()))
}

func TestCollector_ErrIsNilWithoutAFailure(t *testing.T) {
	t.Parallel()
	require.NoError(t, diagnostic.NewCollector(diagnostic.NoLimit).Err())
	c := diagnostic.NewCollector(diagnostic.NoLimit)
	c.CollectAll(named("w1 i1 h1"))
	require.NoError(t, c.Err())
}

func TestCollector_ErrHoldsTheFailuresAlone(t *testing.T) {
	t.Parallel()
	// The collector stores three of the four failures and neither warning.
	c := diagnostic.NewCollector(3)
	c.Collect(build(diagnostic.Warning, snapshot.W_SNAPSHOT_UNRESOLVED_REQUIRED, "w1"))
	c.Collect(build(diagnostic.Warning, schema.E_SYNTAX, "w2"))
	c.Collect(build(diagnostic.Error, schema.E_SYNTAX, "e1"))
	c.Collect(build(diagnostic.Fatal, diagnostic.E_INTERNAL, "f1"))
	c.Collect(build(diagnostic.Error, schema.E_SYNTAX, "e2"))
	c.Collect(build(diagnostic.Error, schema.E_UNKNOWN_TYPE, "e3"))
	require.Equal(t, 3, c.Result().DroppedCount())

	res := failure(t, c.Err())
	assert.Equal(t, "f1 e1 e2", storedNames(res))
	assert.True(t, res.LimitReached())
	assert.Equal(t, 1, res.DroppedCount())
	assert.Equal(t, diagnostic.SeverityCounts{Fatal: 1, Errors: 3}, res.SeverityCounts())
	assert.Equal(t, map[diagnostic.Severity]map[diagnostic.Code]int{
		diagnostic.Fatal: {diagnostic.E_INTERNAL: 1},
		diagnostic.Error: {schema.E_SYNTAX: 2, schema.E_UNKNOWN_TYPE: 1},
	}, codeCounts(res))

	// A collector that dropped only warnings, and one that stores a warning beside the failure.
	for _, limit := range []int{1, 2} {
		c := diagnostic.NewCollector(limit)
		c.CollectAll(named("w1 e1 w2"))
		res := failure(t, c.Err())
		assert.Equal(t, "e1", storedNames(res), "limit %d", limit)
		assert.False(t, res.LimitReached(), "limit %d", limit)
		assert.Zero(t, res.DroppedCount(), "limit %d", limit)
	}
}

func TestCollector_AnErrorMergesInArrivalOrder(t *testing.T) {
	t.Parallel()
	c := diagnostic.NewCollector(diagnostic.NoLimit)
	c.CollectAll(named("e2 e1"))
	into := diagnostic.NewCollector(1)
	into.Merge(failure(t, c.Err()))
	assert.Equal(t, "e2", storedNames(into.Result()))
}

func TestRouteWarnings_SendsWhatIsBelowAFailureInArrivalOrder(t *testing.T) {
	t.Parallel()
	const arrive = "w3 e2 i1 w1 f1 h1 w2 e1"
	for name, enter := range entries() {
		c := diagnostic.NewCollector(diagnostic.NoLimit)
		var got []string
		c.RouteWarnings(func(issue diagnostic.Issue) {
			// The route runs outside the collector's lock, so it may read the collector.
			got = append(got, fmt.Sprintf("%s after %d", issue.Message(), c.Result().Len()))
		})
		enter(c, named(arrive))
		want := []string{"w3 after 0", "i1 after 1", "w1 after 1", "h1 after 2", "w2 after 2"}
		if strings.HasPrefix(name, "Merge") && name != "Merge of each issue alone" {
			// A merge stores its failures first.
			want = []string{"w3 after 3", "i1 after 3", "w1 after 3", "h1 after 3", "w2 after 3"}
		}
		assert.Equal(t, want, got, name)

		res := c.Result()
		assert.Equal(t, "f1 e1 e2", storedNames(res), name)
		assert.Zero(t, res.DroppedCount(), name)
		assert.Equal(t, diagnostic.SeverityCounts{Fatal: 1, Errors: 2}, res.SeverityCounts(), name)
		assert.Equal(t, map[diagnostic.Severity]map[diagnostic.Code]int{
			diagnostic.Fatal: {diagnostic.E_INTERNAL: 1}, diagnostic.Error: {diagnostic.E_INTERNAL: 2},
		}, codeCounts(res), name)
	}
}

func TestRouteWarnings_NilDiscards(t *testing.T) {
	t.Parallel()
	for name, enter := range entries() {
		c := diagnostic.NewCollector(diagnostic.NoLimit)
		c.RouteWarnings(nil)
		enter(c, named("w1 i1 h1"))
		assert.Equal(t, diagnostic.SeverityCounts{}, c.Result().SeverityCounts(), name)
		assert.Zero(t, c.Result().Len(), name)
	}
}

func TestRouteWarnings_LeavesTheLimitToTheFailures(t *testing.T) {
	t.Parallel()
	c := diagnostic.NewCollector(1)
	routed := 0
	c.RouteWarnings(func(diagnostic.Issue) { routed++ })
	c.CollectAll(named("w1 w2 w3 e1 e2"))
	assert.Equal(t, 3, routed)
	assert.Equal(t, "e1", storedNames(c.Result()))
	assert.Equal(t, 1, c.Result().DroppedCount())
}

func TestRouteWarnings_AMergeOfADroppedWarningPanics(t *testing.T) {
	t.Parallel()
	toWarning := func(diagnostic.Severity, diagnostic.Code) (diagnostic.Severity, bool) {
		return diagnostic.Warning, true
	}
	for _, row := range []struct {
		entry string
		merge func(c *diagnostic.Collector)
	}{
		{"Merge", func(c *diagnostic.Collector) { c.Merge(collected(2, named("w1 e1 w2")...)) }},
		{"Merge", func(c *diagnostic.Collector) { c.Merge(collected(1, named("i1 i2")...)) }},
		{"Merge", func(c *diagnostic.Collector) { c.Merge(collected(1, named("h1 h2")...)) }},
		{"MergeFunc", func(c *diagnostic.Collector) { c.MergeFunc(collected(2, named("w1 e1 w2")...), sameIssue) }},
		{"MergeRetag", func(c *diagnostic.Collector) {
			c.MergeRetag(collected(1, named("e1 e2")...), toWarning, retagTo(diagnostic.Warning))
		}},
	} {
		c := diagnostic.NewCollector(diagnostic.NoLimit)
		c.RouteWarnings(nil)
		assert.PanicsWithValue(t, "diagnostic.Collector."+row.entry+": a routed merge was given a result that saw 2 issues below "+
			"failure severity and holds 1; only the collector a warning reaches last may cap it", func() { row.merge(c) })
		assert.Zero(t, c.Result().Len(), "%s stores nothing first", row.entry)
	}
}

func TestRouteWarnings_AMergeKeepsTheDropsOfTheFailures(t *testing.T) {
	t.Parallel()
	failures := collected(1, build(diagnostic.Error, schema.E_SYNTAX, "e1"), build(diagnostic.Error, schema.E_UNKNOWN_TYPE, "e2"))
	withWarning := diagnostic.NewCollector(diagnostic.NoLimit)
	withWarning.Merge(failures)
	withWarning.CollectAll(named("w1"))
	for name, row := range map[string]struct {
		res    diagnostic.Result
		routed int
	}{"failures alone": {failures, 0}, "a warning beside them": {withWarning.Result(), 1}} {
		c := diagnostic.NewCollector(diagnostic.NoLimit)
		routed := 0
		c.RouteWarnings(func(diagnostic.Issue) { routed++ })
		c.Merge(row.res)
		res := c.Result()
		assert.Equal(t, row.routed, routed, name)
		assert.Equal(t, "e1", storedNames(res), name)
		assert.Equal(t, 1, res.DroppedCount(), name)
		assert.Equal(t, map[diagnostic.Severity]map[diagnostic.Code]int{diagnostic.Error: {schema.E_SYNTAX: 1, schema.E_UNKNOWN_TYPE: 1}}, codeCounts(res), name)
	}
}
