package snapshot_test

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/instancetest"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

const typeBindingSchema = `schema "geo"

type County {
	fips String primary
	name String required
}
`

// Two loads of identical text under two module roots have one StructuralHash and different type identities.
func loadUnderModuleRoot(t *testing.T, moduleRoot string) schema.Schema {
	t.Helper()
	s, err := schema.LoadSourcesWithEntry(t.Context(),
		map[string][]byte{"geo.yammm": []byte(typeBindingSchema)}, "geo.yammm", schema.WithModuleRoot(moduleRoot))
	if err != nil {
		t.Fatalf("load under %q: %v", moduleRoot, err)
	}
	return s
}

// The identities do not depend on the process.
func loadUnderSyntheticRoot(t *testing.T, root string) schema.Schema {
	t.Helper()
	s, err := schema.LoadSourcesWithEntry(t.Context(),
		map[string][]byte{"geo.yammm": []byte(typeBindingSchema)}, "geo.yammm",
		schema.WithSourcesOnly(true), schema.WithSyntheticRoot(root))
	if err != nil {
		t.Fatalf("load under %q: %v", root, err)
	}
	return s
}

func marshalCounty(t *testing.T, s schema.Schema) []byte {
	t.Helper()
	county, ok := s.Type("County")
	if !ok {
		t.Fatal("fixture is missing County")
	}
	id := county.ID()
	built := snappartstest.Loaded(t, s, snapparts.Parts{
		Types: []schema.TypeID{id},
		Instances: []snapparts.Instance{
			{
				TypeID:     id,
				PrimaryKey: immutable.WrapKey([]any{"01001"}),
				Properties: immutable.WrapProperties(map[string]any{"fips": "01001", "name": "Autauga"}),
			},
		},
	})
	data, err := snapshot.Marshal(t.Context(), built)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return data
}

func headerOf(t *testing.T, data []byte) *snapshot.Header {
	t.Helper()
	header, err := snapshot.ReadHeader(t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatalf("header-only read: %v", err)
	}
	return header
}

func mustBind(t *testing.T, data []byte, s schema.Schema, what string) {
	t.Helper()
	if !headerOf(t, data).SchemaHashMatches(s) {
		t.Fatalf("%s: the header does not classify the document as current", what)
	}
	loaded, err := snapshot.Unmarshal(t.Context(), data, s)
	if err != nil {
		t.Fatalf("%s: full load: %v", what, err)
	}
	if loaded.IsZero() {
		t.Fatalf("%s: expected a loaded snapshot", what)
	}
}

// StructuralHash excludes source paths, so a table keyed by path would leave every row unbindable under a
// matching hash.
func TestTypeTable_PathMoveDoesNotUnbindRows(t *testing.T) {
	t.Parallel()

	written := loadUnderModuleRoot(t, "/project")
	read := loadUnderModuleRoot(t, "/elsewhere")
	mustBind(t, marshalCounty(t, written), read, "a schema loaded from another directory")
}

func TestSyntheticRoot_SnapshotReadsBackFromAnotherWorkingDirectory(t *testing.T) {
	// t.Chdir forbids t.Parallel.
	written := loadUnderSyntheticRoot(t, "embedded://app")
	data := marshalCounty(t, written)

	t.Chdir(t.TempDir())

	mustBind(t, data, loadUnderSyntheticRoot(t, "embedded://app"), "the synthetic root from another working directory")

	// A "." module root resolves against the working directory, so every type has another source path here.
	mustBind(t, data, loadUnderModuleRoot(t, "."), "a cwd-derived load")
}

const layoutEntry = `schema "app"

import "lib/item" as x

type Item {
	id String primary
	--> HOLDS (_:one) x.Item
}
`

const layoutLib = `schema "lib"

type Item {
	id String primary
	--> NEXT (_:one) Item
}
`

// Moving the entry file moves its source path past the library's while both texts and schema names stay. Both
// schemas declare Item, so only the schema name tells their identities apart.
func loadLayout(t *testing.T, entryPath string) schema.Schema {
	t.Helper()
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		entryPath:        []byte(layoutEntry),
		"lib/item.yammm": []byte(layoutLib),
	}, entryPath, schema.WithSourcesOnly(true), schema.WithModuleRoot("/project"))
	if err != nil {
		t.Fatalf("load with the entry at %s: %v", entryPath, err)
	}
	return s
}

// Keys resolve on the host, so the library's path is read from the closure.
func entryAfterLibrary(t *testing.T, s schema.Schema) bool {
	t.Helper()
	for member := range s.Closure() {
		if member.Name() == "lib" {
			return s.SourceID().String() > member.SourceID().String()
		}
	}
	t.Fatal("the closure holds no schema lib")
	return false
}

// layoutGraph has each schema's type source one edge, one unresolved record and one duplicate.
func layoutGraph(t *testing.T, s schema.Schema) graph.Snapshot {
	t.Helper()
	g := graph.New(s)
	target := func(key string) map[string]any { return map[string]any{"_target_id": key} }
	adds := []struct {
		typeName string
		props    map[string]any
	}{
		{"Item", map[string]any{"id": "k", "holds": target("k")}},
		{"Item", map[string]any{"id": "k", "holds": target("k")}},
		{"Item", map[string]any{"id": "a2", "holds": target("gone")}},
		{"x.Item", map[string]any{"id": "k", "next": target("gone")}},
		{"x.Item", map[string]any{"id": "k", "next": target("gone")}},
		{"x.Item", map[string]any{"id": "j", "next": target("k")}},
	}
	for _, add := range adds {
		err := g.Add(t.Context(), instancetest.Valid(t, s, add.typeName, add.props))
		if err != nil && !errors.Is(err, diag.E_DUPLICATE_PK) {
			t.Fatalf("add %s %v: %v", add.typeName, add.props["id"], err)
		}
	}
	return g.Snapshot()
}

func typeNames(snap graph.Snapshot) []string {
	var names []string
	for _, id := range snap.Types() {
		names = append(names, schema.TagForm(snap.Schema(), id))
	}
	return names
}

func edgeSources(snap graph.Snapshot) []string {
	var names []string
	for e := range snap.Edges() {
		names = append(names, schema.TagForm(snap.Schema(), e.Source().TypeID()))
	}
	return names
}

// A document's bytes follow the schema names, not the source paths.
func TestMarshal_ClosureLayoutDoesNotMoveBytes(t *testing.T) {
	t.Parallel()

	atRoot, inDir := loadLayout(t, "main.yammm"), loadLayout(t, "a/main.yammm")
	if entryAfterLibrary(t, atRoot) == entryAfterLibrary(t, inDir) {
		t.Fatal("fixture is vacuous: the two layouts order the entry and the library alike")
	}
	a, b := layoutGraph(t, atRoot), layoutGraph(t, inDir)
	if n, u, d := len(slices.Collect(a.Edges())), len(slices.Collect(a.Unresolved())), len(slices.Collect(a.Duplicates())); n != 2 || u != 2 || d != 2 {
		t.Fatalf("fixture is vacuous: %d edges, %d unresolved, %d duplicates, want 2 of each", n, u, d)
	}
	if an, bn := typeNames(a), typeNames(b); !slices.Equal(an, bn) {
		t.Errorf("Types orders one closure in two layouts as %v and %v", an, bn)
	}
	if an, bn := edgeSources(a), edgeSources(b); !slices.Equal(an, bn) {
		t.Errorf("Edges orders one closure in two layouts by source as %v and %v", an, bn)
	}
	ab, err := snapshot.Marshal(t.Context(), a)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	bb, err := snapshot.Marshal(t.Context(), b)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !bytes.Equal(ab, bb) {
		t.Errorf("one closure in two layouts writes two documents:\n%s\n---\n%s", ab, bb)
	}
}
