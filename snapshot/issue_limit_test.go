package snapshot_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/instancetest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

// revalDocumentWithFailures is a document of n Things that each violate the count bound.
func revalDocumentWithFailures(t *testing.T, s schema.Schema, n int) []byte {
	t.Helper()
	insts := make([]instance.ValidInstance, 0, n)
	for i := range n {
		id := fmt.Sprintf("t%d", i)
		insts = append(insts, instancetest.Valid(t, s, "Thing", map[string]any{
			"id": id, "count": int64(5),
			"items": []any{map[string]any{"sku": "sku-" + id}},
		}))
	}
	return revalDocumentOf(t, s, insts, revalEdit{`"count":5`, `"count":99`})
}

// refusedLoad revalidates at Error, so every finding is a failure the issue limit caps.
func refusedLoad(t *testing.T, s schema.Schema, data []byte, opts ...snapshot.Option) diag.Result {
	t.Helper()
	snap, err := snapshot.Unmarshal(t.Context(), data, s, append([]snapshot.Option{snapshot.WithRevalidation(diag.Error)}, opts...)...)
	if err == nil || !snap.IsZero() {
		t.Fatalf("a revalidation at Error of a failing document loaded it: err=%v", err)
	}
	return diagtest.Failures(t, err)
}

func unlimitedFindings(t *testing.T, s schema.Schema, data []byte) int {
	t.Helper()
	res := refusedLoad(t, s, data, snapshot.WithIssueLimit(0))
	if res.LimitReached() {
		t.Fatal("an unlimited load reports a reached limit")
	}
	return res.Len()
}

// Stored plus dropped equals the unlimited total, so the walk does not stop when the collector fills.
func TestLoad_WithIssueLimit_BoundsTheStoredIssuesNotTheWalk(t *testing.T) {
	t.Parallel()
	s := revalLoadSchema(t)
	data := revalDocumentWithFailures(t, s, 7)
	total := unlimitedFindings(t, s, data)
	if total < 7 {
		t.Fatalf("fixture produced %d findings, want at least 7", total)
	}

	res := refusedLoad(t, s, data, snapshot.WithIssueLimit(3))
	if got := res.Len(); got != 3 {
		t.Errorf("stored issues = %d, want 3", got)
	}
	if !res.LimitReached() {
		t.Error("LimitReached() = false, want true")
	}
	if got, want := res.DroppedCount(), total-3; got != want {
		t.Errorf("DroppedCount() = %d, want %d (the walk must complete)", got, want)
	}
	if got := res.SeverityCounts().Errors; got != total {
		t.Errorf("SeverityCounts().Errors = %d, want %d (seen-based, not stored-based)", got, total)
	}
	if res.TruncationNote() == "" {
		t.Error("TruncationNote() is empty on a truncated result")
	}
}

func TestLoad_IssueLimitDefaultsTo100(t *testing.T) {
	t.Parallel()
	s := revalLoadSchema(t)
	data := revalDocumentWithFailures(t, s, 120)
	total := unlimitedFindings(t, s, data)
	if total <= 100 {
		t.Fatalf("fixture produced %d findings, want more than 100", total)
	}

	res := refusedLoad(t, s, data)
	if got := res.Len(); got != 100 {
		t.Errorf("stored issues without the option = %d, want the default 100", got)
	}
	if got, want := res.DroppedCount(), total-100; got != want {
		t.Errorf("DroppedCount() = %d, want %d", got, want)
	}
}

func TestLoad_WithIssueLimitZero_IsUnlimited(t *testing.T) {
	t.Parallel()
	s := revalLoadSchema(t)
	res := refusedLoad(t, s, revalDocumentWithFailures(t, s, 120), snapshot.WithIssueLimit(0))
	if res.LimitReached() || res.DroppedCount() != 0 {
		t.Errorf("WithIssueLimit(0) truncated: limitReached=%v dropped=%d", res.LimitReached(), res.DroppedCount())
	}
	if res.Len() <= 100 {
		t.Errorf("stored issues = %d, want more than 100 under no limit", res.Len())
	}
}

func TestLoad_WarningsTakeNoIssueLimit(t *testing.T) {
	t.Parallel()
	s := revalLoadSchema(t)
	data := revalDocumentWithFailures(t, s, 120)
	total := unlimitedFindings(t, s, data)
	for _, limit := range []int{0, 1, 100} {
		delivered := 0
		_, err := snapshot.Unmarshal(t.Context(), data, s, snapshot.WithRevalidation(diag.Warning),
			snapshot.WithIssueLimit(limit), snapshot.WithWarnings(func(diag.Issue) { delivered++ }))
		if err != nil {
			t.Fatalf("limit %d: a revalidation at Warning refused the document: %v", limit, err)
		}
		if delivered != total {
			t.Errorf("limit %d: %d warnings delivered, want every one of the walk's %d", limit, delivered, total)
		}
	}
}

func findingProperties(res diag.Result) []string {
	var props []string
	for issue := range res.Issues() {
		if issue.Code() != diag.E_CONSTRAINT_FAIL {
			continue
		}
		for _, d := range issue.Details() {
			if d.Key == diag.DetailKeyProperty {
				props = append(props, d.Value)
			}
		}
	}
	return props
}

// The validator raises count, state and code in declaration order, and a result sorts code first. The
// document draws no other finding.
func TestLoad_WithIssueLimit_KeepsTheFindingsRaisedFirst(t *testing.T) {
	t.Parallel()
	s := revalLoadSchema(t)
	data := revalThreeFindings(t, s)

	if got, want := findingProperties(refusedLoad(t, s, data, snapshot.WithIssueLimit(0))), []string{"code", "count", "state"}; !slices.Equal(got, want) {
		t.Fatalf("unlimited findings = %v, want %v", got, want)
	}

	cases := []struct {
		limit int
		want  []string
	}{
		{limit: 1, want: []string{"count"}},
		{limit: 2, want: []string{"count", "state"}},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("limit_%d", tc.limit), func(t *testing.T) {
			t.Parallel()
			res := refusedLoad(t, s, data, snapshot.WithIssueLimit(tc.limit))
			if got := findingProperties(res); !slices.Equal(got, tc.want) {
				t.Errorf("kept findings = %v, want %v", got, tc.want)
			}
			if !res.LimitReached() {
				t.Error("LimitReached() = false, want true")
			}
			if got, want := res.DroppedCount(), 3-tc.limit; got != want {
				t.Errorf("DroppedCount() = %d, want %d", got, want)
			}
			if got := res.SeverityCounts().Errors; got != 3 {
				t.Errorf("SeverityCounts().Errors = %d, want 3", got)
			}
		})
	}
}

// revalThreeFindings is a document of one Thing that violates count, state and code, and nothing else.
func revalThreeFindings(t *testing.T, s schema.Schema) []byte {
	t.Helper()
	owned := revalThing()
	owned["owner"] = map[string]any{"_target_id": "x1"}
	return revalDocument(t, s, owned,
		revalEdit{`"count":5`, `"count":99`},
		revalEdit{`"state":"on"`, `"state":"neither"`},
		revalEdit{`"code":"c-9"`, `"code":"bad"`},
	)
}

// The callback holds no lock, so a concurrent delivery fails under -race.
func TestLoad_WarningsArriveInTheOrderFound(t *testing.T) {
	t.Parallel()
	s := revalLoadSchema(t)
	data := revalThreeFindings(t, s)

	var order []string
	inCall := true
	_, err := snapshot.Unmarshal(t.Context(), data, s,
		snapshot.WithRevalidation(diag.Warning), snapshot.WithIssueLimit(1),
		snapshot.WithWarnings(func(issue diag.Issue) {
			if !inCall {
				t.Error("a warning arrived after Unmarshal returned")
			}
			for _, d := range issue.Details() {
				if issue.Code() == diag.E_CONSTRAINT_FAIL && d.Key == diag.DetailKeyProperty {
					order = append(order, d.Value)
				}
			}
		}))
	inCall = false
	if err != nil {
		t.Fatalf("a revalidation at Warning refused the document: %v", err)
	}
	if want := []string{"count", "state", "code"}; !slices.Equal(order, want) {
		t.Errorf("warnings arrived as %v, want %v", order, want)
	}
}

func TestVerify_HonorsIssueLimit(t *testing.T) {
	t.Parallel()
	s := revalLoadSchema(t)
	data := revalDocumentWithFailures(t, s, 7)
	total := unlimitedFindings(t, s, data)

	err := snapshot.Verify(t.Context(), data, s, snapshot.WithRevalidation(diag.Error), snapshot.WithIssueLimit(2))
	if err == nil {
		t.Fatal("Verify accepted a document a revalidation at Error refuses")
	}
	res := diagtest.Failures(t, err)
	if got := res.Len(); got != 2 {
		t.Errorf("stored issues = %d, want 2", got)
	}
	if got, want := res.DroppedCount(), total-2; got != want {
		t.Errorf("DroppedCount() = %d, want %d", got, want)
	}
}

// revalItemsDocument draws 102 findings in one row: 101 Items that violate the sku pattern, and one
// unresolved association.
func revalItemsDocument(t *testing.T, s schema.Schema) []byte {
	t.Helper()
	items := make([]any, 0, 101)
	for i := range 101 {
		items = append(items, map[string]any{"sku": fmt.Sprintf("sku-%d", i)})
	}
	return revalDocumentOf(t, s, []instance.ValidInstance{
		instancetest.Valid(t, s, "Thing", map[string]any{"id": "t1", "count": int64(5), "items": items}),
	}, revalEdit{`"sku":"sku-`, `"sku":"bad-`})
}

func TestLoad_RevalidationSharesTheLoadsIssueLimit(t *testing.T) {
	t.Parallel()
	s := revalLoadSchema(t)
	data := revalItemsDocument(t, s)

	tests := []struct {
		name        string
		limit       int
		wantLen     int
		wantReached bool
		wantDropped int
	}{
		{name: "unlimited", limit: 0, wantLen: 102, wantReached: false, wantDropped: 0},
		{name: "limit 50", limit: 50, wantLen: 50, wantReached: true, wantDropped: 52},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res := refusedLoad(t, s, data, snapshot.WithIssueLimit(tt.limit))
			if res.Len() != tt.wantLen || res.LimitReached() != tt.wantReached || res.DroppedCount() != tt.wantDropped {
				t.Errorf("Len=%d LimitReached=%t DroppedCount=%d; want %d, %t, %d",
					res.Len(), res.LimitReached(), res.DroppedCount(), tt.wantLen, tt.wantReached, tt.wantDropped)
			}
			if got := res.SeverityCounts().Errors; got != 102 {
				t.Errorf("Errors = %d; want 102, every finding seen", got)
			}
		})
	}
}

func TestLoad_RevalidatorTakesNoCapBelowFailure(t *testing.T) {
	t.Parallel()
	s := revalLoadSchema(t)
	data := revalItemsDocument(t, s)
	for _, limit := range []int{0, 1, 50} {
		delivered := 0
		_, err := snapshot.Unmarshal(t.Context(), data, s,
			snapshot.WithRevalidation(diag.Warning), snapshot.WithIssueLimit(limit),
			snapshot.WithWarnings(func(diag.Issue) { delivered++ }))
		if err != nil {
			t.Fatalf("limit %d: a revalidation at Warning refused the document: %v", limit, err)
		}
		if delivered != 102 {
			t.Errorf("limit %d: %d warnings delivered, want 102", limit, delivered)
		}
	}
}
