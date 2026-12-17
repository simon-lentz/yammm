package snapshot_test

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

func hasCode(result diag.Result, code diag.Code) bool {
	for issue := range result.Issues() {
		if issue.Code() == code {
			return true
		}
	}
	return false
}

// The entry schema has no name for the child's type, which is addressed through its parent.
func TestImportSnapshot_KeepsATransitivelyImportedComposedChild(t *testing.T) {
	t.Parallel()
	s := loadIdentitySchema(t)

	siteID := mustTypeIDIn(t, s, "", "Site")
	deepPart := mustDeepTypeID(t, s, "Part")
	if _, addressable := schema.AddressableTag(s, deepPart); addressable {
		t.Fatal("fixture is vacuous: the entry schema can name deep.Part")
	}

	basePart := mustTypeIDIn(t, s, "base", "Part")
	built := snappartstest.Loaded(t, s, snapparts.Parts{
		Types: []schema.TypeID{siteID},
		Instances: []snapparts.Instance{
			{
				TypeID:     siteID,
				PrimaryKey: immutable.WrapKey([]any{"site1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "site1"}),
				Composed: map[string][]snapparts.Instance{
					"IMPORTED": {{
						TypeID:     basePart,
						PrimaryKey: immutable.WrapKey([]any{"bp1"}),
						Properties: immutable.WrapProperties(map[string]any{"name": "bp1", "mass": float64(1)}),
						Composed: map[string][]snapparts.Instance{
							"DEEP": {{
								TypeID:     deepPart,
								PrimaryKey: immutable.WrapKey([]any{"dp1"}),
								Properties: immutable.WrapProperties(map[string]any{"name": "dp1", "density": float64(2)}),
							}},
						},
					}},
				},
			},
		},
	})

	after := graph.NewFromSnapshot(built).Snapshot()
	roots := slices.Collect(after.InstancesOf(siteID))
	if len(roots) != 1 {
		t.Fatalf("importing dropped the root: want 1, got %d", len(roots))
	}
	parents := slices.Collect(roots[0].Composed("IMPORTED"))
	if len(parents) != 1 {
		t.Fatalf("importing dropped the base.Part child: want 1, got %d", len(parents))
	}
	children := slices.Collect(parents[0].Composed("DEEP"))
	if len(children) != 1 {
		t.Fatalf("importing a transitively imported child dropped it: want 1, got %d", len(children))
	}
	if got := children[0].TypeID(); got != deepPart {
		t.Errorf("the child carries type %s, want %s", got, deepPart)
	}
}

// sameNameBeacons holds the entry schema's Beacon beside base's: their tags differ, and their bare names do
// not.
func sameNameBeacons(t *testing.T, s schema.Schema) (graph.Snapshot, schema.TypeID, schema.TypeID) {
	t.Helper()
	localBeacon := mustTypeIDIn(t, s, "", "Beacon")
	importedBeacon := mustTypeIDIn(t, s, "base", "Beacon")
	if localBeacon.Name() != importedBeacon.Name() {
		t.Fatalf("fixture is vacuous: the two Beacons have different names (%q, %q)",
			localBeacon.Name(), importedBeacon.Name())
	}
	if tagForm(s, localBeacon) == tagForm(s, importedBeacon) {
		t.Fatalf("fixture is vacuous: two addressable types render one tag (%q)", tagForm(s, localBeacon))
	}
	for _, id := range []schema.TypeID{localBeacon, importedBeacon} {
		if _, addressable := schema.AddressableTag(s, id); !addressable {
			t.Fatalf("fixture is vacuous: %s is not addressable, so it cannot hold a root", id)
		}
	}
	beacon := func(id schema.TypeID, key string) snapparts.Instance {
		return snapparts.Instance{
			TypeID:     id,
			PrimaryKey: immutable.WrapKey([]any{key}),
			Properties: immutable.WrapProperties(map[string]any{"id": key, "power": float64(1)}),
		}
	}
	built := snappartstest.Loaded(t, s, snapparts.Parts{
		Types: []schema.TypeID{localBeacon, importedBeacon},
		Instances: []snapparts.Instance{
			beacon(localBeacon, "local1"),
			beacon(importedBeacon, "imported1"),
		},
	})
	return built, localBeacon, importedBeacon
}

func TestLoad_SeparatesOneNameTwoSchemasDeclare(t *testing.T) {
	t.Parallel()
	s := loadIdentitySchema(t)

	built, localBeacon, importedBeacon := sameNameBeacons(t, s)
	if got := len(slices.Collect(built.InstancesOf(localBeacon))); got != 1 {
		t.Errorf("the local Beacon was merged away: want 1 instance, got %d", got)
	}
	if got := len(slices.Collect(built.InstancesOf(importedBeacon))); got != 1 {
		t.Errorf("the imported Beacon was merged away: want 1 instance, got %d", got)
	}
}

func TestGraphSnapshot_SeparatesOneNameTwoSchemasDeclare(t *testing.T) {
	t.Parallel()
	s := loadIdentitySchema(t)

	built, _, _ := sameNameBeacons(t, s)
	after := graph.NewFromSnapshot(built).Snapshot()

	var count int
	for range after.Instances() {
		count++
	}
	if count != 2 {
		t.Errorf("Graph.Snapshot merged two types sharing one name: want 2 instances, got %d", count)
	}
}

func TestRoundTrip_SeparatesOneNameTwoSchemasDeclare(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)

	built, localBeacon, importedBeacon := sameNameBeacons(t, s)
	data, readErr := snapshot.Marshal(ctx, built)
	if err := readErr; err != nil {
		t.Fatalf("marshal: %v", err)
	}
	loaded, readErr := snapshot.Unmarshal(ctx, data, s)
	if err := readErr; err != nil {
		t.Fatalf("load rejected a document Marshal produced: %v\n%s", err, data)
	}
	if got := len(slices.Collect(loaded.InstancesOf(localBeacon))); got != 1 {
		t.Errorf("the local Beacon did not survive the round trip: got %d\n%s", got, data)
	}
	if got := len(slices.Collect(loaded.InstancesOf(importedBeacon))); got != 1 {
		t.Errorf("the imported Beacon did not survive the round trip: got %d\n%s", got, data)
	}
}

// The source type is imported, so its tag is alias-qualified.
func TestImportSnapshot_ResolvesJSONFieldForImportedSource(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, err := schema.LoadSourcesWithEntry(ctx, map[string][]byte{
		"entry.yammm": []byte("schema \"entry\"\n\nimport \"base.yammm\" as base\n\ntype Anchor {\n\tid String primary\n}\n"),
		"base.yammm":  []byte("schema \"base\"\n\ntype Basin {\n\tid String primary\n\t--> NEAR (one:one) Basin\n}\n"),
	}, "entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	if err != nil {
		t.Fatalf("load: %s", err)
	}

	basinID := mustTypeIDIn(t, s, "base", "Basin")
	built := snappartstest.Loaded(t, s, snapparts.Parts{
		Types: []schema.TypeID{basinID},
		Instances: []snapparts.Instance{
			{
				TypeID:     basinID,
				PrimaryKey: immutable.WrapKey([]any{"b1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "b1"}),
			},
		},
		Unresolved: []snapparts.Unresolved{{
			SourceType: basinID,
			SourceKey:  immutable.WrapKey([]any{"b1"}),
			Relation:   "NEAR",
			TargetKey:  immutable.WrapKey([]any{"gone"}),
			Reason:     "target_missing",
		}},
	})

	checked := diagtest.Failures(t, graph.NewFromSnapshot(built).Check(ctx))

	var seen bool
	field := "<none>"
	for issue := range checked.Issues() {
		if issue.Code() != diag.E_UNRESOLVED_REQUIRED {
			continue
		}
		seen = true
		for _, d := range issue.Details() {
			if d.Key == diag.DetailKeyJSONField {
				field = d.Value
			}
		}
	}
	if !seen {
		t.Fatalf("no %s issue was reported: %s", diag.E_UNRESOLVED_REQUIRED, checked)
	}
	if field != "near" {
		t.Errorf("the %s detail is %q, want the relation's field name %q", diag.DetailKeyJSONField, field, "near")
	}
}

func TestInfo_InstanceCountsKeyedByIdentity(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)
	built, localBeacon, importedBeacon := sameNameBeacons(t, s)

	data, readErr := snapshot.Marshal(ctx, built)
	if readErr != nil {
		t.Fatalf("marshal: %v", readErr)
	}
	info, readErr2 := snapshot.Stat(ctx, data)
	if err := readErr2; err != nil {
		t.Fatalf("info: %v", err)
	}

	localRef := snapshot.TypeRef{Schema: schemaNameOf(t, s, localBeacon), Name: localBeacon.Name()}
	baseRef := snapshot.TypeRef{Schema: schemaNameOf(t, s, importedBeacon), Name: importedBeacon.Name()}
	if localRef == baseRef {
		t.Fatal("fixture is vacuous: the two Beacons share one TypeRef")
	}
	if got := info.InstanceCounts[localRef]; got != 1 {
		t.Errorf("InstanceCounts[%s] = %d, want 1", localRef, got)
	}
	if got := info.InstanceCounts[baseRef]; got != 1 {
		t.Errorf("InstanceCounts[%s] = %d, want 1", baseRef, got)
	}
	if info.TotalInstances != 2 {
		t.Errorf("TotalInstances = %d, want 2", info.TotalInstances)
	}
	sum := 0
	for _, c := range info.InstanceCounts {
		sum += c
	}
	if sum != info.TotalInstances {
		t.Errorf("per-type counts sum to %d, total says %d", sum, info.TotalInstances)
	}
}

const typeRefRendered = "a#Person"

func sampleTypeRef() snapshot.TypeRef {
	return snapshot.TypeRef{Schema: "a", Name: "Person"}
}

// schema.TypeID renders "path:name", and TypeRef "schema#name".
func TestTypeRef_RendersSchemaHashName(t *testing.T) {
	t.Parallel()
	ref := sampleTypeRef()

	if got := ref.String(); got != typeRefRendered {
		t.Errorf("String() = %q, want %q", got, typeRefRendered)
	}
	text, err := ref.MarshalText()
	if err != nil {
		t.Fatalf("MarshalText: %v", err)
	}
	if string(text) != typeRefRendered {
		t.Errorf("MarshalText() = %q, want %q", text, typeRefRendered)
	}
}

// A map[TypeRef]int has no JSON encoding without a text marshaler for its key.
func TestTypeRef_SerializesAsAStringKey(t *testing.T) {
	t.Parallel()

	enc, err := json.Marshal(map[snapshot.TypeRef]int{sampleTypeRef(): 2})
	if err != nil {
		t.Fatalf("marshal a TypeRef-keyed map: %v", err)
	}
	if want := `{"` + typeRefRendered + `":2}`; string(enc) != want {
		t.Errorf("marshalled map as %s, want %s", enc, want)
	}

	list, err := json.Marshal([]snapshot.TypeRef{sampleTypeRef()})
	if err != nil {
		t.Fatalf("marshal a TypeRef slice: %v", err)
	}
	if want := `["` + typeRefRendered + `"]`; string(list) != want {
		t.Errorf("marshalled slice as %s, want %s", list, want)
	}
}

// A type name holds no '#', so the rendering is injective over the values yammm produces, but not over an
// arbitrary TypeRef. docs/API.md states that TypeRef is write-only.
func TestTypeRef_IsWriteOnly(t *testing.T) {
	t.Parallel()

	var ref snapshot.TypeRef
	if err := json.Unmarshal([]byte(`"`+typeRefRendered+`"`), &ref); err == nil {
		t.Error("TypeRef decoded from its rendered form: it gained UnmarshalText, so its godoc and the write-only statement in docs/API.md need updating with it")
	}

	var info snapshot.Header
	if err := json.Unmarshal([]byte(`{"Types":["`+typeRefRendered+`"]}`), &info); err == nil {
		t.Error("Header decoded from the form yammm snapshot info writes; the surfaces are documented as one-way")
	}
}

// schemaNameOf returns the declared name of the closure member that declares id.
func schemaNameOf(t *testing.T, s schema.Schema, id schema.TypeID) string {
	t.Helper()
	for cs := range s.Closure() {
		if cs.SourceID() == id.SchemaPath() {
			return cs.Name()
		}
	}
	t.Fatalf("no closure member declares %s", id)
	return ""
}
