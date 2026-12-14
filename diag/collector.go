package diag

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"sync"
)

// Collector collects issues, for concurrent use. Under a limit it stores the most severe ones, the earliest
// first among equals, so a flood of warnings never displaces an error. [Collector.Err] and the counts of a
// [Result] also count the issues it dropped.
type Collector struct {
	mu           sync.RWMutex
	issues       []storedIssue
	nextArrival  uint64
	limit        int
	limitReached bool
	droppedCount int

	// counts and codeCounts cover every issue seen, dropped ones included.
	counts SeverityCounts

	codeCounts codeCounts

	// The causes of the issues seen and not stored.
	droppedCauses []droppedCause

	// Counts over the stored issues alone, so an eviction finds its victim's severity without a scan.
	storedCounts SeverityCounts

	cachedResult *Result

	// See [Collector.RouteWarnings].
	warn func(Issue)
}

// RouteWarnings sends every issue below failure severity that reaches c, collected or merged, to fn instead
// of storing or counting it. A nil fn discards them. fn runs outside c's lock, on the goroutine that collects
// or merges, in the order the issues arrive. A routed merge panics on a Result that dropped an issue it would
// hand fn, so only a collector that is a warning's last stop may cap it.
func (c *Collector) RouteWarnings(fn func(Issue)) {
	if fn == nil {
		fn = func(Issue) {}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.warn = fn
}

// route returns c's warning route, or nil when c routes nothing.
func (c *Collector) route() func(Issue) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.warn
}

// droppedCause is the Go error behind a dropped issue.
type droppedCause struct {
	severity Severity
	code     Code
	err      error
}

// storedIssue is an issue and the sequence number it arrived under. Eviction reuses a slot in place, so slice
// position does not tell arrival order.
type storedIssue struct {
	issue   Issue
	arrival uint64
}

// NoLimit makes [NewCollector] build a collector that stores every issue.
const NoLimit = 0

// NewCollector returns a collector that stores at most limit issues, or every one under [NoLimit]. It panics
// on a negative limit.
func NewCollector(limit int) *Collector {
	if limit < 0 {
		panic(fmt.Sprintf("diag.NewCollector: negative limit %d", limit))
	}
	return &Collector{
		limit: limit,
	}
}

// Collect adds issue. It panics on a zero or invalid one. At the limit it drops the least severe issue, the
// latest to arrive among equals, which can be issue itself.
func (c *Collector) Collect(issue Issue) {
	c.validateIssue("Collect", issue)
	c.mu.Lock()
	if warn := c.warn; warn != nil && !issue.Severity().isFailure() {
		c.mu.Unlock()
		warn(issue)
		return
	}
	defer c.mu.Unlock()

	c.collectLocked(issue)
}

// CollectAll collects each of issues in order, as [Collector.Collect] does. It panics before it collects any
// when one is invalid.
func (c *Collector) CollectAll(issues []Issue) {
	for _, issue := range issues {
		c.validateIssue("CollectAll", issue)
	}
	if warn := c.route(); warn != nil {
		// A failure is stored before the warning after it is delivered.
		for _, issue := range issues {
			c.Collect(issue)
		}
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	for _, issue := range issues {
		c.collectLocked(issue)
	}
}

// Merge adds res's issues and counts to c. An issue res dropped still counts and still marks c's results as
// truncated, but it cannot be stored. c's own limit governs what c stores.
func (c *Collector) Merge(res Result) {
	c.fold("Merge", res.SeverityCounts(), res.codeCounts, res.droppedCount, res.droppedCauses, res.inArrivalOrder())
}

// MergeFunc is [Collector.Merge] with fn applied to each issue before it is stored. It panics when fn returns
// an invalid issue or changes an issue's severity or code, which [FromIssue] keeps. fn runs outside c's lock,
// so it may use c.
func (c *Collector) MergeFunc(res Result, fn func(Issue) Issue) {
	// fold takes res's counts whole, so a changed severity or code would leave them describing no stored
	// issue.
	ordered := res.inArrivalOrder()
	transformed := make([]Issue, len(ordered))
	for i, issue := range ordered {
		out := fn(issue)
		c.validateIssue("MergeFunc", out)
		if out.Severity() != issue.Severity() || out.Code() != issue.Code() {
			panic(fmt.Sprintf("diag.Collector.MergeFunc: fn changed an issue's severity or code (%s %s -> %s %s); rebuild with FromIssue",
				issue.Severity(), issue.Code(), out.Severity(), out.Code()))
		}
		transformed[i] = out
	}
	c.fold("MergeFunc", res.SeverityCounts(), res.codeCounts, res.droppedCount, res.droppedCauses, transformed)
}

// MergeRetag is [Collector.MergeFunc] for a merge that changes an issue's severity or leaves it out. retag
// returns, for a severity and code res counted, the severity to store at and whether to keep the issue, and
// fn builds each kept issue at that severity. retag runs once per pair, in (severity, code) order, so the
// counts stay exact when res was truncated. It panics when a kept code's severity is outside Fatal to Hint,
// or when fn's issue is invalid or differs from retag's answer.
func (c *Collector) MergeRetag(res Result, retag func(Severity, Code) (Severity, bool), fn func(Issue) Issue) {
	type key struct {
		sev  Severity
		code Code
	}
	type decision struct {
		to   Severity
		keep bool
	}
	decisions := make(map[key]decision)
	var counts SeverityCounts
	var codes codeCounts
	seen := 0
	for _, sev := range slices.Sorted(maps.Keys(res.codeCounts)) {
		byCode := res.codeCounts[sev]
		for _, code := range slices.SortedFunc(maps.Keys(byCode), func(a, b Code) int { return cmp.Compare(a.value, b.value) }) {
			to, keep := retag(sev, code)
			decisions[key{sev, code}] = decision{to: to, keep: keep}
			if !keep {
				continue
			}
			// A code res only counted reaches no issue's checks.
			if to < Fatal || to > Hint {
				panic(fmt.Sprintf("diag.Collector.MergeRetag: retag declared invalid severity %d for %s %s", to, sev, code))
			}
			n := byCode[code]
			counts.addN(to, n)
			codes.addN(to, code, n)
			seen += n
		}
	}
	var causes []droppedCause
	for _, cause := range res.droppedCauses {
		if d := decisions[key{cause.severity, cause.code}]; d.keep {
			causes = append(causes, droppedCause{severity: d.to, code: cause.code, err: cause.err})
		}
	}
	ordered := res.inArrivalOrder()
	kept := make([]Issue, 0, len(ordered))
	for _, issue := range ordered {
		d := decisions[key{issue.Severity(), issue.Code()}]
		if !d.keep {
			continue
		}
		out := fn(issue)
		c.validateIssue("MergeRetag", out)
		if out.Severity() != d.to || out.Code() != issue.Code() {
			panic(fmt.Sprintf("diag.Collector.MergeRetag: fn built %s %s where retag declared %s %s",
				out.Severity(), out.Code(), d.to, issue.Code()))
		}
		kept = append(kept, out)
	}
	c.fold("MergeRetag", counts, codes, seen-len(kept), causes, kept)
}

// fold adds a merged result's counts, dropped causes and issues to c, or to its route. It panics when the
// route is owed an issue the result dropped.
func (c *Collector) fold(entry string, counts SeverityCounts, codes codeCounts, dropped int, causes []droppedCause, issues []Issue) {
	warn := c.route()
	seenBelow := counts.Warnings + counts.Info + counts.Hints
	if warn == nil || seenBelow == 0 {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.foldLocked(counts, codes, dropped, causes, issues)
		return
	}
	var failures, below []Issue
	for _, issue := range issues {
		if issue.Severity().isFailure() {
			failures = append(failures, issue)
			continue
		}
		below = append(below, issue)
	}
	if seenBelow > len(below) {
		panic(fmt.Sprintf("diag.Collector.%s: a routed merge was given a result that saw %d issues below failure severity and holds %d; only the collector a warning reaches last may cap it",
			entry, seenBelow, len(below)))
	}
	if failureCounts := (SeverityCounts{Fatal: counts.Fatal, Errors: counts.Errors}); failureCounts.Fatal+failureCounts.Errors > 0 {
		c.mu.Lock()
		c.foldLocked(failureCounts, codes.failures(), failureCounts.Fatal+failureCounts.Errors-len(failures), causes, failures)
		c.mu.Unlock()
	}
	for _, issue := range below {
		warn(issue)
	}
}

// foldLocked is [Collector.fold] with no route. The caller holds c.mu.
func (c *Collector) foldLocked(counts SeverityCounts, codes codeCounts, dropped int, causes []droppedCause, issues []Issue) {
	c.cachedResult = nil

	// The counts cover res's dropped issues, so they are added whole and never recounted from issues.
	c.counts.addCounts(counts)
	c.codeCounts.addCounts(codes)

	// The merged result's drops can never be recovered.
	if dropped > 0 {
		c.limitReached = true
		c.droppedCount += dropped
		c.droppedCauses = append(c.droppedCauses, causes...)
	}

	for _, issue := range issues {
		c.storeLocked(issue)
	}
}

// validateIssue panics on an invalid issue, naming the entry point that received it.
func (c *Collector) validateIssue(entry string, issue Issue) {
	if issue.IsZero() {
		panic("diag.Collector." + entry + ": zero-value Issue")
	}
	if !issue.IsValid() {
		panic(fmt.Sprintf("diag.Collector.%s: invalid Issue (code=%s, message=%q)",
			entry, issue.Code().String(), issue.Message()))
	}
}

// collectLocked adds an issue. The caller holds c.mu.
func (c *Collector) collectLocked(issue Issue) {
	c.cachedResult = nil

	// The loader and completer judge a schema by the ErrorCount delta, so a dropped error must count.
	c.counts.add(issue.Severity())
	c.codeCounts.add(issue.Severity(), issue.Code())

	c.storeLocked(issue)
}

// storeLocked stores a counted issue, or keeps the more severe of it and the collector's least severe one at
// the limit. The caller holds c.mu.
func (c *Collector) storeLocked(issue Issue) {
	if c.limit > 0 && len(c.issues) >= c.limit {
		idx, ok := c.evictionSlotLocked(issue.Severity())
		if !ok {
			c.dropLocked(issue) // Nothing stored is less severe.
			return
		}
		c.dropLocked(c.issues[idx].issue)
		c.storedCounts.sub(c.issues[idx].issue.Severity())
		c.storedCounts.add(issue.Severity())
		// Result sorts, so slice position carries no meaning.
		c.issues[idx] = storedIssue{issue: issue, arrival: c.nextArrival}
		c.nextArrival++
		return
	}

	c.issues = append(c.issues, storedIssue{issue: issue, arrival: c.nextArrival})
	c.nextArrival++
	c.storedCounts.add(issue.Severity())
}

// dropLocked records that a counted issue is not stored. The caller holds c.mu.
func (c *Collector) dropLocked(issue Issue) {
	c.limitReached = true
	c.droppedCount++
	if issue.cause != nil {
		c.droppedCauses = append(c.droppedCauses, droppedCause{issue.severity, issue.code, issue.cause})
	}
}

// evictionSlotLocked returns the index of the stored issue that yields to one of severity sev: the latest to
// arrive of the least severe ones. The caller holds c.mu.
func (c *Collector) evictionSlotLocked(sev Severity) (int, bool) {
	victim, ok := c.storedCounts.leastSevere()
	if !ok || !sev.isMoreSevereThan(victim) {
		return 0, false
	}
	idx, found := 0, false
	for i, st := range c.issues {
		if st.issue.Severity() == victim && (!found || st.arrival > c.issues[idx].arrival) {
			idx, found = i, true
		}
	}
	return idx, found // found is always true: storedCounts said one exists.
}

// Result returns a snapshot that later calls on c do not change. Its issues are sorted by location, then by
// code: issues with a span first, in [location.Span.Compare] order, then the rest by source name and path.
func (c *Collector) Result() Result {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.cachedResult != nil {
		return *c.cachedResult
	}

	sorted, arrival := sortStored(c.issues)

	// A count of sorted would miss the dropped issues.
	result := newResult(sorted, c.limitReached, c.droppedCount, slices.Clone(c.droppedCauses), c.counts, c.codeCounts.clone(), arrival)
	c.cachedResult = &result
	return result
}

// Err returns nil when c has counted no failure, dropped ones included, and otherwise a *[ResultError] whose
// Result holds c's failures alone. Its [Result.DroppedCount] is the failures seen less the failures stored.
func (c *Collector) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	seen := c.counts.Fatal + c.counts.Errors
	if seen == 0 {
		return nil
	}
	stored := make([]storedIssue, 0, c.storedCounts.Fatal+c.storedCounts.Errors)
	for _, st := range c.issues {
		if st.issue.Severity().isFailure() {
			stored = append(stored, st)
		}
	}
	sorted, arrival := sortStored(stored)
	dropped := seen - len(sorted)
	counts := SeverityCounts{Fatal: c.counts.Fatal, Errors: c.counts.Errors}
	return &ResultError{Result: newResult(sorted, dropped > 0, dropped, slices.Clone(c.droppedCauses), counts, c.codeCounts.failures(), arrival)}
}

// sortStored returns the issues of stored in [compareIssues] order beside the arrival number of each.
func sortStored(stored []storedIssue) ([]Issue, []uint64) {
	ordered := slices.Clone(stored)
	slices.SortFunc(ordered, func(a, b storedIssue) int { return compareIssues(a.issue, b.issue) })
	sorted := make([]Issue, len(ordered))
	arrival := make([]uint64, len(ordered))
	for i, st := range ordered {
		sorted[i], arrival[i] = st.issue, st.arrival
	}
	return sorted, arrival
}

// compareIssues orders every two distinct issues, so a Result depends neither on collection order nor on
// concurrency.
func compareIssues(a, b Issue) int {
	aHasSpan := !a.span.IsZero()
	bHasSpan := !b.span.IsZero()
	if aHasSpan != bHasSpan {
		if aHasSpan {
			return -1
		}
		return 1
	}

	if aHasSpan {
		if c := a.span.Compare(b.span); c != 0 {
			return c
		}
	} else {
		if c := cmp.Compare(a.sourceName, b.sourceName); c != 0 {
			return c
		}
		if c := cmp.Compare(a.path, b.path); c != 0 {
			return c
		}
	}

	if c := cmp.Compare(a.code.value, b.code.value); c != 0 {
		return c
	}
	if c := cmp.Compare(a.severity, b.severity); c != 0 {
		return c
	}
	if c := cmp.Compare(a.message, b.message); c != 0 {
		return c
	}

	if c := cmp.Compare(a.hint, b.hint); c != 0 {
		return c
	}

	// Two issues with one span can still differ in source name or path.
	if c := cmp.Compare(a.sourceName, b.sourceName); c != 0 {
		return c
	}
	if c := cmp.Compare(a.path, b.path); c != 0 {
		return c
	}

	if cmp := compareDetails(a.details, b.details); cmp != 0 {
		return cmp
	}

	return compareRelated(a.related, b.related)
}

func compareDetails(a, b []Detail) int {
	for i := range min(len(a), len(b)) {
		if c := cmp.Compare(a[i].Key, b[i].Key); c != 0 {
			return c
		}
		if c := cmp.Compare(a[i].Value, b[i].Value); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(a), len(b))
}

func compareRelated(a, b []RelatedInfo) int {
	for i := range min(len(a), len(b)) {
		if c := a[i].Span.Compare(b[i].Span); c != 0 {
			return c
		}
		if c := cmp.Or(
			cmp.Compare(a[i].SourceName, b[i].SourceName),
			cmp.Compare(a[i].Path, b[i].Path),
			cmp.Compare(a[i].Message, b[i].Message),
		); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(a), len(b))
}

// HasErrors reports whether any Fatal or Error issue has been collected, stored or dropped.
func (c *Collector) HasErrors() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.counts.Fatal > 0 || c.counts.Errors > 0
}

// ErrorCount returns the number of Fatal and Error issues collected, stored or dropped.
func (c *Collector) ErrorCount() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.counts.Fatal + c.counts.Errors
}
