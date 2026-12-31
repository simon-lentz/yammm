package yammmtest_test

import (
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/yammmtest"
)

func TestCostRatio_DividesEachSizesFastestTry(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		limit        float64
		small, large []time.Duration
		sizes        []int
	}{
		"never under the limit": {8, []time.Duration{5, 3, 4, 9, 6}, []time.Duration{40, 30, 24, 50, 60}, []int{10, 80, 10, 80, 10, 80, 10, 80, 10, 80}},
		"under it at once":      {9, []time.Duration{3, 3, 4, 9, 6}, []time.Duration{24}, []int{10, 80, 10, 10, 10, 10}},
		"over it again at the last small try": {
			9, []time.Duration{5, 5, 5, 5, 3}, []time.Duration{40, 30, 24}, []int{10, 80, 10, 10, 10, 10, 80, 80},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tries := map[int][]time.Duration{10: c.small, 80: c.large}
			var sizes []int
			ratio := yammmtest.CostRatio(t, c.limit, 10, func(n int) time.Duration {
				sizes = append(sizes, n)
				cost := tries[n][0]
				tries[n] = tries[n][1:]
				return cost
			})
			assert.Equal(t, float64(8), ratio)
			assert.Equal(t, c.sizes, sizes)
		})
	}
}

type recorder struct {
	testing.TB
	fatal string
}

func (r *recorder) Helper() {}

func (r *recorder) Fatalf(format string, args ...any) {
	r.fatal = format
}

// A zero small cost would fail a linear run, and a zero large cost would pass a quadratic one.
func TestCostRatio_FailsARunThatMeasuresNoTime(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		size int
		cost time.Duration
	}{
		"small zero":     {4, 0},
		"small negative": {4, -1},
		"large zero":     {32, 0},
		"large negative": {32, -1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := &recorder{TB: t}
			ratio := yammmtest.CostRatio(r, 16, 4, func(n int) time.Duration {
				if n == c.size {
					return c.cost
				}
				return time.Millisecond
			})
			assert.Contains(t, r.fatal, "raise the size")
			assert.Zero(t, ratio)
		})
	}
}

func TestCostRatio_RefusesASizeWithNoEightTimesSize(t *testing.T) {
	t.Parallel()
	for _, small := range []int{0, -1, math.MaxInt/8 + 1} {
		t.Run(strconv.Itoa(small), func(t *testing.T) {
			t.Parallel()
			r := &recorder{TB: t}
			runs := 0
			ratio := yammmtest.CostRatio(r, 16, small, func(int) time.Duration {
				runs++
				return time.Millisecond
			})
			assert.Contains(t, r.fatal, "positive size")
			assert.Zero(t, ratio)
			assert.Zero(t, runs)
		})
	}
}
