//go:build unix

package snapshot_test

import (
	"math"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// Skipped under -short and under the race detector, which slows the two sides by different factors;
// scripts/test.sh runs it without -race. It does not call t.Parallel, as a [yammmtest.CPUTime] measure
// requires.
func TestUpdateMetadata_CostsAThirdOfARemarshalAtMost(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping the cost floor under -short")
	}
	raceskip.Skip(t)
	in := loadBenchInputs(t)
	ctx := t.Context()

	cpu := func(run func()) time.Duration {
		runtime.GC()
		start := yammmtest.CPUTime(t)
		run()
		return yammmtest.CPUTime(t) - start
	}
	update := func() {
		_, err := snapshot.UpdateMetadata(ctx, in.data, yammmtest.ReplaceMetadata(in.newMeta))
		require.NoError(t, err)
	}
	reMarshal := func() {
		loaded, err := snapshot.Unmarshal(ctx, in.data, in.schema)
		require.NoError(t, err)
		_, err = snapshot.Marshal(ctx, loaded, snapshot.WithMetadata(in.newMeta))
		require.NoError(t, err)
	}

	fast, slow := time.Duration(math.MaxInt64), time.Duration(math.MaxInt64)
	for range 5 {
		fast = min(fast, cpu(update))
		slow = min(slow, cpu(reMarshal))
	}
	require.Positive(t, fast, "the document is too small to time")
	ratio := float64(slow) / float64(fast)
	t.Logf("UpdateMetadata %s, Unmarshal + Marshal %s of CPU time: %.2fx", fast, slow, ratio)
	assert.GreaterOrEqual(t, ratio, 3.0, "Unmarshal + Marshal over UpdateMetadata's CPU time")
}
