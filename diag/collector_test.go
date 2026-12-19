package diag_test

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

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

// named builds one issue for each word of names. A word's first letter is its severity's.
func named(names string) []diag.Issue {
	letters := map[byte]diag.Severity{'f': diag.Fatal, 'e': diag.Error, 'w': diag.Warning, 'i': diag.Info, 'h': diag.Hint}
	var out []diag.Issue
	for name := range strings.FieldsSeq(names) {
		out = append(out, build(letters[name[0]], diag.E_INTERNAL, name))
	}
	return out
}

func storedNames(res diag.Result) string { return strings.Join(messages(res.Issues()), " ") }

// entries holds each way a collector takes in issues, in the order given.
func entries() map[string]func(c *diag.Collector, issues []diag.Issue) {
	whole := func(issues []diag.Issue) diag.Result { return collected(diag.NoLimit, issues...) }
	return map[string]func(c *diag.Collector, issues []diag.Issue){
		"Collect": func(c *diag.Collector, issues []diag.Issue) {
			for _, issue := range issues {
				c.Collect(issue)
			}
		},
		"CollectAll": (*diag.Collector).CollectAll,
		"Merge":      func(c *diag.Collector, issues []diag.Issue) { c.Merge(whole(issues)) },
		"Merge of each issue alone": func(c *diag.Collector, issues []diag.Issue) {
			for _, issue := range issues {
				c.Merge(collected(diag.NoLimit, issue))
			}
		},
		"Merge of a merged result": func(c *diag.Collector, issues []diag.Issue) {
			relay := diag.NewCollector(diag.NoLimit)
			relay.Merge(whole(issues))
			c.Merge(relay.Result())
		},
		"MergeFunc":  func(c *diag.Collector, issues []diag.Issue) { c.MergeFunc(whole(issues), sameIssue) },
		"MergeRetag": func(c *diag.Collector, issues []diag.Issue) { c.MergeRetag(whole(issues), sameSeverity, sameIssue) },
	}
}

func codeCounts(res diag.Result) map[diag.Severity]map[diag.Code]int {
	out := make(map[diag.Severity]map[diag.Code]int)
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
		assert.PanicsWithValue(t, fmt.Sprintf("diag.NewCollector: negative limit %d", limit), func() { diag.NewCollector(limit) })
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
		{diag.NoLimit, "w1 e1 w2", "e1 w1 w2"},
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
		seen := collected(diag.NoLimit, arriving...)
		for name, enter := range entries() {
			c := diag.NewCollector(row.limit)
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
	toZero := func(diag.Issue) diag.Issue { return diag.Issue{} }
	res := collected(diag.NoLimit, named("e1")...)
	for entry, enter := range map[string]func(c *diag.Collector){
		"Collect":    func(c *diag.Collector) { c.Collect(diag.Issue{}) },
		"CollectAll": func(c *diag.Collector) { c.CollectAll(append(named("e1"), diag.Issue{})) },
		"MergeFunc":  func(c *diag.Collector) { c.MergeFunc(res, toZero) },
		"MergeRetag": func(c *diag.Collector) { c.MergeRetag(res, sameSeverity, toZero) },
	} {
		c := diag.NewCollector(diag.NoLimit)
		assert.PanicsWithValue(t, "diag.Collector."+entry+": zero-value Issue", func() { enter(c) })
		assert.Zero(t, c.Result().Len(), "%s stores nothing first", entry)
	}
}

func TestCollector_CountsTheFailuresItSaw(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		arrive string
		want   int
	}{{"", 0}, {"w1 i1 h1", 0}, {"e1", 1}, {"f1", 1}, {"w1 e1 f1 e2", 3}} {
		for _, limit := range []int{diag.NoLimit, 1} {
			c := diag.NewCollector(limit)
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
		build(diag.Error, schema.E_SYNTAX, "kept"),
		build(diag.Error, schema.E_UNKNOWN_TYPE, "dropped"),
		build(diag.Warning, snapshot.W_SNAPSHOT_UNRESOLVED_REQUIRED, "dropped"))
	for name, merge := range map[string]func(c *diag.Collector){
		"Merge":      func(c *diag.Collector) { c.Merge(res) },
		"MergeFunc":  func(c *diag.Collector) { c.MergeFunc(res, sameIssue) },
		"MergeRetag": func(c *diag.Collector) { c.MergeRetag(res, sameSeverity, sameIssue) },
	} {
		c := diag.NewCollector(diag.NoLimit)
		c.Collect(build(diag.Error, schema.E_SYNTAX, "own"))
		merge(c)
		merge(c)
		c.Merge(diag.Result{}) // which dropped nothing
		got := c.Result()
		assert.Equal(t, "kept kept own", storedNames(got), name)
		assert.True(t, got.LimitReached(), name)
		assert.Equal(t, 4, got.DroppedCount(), name)
		assert.Equal(t, diag.SeverityCounts{Errors: 5, Warnings: 2}, got.SeverityCounts(), name)
		assert.Equal(t, map[diag.Severity]map[diag.Code]int{
			diag.Error:   {schema.E_SYNTAX: 3, schema.E_UNKNOWN_TYPE: 2},
			diag.Warning: {snapshot.W_SNAPSHOT_UNRESOLVED_REQUIRED: 2},
		}, codeCounts(got), name)
	}
}

// fn runs outside the collector's lock, so it may use the collector.
func TestCollector_MergeFuncStoresWhatFnBuilds(t *testing.T) {
	t.Parallel()
	c := diag.NewCollector(diag.NoLimit)
	c.MergeFunc(collected(2, named("e1 e2 e3")...), func(issue diag.Issue) diag.Issue {
		return diag.FromIssue(issue).WithDetail(diag.DetailKeyInstanceIndex, strconv.Itoa(c.Result().Len())).Build()
	})
	res := c.Result()
	assert.Equal(t, "e1 e2", storedNames(res))
	assert.Equal(t, 1, res.DroppedCount())
	assert.Equal(t, diag.SeverityCounts{Errors: 3}, res.SeverityCounts())
	for issue := range res.Issues() {
		assert.Equal(t, details(diag.DetailKeyInstanceIndex, "0"), issue.Details(), issue.Message())
	}
}

func TestCollector_MergeFuncPanicsWhenFnChangesTheSeverityOrCode(t *testing.T) {
	t.Parallel()
	res := collected(diag.NoLimit, build(diag.Error, schema.E_SYNTAX, "m"))
	for _, row := range []struct {
		built diag.Issue
		want  string
	}{
		{build(diag.Warning, schema.E_SYNTAX, "m"), "error E_SYNTAX -> warning E_SYNTAX"},
		{build(diag.Error, instance.E_TYPE_MISMATCH, "m"), "error E_SYNTAX -> error E_TYPE_MISMATCH"},
	} {
		assert.PanicsWithValue(t,
			"diag.Collector.MergeFunc: fn changed an issue's severity or code ("+row.want+"); rebuild with FromIssue",
			func() {
				diag.NewCollector(diag.NoLimit).MergeFunc(res, func(diag.Issue) diag.Issue { return row.built })
			})
	}
}

// retagTo rebuilds each issue at sev.
func retagTo(sev diag.Severity) func(diag.Issue) diag.Issue {
	return func(issue diag.Issue) diag.Issue { return build(sev, issue.Code(), issue.Message()) }
}

func TestCollector_MergeRetagStoresAndCountsAtTheDeclaredSeverity(t *testing.T) {
	t.Parallel()
	for sev, counts := range map[diag.Severity]diag.SeverityCounts{
		diag.Fatal:   {Fatal: 3},
		diag.Error:   {Errors: 3},
		diag.Warning: {Warnings: 3},
		diag.Info:    {Info: 3},
		diag.Hint:    {Hints: 3},
	} {
		// The source holds two of the three errors it saw.
		c := diag.NewCollector(diag.NoLimit)
		c.MergeRetag(collected(2, named("e1 e2 e3")...),
			func(diag.Severity, diag.Code) (diag.Severity, bool) { return sev, true }, retagTo(sev))
		res := c.Result()
		assert.Equal(t, []string{"e1", "e2"}, messages(res.BySeverity(sev)), "%s", sev)
		assert.Equal(t, 2, res.Len(), "%s", sev)
		assert.Equal(t, 1, res.DroppedCount(), "%s", sev)
		assert.Equal(t, counts, res.SeverityCounts(), "%s", sev)
		assert.Equal(t, map[diag.Severity]map[diag.Code]int{sev: {diag.E_INTERNAL: 3}}, codeCounts(res), "%s", sev)
	}
}

// A merge that leaves out every issue its source dropped is not truncated.
func TestCollector_MergeRetagJudgesEachSeverityAndCodeAlone(t *testing.T) {
	t.Parallel()
	type pair struct {
		sev  diag.Severity
		code diag.Code
	}
	res := collected(2,
		build(diag.Fatal, diag.E_INTERNAL, "fatal"),
		build(diag.Error, schema.E_SYNTAX, "kept"),
		build(diag.Error, schema.E_SYNTAX, "dropped"),
		build(diag.Warning, schema.E_SYNTAX, "dropped"),
		build(diag.Error, instance.E_TYPE_MISMATCH, "dropped"),
	)
	for _, row := range []struct {
		name    string
		to      map[pair]diag.Severity
		stored  string
		dropped int
		codes   map[diag.Severity]map[diag.Code]int
	}{
		{
			"one code at two severities",
			map[pair]diag.Severity{{diag.Error, schema.E_SYNTAX}: diag.Warning, {diag.Warning, schema.E_SYNTAX}: diag.Hint},
			"kept", 2,
			map[diag.Severity]map[diag.Code]int{diag.Warning: {schema.E_SYNTAX: 2}, diag.Hint: {schema.E_SYNTAX: 1}},
		},
		{
			"two codes at one severity",
			map[pair]diag.Severity{{diag.Fatal, diag.E_INTERNAL}: diag.Error, {diag.Error, instance.E_TYPE_MISMATCH}: diag.Error},
			"fatal", 1,
			map[diag.Severity]map[diag.Code]int{diag.Error: {diag.E_INTERNAL: 1, instance.E_TYPE_MISMATCH: 1}},
		},
		{
			"no code the source dropped",
			map[pair]diag.Severity{{diag.Fatal, diag.E_INTERNAL}: diag.Fatal},
			"fatal", 0,
			map[diag.Severity]map[diag.Code]int{diag.Fatal: {diag.E_INTERNAL: 1}},
		},
		{"nothing", nil, "", 0, map[diag.Severity]map[diag.Code]int{}},
	} {
		c := diag.NewCollector(diag.NoLimit)
		// A pair left out needs no severity: retag answers 0 for it.
		c.MergeRetag(res,
			func(sev diag.Severity, code diag.Code) (diag.Severity, bool) {
				to, keep := row.to[pair{sev, code}]
				return to, keep
			},
			func(issue diag.Issue) diag.Issue {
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
	var mixed []diag.Issue
	for _, code := range []diag.Code{schema.E_SYNTAX, instance.E_TYPE_MISMATCH, diag.E_INTERNAL, schema.E_UNKNOWN_TYPE} {
		for _, sev := range []diag.Severity{diag.Warning, diag.Error, diag.Warning} {
			mixed = append(mixed, build(sev, code, "m"))
		}
	}
	var asked []string
	diag.NewCollector(diag.NoLimit).MergeRetag(collected(1, mixed...),
		func(sev diag.Severity, code diag.Code) (diag.Severity, bool) {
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
	res := collected(1, build(diag.Error, diag.E_INTERNAL, "m"), build(diag.Error, schema.E_SYNTAX, "m"))
	to := func(sev diag.Severity) func(diag.Severity, diag.Code) (diag.Severity, bool) {
		return func(diag.Severity, diag.Code) (diag.Severity, bool) { return sev, true }
	}
	for _, row := range []struct {
		name  string
		retag func(diag.Severity, diag.Code) (diag.Severity, bool)
		fn    func(diag.Issue) diag.Issue
		want  string
	}{
		{"the zero severity", to(0), sameIssue, "retag declared invalid severity 0 for error E_INTERNAL"},
		{"a severity past Hint", to(diag.Hint + 1), sameIssue, "retag declared invalid severity 6 for error E_INTERNAL"},
		{"an invalid severity for a code the source only counted", func(sev diag.Severity, code diag.Code) (diag.Severity, bool) {
			if code == schema.E_SYNTAX {
				return 0, true
			}
			return sev, true
		}, sameIssue, "retag declared invalid severity 0 for error E_SYNTAX"},
		{"fn keeps the old severity", to(diag.Warning), sameIssue, "fn built error E_INTERNAL where retag declared warning E_INTERNAL"},
		{"fn changes the code", sameSeverity, func(diag.Issue) diag.Issue { return build(diag.Error, schema.E_SYNTAX, "m") }, "fn built error E_SYNTAX where retag declared error E_INTERNAL"},
	} {
		assert.PanicsWithValue(t, "diag.Collector.MergeRetag: "+row.want, func() {
			diag.NewCollector(diag.NoLimit).MergeRetag(res, row.retag, row.fn)
		}, row.name)
	}
}

func TestCollector_AResultAndAnErrorAreSnapshots(t *testing.T) {
	t.Parallel()
	c := diag.NewCollector(diag.NoLimit)
	c.Collect(build(diag.Error, schema.E_SYNTAX, "first"))
	res, err := c.Result(), c.Err()
	assert.Equal(t, res, c.Result())

	c.Collect(build(diag.Error, schema.E_UNKNOWN_TYPE, "second"))
	c.Collect(build(diag.Error, schema.E_SYNTAX, "third"))
	for _, early := range []diag.Result{res, failure(t, err)} {
		assert.Equal(t, "first", storedNames(early))
		assert.Equal(t, map[diag.Severity]map[diag.Code]int{diag.Error: {schema.E_SYNTAX: 1}}, codeCounts(early))
	}
	assert.Equal(t, "first third second", storedNames(c.Result()))
	assert.Equal(t, map[diag.Severity]map[diag.Code]int{diag.Error: {schema.E_SYNTAX: 2, schema.E_UNKNOWN_TYPE: 1}}, codeCounts(c.Result()))
}

// rankedIssue returns an issue whose every field holds its higher value, but for the one named lowered.
func rankedIssue(hasSpan bool, lowered string) diag.Issue {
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
	severity, code := diag.Warning, schema.E_UNKNOWN_TYPE
	if lowered == "severity" {
		severity = diag.Error
	}
	if lowered == "code" {
		code = schema.E_SYNTAX
	}
	b := diag.NewIssue(severity, code, pick("message")).
		WithHint(pick("hint")).
		WithPath(pick("source name"), pick("path")).
		WithDetail(pick("detail key"), pick("detail value")).
		WithRelated(diag.RelatedInfo{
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
		b.WithRelated(diag.RelatedInfo{Message: pick("second related")})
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
	var ordered []diag.Issue
	for _, field := range append([]string{"span", "code", "severity", "message", "hint", "source name", "path"}, last...) {
		ordered = append(ordered, rankedIssue(true, field))
	}
	for _, field := range append([]string{"source name", "path", "code", "severity", "message", "hint"}, last...) {
		ordered = append(ordered, rankedIssue(false, field))
	}
	for i, a := range ordered {
		for j, b := range ordered[i+1:] {
			want := []diag.Issue{a, b}
			assert.Equal(t, want, slices.Collect(collected(diag.NoLimit, a, b).Issues()), "issues %d and %d", i, i+1+j)
			assert.Equal(t, want, slices.Collect(collected(diag.NoLimit, b, a).Issues()), "issues %d and %d, reversed", i, i+1+j)
		}
	}
}

func TestCollector_ConcurrentUse(t *testing.T) {
	t.Parallel()
	c := diag.NewCollector(diag.NoLimit)
	var all []diag.Issue
	var wg sync.WaitGroup
	for name, enter := range entries() {
		var own []diag.Issue
		for i := range 50 {
			own = append(own, build(diag.Error, diag.E_INTERNAL, fmt.Sprintf("%s %d", name, i)))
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
	assert.Equal(t, messages(collected(diag.NoLimit, all...).Issues()), messages(c.Result().Issues()))
}

func TestCollector_ErrIsNilWithoutAFailure(t *testing.T) {
	t.Parallel()
	require.NoError(t, diag.NewCollector(diag.NoLimit).Err())
	c := diag.NewCollector(diag.NoLimit)
	c.CollectAll(named("w1 i1 h1"))
	require.NoError(t, c.Err())
}

func TestCollector_ErrHoldsTheFailuresAlone(t *testing.T) {
	t.Parallel()
	// The collector stores three of the four failures and neither warning.
	c := diag.NewCollector(3)
	c.Collect(build(diag.Warning, snapshot.W_SNAPSHOT_UNRESOLVED_REQUIRED, "w1"))
	c.Collect(build(diag.Warning, schema.E_SYNTAX, "w2"))
	c.Collect(build(diag.Error, schema.E_SYNTAX, "e1"))
	c.Collect(build(diag.Fatal, diag.E_INTERNAL, "f1"))
	c.Collect(build(diag.Error, schema.E_SYNTAX, "e2"))
	c.Collect(build(diag.Error, schema.E_UNKNOWN_TYPE, "e3"))
	require.Equal(t, 3, c.Result().DroppedCount())

	res := failure(t, c.Err())
	assert.Equal(t, "f1 e1 e2", storedNames(res))
	assert.True(t, res.LimitReached())
	assert.Equal(t, 1, res.DroppedCount())
	assert.Equal(t, diag.SeverityCounts{Fatal: 1, Errors: 3}, res.SeverityCounts())
	assert.Equal(t, map[diag.Severity]map[diag.Code]int{
		diag.Fatal: {diag.E_INTERNAL: 1},
		diag.Error: {schema.E_SYNTAX: 2, schema.E_UNKNOWN_TYPE: 1},
	}, codeCounts(res))

	// A collector that dropped only warnings, and one that stores a warning beside the failure.
	for _, limit := range []int{1, 2} {
		c := diag.NewCollector(limit)
		c.CollectAll(named("w1 e1 w2"))
		res := failure(t, c.Err())
		assert.Equal(t, "e1", storedNames(res), "limit %d", limit)
		assert.False(t, res.LimitReached(), "limit %d", limit)
		assert.Zero(t, res.DroppedCount(), "limit %d", limit)
	}
}

func TestCollector_AnErrorMergesInArrivalOrder(t *testing.T) {
	t.Parallel()
	c := diag.NewCollector(diag.NoLimit)
	c.CollectAll(named("e2 e1"))
	into := diag.NewCollector(1)
	into.Merge(failure(t, c.Err()))
	assert.Equal(t, "e2", storedNames(into.Result()))
}

func TestRouteWarnings_SendsWhatIsBelowAFailureInArrivalOrder(t *testing.T) {
	t.Parallel()
	const arrive = "w3 e2 i1 w1 f1 h1 w2 e1"
	for name, enter := range entries() {
		c := diag.NewCollector(diag.NoLimit)
		var got []string
		c.RouteWarnings(func(issue diag.Issue) {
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
		assert.Equal(t, diag.SeverityCounts{Fatal: 1, Errors: 2}, res.SeverityCounts(), name)
		assert.Equal(t, map[diag.Severity]map[diag.Code]int{
			diag.Fatal: {diag.E_INTERNAL: 1}, diag.Error: {diag.E_INTERNAL: 2},
		}, codeCounts(res), name)
	}
}

func TestRouteWarnings_NilDiscards(t *testing.T) {
	t.Parallel()
	for name, enter := range entries() {
		c := diag.NewCollector(diag.NoLimit)
		c.RouteWarnings(nil)
		enter(c, named("w1 i1 h1"))
		assert.Equal(t, diag.SeverityCounts{}, c.Result().SeverityCounts(), name)
		assert.Zero(t, c.Result().Len(), name)
	}
}

func TestRouteWarnings_LeavesTheLimitToTheFailures(t *testing.T) {
	t.Parallel()
	c := diag.NewCollector(1)
	routed := 0
	c.RouteWarnings(func(diag.Issue) { routed++ })
	c.CollectAll(named("w1 w2 w3 e1 e2"))
	assert.Equal(t, 3, routed)
	assert.Equal(t, "e1", storedNames(c.Result()))
	assert.Equal(t, 1, c.Result().DroppedCount())
}

func TestRouteWarnings_AMergeOfADroppedWarningPanics(t *testing.T) {
	t.Parallel()
	toWarning := func(diag.Severity, diag.Code) (diag.Severity, bool) { return diag.Warning, true }
	for _, row := range []struct {
		entry string
		merge func(c *diag.Collector)
	}{
		{"Merge", func(c *diag.Collector) { c.Merge(collected(2, named("w1 e1 w2")...)) }},
		{"Merge", func(c *diag.Collector) { c.Merge(collected(1, named("i1 i2")...)) }},
		{"Merge", func(c *diag.Collector) { c.Merge(collected(1, named("h1 h2")...)) }},
		{"MergeFunc", func(c *diag.Collector) { c.MergeFunc(collected(2, named("w1 e1 w2")...), sameIssue) }},
		{"MergeRetag", func(c *diag.Collector) {
			c.MergeRetag(collected(1, named("e1 e2")...), toWarning, retagTo(diag.Warning))
		}},
	} {
		c := diag.NewCollector(diag.NoLimit)
		c.RouteWarnings(nil)
		assert.PanicsWithValue(t, "diag.Collector."+row.entry+": a routed merge was given a result that saw 2 issues below "+
			"failure severity and holds 1; only the collector a warning reaches last may cap it", func() { row.merge(c) })
		assert.Zero(t, c.Result().Len(), "%s stores nothing first", row.entry)
	}
}

func TestRouteWarnings_AMergeKeepsTheDropsOfTheFailures(t *testing.T) {
	t.Parallel()
	failures := collected(1, build(diag.Error, schema.E_SYNTAX, "e1"), build(diag.Error, schema.E_UNKNOWN_TYPE, "e2"))
	withWarning := diag.NewCollector(diag.NoLimit)
	withWarning.Merge(failures)
	withWarning.CollectAll(named("w1"))
	for name, row := range map[string]struct {
		res    diag.Result
		routed int
	}{"failures alone": {failures, 0}, "a warning beside them": {withWarning.Result(), 1}} {
		c := diag.NewCollector(diag.NoLimit)
		routed := 0
		c.RouteWarnings(func(diag.Issue) { routed++ })
		c.Merge(row.res)
		res := c.Result()
		assert.Equal(t, row.routed, routed, name)
		assert.Equal(t, "e1", storedNames(res), name)
		assert.Equal(t, 1, res.DroppedCount(), name)
		assert.Equal(t, map[diag.Severity]map[diag.Code]int{diag.Error: {schema.E_SYNTAX: 1, schema.E_UNKNOWN_TYPE: 1}}, codeCounts(res), name)
	}
}
