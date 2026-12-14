package snapshot_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/internal/instancetest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
	"github.com/simon-lentz/yammm/snapshot/snapshottest"
)

// crossSchemaSources gives the graph an instance whose tag form is alias-qualified.
var crossSchemaSources = map[string][]byte{
	"entry.yammm": []byte(`schema "geo"

import "base.yammm" as base

type Anchor {
	id String primary
	depth Float
}
`),
	"base.yammm": []byte(`schema "base"

type Basin {
	id String primary
	area Float
}
`),
}

func loadCrossSchema(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.LoadSourcesWithEntry(t.Context(), crossSchemaSources, "entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	if err != nil {
		t.Fatalf("load cross-schema fixture: %s", err)
	}
	return s
}

// The relation's name differs from its target's, so a reader that derived the type from it would rebind the
// child.
func TestRoundTrip_ComposedChildKeepsTypeIdentity(t *testing.T) {
	ctx := context.Background()
	s := loadWireTestSchema(t)
	snap := buildWireTestSnapshot(t, s, float64(2), []any{float64(1)})

	data, readErr := snapshot.Marshal(ctx, snap)
	if err := readErr; err != nil {
		t.Fatalf("marshal: %v", err)
	}
	loaded, readErr := snapshot.Unmarshal(ctx, data, s)
	if err := readErr; err != nil {
		t.Fatalf("load: %v", err)
	}

	sensor, ok := loaded.InstanceByKey(tidOf(t, s, "Sensor"), graph.FormatKey("s1"))
	if !ok {
		t.Fatal("sensor s1 missing after round trip")
	}
	children := slices.Collect(sensor.Composed("PARTS"))
	if len(children) != 1 {
		t.Fatalf("PARTS children = %d, want 1", len(children))
	}
	child := children[0]
	if got := child.TypeName(); got != "Part" {
		t.Errorf("child TypeName = %q, want %q — the relation name replaced the type", got, "Part")
	}
	if child.TypeID().IsZero() {
		t.Error("child TypeID is zero — the child lost its type identity across the round trip")
	}
	if got := child.TypeID().Name(); got != "Part" {
		t.Errorf("child TypeID name = %q, want %q", got, "Part")
	}
}

func TestDiffSnapshots_SeesComposedChildType(t *testing.T) {
	ctx := context.Background()
	s := loadWireTestSchema(t)
	snap := buildWireTestSnapshot(t, s, float64(2), []any{float64(1)})
	snapshottest.AssertRoundTrip(t, snap)

	data, readErr := snapshot.Marshal(ctx, snap)
	if err := readErr; err != nil {
		t.Fatalf("marshal: %v", err)
	}
	loaded, readErr := snapshot.Unmarshal(ctx, data, s)
	if err := readErr; err != nil {
		t.Fatalf("load: %v", err)
	}
	snapshottest.DiffSnapshots(t, snap, loaded)
}

func TestRoundTrip_CrossSchemaInstance(t *testing.T) {
	ctx := context.Background()
	s := loadCrossSchema(t)

	anchor := mustValidInstance(t, s, "Anchor", []any{"a1"},
		map[string]any{"id": "a1", "depth": float64(3)})
	imported := instancetest.Valid(t, s, "base.Basin", map[string]any{"id": "b1", "area": float64(7)})
	snap := snapshottest.BuildSnapshot(t, s, anchor, imported)

	data, readErr := snapshot.Marshal(ctx, snap)
	if err := readErr; err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"name":"Basin"`) {
		t.Fatalf("marshalled types table does not carry the imported identity:\n%s", data)
	}

	loaded, readErr := snapshot.Unmarshal(ctx, data, s)
	if err := readErr; err != nil {
		t.Fatalf("load rejected a document Marshal produced: %v", err)
	}
	if _, ok := loaded.InstanceByKey(tidOf(t, s, "base.Basin"), graph.FormatKey("b1")); !ok {
		t.Error("imported-type instance missing after round trip")
	}
	snapshottest.AssertRoundTrip(t, snap)
}
