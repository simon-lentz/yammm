package yammmtest

import (
	"math"
	"testing"
	"time"
)

// CostRatio returns run's cost at eight times small over its cost at small, each the fastest of five tries taken
// in turns. It fails tb for a size that has no eight-times size or whose fastest try measures no time.
func CostRatio(tb testing.TB, small int, run func(n int) time.Duration) float64 {
	tb.Helper()
	if small <= 0 || small > math.MaxInt/8 {
		tb.Fatalf("size %d has no eight-times size; give a positive size up to %d", small, math.MaxInt/8)
		return 0
	}
	bestSmall, bestLarge := time.Duration(math.MaxInt64), time.Duration(math.MaxInt64)
	for range 5 {
		bestSmall = min(bestSmall, run(small))
		bestLarge = min(bestLarge, run(8*small))
	}
	if bestSmall <= 0 || bestLarge <= 0 {
		tb.Fatalf("runs of size %d and %d measured %s and %s; raise the size until both measure time", small, 8*small, bestSmall, bestLarge)
		return 0
	}
	return float64(bestLarge) / float64(bestSmall)
}
