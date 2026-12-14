package diag

import (
	"slices"
	"testing"
)

// The merged warnings arrive A, B, C and sort C, B, A. Two evictions drop C then B, the latest to arrive,
// where a store in sort order would drop A then B.
func TestMerge_StoresSurvivorsInArrivalOrder(t *testing.T) {
	t.Parallel()

	src := NewCollector(NoLimit)
	src.Collect(NewIssue(Warning, E_SYNTAX, "c arrives first, sorts last").Build())
	src.Collect(NewIssue(Warning, E_SYNTAX, "b arrives second, sorts second").Build())
	src.Collect(NewIssue(Warning, E_SYNTAX, "a arrives third, sorts first").Build())
	res := src.Result()

	same := func(is Issue) Issue { return is }
	merges := []struct {
		name  string
		merge func(c *Collector)
	}{
		{"Merge", func(c *Collector) { c.Merge(res) }},
		{"MergeFunc", func(c *Collector) { c.MergeFunc(res, same) }},
		{"MergeRetag", func(c *Collector) {
			c.MergeRetag(res, func(sev Severity, _ Code) (Severity, bool) { return sev, true }, same)
		}},
	}

	for _, m := range merges {
		t.Run(m.name, func(t *testing.T) {
			t.Parallel()
			c := NewCollector(3)
			m.merge(c)
			c.Collect(NewIssue(Error, E_INTERNAL, "first error").Build())
			c.Collect(NewIssue(Error, E_INTERNAL, "second error").Build())

			got := retainedMessages(c)
			want := []string{"c arrives first, sorts last", "first error", "second error"}
			if !slices.Equal(got, want) {
				t.Errorf("retained = %v\nwant       %v\nthe evicted warnings are not the latest-arrived", got, want)
			}
		})
	}
}

// A second merge of one result evicts the same issues.
func TestResult_KeepsArrivalOrderAcrossMerge(t *testing.T) {
	t.Parallel()

	src := NewCollector(NoLimit)
	src.Collect(NewIssue(Warning, E_SYNTAX, "z first").Build())
	src.Collect(NewIssue(Warning, E_SYNTAX, "y second").Build())
	src.Collect(NewIssue(Warning, E_SYNTAX, "x third").Build())
	res := src.Result()

	relay := NewCollector(NoLimit)
	relay.Merge(res)

	c := NewCollector(2)
	c.Merge(relay.Result())
	c.Collect(NewIssue(Error, E_INTERNAL, "the error").Build())

	got := retainedMessages(c)
	want := []string{"the error", "z first"}
	if !slices.Equal(got, want) {
		t.Errorf("retained = %v\nwant       %v\narrival order did not survive two merges", got, want)
	}
}
