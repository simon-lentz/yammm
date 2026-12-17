package graph_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/instancetest"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// loadFromDisk loads testdata/composed.yammm, whose file-backed identities carry a path.
func loadFromDisk(t *testing.T) schema.Schema {
	t.Helper()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)
	path, err := filepath.Abs(filepath.Join("testdata", "composed.yammm"))
	if err != nil {
		t.Fatalf("abs testdata path: %v", err)
	}
	s, loadErr := schema.Load(t.Context(), path)
	if loadErr != nil {
		t.Fatalf("load %s: %s", path, loadErr)
	}
	return s
}

func loadFromDiskAt(t *testing.T, file string) schema.Schema {
	t.Helper()
	text, err := os.ReadFile(filepath.Join("testdata", "composed.yammm"))
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	if err := os.WriteFile(file, text, 0o600); err != nil {
		t.Fatalf("write schema: %v", err)
	}
	s, loadErr := schema.Load(t.Context(), file)
	if loadErr != nil {
		t.Fatalf("load %s: %s", file, loadErr)
	}
	return s
}

// orderWithNotes validates an Order holding one Section with a Note per id.
func orderWithNotes(t *testing.T, s schema.Schema, ids ...string) instance.ValidInstance {
	t.Helper()
	notes := make([]any, len(ids))
	for i, id := range ids {
		notes[i] = map[string]any{"note_id": id, "body": "b"}
	}
	return instancetest.Valid(t, s, "Order", map[string]any{
		"order_id": "o1",
		"customer": "c",
		"sections": []any{map[string]any{"section_id": "s1", "heading": "h", "notes": notes}},
		"invoice":  []any{map[string]any{"invoice_id": "inv1", "amount": "10"}},
		"stamp":    []any{map[string]any{"mark": "paid"}},
	})
}

// The tests below check nothing unless a type identity loaded from disk carries the checkout's path.
func TestFileLoadedSchema_RendersAnAbsolutePath(t *testing.T) {
	t.Parallel()
	s := loadFromDisk(t)
	typ, ok := s.Type("Order")
	if !ok {
		t.Fatal("Order not found")
	}
	if !filepath.IsAbs(typ.ID().SchemaPath().String()) {
		t.Fatalf("schema path %q is not absolute; this corpus is no longer file-backed",
			typ.ID().SchemaPath().String())
	}
}

// The corpus composes a (one) slot of a keyed part and of a keyless one.
func TestFileLoadedSchema_OneCompositionShapes(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)
	file := filepath.Join(t.TempDir(), "composed.yammm")
	s := loadFromDiskAt(t, file)
	ctx := t.Context()

	order := orderWithNotes(t, s, "n1")

	g := graph.New(s)
	if err := g.Add(ctx, order); err != nil {
		t.Fatalf("a (one) composition to a keyed and a keyless part was refused: %s", err)
	}

	roots := slices.Collect(g.Snapshot().InstancesOf(mustTypeID(t, s, "Order")))
	if len(roots) != 1 {
		t.Fatalf("got %d Order instances; want 1", len(roots))
	}

	// A (_:many) slot can hold one child too, so the declared cardinality is checked beside the count.
	orderType, ok := s.Type("Order")
	if !ok {
		t.Fatal("Order is not in the schema")
	}
	for _, rel := range []string{"INVOICE", "STAMP"} {
		if n := roots[0].ComposedCount(rel); n != 1 {
			t.Errorf("%s holds %d composed children; want 1", rel, n)
		}
		r, ok := orderType.Relation(rel)
		if !ok {
			t.Fatalf("%s is not a relation on Order", rel)
		}
		if r.IsMany() {
			t.Errorf("%s is declared (many); the fixture's whole point is a (one) slot", rel)
		}
	}
}
