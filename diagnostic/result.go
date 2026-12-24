package diagnostic

import (
	"cmp"
	"fmt"
	"iter"
	"log/slog"
	"maps"
	"slices"
	"strings"
)

// SeverityCounts holds a count of issues per severity.
type SeverityCounts struct {
	Fatal    int
	Errors   int
	Warnings int
	Info     int
	Hints    int
}

func (c *SeverityCounts) add(sev Severity) {
	c.addN(sev, 1)
}

func (c *SeverityCounts) addN(sev Severity, n int) {
	//exhaustive:enforce
	switch sev {
	case Fatal:
		c.Fatal += n
	case Error:
		c.Errors += n
	case Warning:
		c.Warnings += n
	case Info:
		c.Info += n
	case Hint:
		c.Hints += n
	}
}

// leastSevere returns the least severe severity with a non-zero count. One count must not be zero.
func (c SeverityCounts) leastSevere() Severity {
	switch {
	case c.Hints > 0:
		return Hint
	case c.Info > 0:
		return Info
	case c.Warnings > 0:
		return Warning
	case c.Errors > 0:
		return Error
	default:
		return Fatal
	}
}

func (c *SeverityCounts) addCounts(o SeverityCounts) {
	c.Fatal += o.Fatal
	c.Errors += o.Errors
	c.Warnings += o.Warnings
	c.Info += o.Info
	c.Hints += o.Hints
}

// Result is an immutable, sorted snapshot of the issues a [Collector] saw. The zero Result holds none. Its
// counts cover every issue seen, and its iterators yield the stored ones.
type Result struct {
	issues       []Issue
	limitReached bool
	droppedCount int

	// The causes of the dropped issues.
	droppedCauses []droppedCause

	// counts and codeCounts cover every issue seen, as the collector's do.
	counts SeverityCounts

	codeCounts codeCounts

	// arrival[i] is the order issues[i] was collected in, which a merge stores by.
	arrival []uint64
}

// inArrivalOrder returns r's issues in the order they were collected.
func (r Result) inArrivalOrder() []Issue {
	order := make([]int, len(r.issues))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		return cmp.Compare(r.arrival[a], r.arrival[b])
	})
	out := make([]Issue, len(r.issues))
	for i, idx := range order {
		out[i] = r.issues[idx]
	}
	return out
}

type codeCounts map[Severity]map[Code]int

func (c *codeCounts) add(sev Severity, code Code) {
	c.addN(sev, code, 1)
}

func (c *codeCounts) addN(sev Severity, code Code, n int) {
	if *c == nil {
		*c = make(codeCounts)
	}
	m := (*c)[sev]
	if m == nil {
		m = make(map[Code]int)
		(*c)[sev] = m
	}
	m[code] += n
}

func (c *codeCounts) addCounts(o codeCounts) {
	for sev, m := range o {
		for code, n := range m {
			c.addN(sev, code, n)
		}
	}
}

func (c codeCounts) failures() codeCounts {
	var out codeCounts
	for sev, m := range c {
		if !sev.isFailure() {
			continue
		}
		for code, n := range m {
			out.addN(sev, code, n)
		}
	}
	return out
}

// clone deep-copies c, so a Result shares no map with its Collector.
func (c codeCounts) clone() codeCounts {
	if c == nil {
		return nil
	}
	out := make(codeCounts, len(c))
	for sev, m := range c {
		out[sev] = maps.Clone(m)
	}
	return out
}

// newResult is the one constructor of a non-zero Result, which owns issues and arrival from then on.
func newResult(issues []Issue, limitReached bool, droppedCount int, causes []droppedCause, counts SeverityCounts, codes codeCounts, arrival []uint64) Result {
	return Result{
		issues:        issues,
		limitReached:  limitReached,
		droppedCount:  droppedCount,
		droppedCauses: causes,
		counts:        counts,
		codeCounts:    codes,
		arrival:       arrival,
	}
}

// HasFatal reports whether the result saw a Fatal issue, stored or dropped.
func (r Result) HasFatal() bool {
	return r.counts.Fatal > 0
}

func (r Result) HasWarnings() bool {
	return r.counts.Warnings > 0
}

// HasCode reports whether a stored issue carries code. A code that only dropped issues carry reads false;
// [Result.CodeCounts] counts those too.
func (r Result) HasCode(code Code) bool {
	for _, issue := range r.issues {
		if issue.Code() == code {
			return true
		}
	}
	return false
}

// Len returns the number of stored issues.
func (r Result) Len() int {
	return len(r.issues)
}

// LimitReached reports whether an issue was dropped at a collection limit.
func (r Result) LimitReached() bool {
	return r.limitReached
}

// DroppedCount returns how many issues were dropped at a collection limit.
func (r Result) DroppedCount() int {
	return r.droppedCount
}

// TruncationNote returns a one-line summary of how many issues were dropped, or "" when none were.
func (r Result) TruncationNote() string {
	if !r.limitReached {
		return ""
	}
	return fmt.Sprintf("%d more issue(s) dropped at an issue limit; resolve issues and re-run to see the rest", r.droppedCount)
}

// SeverityCounts returns the count of issues seen at each severity, stored or dropped.
func (r Result) SeverityCounts() SeverityCounts {
	return r.counts
}

// CodeCounts returns how many issues of each code were seen at sev, stored or dropped. The map is a copy, and
// a code never seen at sev is absent.
func (r Result) CodeCounts(sev Severity) map[Code]int {
	m := r.codeCounts[sev]
	if m == nil {
		return map[Code]int{}
	}
	return maps.Clone(m)
}

// Issues returns an iterator over the stored issues, in sorted order.
func (r Result) Issues() iter.Seq[Issue] {
	return slices.Values(r.issues)
}

// Errors returns an iterator over the stored Fatal and Error issues.
func (r Result) Errors() iter.Seq[Issue] {
	return func(yield func(Issue) bool) {
		for _, issue := range r.issues {
			if issue.Severity().isFailure() {
				if !yield(issue) {
					return
				}
			}
		}
	}
}

// BySeverity returns an iterator over the stored issues at exactly the given severity.
func (r Result) BySeverity(severity Severity) iter.Seq[Issue] {
	return func(yield func(Issue) bool) {
		for _, issue := range r.issues {
			if issue.Severity() == severity {
				if !yield(issue) {
					return
				}
			}
		}
	}
}

// ResultError is a failure: the Fatal and Error issues a call drew, as one error value. [Collector.Err]
// builds it.
type ResultError struct {
	// Result holds the failures alone in an error [Collector.Err] builds.
	Result Result
}

// Error returns [Result.String].
func (e *ResultError) Error() string {
	return e.Result.String()
}

// Is reports whether target is the [Code] of a Fatal or Error issue the failure saw, stored or dropped.
func (e *ResultError) Is(target error) bool {
	code, ok := target.(Code)
	if !ok || code.IsZero() {
		return false
	}
	for sev, byCode := range e.Result.codeCounts {
		if sev.isFailure() && byCode[code] > 0 {
			return true
		}
	}
	return false
}

// Unwrap returns the [Issue.Cause] of each Fatal and Error issue the Result saw, stored or dropped.
func (e *ResultError) Unwrap() []error {
	var causes []error
	for issue := range e.Result.Errors() {
		if issue.cause != nil {
			causes = append(causes, issue.cause)
		}
	}
	for _, dropped := range e.Result.droppedCauses {
		if dropped.severity.isFailure() {
			causes = append(causes, dropped.err)
		}
	}
	return causes
}

// LogValue implements [slog.LogValuer]. The group holds "code", the first failure's code when it has one,
// "counts", a group of "errors" (Fatal and Error) and "warnings", and "issues", one map per issue in
// [Issue.LogValue]'s shape. "limit_reached" and "dropped" join them when the Result was truncated. A nil
// receiver returns an empty group.
func (e *ResultError) LogValue() slog.Value {
	if e == nil {
		return slog.GroupValue()
	}
	return slog.GroupValue(resultLogAttrs(e.Result)...)
}

// resultLogAttrs returns the attributes of [ResultError.LogValue]. The issues are maps because of
// [issueLogMap]'s reason.
func resultLogAttrs(r Result) []slog.Attr {
	attrs := make([]slog.Attr, 0, 5)
	if i := slices.IndexFunc(r.issues, func(issue Issue) bool { return issue.severity.isFailure() }); i >= 0 {
		attrs = append(attrs, slog.String("code", r.issues[i].code.String()))
	}

	counts := r.SeverityCounts()
	attrs = append(attrs, slog.Group(
		"counts",
		slog.Int("errors", counts.Fatal+counts.Errors),
		slog.Int("warnings", counts.Warnings),
	))

	attrs = append(attrs, truncationAttrs(r)...)

	issues := slices.Collect(r.Issues())
	issueMaps := make([]map[string]any, len(issues))
	for i, iss := range issues {
		issueMaps[i] = issueLogMap(iss)
	}
	return append(attrs, slog.Any("issues", issueMaps))
}

// logSample is how many messages [Result.LogValue] holds at most.
const logSample = 5

// LogValue implements [slog.LogValuer]. The group holds "counts", a group of "errors" (Fatal and Error),
// "warnings", and "info" and "hints" when there are any, and "sample", the [Issue.String] of at most five
// stored issues, the most severe first. "codes", a group of the count of each code, joins them when an issue
// was seen, and "limit_reached" and "dropped" when the Result was truncated.
func (r Result) LogValue() slog.Value {
	counts := []any{slog.Int("errors", r.counts.Fatal+r.counts.Errors), slog.Int("warnings", r.counts.Warnings)}
	if r.counts.Info > 0 {
		counts = append(counts, slog.Int("info", r.counts.Info))
	}
	if r.counts.Hints > 0 {
		counts = append(counts, slog.Int("hints", r.counts.Hints))
	}

	byCode := map[string]int{}
	for _, m := range r.codeCounts {
		for code, n := range m {
			byCode[code.String()] += n
		}
	}
	codes := make([]any, 0, len(byCode))
	for _, code := range slices.Sorted(maps.Keys(byCode)) {
		codes = append(codes, slog.Int(code, byCode[code]))
	}

	sample := make([]string, 0, logSample)
	for sev := Fatal; sev <= Hint; sev++ {
		for issue := range r.BySeverity(sev) {
			if len(sample) == logSample {
				break
			}
			sample = append(sample, issue.String())
		}
	}

	attrs := append([]slog.Attr{slog.Group("counts", counts...)}, truncationAttrs(r)...)
	return slog.GroupValue(append(attrs, slog.Group("codes", codes...), slog.Any("sample", sample))...)
}

// truncationAttrs returns the attributes that a log form adds for a truncated Result, and none for another.
func truncationAttrs(r Result) []slog.Attr {
	if !r.limitReached {
		return nil
	}
	return []slog.Attr{slog.Bool("limit_reached", true), slog.Int("dropped", r.droppedCount)}
}

// String returns "OK" when the result saw no issue. Otherwise it returns a summary line, which opens with
// "OK" or the error count, then one line per stored issue with its code and message. A control character
// other than a tab is written as a visible glyph, so each issue keeps its one line.
func (r Result) String() string {
	if len(r.issues) == 0 && !r.limitReached {
		return "OK"
	}

	var sb strings.Builder
	counts := r.SeverityCounts()

	if failures := counts.Fatal + counts.Errors; failures == 0 {
		sb.WriteString("OK")
	} else {
		fmt.Fprintf(&sb, "%d error(s)", failures)
	}
	if counts.Warnings > 0 {
		fmt.Fprintf(&sb, ", %d warning(s)", counts.Warnings)
	}
	if counts.Info > 0 {
		fmt.Fprintf(&sb, ", %d info", counts.Info)
	}
	if counts.Hints > 0 {
		fmt.Fprintf(&sb, ", %d hint(s)", counts.Hints)
	}
	if r.limitReached {
		fmt.Fprintf(&sb, " [limit reached, %d dropped]", r.droppedCount)
	}
	for _, issue := range r.issues {
		sb.WriteString("\n  " + issue.String())
	}

	return sb.String()
}
