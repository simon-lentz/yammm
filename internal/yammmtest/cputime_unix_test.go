//go:build unix

package yammmtest_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/yammmtest"
)

var sink int

// A loaded host can schedule the spin out, so the bound is low and it judges the best of five tries.
func TestCPUTime_CountsUserTime(t *testing.T) {
	best := 0.0
	for range 5 {
		cpuStart, wallStart := yammmtest.CPUTime(t), time.Now()
		for time.Since(wallStart) < 50*time.Millisecond {
			for i := range 1 << 12 {
				sink += i
			}
		}
		cpu, wall := yammmtest.CPUTime(t)-cpuStart, time.Since(wallStart)
		require.GreaterOrEqual(t, cpu, time.Duration(0))
		best = max(best, float64(cpu)/float64(wall))
	}
	assert.GreaterOrEqual(t, best, 0.1)
}
