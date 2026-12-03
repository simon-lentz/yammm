package schema_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/schema"
)

// A load allocates in proportion to the depth of an inheritance chain:
// completing a type reads each ancestor's members without allocating for the
// ancestor itself, so doubling the depth about doubles the allocations.
func TestLoad_AllocationsGrowLinearlyWithInheritanceDepth(t *testing.T) {
	raceskip.Skip(t)
	chain := func(n int) string {
		var b strings.Builder
		b.WriteString("schema \"main\"\nabstract type C0 {\n    x String\n}\n")
		for i := 1; i < n; i++ {
			fmt.Fprintf(&b, "abstract type C%d extends C%d {\n}\n", i, i-1)
		}
		fmt.Fprintf(&b, "type L extends C%d {\n    id String primary\n}\n", n-1)
		return b.String()
	}
	allocs := func(n int) float64 {
		src := chain(n)
		return testing.AllocsPerRun(3, func() {
			if _, err := schema.LoadString(t.Context(), src, "main.yammm"); err != nil {
				t.Fatal(err)
			}
		})
	}
	a, b := allocs(200), allocs(400)
	if b > 2.5*a {
		t.Errorf("a chain of 200 allocates %v times and one of 400 %v, want at most 2.5 times as many", a, b)
	}
}
