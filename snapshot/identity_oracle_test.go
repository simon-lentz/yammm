package snapshot_test

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

// The expected identities come from the caller's input and the schema's import table, so a marshal rule and a
// decode rule wrong in agreement still fail.

const identityEntrySource = `schema "geo"

import "base.yammm" as base

part type Part {
	name String primary
	weight Float
	*-> SEGMENTS (many) Segment
}

part type Segment {
	id String primary
	span Float
}

type Anchor {
	id String primary
	depth Float
}

type Site {
	id String primary
	*-> PARTS (many) Part
	*-> MAIN (_:one) Part
	*-> IMPORTED (many) base.Part
}

// Beacon is declared here, in base and in deep. The entry schema names the
// first two, and their tags differ; it cannot name deep's, which base alone
// imports, so deep's holds a root by its identity alone.
type Beacon {
	id String primary
	power Float
}
`

const identityBaseSource = `schema "base"

import "deep.yammm" as deep

part type Part {
	name String primary
	mass Float
	*-> DEEP (many) deep.Part
}

type Basin {
	id String primary
	area Float
	--> NEAR (_) Basin {
		strength Float
	}
}

// Marker is declared here and in deep, and nowhere in the entry schema. That
// is the only shape a bare tag can be ambiguous in: a name the entry schema
// cannot resolve locally and more than one closure schema declares.
type Marker {
	id String primary
}

// Beacon is declared here and in the entry schema. Both are addressable — the
// entry schema names this one "base.Beacon" and its own one "Beacon" — so the
// two tags differ while the bare NAME does not. That is identity keying without
// a collision: a position keyed by TypeID separates them and one keyed by the
// bare name merges them.
type Beacon {
	id String primary
	power Float
}
`

// identityDeepSource is reachable only through base, so the entry schema holds no alias for it.
const identityDeepSource = `schema "deep"

part type Part {
	name String primary
	density Float
}

type Probe {
	id String primary
	reading Float
}

type Marker {
	id String primary
}

type Beacon {
	id String primary
	power Float
	--> LINK (_) Beacon
}
`

func loadIdentitySchema(t *testing.T) schema.Schema {
	t.Helper()
	sources := map[string][]byte{
		"entry.yammm": []byte(identityEntrySource),
		"base.yammm":  []byte(identityBaseSource),
		"deep.yammm":  []byte(identityDeepSource),
	}
	s, err := schema.LoadSourcesWithEntry(t.Context(), sources, "entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	if err != nil {
		t.Fatalf("load identity fixture: %s", err)
	}
	return s
}

// tagForm derives the naming rule from the schema's import table and calls neither the emitter nor the
// decoder.
func tagForm(s schema.Schema, id schema.TypeID) string {
	if id.IsZero() || id.SchemaPath() == s.SourceID() {
		return id.Name()
	}
	if alias, ok := s.FindImportAlias(id.SchemaPath()); ok {
		return alias + "." + id.Name()
	}
	for member := range s.Closure() {
		if member.SourceID() == id.SchemaPath() {
			return member.Name() + "#" + id.Name()
		}
	}
	return id.Name()
}

// mustTypeIDIn resolves a type in the entry schema, for an empty alias, or in one of its imports.
func mustTypeIDIn(t *testing.T, s schema.Schema, alias, name string) schema.TypeID {
	t.Helper()
	if alias == "" {
		typ, ok := s.Type(name)
		if !ok {
			t.Fatalf("type %q not found in entry schema", name)
		}
		return typ.ID()
	}
	imp, ok := s.ImportByAlias(alias)
	if !ok {
		t.Fatalf("import alias %q not found", alias)
	}
	imported := imp.Schema()
	if imported.IsZero() {
		t.Fatalf("import alias %q resolved to no schema", alias)
	}
	typ, ok := imported.Type(name)
	if !ok {
		t.Fatalf("type %q not found in schema imported as %q", name, alias)
	}
	return typ.ID()
}

// mustDeepTypeID resolves a type of the deep schema, which tagForm renders "schema#Name".
func mustDeepTypeID(t *testing.T, s schema.Schema, name string) schema.TypeID {
	t.Helper()
	base, ok := s.ImportByAlias("base")
	if !ok || base.Schema().IsZero() {
		t.Fatal("import alias base did not resolve in the entry schema")
	}
	deep, ok := base.Schema().ImportByAlias("deep")
	if !ok || deep.Schema().IsZero() {
		t.Fatal("import alias deep did not resolve in base")
	}
	typ, ok := deep.Schema().Type(name)
	if !ok {
		t.Fatalf("type %q not found in the deep schema", name)
	}
	return typ.ID()
}

// tidOf resolves a tag form to the identity it renders.
func tidOf(t *testing.T, s schema.Schema, tag string) schema.TypeID {
	t.Helper()
	if alias, name, ok := strings.Cut(tag, "."); ok {
		return mustTypeIDIn(t, s, alias, name)
	}
	return mustTypeIDIn(t, s, "", tag)
}

// identityRecord is one instance's identity at one position, rendered so identities compare as sorted text.
type identityRecord string

func recordOf(position string, inst graph.Instance) identityRecord {
	return identityRecord(fmt.Sprintf("%s | name=%s | id=%s | pk=%s | props={%s}",
		position, inst.TypeName(), inst.TypeID().String(), inst.PrimaryKey().String(),
		renderProps(inst.Properties().Clone())))
}

// renderProps records each value's dynamic type: a whole float narrowed to int64 is a loss the value does not
// show.
func renderProps(props map[string]any) string {
	keys := slices.Sorted(maps.Keys(props))
	rendered := make([]string, len(keys))
	for i, k := range keys {
		rendered[i] = k + "=" + renderValue(props[k])
	}
	return strings.Join(rendered, ",")
}

// renderValue descends into containers, whose own %T hides an element that changed type.
func renderValue(v any) string {
	rv := reflect.ValueOf(v)
	if v != nil && rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() == reflect.Interface {
		parts := make([]string, rv.Len())
		for i := range parts {
			parts[i] = renderValue(rv.Index(i).Interface())
		}
		return fmt.Sprintf("%T[%s]", v, strings.Join(parts, ","))
	}
	return fmt.Sprintf("%T(%v)", v, v)
}

// collectIdentities returns the identity at every position, sorted, so an instance moved to another type key
// shows as a changed record.
func collectIdentities(snap graph.Snapshot) []identityRecord {
	var out []identityRecord
	var walk func(position string, inst graph.Instance)
	walk = func(position string, inst graph.Instance) {
		out = append(out, recordOf(position, inst))
		for _, rel := range inst.ComposedRelations() {
			for child := range inst.Composed(rel) {
				walk(position+"/composed["+rel+"]", child)
			}
		}
	}
	for _, typeName := range snap.Types() {
		for inst := range snap.InstancesOf(typeName) {
			walk("root", inst)
		}
	}
	for d := range snap.Duplicates() {
		walk("duplicate", d.Instance())
		// A conflict that resolves to another instance is a loss the rejected instance's record does not
		// show.
		conflict := "-"
		if !d.Conflict().IsZero() {
			conflict = fmt.Sprintf("%s[%s]", d.Conflict().TypeID(), d.Conflict().PrimaryKey())
		}
		out = append(out, identityRecord(fmt.Sprintf(
			"duplicate-coords | id=%s | pk=%s | conflict=%s",
			d.Instance().TypeID(), d.Instance().PrimaryKey(), conflict,
		)))
	}
	for u := range snap.Unresolved() {
		out = append(out, identityRecord(fmt.Sprintf(
			"unresolved | source=%s | sourceId=%s | sourcePk=%s | rel=%s | target=%s | targetKey=%s | required=%t | reason=%s | props={%s}",
			u.Source().TypeName(), u.Source().TypeID(), u.Source().PrimaryKey().String(), u.Relation(),
			u.TargetType(), u.TargetKey(), u.Required(), u.Reason(),
			renderProps(u.Properties().Clone()),
		)))
	}
	slices.Sort(out)
	return out
}

// assertTagFormConsistent holds each name to its identity: a wrong name can survive a round trip unchanged.
func assertTagFormConsistent(t *testing.T, s schema.Schema, snap graph.Snapshot, when string) {
	t.Helper()
	var check func(position string, inst graph.Instance)
	check = func(position string, inst graph.Instance) {
		if want := tagForm(s, inst.TypeID()); inst.TypeName() != want {
			t.Errorf("%s: %s pk=%s carries TypeName %q but its TypeID renders as %q",
				when, position, inst.PrimaryKey().String(), inst.TypeName(), want)
		}
		for _, rel := range inst.ComposedRelations() {
			for child := range inst.Composed(rel) {
				check(position+"/composed["+rel+"]", child)
			}
		}
	}
	for _, typeName := range snap.Types() {
		for inst := range snap.InstancesOf(typeName) {
			check("root", inst)
		}
	}
	for d := range snap.Duplicates() {
		check("duplicate", d.Instance())
	}
}

// identityCase places any identity at any position, including shapes only a document can hold.
type identityCase struct {
	name     string
	origin   string
	position string
	build    func(t *testing.T, s schema.Schema) snapparts.Parts
}

// partProps names the float property the schema's Part declares, so a child read as the other Part loses its
// indicator.
func partProps(alias, name string) immutable.Properties {
	floatProp := "weight"
	if alias != "" {
		floatProp = "mass"
	}
	return immutable.WrapProperties(map[string]any{"name": name, floatProp: float64(1)})
}

func identityCases() []identityCase {
	return []identityCase{
		{
			name:     "root_local",
			origin:   "local",
			position: "root",
			build: func(t *testing.T, s schema.Schema) snapparts.Parts {
				t.Helper()
				id := mustTypeIDIn(t, s, "", "Anchor")
				return snapparts.Parts{
					Types: []schema.TypeID{id},
					Instances: []snapparts.Instance{
						{
							TypeID:     id,
							PrimaryKey: immutable.WrapKey([]any{"a1"}),
							Properties: immutable.WrapProperties(map[string]any{"id": "a1", "depth": float64(3)}),
						},
					},
				}
			},
		},
		{
			name:     "root_imported",
			origin:   "imported",
			position: "root",
			build: func(t *testing.T, s schema.Schema) snapparts.Parts {
				t.Helper()
				id := mustTypeIDIn(t, s, "base", "Basin")
				return snapparts.Parts{
					Types: []schema.TypeID{id},
					Instances: []snapparts.Instance{
						{
							TypeID:     id,
							PrimaryKey: immutable.WrapKey([]any{"b1"}),
							Properties: immutable.WrapProperties(map[string]any{"id": "b1", "area": float64(7)}),
						},
					},
				}
			},
		},
		{
			name:     "composed_local_relation_name_differs",
			origin:   "local",
			position: "composed",
			build:    composedCase("PARTS", "", "Part", "p1"),
		},
		{
			name:     "composed_imported_relation_targets_it",
			origin:   "imported",
			position: "composed",
			build:    composedCase("IMPORTED", "base", "Part", "p2"),
		},
		{
			// Two Parts side by side: a rule comparing names alone rebinds one to the other's schema.
			name:     "composed_collided_name_across_schemas",
			origin:   "collided",
			position: "composed",
			build: func(t *testing.T, s schema.Schema) snapparts.Parts {
				t.Helper()
				parts := composedCase("PARTS", "", "Part", "p3")(t, s)
				imported := composedCase("IMPORTED", "base", "Part", "p4")(t, s)
				parts.Instances[0].Composed["IMPORTED"] = imported.Instances[0].Composed["IMPORTED"]
				return parts
			},
		},
		{
			// The one position where the parent's own type reference is not a root's.
			name:     "nested_child_depth_two",
			origin:   "local",
			position: "nested",
			build: func(t *testing.T, s schema.Schema) snapparts.Parts {
				t.Helper()
				siteID := mustTypeIDIn(t, s, "", "Site")
				partID := mustTypeIDIn(t, s, "", "Part")
				segmentID := mustTypeIDIn(t, s, "", "Segment")
				return snapparts.Parts{
					Types: []schema.TypeID{siteID},
					Instances: []snapparts.Instance{
						{
							TypeID:     siteID,
							PrimaryKey: immutable.WrapKey([]any{"site2"}),
							Properties: immutable.WrapProperties(map[string]any{"id": "site2"}),
							Composed: map[string][]snapparts.Instance{
								"PARTS": {{
									TypeID:     partID,
									PrimaryKey: immutable.WrapKey([]any{"p6"}),
									Properties: immutable.WrapProperties(map[string]any{"name": "p6", "weight": float64(2)}),
									Composed: map[string][]snapparts.Instance{
										"SEGMENTS": {{
											TypeID:     segmentID,
											PrimaryKey: immutable.WrapKey([]any{"sg1"}),
											Properties: immutable.WrapProperties(map[string]any{"id": "sg1", "span": float64(0.5)}),
										}},
									},
								}},
							},
						},
					},
				}
			},
		},
		{
			name:     "unresolved_edge_imported_source",
			origin:   "imported",
			position: "unresolved",
			build: func(t *testing.T, s schema.Schema) snapparts.Parts {
				t.Helper()
				id := mustTypeIDIn(t, s, "base", "Basin")
				return snapparts.Parts{
					Types: []schema.TypeID{id},
					Instances: []snapparts.Instance{
						{
							TypeID:     id,
							PrimaryKey: immutable.WrapKey([]any{"b1"}),
							Properties: immutable.WrapProperties(map[string]any{"id": "b1", "area": float64(7)}),
						},
					},
					Unresolved: []snapparts.Unresolved{{
						SourceType: id,
						SourceKey:  immutable.WrapKey([]any{"b1"}),
						Relation:   "NEAR",
						TargetKey:  immutable.WrapKey([]any{"gone"}),
						Reason:     "target_missing",
						Properties: immutable.WrapProperties(map[string]any{"strength": float64(1)}),
					}},
				}
			},
		},
		{
			// The entry schema has no name for this type, which is legal only under base.Part's DEEP.
			name:     "composed_transitively_imported",
			origin:   "transitive",
			position: "composed",
			build: func(t *testing.T, s schema.Schema) snapparts.Parts {
				t.Helper()
				siteID := mustTypeIDIn(t, s, "", "Site")
				basePartID := mustTypeIDIn(t, s, "base", "Part")
				childID := mustDeepTypeID(t, s, "Part")
				return snapparts.Parts{
					Types: []schema.TypeID{siteID},
					Instances: []snapparts.Instance{
						{
							TypeID:     siteID,
							PrimaryKey: immutable.WrapKey([]any{"site1"}),
							Properties: immutable.WrapProperties(map[string]any{"id": "site1"}),
							Composed: map[string][]snapparts.Instance{
								"IMPORTED": {{
									TypeID:     basePartID,
									PrimaryKey: immutable.WrapKey([]any{"bp1"}),
									Properties: partProps("base", "bp1"),
									Composed: map[string][]snapparts.Instance{
										"DEEP": {{
											TypeID:     childID,
											PrimaryKey: immutable.WrapKey([]any{"dp1"}),
											Properties: immutable.WrapProperties(map[string]any{"name": "dp1", "density": float64(1)}),
										}},
									},
								}},
							},
						},
					},
				}
			},
		},
		{
			// A position keyed by the bare name merges the two groups. A part type cannot hold a root, so the
			// case uses Beacon.
			name:     "root_one_name_two_schemas",
			origin:   "collided",
			position: "root",
			build: func(t *testing.T, s schema.Schema) snapparts.Parts {
				t.Helper()
				localID := mustTypeIDIn(t, s, "", "Beacon")
				importedID := mustTypeIDIn(t, s, "base", "Beacon")
				return snapparts.Parts{
					Types: []schema.TypeID{localID, importedID},
					Instances: []snapparts.Instance{
						{
							TypeID:     localID,
							PrimaryKey: immutable.WrapKey([]any{"lb1"}),
							Properties: immutable.WrapProperties(map[string]any{"id": "lb1", "power": float64(1)}),
						},
						{
							TypeID:     importedID,
							PrimaryKey: immutable.WrapKey([]any{"ib1"}),
							Properties: immutable.WrapProperties(map[string]any{"id": "ib1", "power": float64(2)}),
						},
					},
				}
			},
		},
		{
			// The entry schema has no name for the type.
			name:     "root_transitively_imported",
			origin:   "transitive",
			position: "root",
			build: func(t *testing.T, s schema.Schema) snapparts.Parts {
				t.Helper()
				id := mustDeepTypeID(t, s, "Probe")
				return snapparts.Parts{
					Types: []schema.TypeID{id},
					Instances: []snapparts.Instance{
						{
							TypeID:     id,
							PrimaryKey: immutable.WrapKey([]any{"pr1"}),
							Properties: immutable.WrapProperties(map[string]any{"id": "pr1", "reading": float64(5)}),
						},
					},
				}
			},
		},
		{
			// deep's Beacon renders the entry Beacon's bare name, and both hold a root at one key.
			name:     "root_transitively_imported_beside_its_namesake",
			origin:   "transitive",
			position: "root",
			build: func(t *testing.T, s schema.Schema) snapparts.Parts {
				t.Helper()
				localID := mustTypeIDIn(t, s, "", "Beacon")
				deepID := mustDeepTypeID(t, s, "Beacon")
				return snapparts.Parts{
					Types: []schema.TypeID{localID, deepID},
					Instances: []snapparts.Instance{
						{
							TypeID:     localID,
							PrimaryKey: immutable.WrapKey([]any{"b1"}),
							Properties: immutable.WrapProperties(map[string]any{"id": "b1", "power": float64(1)}),
						},
						{
							TypeID:     deepID,
							PrimaryKey: immutable.WrapKey([]any{"b1"}),
							Properties: immutable.WrapProperties(map[string]any{"id": "b1", "power": float64(2)}),
						},
					},
				}
			},
		},
		{
			name:     "duplicate_local",
			origin:   "local",
			position: "duplicate",
			build:    duplicateCase("", "Anchor", "a9", map[string]any{"id": "a9", "depth": float64(4)}),
		},
		{
			name:     "duplicate_imported",
			origin:   "imported",
			position: "duplicate",
			build:    duplicateCase("base", "Basin", "b9", map[string]any{"id": "b9", "area": float64(9)}),
		},
	}
}

func composedCase(relation, childAlias, childType, childKey string) func(*testing.T, schema.Schema) snapparts.Parts { //nolint:unparam // ingredient kept explicit; the collision is about this name
	return func(t *testing.T, s schema.Schema) snapparts.Parts {
		t.Helper()
		siteID := mustTypeIDIn(t, s, "", "Site")
		childID := mustTypeIDIn(t, s, childAlias, childType)
		return snapparts.Parts{
			Types: []schema.TypeID{siteID},
			Instances: []snapparts.Instance{
				{
					TypeID:     siteID,
					PrimaryKey: immutable.WrapKey([]any{"site1"}),
					Properties: immutable.WrapProperties(map[string]any{"id": "site1"}),
					Composed: map[string][]snapparts.Instance{
						relation: {{
							TypeID:     childID,
							PrimaryKey: immutable.WrapKey([]any{childKey}),
							Properties: partProps(childAlias, childKey),
						}},
					},
				},
			},
		}
	}
}

func duplicateCase(alias, typeName, key string, props map[string]any) func(*testing.T, schema.Schema) snapparts.Parts {
	return func(t *testing.T, s schema.Schema) snapparts.Parts {
		t.Helper()
		id := mustTypeIDIn(t, s, alias, typeName)
		inst := snapparts.Instance{
			TypeID:     id,
			PrimaryKey: immutable.WrapKey([]any{key}),
			Properties: immutable.WrapProperties(props),
		}
		return snapparts.Parts{
			Types: []schema.TypeID{id},
			Instances: []snapparts.Instance{
				inst,
			},
			Duplicates: []snapparts.Instance{inst},
		}
	}
}

// suppliedIdentities renders the identity and key of every instance parts states, at every depth, sorted.
func suppliedIdentities(parts snapparts.Parts) []string {
	var out []string
	var walk func(position string, ip snapparts.Instance)
	walk = func(position string, ip snapparts.Instance) {
		out = append(out, position+" "+ip.TypeID.String()+" "+ip.PrimaryKey.String())
		for rel, children := range ip.Composed {
			for _, child := range children {
				walk(position+"/"+rel, child)
			}
		}
	}
	for _, ip := range parts.Instances {
		walk("root", ip)
	}
	for _, ip := range parts.Duplicates {
		walk("duplicate", ip)
	}
	slices.Sort(out)
	return out
}

// loadedIdentities is [suppliedIdentities] over a snapshot.
func loadedIdentities(snap graph.Snapshot) []string {
	var out []string
	var walk func(position string, inst graph.Instance)
	walk = func(position string, inst graph.Instance) {
		out = append(out, position+" "+inst.TypeID().String()+" "+inst.PrimaryKey().String())
		for _, rel := range inst.ComposedRelations() {
			for child := range inst.Composed(rel) {
				walk(position+"/"+rel, child)
			}
		}
	}
	for inst := range snap.Instances() {
		walk("root", inst)
	}
	for d := range snap.Duplicates() {
		walk("duplicate", d.Instance())
	}
	slices.Sort(out)
	return out
}

func TestIdentityOracle_RoundTripPreservesIdentity(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)

	cases := identityCases()
	covered := make(map[string]bool, len(cases))
	for _, tc := range cases {
		covered[tc.position+"/"+tc.origin] = true
	}
	// The floor is the ingredient matrix: a deleted case names its hole.
	for _, want := range []string{
		"root/local", "root/imported", "root/collided", "root/transitive",
		"composed/local", "composed/imported", "composed/collided",
		"composed/transitive",
		"nested/local",
		"duplicate/local", "duplicate/imported",
		"unresolved/imported",
	} {
		if !covered[want] {
			t.Fatalf("the oracle generates no %s document; the ingredient matrix has a hole", want)
		}
	}
	// Illegal: a composed child is an instance of its slot's declared target, and a slot is a composition its
	// parent declares.
	for name, build := range map[string]func(*testing.T, schema.Schema) snapparts.Parts{
		"base.Part under PARTS":           composedCase("PARTS", "base", "Part", "p3"),
		"geo.Part under IMPORTED":         composedCase("IMPORTED", "", "Part", "p4"),
		"geo.Part under undeclared GHOST": composedCase("GHOST", "", "Part", "p5"),
	} {
		if _, err := snapshot.Unmarshal(ctx, snappartstest.Document(t, s, build(t, s)), s); err == nil {
			t.Errorf("Load admitted %s, which a validator refuses", name)
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			parts := tc.build(t, s)
			built := snappartstest.Loaded(t, s, parts)

			if got, want := loadedIdentities(built), suppliedIdentities(parts); !slices.Equal(got, want) {
				t.Errorf("Load bound another identity than the document states\nstated: %q\nloaded: %q", want, got)
			}
			assertTagFormConsistent(t, s, built, "before the round trip")
			want := collectIdentities(built)

			data, readErr := snapshot.Marshal(ctx, built)
			if err := readErr; err != nil {
				t.Fatalf("marshal: %v", err)
			}
			loaded, readErr := snapshot.Unmarshal(ctx, data, s)
			if err := readErr; err != nil {
				t.Fatalf("load rejected a document Marshal produced: %v\n%s", err, data)
			}

			got := collectIdentities(loaded)
			if !slices.Equal(want, got) {
				t.Errorf("identity did not survive the round trip (%s type at %s position)\nbefore:\n  %s\nafter:\n  %s\ndocument:\n%s",
					tc.origin, tc.position,
					strings.Join(asStrings(want), "\n  "),
					strings.Join(asStrings(got), "\n  "),
					data)
			}
			assertTagFormConsistent(t, s, loaded, "after the round trip")
		})
	}
}

// A lost identity can still be a fixpoint, so this runs beside the identity check.
func TestIdentityOracle_ByteFixpoint(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadIdentitySchema(t)

	for _, tc := range identityCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			built := snappartstest.Loaded(t, s, tc.build(t, s))
			first, readErr := snapshot.Marshal(ctx, built)
			if err := readErr; err != nil {
				t.Fatalf("first marshal: %v", err)
			}
			loaded, readErr := snapshot.Unmarshal(ctx, first, s)
			if err := readErr; err != nil {
				t.Fatalf("load: %v", err)
			}
			second, readErr := snapshot.Marshal(ctx, loaded)
			if err := readErr; err != nil {
				t.Fatalf("second marshal: %v", err)
			}
			if string(first) != string(second) {
				t.Errorf("Marshal(Load(Marshal(x))) differs from Marshal(x)\nfirst:\n%s\nsecond:\n%s", first, second)
			}
		})
	}
}

func asStrings(rs []identityRecord) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = string(r)
	}
	return out
}
