// The Windows clock behind process times ticks too coarsely for these runs.

//go:build unix

package schema_test

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// maxLinearRatio separates eight times the names at linear cost, measured at 6 to 9 in CPU time on a loaded
// host, from quadratic cost, measured at 24 to 46.
const maxLinearRatio = 16

// A repeated comparison allocates nothing, so the test measures CPU time and not a count. Unknown names are
// refused before the supertypes are reduced.
func TestExtendsClause_ALongClauseOfUnknownNamesLoadsInLinearTime(t *testing.T) {
	raceskip.Skip(t)
	ratio := yammmtest.CostRatio(t, 8000, func(n int) time.Duration {
		names := make([]string, n)
		for i := range names {
			names[i] = "T" + strconv.Itoa(i)
		}
		src := "schema \"m\"\ntype A extends " + strings.Join(names, ", ") + " { id String primary }\n"
		start := yammmtest.CPUTime(t)
		_, _ = schema.LoadString(t.Context(), src, "m.yammm")
		return yammmtest.CPUTime(t) - start
	})
	if ratio >= maxLinearRatio {
		t.Errorf("eight times the names cost %.0f times the load, want under %d", ratio, maxLinearRatio)
	}
}

// Declared names reach the reduction over direct supertypes, which unknown names do not.
func TestExtendsClause_ALongClauseOfDeclaredTypesLoadsInLinearTime(t *testing.T) {
	raceskip.Skip(t)
	ratio := yammmtest.CostRatio(t, 2000, func(n int) time.Duration {
		var src strings.Builder
		src.WriteString("schema \"m\"\n")
		names := make([]string, n)
		for i := range names {
			names[i] = "T" + strconv.Itoa(i)
			src.WriteString("abstract type " + names[i] + " { }\n")
		}
		src.WriteString("type A extends " + strings.Join(names, ", ") + " { id String primary }\n")
		start := yammmtest.CPUTime(t)
		_, err := schema.LoadString(t.Context(), src.String(), "m.yammm")
		if err != nil {
			t.Fatal(err)
		}
		return yammmtest.CPUTime(t) - start
	})
	if ratio >= maxLinearRatio {
		t.Errorf("eight times the names cost %.0f times the load, want under %d", ratio, maxLinearRatio)
	}
}
