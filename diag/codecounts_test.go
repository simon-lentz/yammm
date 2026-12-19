package diag

import "testing"

func TestResult_CodeCounts_SeenBasedUnderTruncation(t *testing.T) {
	c := NewCollector(1)
	c.Collect(NewIssue(Warning, warningA, "stored").Build())
	c.Collect(NewIssue(Warning, warningB, "dropped").Build())
	r := c.Result()

	if r.HasCode(warningB) {
		t.Fatal("setup: the second code must have been dropped past the limit")
	}
	if got := r.CodeCounts(Warning)[warningB]; got != 1 {
		t.Errorf("CodeCounts(Warning)[dropped code] = %d; want 1", got)
	}
	if got := r.CodeCounts(Warning)[warningA]; got != 1 {
		t.Errorf("CodeCounts(Warning)[stored code] = %d; want 1", got)
	}
	if got := r.CodeCounts(Error)[warningB]; got != 0 {
		t.Errorf("CodeCounts(Error)[a warning's code] = %d; want 0", got)
	}
}

// The same code at two severities counts once under each.
func TestResult_CodeCounts_SeparatesSeverities(t *testing.T) {
	c := NewCollector(NoLimit)
	c.Collect(NewIssue(Error, codeA, "as an error").Build())
	c.Collect(NewIssue(Warning, codeA, "retagged to a warning").Build())
	c.Collect(NewIssue(Warning, codeA, "and again").Build())
	r := c.Result()

	if got := r.CodeCounts(Error)[codeA]; got != 1 {
		t.Errorf("CodeCounts(Error) = %d; want 1", got)
	}
	if got := r.CodeCounts(Warning)[codeA]; got != 2 {
		t.Errorf("CodeCounts(Warning) = %d; want 2", got)
	}
	if got := len(r.CodeCounts(Hint)); got != 0 {
		t.Errorf("CodeCounts(Hint) has %d entries; want none", got)
	}
}

func TestCollector_Merge_SumsCodeCounts(t *testing.T) {
	src := NewCollector(1)
	src.Collect(NewIssue(Warning, warningA, "one").Build())
	src.Collect(NewIssue(Warning, warningA, "two, dropped").Build())

	dst := NewCollector(NoLimit)
	dst.Collect(NewIssue(Warning, warningA, "three").Build())
	dst.Merge(src.Result())

	if got := dst.Result().CodeCounts(Warning)[warningA]; got != 3 {
		t.Errorf("merged CodeCounts(Warning) = %d; want 3 (the dropped one included)", got)
	}
}

func TestResult_CodeCounts_ReturnsACopy(t *testing.T) {
	c := NewCollector(NoLimit)
	c.Collect(NewIssue(Warning, warningA, "one").Build())
	r := c.Result()

	m := r.CodeCounts(Warning)
	m[warningA] = 99
	if got := r.CodeCounts(Warning)[warningA]; got != 1 {
		t.Errorf("a caller's write reached the result: %d; want 1", got)
	}
	if (Result{}).CodeCounts(Warning) == nil {
		t.Error("CodeCounts on an empty result returned nil; want an empty map")
	}
}
