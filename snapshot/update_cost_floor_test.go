//go:build unix

package snapshot_test

import (
	"context"
	"math"
	"runtime"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/internal/yammmtest"

	"github.com/simon-lentz/yammm/internal/costratio"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/snapshot"
)

// Skipped under -short and under the race detector, which slows the two sides by different factors;
// scripts/test.sh runs it without -race. It does not call t.Parallel, as a [costratio.CPUTime] measure
// requires.
func TestUpdateMetadataRatioFloor(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping the cost floor under -short")
	}
	raceskip.Skip(t)
	in := loadBenchInputs(t)
	ctx := context.Background()

	cpu := func(run func()) time.Duration {
		runtime.GC()
		start := costratio.CPUTime(t)
		run()
		return costratio.CPUTime(t) - start
	}
	update := func() {
		if _, err := snapshot.UpdateMetadata(ctx, in.data, yammmtest.ReplaceMetadata(in.newMeta)); err != nil {
			t.Fatalf("UpdateMetadata: %v", err)
		}
	}
	reMarshal := func() {
		loaded, err := snapshot.Unmarshal(ctx, in.data, in.schema)
		if err != nil {
			t.Fatalf("Unmarshal: %v", err)
		}
		if _, err := snapshot.Marshal(ctx, loaded, snapshot.WithMetadata(in.newMeta)); err != nil {
			t.Fatalf("Marshal: %v", err)
		}
	}

	fast, slow := time.Duration(math.MaxInt64), time.Duration(math.MaxInt64)
	for range 5 {
		fast = min(fast, cpu(update))
		slow = min(slow, cpu(reMarshal))
	}
	if fast <= 0 {
		t.Fatalf("UpdateMetadata measured %s of CPU time; the document is too small to time", fast)
	}
	ratio := float64(slow) / float64(fast)
	t.Logf("UpdateMetadata %s, Unmarshal + Marshal %s of CPU time: %.2fx", fast, slow, ratio)
	const floor = 3.0
	if ratio < floor {
		t.Errorf("Unmarshal + Marshal costs %.2fx UpdateMetadata's CPU time, below the %.2fx floor", ratio, floor)
	}
}
