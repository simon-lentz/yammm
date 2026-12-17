package diag

import "testing"

// A small limit fed a severity cycle, so almost every Collect is an eviction or a rejection.
func BenchmarkCollector_Saturated(b *testing.B) {
	sevs := []Severity{Warning, Error, Warning, Fatal, Error, Warning, Info, Error}
	issues := make([]Issue, len(sevs))
	for i, sev := range sevs {
		issues[i] = NewIssue(sev, E_INTERNAL, "bench").Build()
	}
	b.ReportAllocs()
	for b.Loop() {
		c := NewCollector(8)
		for i := range 64 {
			c.Collect(issues[i%len(issues)])
		}
	}
}
