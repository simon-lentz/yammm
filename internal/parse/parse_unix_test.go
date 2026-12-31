// The Windows clock behind process times ticks too coarsely for these runs.

//go:build unix

package parse_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// maxLinearRatio separates eight times the words at linear cost, measured at 6 to 7, from quadratic cost,
// measured at 54 to 56.
const maxLinearRatio = 20

// Recovery asks at every word of the run where the run ends.
func TestParse_ARunOfModifiersCostsItsLengthOnce(t *testing.T) {
	raceskip.Skip(t)
	for _, tc := range []struct {
		name, word, want string
		in               func(run string) string
	}{
		{
			"abstract before the end", "abstract ", `E_SYNTAX@2:10 [abstract] unexpected token "abstract" in a declaration`,
			func(run string) string { return "schema \"s\"\n" + run + "\n" },
		},
		{
			"part before a type", "part ", `E_SYNTAX@2:6 [part] unexpected token "part" in a declaration`,
			func(run string) string { return "schema \"s\"\n" + run + typeB },
		},
		{
			"abstract in a type body", "abstract ", `E_SYNTAX@4:11 [abstract] unexpected token "abstract" in a type body`,
			inType,
		},
	} {
		ratio := yammmtest.CostRatio(t, maxLinearRatio, 4000, func(n int) time.Duration {
			src := tc.in(strings.Repeat(tc.word, n))
			start := yammmtest.CPUTime(t)
			_, issues := parseString(src)
			spent := yammmtest.CPUTime(t) - start
			require.Equal(t, []string{tc.want}, lines(src, issues))
			return spent
		})
		assert.Less(t, ratio, float64(maxLinearRatio), "%s: the cost of eight times the words", tc.name)
	}
}
