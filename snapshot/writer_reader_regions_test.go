package snapshot_test

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

const nestedSchema = `schema "nested"

type Root {
	id String primary
	*-> MID (many) Mid
}

part type Mid {
	id String primary
	*-> LEAF (many) Leaf
}

part type Leaf {
	id String primary
	label String
	*-> LEAF (many) Leaf
}
`

// identity_test.go's schemas have types on both sides and no edge between them.
const crossSchemaEdgeEntry = `schema "geo"

import "base.yammm" as base

type Anchor {
	id String primary
	depth Float
	--> DRAINS (_) base.Basin
}
`

const crossSchemaEdgeBase = `schema "base"

type Basin {
	id String primary
	area Float
}
`

// A document is the only entry point that sets each position's provenance directly.
func TestMarshal_ProvenanceSurvivesTheRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := testSchemaWithComposition(t)
	parentID := mustTypeID(t, s, "Parent")
	childID := mustTypeID(t, s, "Child")

	parts := snapparts.Parts{
		Types: []schema.TypeID{parentID},
		Instances: []snapparts.Instance{
			{
				TypeID:     parentID,
				PrimaryKey: immutable.WrapKey([]any{"p1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "p1", "name": "root"}),
				Provenance: instance.NewProvenance("parents.json", "$.rows[0]", location.Span{}),
				Composed: map[string][]snapparts.Instance{
					"CHILDREN": {{
						TypeID:     childID,
						PrimaryKey: immutable.WrapKey([]any{"c1"}),
						Properties: immutable.WrapProperties(map[string]any{"id": "c1", "value": "v"}),
						Provenance: instance.NewProvenance("children.json", "$.rows[1]", location.Span{}),
					}},
				},
			},
		},
	}

	built := snappartstest.Loaded(t, s, parts)
	data, readErr := snapshot.Marshal(ctx, built)
	if err := readErr; err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), "parents.json") || !strings.Contains(string(data), "children.json") {
		t.Fatalf("marshalled document carries no provenance:\n%s", data)
	}

	loaded, readErr := snapshot.Unmarshal(ctx, data, s)
	if err := readErr; err != nil {
		t.Fatalf("load: %v", err)
	}
	root, ok := loaded.InstanceByKey(parentID, graph.FormatKey("p1"))
	if !ok {
		t.Fatal("parent missing after round trip")
	}
	rp := root.Provenance()
	if rp.IsZero() {
		t.Fatal("root provenance is nil after the round trip")
	}
	if rp.SourceName() != "parents.json" {
		t.Errorf("root provenance source = %q, want %q", rp.SourceName(), "parents.json")
	}

	children := slices.Collect(root.Composed("CHILDREN"))
	if len(children) != 1 {
		t.Fatalf("CHILDREN = %d, want 1", len(children))
	}
	cp := children[0].Provenance()
	if cp.IsZero() {
		t.Fatal("composed-child provenance is nil after the round trip")
	}
	if cp.SourceName() != "children.json" {
		t.Errorf("child provenance source = %q, want %q", cp.SourceName(), "children.json")
	}
}

func TestMarshal_NestedCompositionSurvivesToDepthTwo(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), nestedSchema, "nested.yammm", schema.WithWarnings(warn))
	})
	if diagtest.Err(result) != nil {
		t.Fatalf("load nested schema: %s", result)
	}
	rootID := mustTypeID(t, s, "Root")

	parts := snapparts.Parts{
		Types: []schema.TypeID{rootID},
		Instances: []snapparts.Instance{
			{
				TypeID:     rootID,
				PrimaryKey: immutable.WrapKey([]any{"r1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "r1"}),
				Composed: map[string][]snapparts.Instance{
					"MID": {{
						TypeID:     mustTypeID(t, s, "Mid"),
						PrimaryKey: immutable.WrapKey([]any{"m1"}),
						Properties: immutable.WrapProperties(map[string]any{"id": "m1"}),
						Composed: map[string][]snapparts.Instance{
							"LEAF": {{
								TypeID:     mustTypeID(t, s, "Leaf"),
								PrimaryKey: immutable.WrapKey([]any{"l1"}),
								Properties: immutable.WrapProperties(map[string]any{"id": "l1", "label": "deep"}),
							}},
						},
					}},
				},
			},
		},
	}

	built := snappartstest.Loaded(t, s, parts)
	data, result := diagtest.Issues(t, func() ([]byte, error) {
		return snapshot.Marshal(ctx, built)
	})
	if err := diagtest.Err(result); err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"deep"`) {
		t.Fatalf("the depth-2 child never reached the wire:\n%s", data)
	}

	loaded, result := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(ctx, data, s, snapshot.WithWarnings(warn))
	})
	if err := diagtest.Err(result); err != nil {
		t.Fatalf("load: %v", err)
	}
	root, ok := loaded.InstanceByKey(rootID, graph.FormatKey("r1"))
	if !ok {
		t.Fatal("root missing after round trip")
	}
	mids := slices.Collect(root.Composed("MID"))
	if len(mids) != 1 {
		t.Fatalf("MID = %d, want 1", len(mids))
	}
	leaves := slices.Collect(mids[0].Composed("LEAF"))
	if len(leaves) != 1 {
		t.Fatalf("LEAF = %d, want 1 — the grandchild was dropped between marshal and load", len(leaves))
	}
	if got, ok := leaves[0].Properties().Get("label"); !ok || got.Any() != "deep" {
		t.Errorf("grandchild label = %v, want %q", got.Any(), "deep")
	}
}

func TestRoundTrip_ResolvedEdgeToImportedTypeTarget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
			"entry.yammm": []byte(crossSchemaEdgeEntry),
			"base.yammm":  []byte(crossSchemaEdgeBase),
		}, "entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."), schema.WithWarnings(warn))
	})
	if diagtest.Err(result) != nil {
		t.Fatalf("load cross-schema-with-edge fixture: %s", result)
	}

	anchorID := mustTypeIDIn(t, s, "", "Anchor")
	basinID := mustTypeIDIn(t, s, "base", "Basin")

	parts := snapparts.Parts{
		Types: []schema.TypeID{anchorID, basinID},
		Instances: []snapparts.Instance{
			{
				TypeID:     anchorID,
				PrimaryKey: immutable.WrapKey([]any{"a1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "a1", "depth": float64(3)}),
			},
			{
				TypeID:     basinID,
				PrimaryKey: immutable.WrapKey([]any{"b1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "b1", "area": float64(7)}),
			},
		},
		Edges: []snapparts.Edge{{
			Relation:   "DRAINS",
			SourceType: anchorID,
			SourceKey:  immutable.WrapKey([]any{"a1"}),
			TargetKey:  immutable.WrapKey([]any{"b1"}),
			Properties: immutable.WrapProperties(nil),
		}},
	}

	built := snappartstest.Loaded(t, s, parts)
	data, result := diagtest.Issues(t, func() ([]byte, error) {
		return snapshot.Marshal(ctx, built)
	})
	if err := diagtest.Err(result); err != nil {
		t.Fatalf("marshal: %v", err)
	}
	loaded, result := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(ctx, data, s, snapshot.WithWarnings(warn))
	})
	if err := diagtest.Err(result); err != nil {
		t.Fatalf("load: %v", err)
	}

	anchor, ok := loaded.InstanceByKey(anchorID, graph.FormatKey("a1"))
	if !ok {
		t.Fatal("anchor missing after round trip")
	}
	edges := slices.Collect(loaded.EdgesFrom(anchor))
	if len(edges) != 1 {
		t.Fatalf("edges from anchor = %d, want 1", len(edges))
	}
	target := edges[0].Target()
	if target.TypeID() != basinID {
		t.Errorf("edge target identity = %s, want %s — the cross-schema target lost its identity",
			target.TypeID(), basinID)
	}
	if target.PrimaryKey().String() != graph.FormatKey("b1") {
		t.Errorf("edge target key = %s, want %s", target.PrimaryKey().String(), graph.FormatKey("b1"))
	}
}

func TestUpdateMetadata_PreservesAnIntShapedBodyThatReMarshalHeals(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadWireTestSchema(t)
	snap := buildWireTestSnapshot(t, s, float64(2), []any{float64(1)})

	// Marshal writes the healed form, so the int shape is put back by hand and the document sealed again.
	written, readErr := snapshot.Marshal(ctx, snap)
	if err := readErr; err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if !bytes.Contains(written, []byte(`"reading":2.0`)) {
		t.Fatalf("fixture does not carry the healed form to un-heal:\n%s", written)
	}
	intShaped := rehashDocument(t, bytes.Replace(written, []byte(`"reading":2.0`), []byte(`"reading":2`), 1))
	if !bytes.Contains(intShaped, []byte(`"reading":2,`)) {
		t.Fatalf("fixture is not int-shaped:\n%s", intShaped)
	}

	updated, readErr := snapshot.UpdateMetadata(ctx, intShaped, yammmtest.ReplaceMetadata(map[string]string{"stage": "done"}))
	if err := readErr; err != nil {
		t.Fatalf("UpdateMetadata: %v", err)
	}

	loaded, readErr := snapshot.Unmarshal(ctx, intShaped, s)
	if err := readErr; err != nil {
		t.Fatalf("load: %v", err)
	}
	healed, readErr := snapshot.Marshal(ctx, loaded)
	if err := readErr; err != nil {
		t.Fatalf("re-marshal: %v", err)
	}

	if !bytes.Contains(updated, []byte(`"reading":2,`)) {
		t.Errorf("UpdateMetadata healed the body; it must reuse the input's bytes verbatim:\n%s", updated)
	}
	if !bytes.Contains(healed, []byte(`"reading":2.0`)) {
		t.Errorf("Marshal(Load(x)) did not heal the int-shaped float:\n%s", healed)
	}
}

// A document under this schema holds many edges that agree on all but the relation.
var parallelEdgeSchema = func() string {
	var src strings.Builder
	src.WriteString("schema \"parallel\"\n\ntype Node {\n\tid String primary\n")
	for _, r := range parallelRelations {
		src.WriteString("\t--> R" + string(r) + " (_:many) Node { w Float }\n")
	}
	src.WriteString("}\n")
	return src.String()
}()

const parallelRelations = "ABCDEFGHIJKLMNOP"

// The reader reads each root's edge lists in map order and the sort is not stable, so only a total edge order
// keeps the bytes. Go's sort is stable below a dozen elements, so a small fixture always passes.
func TestLoad_ParallelEdgeOrderIsDeterministic(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, loadErr := schema.LoadString(t.Context(), parallelEdgeSchema, "parallel.yammm")
	if loadErr != nil {
		t.Fatalf("load parallel schema: %s", loadErr)
	}
	typ, ok := s.Type("Node")
	if !ok {
		t.Fatal("Node missing")
	}
	id := typ.ID()

	node := func(k string) snapparts.Instance {
		return snapparts.Instance{
			TypeID:     id,
			PrimaryKey: immutable.WrapKey([]any{k}),
			Properties: immutable.WrapProperties(map[string]any{"id": k}),
		}
	}
	var edges []snapparts.Edge
	weight := 0.0
	for _, r := range parallelRelations {
		for _, target := range []string{"n2", "n3", "n4"} {
			weight++
			edges = append(edges, snapparts.Edge{
				Relation:   "R" + string(r),
				SourceType: id, SourceKey: immutable.WrapKey([]any{"n1"}),
				TargetKey:  immutable.WrapKey([]any{target}),
				Properties: immutable.WrapProperties(map[string]any{"w": weight}),
			})
		}
	}
	built := snappartstest.Loaded(t, s, snapparts.Parts{
		Types: []schema.TypeID{id},
		Instances: []snapparts.Instance{
			node("n1"),
			node("n2"),
			node("n3"),
			node("n4"),
		},
		Edges: edges,
	})
	if len(slices.Collect(built.Edges())) != len(edges) {
		t.Fatalf("fixture is vacuous: %d edges survived assembly, want %d", len(slices.Collect(built.Edges())), len(edges))
	}

	first, readErr := snapshot.Marshal(ctx, built)
	if err := readErr; err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for i := range 16 {
		loaded, readErr := snapshot.Unmarshal(ctx, first, s)
		if err := readErr; err != nil {
			t.Fatalf("load: %v", err)
		}
		again, readErr2 := snapshot.Marshal(ctx, loaded)
		if err := readErr2; err != nil {
			t.Fatalf("re-marshal: %v", err)
		}
		if !bytes.Equal(first, again) {
			t.Fatalf("reload %d produced different bytes: the round trip depends on map iteration order", i)
		}
	}
}
