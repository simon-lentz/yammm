package schema_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/schema"
)

// TestLoad_InvariantMergeCostIsLinearInTheChain holds the invariant merge's
// allocations to a chain's length: doubling a chain of types that each inherit
// eight invariants, and a chain on which each type forms a new conflict on one
// invariant name, at most doubles the load's allocations, with a margin.
func TestLoad_InvariantMergeCostIsLinearInTheChain(t *testing.T) {
	raceskip.Skip(t)
	inherited := func(n int) string {
		var b strings.Builder
		b.WriteString("schema \"s\"\n")
		for i := range n {
			ext := ""
			if i > 0 {
				ext = fmt.Sprintf(" extends T%d", i-1)
			}
			fmt.Fprintf(&b, "abstract type T%d%s {\n\tp%d Integer\n", i, ext, i)
			for j := range 8 {
				fmt.Fprintf(&b, "\t! \"m%d_%d\" p%d > %d\n", i, j, i, j)
			}
			b.WriteString("}\n")
		}
		return b.String()
	}
	conflicts := func(n int) string {
		var b strings.Builder
		b.WriteString("schema \"s\"\n")
		for i := range n {
			fmt.Fprintf(&b, "abstract type A%d {\n\tn Integer\n\t! \"m\" n > %d\n}\n", i, i)
		}
		b.WriteString("abstract type D0 extends A0 { }\n")
		for i := 1; i < n; i++ {
			fmt.Fprintf(&b, "abstract type D%d extends D%d, A%d { }\n", i, i-1, i)
		}
		return b.String()
	}
	allocs := func(src string) float64 {
		return testing.AllocsPerRun(3, func() { _, _ = schema.LoadString(t.Context(), src, "s.yammm") })
	}
	for name, source := range map[string]func(int) string{"inherited invariants": inherited, "a conflict per type": conflicts} {
		small, large := allocs(source(40)), allocs(source(80))
		if large > 2.2*small {
			t.Errorf("%s: %.0f allocations at 40 types, %.0f at 80; want at most %.0f", name, small, large, 2.2*small)
		}
	}
}
