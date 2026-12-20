package diag_test

import (
	"testing"

	"github.com/simon-lentz/yammm/diag"
)

// A small limit fed a severity cycle, so almost every Collect is an eviction or a rejection.
func BenchmarkCollector_Saturated(b *testing.B) {
	sevs := []diag.Severity{diag.Warning, diag.Error, diag.Warning, diag.Fatal, diag.Error, diag.Warning, diag.Info, diag.Error}
	cycle := make([]diag.Issue, len(sevs))
	for i, sev := range sevs {
		cycle[i] = build(sev, diag.E_INTERNAL, "bench")
	}
	b.ReportAllocs()
	for b.Loop() {
		c := diag.NewCollector(8)
		for i := range 64 {
			c.Collect(cycle[i%len(cycle)])
		}
	}
}
