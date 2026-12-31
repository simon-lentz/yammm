// The Windows clock behind process times ticks too coarsely for these runs.

//go:build unix

package eval

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

func TestBuiltinUnique_CostsLinearTime(t *testing.T) {
	raceskip.Skip(t)
	ratio := yammmtest.CostRatio(t, 32, 2000, func(n int) time.Duration {
		list := make([]any, n)
		for i := range list {
			list[i] = int64(i)
		}
		start := yammmtest.CPUTime(t)
		got, err := builtinUnique(t.Context(), nil, list, nil, nil, nil, nil)
		cost := yammmtest.CPUTime(t) - start
		require.NoError(t, err)
		require.Len(t, got, n)
		return cost
	})
	// Linear cost gives 8 to 15, and a comparison of every pair gives 64.
	assert.Less(t, ratio, float64(32), "the time of eight times the elements over the time of one")
}
