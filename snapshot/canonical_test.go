package snapshot_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/snapshot"
)

// The bytes are edited after the marshal, so the load skips the integrity check.
func TestLoad_CanonicalizesNonConformingWireText(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadTemporalSchema(t)

	data, readErr := snapshot.Marshal(ctx, buildTemporalSnapshot(t, s, false))
	if err := readErr; err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	const canonical = `"created_at":"` + canonicalCreated + `"`
	const nonCanonical = `"created_at":"2026-08-19T12:00:00.500+00:00"`
	edited := strings.Replace(string(data), canonical, nonCanonical, 1)
	if edited == string(data) {
		t.Fatalf("fixture did not carry %s; the edit is a no-op", canonical)
	}

	loaded, readErr2 := snapshot.Unmarshal(ctx, []byte(edited), s, snapshot.WithIntegrityCheck(false))
	if err := readErr2; err != nil {
		t.Fatalf("Load: %v", err)
	}

	sensor := slices.Collect(loaded.InstancesOf(mustTypeID(t, s, "Sensor")))[0]
	v, ok := sensor.Property("created_at")
	if !ok {
		t.Fatal("created_at missing after load")
	}
	if got := v.Any(); got != canonicalCreated {
		t.Errorf("loaded created_at = %#v, want %q — Load did not render it", got, canonicalCreated)
	}
}
