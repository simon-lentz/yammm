package diag

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestResult_TruncationNote(t *testing.T) {
	c := NewCollector(2)
	c.Collect(NewIssue(Error, E_SYNTAX, "a").Build())
	c.Collect(NewIssue(Error, E_SYNTAX, "b").Build())
	c.Collect(NewIssue(Error, E_SYNTAX, "c").Build()) // dropped past the limit

	const want = "1 more issue(s) dropped at an issue limit; resolve issues and re-run to see the rest"
	if note := c.Result().TruncationNote(); note != want {
		t.Errorf("TruncationNote() = %q; want %q", note, want)
	}

	if got := (Result{}).TruncationNote(); got != "" {
		t.Errorf("TruncationNote() on a non-truncated result = %q; want empty", got)
	}
}

// A Result reports no cap, so the collector it is merged into cannot change what the note says.
func TestResult_TruncationNote_SameAfterAMerge(t *testing.T) {
	src := NewCollector(1)
	src.Collect(NewIssue(Warning, E_SYNTAX, "fills the limit").Build())
	src.Collect(NewIssue(Error, E_SYNTAX, "dropped but real").Build())
	want := src.Result().TruncationNote()

	for _, limit := range []int{NoLimit, 50} {
		dst := NewCollector(limit)
		dst.Merge(src.Result())
		r := dst.Result()
		if !r.LimitReached() || r.DroppedCount() != 1 {
			t.Fatalf("limit %d: LimitReached=%v DroppedCount=%d; want true/1", limit, r.LimitReached(), r.DroppedCount())
		}
		if note := r.TruncationNote(); note != want {
			t.Errorf("merged into a collector of limit %d, TruncationNote() = %q; want %q", limit, note, want)
		}
	}
}

// sawFailure reports whether r saw a Fatal or Error issue, stored or dropped.
func sawFailure(r Result) bool {
	counts := r.SeverityCounts()
	return counts.Fatal+counts.Errors > 0
}

// collected returns the Result of a Collector with no limit that collected issues.
func collected(issues ...Issue) Result {
	c := NewCollector(NoLimit)
	for _, issue := range issues {
		c.Collect(issue)
	}
	return c.Result()
}

// collectedPastLimit returns the Result of a Collector with the given limit that collected n errors.
func collectedPastLimit(limit, n int) Result {
	c := NewCollector(limit)
	for i := range n {
		c.Collect(NewIssue(Error, E_SYNTAX, fmt.Sprintf("error %d", i)).Build())
	}
	return c.Result()
}

func TestResult_ZeroIsEmpty(t *testing.T) {
	var r Result
	if sawFailure(r) {
		t.Error("the zero Result saw a failure")
	}
	if r.Len() != 0 {
		t.Errorf("Len() = %d; want 0", r.Len())
	}
	if r.LimitReached() {
		t.Error("LimitReached() = true; want false")
	}
	if r.DroppedCount() != 0 {
		t.Errorf("DroppedCount() = %d; want 0", r.DroppedCount())
	}
	if got := r.SeverityCounts(); got != (SeverityCounts{}) {
		t.Errorf("SeverityCounts() = %+v; want zero", got)
	}
}

func TestResult_HasCode(t *testing.T) {
	issues := []Issue{
		NewIssue(Error, E_SYNTAX, "error").Build(),
		NewIssue(Warning, E_INVALID_NAME, "warning").Build(),
	}
	r := collected(issues...)

	if !r.HasCode(E_SYNTAX) {
		t.Error("HasCode(E_SYNTAX) = false; want true")
	}
	if !r.HasCode(E_INVALID_NAME) {
		t.Error("HasCode(E_INVALID_NAME) = false; want true (any severity matches)")
	}
	if r.HasCode(E_INTERNAL) {
		t.Error("HasCode(E_INTERNAL) = true; want false")
	}
	if (Result{}).HasCode(E_SYNTAX) {
		t.Error("empty result HasCode(E_SYNTAX) = true; want false")
	}
}

func TestResult_HasCode_ReflectsRetainedIssuesUnderTruncation(t *testing.T) {
	c := NewCollector(1)
	c.Collect(NewIssue(Error, E_SYNTAX, "fills the limit").Build())
	c.Collect(NewIssue(Error, E_INTERNAL, "dropped past the limit").Build())
	r := c.Result()

	if !r.LimitReached() || r.DroppedCount() != 1 {
		t.Fatalf("setup: LimitReached=%v DroppedCount=%d; want true/1", r.LimitReached(), r.DroppedCount())
	}
	if r.HasCode(E_INTERNAL) {
		t.Error("HasCode(E_INTERNAL) = true; want false (the issue was dropped past the limit)")
	}
	if got := r.SeverityCounts().Errors; got != 2 {
		t.Errorf("SeverityCounts().Errors = %d; want 2 — the dropped Error is still an Error the collector saw", got)
	}
	if !r.HasCode(E_SYNTAX) {
		t.Error("HasCode(E_SYNTAX) = false; want true (the retained issue)")
	}
}

// A flood of warnings must not displace the errors that explain a failure.
func TestCollector_LimitRetainsMostSevere(t *testing.T) {
	c := NewCollector(3)
	for range 5 {
		c.Collect(NewIssue(Warning, E_SYNTAX, "shadowed annotation").Build())
	}
	c.Collect(NewIssue(Error, E_INTERNAL, "the error that explains the failure").Build())
	r := c.Result()

	if !r.HasCode(E_INTERNAL) {
		t.Error("the Error must be retained in place of a Warning, not dropped at the cap")
	}
	if got := r.Len(); got != 3 {
		t.Errorf("Len() = %d; want 3 — the cap still bounds storage", got)
	}
	// Six issues seen and three stored, whether an issue was rejected or evicted.
	if got := r.DroppedCount(); got != 3 {
		t.Errorf("DroppedCount() = %d; want 3 (seen minus retained)", got)
	}
	if got := r.SeverityCounts(); got.Warnings != 5 || got.Errors != 1 {
		t.Errorf("SeverityCounts() = %+v; want 5 warnings / 1 error seen", got)
	}
}

// Eviction keeps the earliest to arrive of one severity.
func TestCollector_LimitEvictsLatestOfLeastSevere(t *testing.T) {
	c := NewCollector(2)
	c.Collect(NewIssue(Warning, E_SYNTAX, "first warning").Build())
	c.Collect(NewIssue(Warning, E_INVALID_NAME, "second warning").Build())
	c.Collect(NewIssue(Error, E_INTERNAL, "error displaces the LAST warning").Build())
	r := c.Result()

	if !r.HasCode(E_SYNTAX) {
		t.Error("the first warning should survive; eviction takes the latest of the least severe")
	}
	if r.HasCode(E_INVALID_NAME) {
		t.Error("the second warning should have been evicted")
	}
	if !r.HasCode(E_INTERNAL) {
		t.Error("the error should be retained")
	}
}

// Merge stores as Collect does.
func TestCollector_MergeRetainsMostSevere(t *testing.T) {
	full := NewCollector(2)
	full.Collect(NewIssue(Warning, E_SYNTAX, "w1").Build())
	full.Collect(NewIssue(Warning, E_SYNTAX, "w2").Build())

	errs := NewCollector(NoLimit)
	errs.Collect(NewIssue(Error, E_INTERNAL, "the real failure").Build())

	full.Merge(errs.Result())
	r := full.Result()

	if !r.HasCode(E_INTERNAL) {
		t.Error("a merged Error must displace a stored Warning at the limit")
	}
}

func TestResult_SeverityQueries(t *testing.T) {
	issues := []Issue{
		NewIssue(Fatal, E_INTERNAL, "internal fault").Build(),
		NewIssue(Error, E_SYNTAX, "error").Build(),
		NewIssue(Warning, E_INVALID_NAME, "warning").Build(),
		NewIssue(Info, E_INTERNAL, "info").Build(),
		NewIssue(Hint, E_INTERNAL, "hint").Build(),
	}

	r := collected(issues...)

	if !r.HasFatal() {
		t.Error("HasFatal() = false; want true")
	}
	if !r.HasWarnings() {
		t.Error("HasWarnings() = false; want true")
	}

	counts := r.SeverityCounts()
	if counts.Fatal != 1 {
		t.Errorf("SeverityCounts().Fatal = %d; want 1", counts.Fatal)
	}
	if counts.Errors != 1 {
		t.Errorf("SeverityCounts().Errors = %d; want 1", counts.Errors)
	}
	if counts.Warnings != 1 {
		t.Errorf("SeverityCounts().Warnings = %d; want 1", counts.Warnings)
	}
	if counts.Info != 1 {
		t.Errorf("SeverityCounts().Info = %d; want 1", counts.Info)
	}
	if counts.Hints != 1 {
		t.Errorf("SeverityCounts().Hints = %d; want 1", counts.Hints)
	}
}

func TestResult_WarningsAloneAreNoFailure(t *testing.T) {
	issues := []Issue{
		NewIssue(Warning, E_INVALID_NAME, "warning").Build(),
		NewIssue(Info, E_INTERNAL, "info").Build(),
	}

	r := collected(issues...)

	if sawFailure(r) {
		t.Errorf("SeverityCounts() = %+v; want no Fatal or Error (only warnings)", r.SeverityCounts())
	}
}

func TestResult_LimitTracking(t *testing.T) {
	r := collectedPastLimit(1, 6)

	if !r.LimitReached() {
		t.Error("LimitReached() = false; want true")
	}
	if r.DroppedCount() != 5 {
		t.Errorf("DroppedCount() = %d; want 5", r.DroppedCount())
	}
}

func TestResult_Issues_Iterator(t *testing.T) {
	// Collected second, third, first. Issues yields the sorted order, here by code.
	r := collected(
		NewIssue(Warning, E_INVALID_NAME, "second").Build(),
		NewIssue(Error, E_SYNTAX, "third").Build(),
		NewIssue(Error, E_DUPLICATE_TYPE, "first").Build(),
	)

	var count int
	var messages []string
	for issue := range r.Issues() {
		count++
		messages = append(messages, issue.Message())
	}

	if count != 3 {
		t.Errorf("Issues() yielded %d; want 3", count)
	}
	if messages[0] != "first" || messages[1] != "second" || messages[2] != "third" {
		t.Errorf("Issues() order wrong: %v", messages)
	}
}

func TestResult_Issues_EarlyBreak(t *testing.T) {
	issues := []Issue{
		NewIssue(Error, E_SYNTAX, "first").Build(),
		NewIssue(Error, E_SYNTAX, "second").Build(),
		NewIssue(Error, E_SYNTAX, "third").Build(),
	}

	r := collected(issues...)

	var count int
	for range r.Issues() {
		count++
		if count == 2 {
			break
		}
	}

	if count != 2 {
		t.Errorf("early break yielded %d; want 2", count)
	}
}

func TestResult_Errors(t *testing.T) {
	issues := []Issue{
		NewIssue(Fatal, E_INTERNAL, "fatal").Build(),
		NewIssue(Error, E_SYNTAX, "error").Build(),
		NewIssue(Warning, E_INVALID_NAME, "warning").Build(),
	}

	r := collected(issues...)

	var count int
	for issue := range r.Errors() {
		if !issue.Severity().isFailure() {
			t.Errorf("Errors() yielded %s issue", issue.Severity())
		}
		count++
	}

	if count != 2 {
		t.Errorf("Errors() yielded %d; want 2", count)
	}
}

func TestResult_BySeverity(t *testing.T) {
	issues := []Issue{
		NewIssue(Fatal, E_INTERNAL, "fatal").Build(),
		NewIssue(Error, E_SYNTAX, "error").Build(),
		NewIssue(Warning, E_INVALID_NAME, "warning").Build(),
		NewIssue(Info, E_INTERNAL, "info").Build(),
		NewIssue(Hint, E_INTERNAL, "hint").Build(),
	}

	r := collected(issues...)

	for _, sev := range []Severity{Fatal, Error, Warning, Info, Hint} {
		var count int
		for issue := range r.BySeverity(sev) {
			if issue.Severity() != sev {
				t.Errorf("BySeverity(%s) yielded %s issue", sev, issue.Severity())
			}
			count++
		}
		if count != 1 {
			t.Errorf("BySeverity(%s) yielded %d; want 1", sev, count)
		}
	}
}

func TestResult_String_OK(t *testing.T) {
	var r Result

	if s := r.String(); s != "OK" {
		t.Errorf("String() = %q; want %q", s, "OK")
	}
}

// A caller on a HasWarnings branch that reaches for String must not log a bare "OK".
func TestResult_String_WarningsOnlyRendersThem(t *testing.T) {
	c := NewCollector(NoLimit)
	c.Collect(NewIssue(Warning, W_ANNOTATION_SHADOWED, "shadowed").Build())
	c.Collect(NewIssue(Info, E_INTERNAL, "for the record").Build())
	r := c.Result()
	if sawFailure(r) {
		t.Fatal("setup: result must hold no failure")
	}

	s := r.String()
	for _, want := range []string{"OK, 1 warning(s), 1 info", "W_ANNOTATION_SHADOWED: shadowed", "E_INTERNAL: for the record"} {
		if !strings.Contains(s, want) {
			t.Errorf("String() = %q; want it to contain %q", s, want)
		}
	}
}

func TestResult_String_ErrorsAndWarningsRenderBoth(t *testing.T) {
	c := NewCollector(NoLimit)
	c.Collect(NewIssue(Error, E_SYNTAX, "syntax error").Build())
	c.Collect(NewIssue(Warning, W_ANNOTATION_SHADOWED, "first shadow").Build())
	c.Collect(NewIssue(Warning, W_ANNOTATION_SHADOWED, "second shadow").Build())
	s := c.Result().String()

	for _, want := range []string{"1 error(s), 2 warning(s)", "E_SYNTAX: syntax error", "first shadow", "second shadow"} {
		if !strings.Contains(s, want) {
			t.Errorf("String() = %q; want it to contain %q", s, want)
		}
	}
}

func TestResult_String_WarningsOnlyKeepsTheLimitNote(t *testing.T) {
	c := NewCollector(1)
	c.Collect(NewIssue(Warning, W_ANNOTATION_SHADOWED, "kept").Build())
	c.Collect(NewIssue(Warning, W_ANNOTATION_SHADOWED, "dropped").Build())
	s := c.Result().String()

	if want := "OK, 2 warning(s) [limit reached, 1 dropped]\n  W_ANNOTATION_SHADOWED: kept"; s != want {
		t.Errorf("String() = %q; want %q", s, want)
	}
}

func TestResult_String_WithErrors(t *testing.T) {
	issues := []Issue{
		NewIssue(Error, E_SYNTAX, "syntax error").Build(),
		NewIssue(Error, E_DUPLICATE_TYPE, "type collision").Build(),
	}

	r := collected(issues...)

	s := r.String()
	if !strings.Contains(s, "2 error(s)") {
		t.Errorf("String() should contain error count: %q", s)
	}
	if !strings.Contains(s, "E_SYNTAX") {
		t.Errorf("String() should contain error code: %q", s)
	}
}

func TestResult_String_WithLimitReached(t *testing.T) {
	r := collectedPastLimit(1, 6)

	s := r.String()
	if !strings.Contains(s, "limit reached") {
		t.Errorf("String() should contain limit info: %q", s)
	}
	if !strings.Contains(s, "5 dropped") {
		t.Errorf("String() should contain dropped count: %q", s)
	}
}

func TestResult_Immutability(t *testing.T) {
	issues := []Issue{
		NewIssue(Error, E_SYNTAX, "test").Build(),
	}
	r := collected(issues...)

	slice1 := slices.Collect(r.Issues())
	slice2 := slices.Collect(r.Issues())

	if len(slice1) == 0 {
		t.Fatal("Issues() yielded nothing")
	}

	if &slice1[0] == &slice2[0] {
		t.Error("slices.Collect returned same backing array")
	}
}

// An eviction reuses its slot in place, so a victim chosen by slot position is the wrong one from the second
// eviction on.
func TestCollector_LimitEvictsLatestAcrossRepeatedEvictions(t *testing.T) {
	c := NewCollector(2)
	c.Collect(NewIssue(Warning, E_SYNTAX, "W1").Build())
	c.Collect(NewIssue(Warning, E_SYNTAX, "W2").Build())
	c.Collect(NewIssue(Error, E_INTERNAL, "E1").Build())
	c.Collect(NewIssue(Error, E_INTERNAL, "E2").Build())
	c.Collect(NewIssue(Fatal, E_INTERNAL, "F1").Build())

	got := retainedMessages(c)
	want := []string{"E1", "F1"}
	if !slices.Equal(got, want) {
		t.Errorf("retained messages = %v, want %v (earliest-arrived of each severity survives)", got, want)
	}
}

func TestCollector_MergeEvictsLatestAcrossRepeatedEvictions(t *testing.T) {
	c := NewCollector(2)
	c.Collect(NewIssue(Warning, E_SYNTAX, "W1").Build())
	c.Collect(NewIssue(Warning, E_SYNTAX, "W2").Build())

	errs := NewCollector(NoLimit)
	errs.Collect(NewIssue(Error, E_INTERNAL, "E1").Build())
	errs.Collect(NewIssue(Error, E_INTERNAL, "E2").Build())
	c.Merge(errs.Result())

	fatal := NewCollector(NoLimit)
	fatal.Collect(NewIssue(Fatal, E_INTERNAL, "F1").Build())
	c.Merge(fatal.Result())

	got := retainedMessages(c)
	want := []string{"E1", "F1"}
	if !slices.Equal(got, want) {
		t.Errorf("retained messages = %v, want %v", got, want)
	}
}

// retainedMessages returns the stored issues' messages, sorted.
func retainedMessages(c *Collector) []string {
	var got []string
	for iss := range c.Result().Issues() {
		got = append(got, iss.Message())
	}
	slices.Sort(got)
	return got
}
