// The Windows clock behind process times ticks too coarsely for these runs.

//go:build unix

package schema_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
	ratio := yammmtest.CostRatio(t, maxLinearRatio, 8000, func(n int) time.Duration {
		names := make([]string, n)
		for i := range names {
			names[i] = "T" + strconv.Itoa(i)
		}
		src := "schema \"m\"\ntype A extends " + strings.Join(names, ", ") + " { id String primary }\n"
		start := yammmtest.CPUTime(t)
		_, _ = schema.LoadString(t.Context(), src, "m.yammm")
		return yammmtest.CPUTime(t) - start
	})
	assert.Less(t, ratio, float64(maxLinearRatio), "the cost of eight times the names")
}

// Declared names reach the reduction over direct supertypes, which unknown names do not.
func TestExtendsClause_ALongClauseOfDeclaredTypesLoadsInLinearTime(t *testing.T) {
	raceskip.Skip(t)
	ratio := yammmtest.CostRatio(t, maxLinearRatio, 2000, func(n int) time.Duration {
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
		require.NoError(t, err)
		return yammmtest.CPUTime(t) - start
	})
	assert.Less(t, ratio, float64(maxLinearRatio), "the cost of eight times the names")
}

// maxQuadraticRatio separates eight times the depth at quadratic cost, measured at 58 to 82, from cubic cost,
// measured at 219 from a depth of 150.
const maxQuadraticRatio = 160

// maxLinearMixinRatio separates eight times the mixins at linear cost, measured at 6.4 to 7.1, from quadratic
// cost, measured at 16.5 to 16.8.
const maxLinearMixinRatio = 12

// Each mixin narrows the one before it and the last narrows none, so no definition narrows the rest.
func TestInheritance_ManyMixinsOfOnePropertyCostTheirNumber(t *testing.T) {
	raceskip.Skip(t)
	ratio := yammmtest.CostRatio(t, maxLinearMixinRatio, 2000, func(n int) time.Duration {
		var src strings.Builder
		src.WriteString("schema \"m\"\n")
		for i := range n {
			fmt.Fprintf(&src, "abstract type M%d { x Integer[%d, %d] }\n", i, i, 2*n-i)
		}
		fmt.Fprintf(&src, "abstract type M%d { x Integer[-5, -1] }\ntype T extends M0", n)
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&src, ", M%d", i)
		}
		src.WriteString(" { id String primary }\n")
		start := yammmtest.CPUTime(t)
		_, err := schema.LoadString(t.Context(), src.String(), "m.yammm")
		spent := yammmtest.CPUTime(t) - start
		require.Error(t, err, "want one E_PROPERTY_CONFLICT")
		return spent
	})
	assert.Less(t, ratio, float64(maxLinearMixinRatio), "the cost of eight times the mixins")
}

// The chain holds about n²/2 merged properties, and each type reads each ancestor's own declarations once,
// never its merged view.
func TestInheritance_AChainThatDeclaresAPropertyAtEachLevelCostsItsSquare(t *testing.T) {
	raceskip.Skip(t)
	ratio := yammmtest.CostRatio(t, maxQuadraticRatio, 150, func(n int) time.Duration {
		var src strings.Builder
		src.WriteString("schema \"m\"\nabstract type T0 { p0 String }\n")
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&src, "abstract type T%d extends T%d { p%d String }\n", i, i-1, i)
		}
		fmt.Fprintf(&src, "type Leaf extends T%d { id String primary }\n", n)
		start := yammmtest.CPUTime(t)
		_, err := schema.LoadString(t.Context(), src.String(), "m.yammm")
		spent := yammmtest.CPUTime(t) - start
		require.NoError(t, err)
		return spent
	})
	assert.Less(t, ratio, float64(maxQuadraticRatio), "the cost of eight times the depth")
}
