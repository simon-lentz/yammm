package diagnostic_test

import (
	"testing"

	"github.com/simon-lentz/yammm/diagnostic"
)

// A small limit fed a severity cycle, so almost every Collect is an eviction or a rejection.
func BenchmarkCollector_Saturated(b *testing.B) {
	sevs := []diagnostic.Severity{diagnostic.Warning, diagnostic.Error, diagnostic.Warning, diagnostic.Fatal, diagnostic.Error, diagnostic.Warning, diagnostic.Info, diagnostic.Error}
	cycle := make([]diagnostic.Issue, len(sevs))
	for i, sev := range sevs {
		cycle[i] = build(sev, diagnostic.E_INTERNAL, "bench")
	}
	b.ReportAllocs()
	for b.Loop() {
		c := diagnostic.NewCollector(8)
		for i := range 64 {
			c.Collect(cycle[i%len(cycle)])
		}
	}
}
