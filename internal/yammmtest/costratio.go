package yammmtest

import (
	"math"
	"testing"
	"time"
)

// CostRatio returns run's cost at eight times small over its cost at small, each the fastest of up to five tries
// taken in turns. The large size gets no further try once the ratio is under limit, since one could only lower it.
// It fails tb for a size that has no eight-times size or whose fastest try measures no time.
func CostRatio(tb testing.TB, limit float64, small int, run func(n int) time.Duration) float64 {
	tb.Helper()
	if small <= 0 || small > math.MaxInt/8 {
		tb.Fatalf("size %d has no eight-times size; give a positive size up to %d", small, math.MaxInt/8)
		return 0
	}
	bestSmall, bestLarge := time.Duration(math.MaxInt64), time.Duration(math.MaxInt64)
	large := 0
	for turn := range 5 {
		bestSmall = min(bestSmall, run(small))
		// A faster small try can lift the ratio over the limit again, and the large size then gets the tries it left.
		for large <= turn && float64(bestLarge) >= limit*float64(bestSmall) {
			bestLarge = min(bestLarge, run(8*small))
			large++
		}
	}
	if bestSmall <= 0 || bestLarge <= 0 {
		tb.Fatalf("runs of size %d and %d measured %s and %s; raise the size until both measure time", small, 8*small, bestSmall, bestLarge)
		return 0
	}
	return float64(bestLarge) / float64(bestSmall)
}
