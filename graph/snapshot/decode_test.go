package snapshot_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// The bytes are edited after the marshal, so the load skips the integrity check.
func TestLoad_CanonicalizesNonConformingWireText(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := loadSchema(t, "temporaltest")

	data := mustMarshal(t, buildTemporalSnapshot(t, s, false))

	const canonical = `"created_at":"` + canonicalCreated + `"`
	const nonCanonical = `"created_at":"2026-08-19T12:00:00.500+00:00"`
	edited := editOnce(t, string(data), canonical, nonCanonical)

	loaded, readErr2 := snapshot.Unmarshal(ctx, []byte(edited), s, snapshot.WithIntegrityCheck(false))
	require.NoError(t, readErr2)

	sensor := slices.Collect(loaded.InstancesOf(mustTypeID(t, s, "Sensor")))[0]
	v, ok := sensor.Property("created_at")
	require.True(t, ok, "created_at missing after load")
	assert.Equal(t, canonicalCreated, v.Any())
}

// mustDeepTypeID resolves a type of the deep schema, which tagForm renders "schema#Name".
func mustDeepTypeID(t *testing.T, s schema.Schema, name string) schema.TypeID {
	t.Helper()
	base, ok := s.ImportByAlias("base")
	require.True(t, ok, "import alias base did not resolve in the entry schema")
	require.False(t, base.Schema().IsZero(), "import alias base did not resolve in the entry schema")
	deep, ok := base.Schema().ImportByAlias("deep")
	require.True(t, ok, "import alias deep did not resolve in base")
	require.False(t, deep.Schema().IsZero(), "import alias deep did not resolve in base")
	typ, ok := deep.Schema().Type(name)
	require.True(t, ok, "type %q not found in the deep schema", name)
	return typ.ID()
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
		assert.Equal(t, tagForm(s, inst.TypeID()), inst.TypeName(), "%s %s %s", when, position, inst.PrimaryKey().String())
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

// The expected identities come from the test's input and the schema's import table, so a marshal rule and a decode
// rule wrong in agreement still fail.
func TestIdentityOracle_RoundTripPreservesIdentity(t *testing.T) {
	t.Parallel()
	s := loadSources(t, "identity")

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
		require.True(t, covered[want], "the oracle generates no %s document; the ingredient matrix has a hole", want)
	}
	// Illegal: a composed child is an instance of its slot's declared target, and a slot is a composition its
	// parent declares.
	for name, build := range map[string]func(*testing.T, schema.Schema) snapparts.Parts{
		"base.Part under PARTS":           composedCase("PARTS", "base", "Part", "p3"),
		"geo.Part under IMPORTED":         composedCase("IMPORTED", "", "Part", "p4"),
		"geo.Part under undeclared GHOST": composedCase("GHOST", "", "Part", "p5"),
	} {
		_, err := snapshot.Unmarshal(t.Context(), snappartstest.Document(t, s, build(t, s)), s)
		require.Error(t, err, name)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			parts := tc.build(t, s)
			built := snappartstest.Loaded(t, s, parts)

			assert.Equal(t, suppliedIdentities(parts), loadedIdentities(built))
			assertTagFormConsistent(t, s, built, "before the round trip")
			want := collectIdentities(built)

			data := mustMarshal(t, built)
			loaded, readErr := snapshot.Unmarshal(t.Context(), data, s)
			require.NoError(t, readErr, "%s", data)

			got := collectIdentities(loaded)
			assert.Equal(t, want, got, "%s, %s:\n%s", tc.origin, tc.position, data)
			assertTagFormConsistent(t, s, loaded, "after the round trip")
		})
	}
}

// A lost identity can still be a fixpoint, so this runs beside the identity check.
func TestIdentityOracle_ByteFixpoint(t *testing.T) {
	t.Parallel()
	s := loadSources(t, "identity")

	for _, tc := range identityCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			built := snappartstest.Loaded(t, s, tc.build(t, s))
			first := mustMarshal(t, built)
			loaded, readErr := snapshot.Unmarshal(t.Context(), first, s)
			require.NoError(t, readErr)
			second := mustMarshal(t, loaded)
			assert.Equal(t, string(first), string(second))
		})
	}
}

// The wire writes no target key for "absent" and "empty", so it loads as "" and not as the "[]" a keyless key
// renders.
func TestRoundTrip_AbsentAssociationKeepsEmptyTargetKey(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := loadSchema(t, "test")

	// This Person has no edge under its required EMPLOYER, so the snapshot holds one "absent" record.
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Person", []any{"p1"}, map[string]any{"name": "Alice"}))

	built := slices.Collect(snap.Unresolved())
	require.Len(t, built, 1)
	require.Equal(t, graph.ReasonAbsent, built[0].Reason())
	require.Empty(t, built[0].TargetKey())

	data := mustMarshal(t, snap)
	loaded, readErr := snapshot.Unmarshal(ctx, data, s)
	require.NoError(t, readErr)

	got := slices.Collect(loaded.Unresolved())
	require.Len(t, got, 1)
	assert.Equal(t, graph.ReasonAbsent, got[0].Reason())
	assert.Empty(t, got[0].TargetKey())
}

// A .ys file keeps no span and no validator claim.
func recordWalkOptions() walkOptions {
	return walkOptions{
		OmitTypes: []reflect.Type{reflect.TypeFor[location.Span]()},
		SkipMethod: func(owner, method string) bool {
			return owner == "Instance" && method == "Validated"
		},
	}
}

// composedWalk reaches the composed children, since [graph.Instance.Composed] takes an argument the walker
// cannot give.
func composedWalk(t *testing.T, snap graph.Snapshot) [][]string {
	t.Helper()
	var walks [][]string
	for inst := range snap.Instances() {
		for _, relation := range inst.ComposedRelations() {
			for child := range inst.Composed(relation) {
				walks = append(walks, walkRecord(child, recordWalkOptions()))
				for _, nested := range child.ComposedRelations() {
					for grandchild := range child.Composed(nested) {
						walks = append(walks, walkRecord(grandchild, recordWalkOptions()))
					}
				}
			}
		}
	}
	require.NotEmpty(t, walks, "the fixture holds no composed child")
	return walks
}

func TestLoad_EveryRecordAccessorAnswersAsTheBuiltSnapshot(t *testing.T) {
	s, g := copiesGraph(t)
	built := g.Snapshot()
	loaded, err := snapshot.Unmarshal(t.Context(), mustMarshal(t, built), s)
	require.NoError(t, err)

	yammmtest.Diff(t, walkRecord(built, recordWalkOptions()), walkRecord(loaded, recordWalkOptions()))
	yammmtest.Diff(t, composedWalk(t, built), composedWalk(t, loaded))
	duplicates := func(snap graph.Snapshot) [][]string {
		var out [][]string
		for d := range snap.Duplicates() {
			out = append(out, walkRecord(d.Instance(), recordWalkOptions()))
		}
		return out
	}
	yammmtest.Diff(t, duplicates(built), duplicates(loaded))
}

const typedRecordsSource = `schema "typed"

type Company {
	id UUID primary
	founded Date
	seen Timestamp
	rate Float
	tags List<String>
	on Boolean
	vector Vector[3]
}

type Office {
	id String primary
	--> HOUSED_BY (one) Company {
		since Date
	}
	--> AUDITED_BY (one) Company
}
`

// The canonicalizer runs only for a schema that names Date, Timestamp or UUID, which copies does not.
func TestLoad_TypedValuesAnswerAsTheBuiltSnapshot(t *testing.T) {
	ctx := t.Context()
	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(ctx, typedRecordsSource, "typed.yammm", schema.WithWarnings(warn))
	})
	require.NoError(t, diagnostictest.Err(res))
	const company = "9b2e1c70-6f0a-4f11-8a2d-0d6b4c1f7e10"
	v := instance.NewValidator(s)
	g := graph.New(s)
	add := func(typ string, props map[string]any) {
		t.Helper()
		valid, err := v.ValidateOne(ctx, typ, instance.RawInstance{Properties: props})
		require.NoError(t, err)
		require.NoError(t, g.Add(ctx, valid))
	}
	add("Company", map[string]any{
		"id": company, "founded": "2026-01-02", "seen": "2026-01-02T03:04:05Z", "rate": 1.5,
		"tags": []any{"a", "b"}, "on": true, "vector": []any{1.0, 2.0, 3.0},
	})
	add("Office", map[string]any{
		"id":         "o1",
		"housed_by":  map[string]any{"_target_id": company, "since": "2026-02-03"},
		"audited_by": map[string]any{"_target_id": company},
	})
	add("Office", map[string]any{"id": "o2", "housed_by": map[string]any{"_target_id": "9b2e1c70-6f0a-4f11-8a2d-0d6b4c1f7e11"}})
	built := g.Snapshot()

	data := mustMarshal(t, built)
	loaded, res := loadIssues(t, data, s)
	require.NoError(t, diagnostictest.Err(res))
	yammmtest.Diff(t, walkRecord(built, recordWalkOptions()), walkRecord(loaded, recordWalkOptions()))
}

func TestLoad_ProvenanceSurvivesOnlyWhenTheDocumentHadOne(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "drop_reason")
	targetType, _ := s.Type("Target")

	build := func(prov instance.Provenance) graph.Snapshot {
		t.Helper()
		snap := snappartstest.Loaded(t, s, snapparts.Parts{
			Types: []schema.TypeID{targetType.ID()},
			Instances: []snapparts.Instance{
				{
					TypeID:     targetType.ID(),
					PrimaryKey: immutable.WrapKey([]any{"t1"}),
					Properties: immutable.WrapProperties(map[string]any{"id": "t1"}),
					Provenance: prov,
				},
			},
		})
		return snap
	}
	roundTrip := func(snap graph.Snapshot) graph.Instance {
		t.Helper()
		data := mustMarshal(t, snap)
		loaded, readErr := snapshot.Unmarshal(t.Context(), data, s)
		require.NoError(t, readErr)
		return slices.Collect(loaded.InstancesOf(targetType.ID()))[0]
	}

	written := instance.NewProvenance("a.json", path.Root, location.Span{Start: location.Position{Line: 7, Column: 3}})
	got := roundTrip(build(written)).Provenance()
	require.False(t, got.IsZero(), "a document whose instance carried a provenance loaded without one")
	assert.Equal(t, "a.json", got.SourceName())
	span := got.Span()
	assert.Zero(t, span.Start.Line)
	assert.Zero(t, span.Start.Column)

	p := roundTrip(build(instance.Provenance{})).Provenance()
	assert.True(t, p.IsZero(), "a document whose instance carried no provenance loaded with %v", p)
}

// sameNumber compares a float64 by its bits, so a negative zero is not zero.
func sameNumber(got, want any) bool {
	g, gf := got.(float64)
	w, wf := want.(float64)
	if gf || wf {
		return gf && wf && math.Float64bits(g) == math.Float64bits(w)
	}
	if gl, ok := got.([]any); ok {
		wl, ok := want.([]any)
		if !ok || len(gl) != len(wl) {
			return false
		}
		for i := range gl {
			if !sameNumber(gl[i], wl[i]) {
				return false
			}
		}
		return true
	}
	return got == want
}

// A literal at a Float is its nearest float64, an integer literal past int64 at an Integer stays the literal,
// and one no finite float64 holds stays the literal anywhere.
func TestLoad_ReadsANumberAtTheKindItsPositionDeclares(t *testing.T) {
	t.Parallel()
	s, gauge := loadNumberRuleSchema(t)
	for _, c := range []struct {
		name    string
		prop    string
		spelled any
		want    any
		written string
	}{
		{"an integer at an Integer", "count", json.Number("5"), int64(5), `"count":5,`},
		{"-0 at an Integer", "count", json.Number("-0"), int64(0), `"count":0,`},
		{"an integer past int64 at an Integer", "count", json.Number("9223372036854775808"), json.Number("9223372036854775808"), `"count":9223372036854775808,`},
		{"an integer below int64 at an Integer", "count", json.Number("-9223372036854775809"), json.Number("-9223372036854775809"), `"count":-9223372036854775809,`},
		{"a whole float at an Integer", "count", json.Number("5.0"), float64(5), `"count":5.0,`},
		{"an integer at a Float", "level", json.Number("5"), float64(5), `"level":5.0}`},
		{"-0 at a Float", "level", json.Number("-0"), math.Copysign(0, -1), `"level":-0.0}`},
		{"an integer past 2^53 at a Float", "level", json.Number("9007199254740993"), float64(9007199254740992), `"level":9007199254740992.0}`},
		{"an integer past int64 at a Float", "level", json.Number("99999999999999999999"), float64(1e20), `"level":100000000000000000000.0}`},
		{"an exponent at a Float", "level", json.Number("1e2"), float64(100), `"level":100.0}`},
		{"a literal no float64 holds at a Float", "level", json.Number("1e400"), json.Number("1e400"), `"level":1e400}`},
		{"an integer at an alias of Float", "ratio", json.Number("7"), float64(7), `"ratio":7.0}`},
		{"integers in a List of Float", "levels", []any{json.Number("1"), json.Number("-0"), json.Number("2.5")}, []any{float64(1), math.Copysign(0, -1), 2.5}, `"levels":[1.0,-0.0,2.5]}`},
		{"integers in a List of Integer", "counts", []any{json.Number("1"), json.Number("18446744073709551616")}, []any{int64(1), json.Number("18446744073709551616")}, `"counts":[1,18446744073709551616],`},
		{"integers in a Vector", "points", []any{json.Number("3"), json.Number("4")}, []any{float64(3), float64(4)}, `"points":[3.0,4.0]}`},
		{"an integer at an edge property", "weight", json.Number("2"), float64(2), `"weight":2.0`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			doc := numberRuleDoc(t, s, gauge, c.prop, c.spelled)
			snap, err := snapshot.Unmarshal(t.Context(), rehashDocument(t, doc), s)
			require.NoError(t, err)
			g1, ok := snap.InstanceByKey(gauge, graph.FormatKey("g1"))
			require.True(t, ok, "g1 did not load")
			var got any
			if c.prop == "weight" {
				for e := range snap.Edges() {
					got = e.Properties().Clone()["weight"]
				}
			} else {
				got = g1.Properties().Clone()[c.prop]
			}
			assert.True(t, sameNumber(got, c.want), "loaded %#v, want %#v", got, c.want)
			data := mustMarshal(t, snap)
			assert.Contains(t, string(data), c.written)
			again, readErr2 := snapshot.Unmarshal(t.Context(), rehashDocument(t, data), s)
			require.NoError(t, readErr2)
			data2 := mustMarshal(t, again)
			assert.Equal(t, string(data), string(data2))
		})
	}
}

func TestLoad_ReadsAnUnresolvedRecordsNumberAtItsRelationsKind(t *testing.T) {
	t.Parallel()
	s, gauge := loadNumberRuleSchema(t)
	doc := snappartstest.Document(t, s, snapparts.Parts{
		Types: []schema.TypeID{gauge},
		Instances: []snapparts.Instance{
			{TypeID: gauge, PrimaryKey: immutable.WrapKey([]any{"g1"}), Properties: immutable.WrapProperties(map[string]any{"id": "g1"})},
		},
		Unresolved: []snapparts.Unresolved{{
			SourceType: gauge, SourceKey: immutable.WrapKey([]any{"g1"}), Relation: "LINK",
			TargetKey: immutable.WrapKey([]any{"ghost"}), Reason: "target_missing",
			Properties: immutable.WrapProperties(map[string]any{"weight": json.Number("2")}),
		}},
	})
	snap, err := snapshot.Unmarshal(t.Context(), rehashDocument(t, doc), s)
	require.NoError(t, err)
	for rec := range snap.Unresolved() {
		got, _ := rec.Properties().Get("weight")
		assert.Equal(t, float64(2), got.Any())
	}
	data := mustMarshal(t, snap)
	assert.Contains(t, string(data), `"weight":2.0`)
}

// A literal past every float64 stays a literal, and the order duplicates sort by still compares it.
func TestUnmarshal_DuplicatesHoldingNumbersPastEveryFloatLoad(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), `schema "ov"

type T {
	id String primary
	x Float
}
`, "ov.yammm")
	require.NoError(t, err)
	doc := readerDoc(t, s,
		map[string]any{"$type": "T", "id": "a", "x": 1.0},
		map[string]any{"$type": "T", "id": "a", "x": 7.0},
		map[string]any{"$type": "T", "id": "a", "x": 8.0},
		map[string]any{"$type": "T", "id": "a", "x": 9.0},
	)
	doc = editOnce(t, doc, `"x":7.0`, `"x":1e400`)
	doc = editOnce(t, doc, `"x":8.0`, `"x":-2e400`)
	data := rehashDocument(t, []byte(doc))

	snap, err := snapshot.Unmarshal(t.Context(), data, s)
	require.NoError(t, err)
	out := mustMarshal(t, snap)
	again, err := snapshot.Unmarshal(t.Context(), out, s)
	require.NoError(t, err)
	back := mustMarshal(t, again)
	assert.Equal(t, string(out), string(back))
}

func TestRead_KeepsADuplicateOfATypeTheEntrySchemaCannotName(t *testing.T) {
	t.Parallel()
	s, _, _, beacon := unnameableFixture(t)
	record := snapparts.Instance{
		TypeID:     beacon,
		PrimaryKey: immutable.WrapKey([]any{"b"}),
		Properties: immutable.WrapProperties(map[string]any{"id": "b"}),
	}
	doc := snappartstest.Document(t, s, snapparts.Parts{
		Instances:  []snapparts.Instance{record},
		Duplicates: []snapparts.Instance{record},
	})
	_, err := snapshot.Unmarshal(t.Context(), doc, s)
	assert.NoError(t, err)
	assert.NoError(t, snapshot.Verify(t.Context(), doc, s))
}

const maxDepth = 24

type walkOptions struct {
	// SkipMethod names an accessor two implementations may answer differently.
	SkipMethod func(owner, method string) bool
	// OmitTypes lists types rendered by name alone, at any depth.
	OmitTypes []reflect.Type
}

// walkRecord returns one line for each answer of each no-argument accessor reachable from v. A handle renders as
// the ordinal of its first visit, so two walks agree only if the records share identities.
func walkRecord(v any, opts walkOptions) []string {
	w := &walker{opts: opts, ordinals: map[identity]int{}, walked: map[identity]bool{}, dumping: map[reference]int{}}
	w.walk("root", reflect.ValueOf(v))
	for id := range w.ordinals {
		if !w.walked[id] {
			panic("record walk: a " + id.typ.String() + " record was reached only below a value, so its accessors were not compared")
		}
	}
	return w.lines
}

// identity names one record. Two handle types can name one state and answer differently, so the type is part
// of it.
type identity struct {
	typ reflect.Type
	ptr uintptr
}

type dumpMode int

const (
	assignOrdinals dumpMode = iota // a new record takes the next ordinal
	readOrdinals                   // a new record renders with no ordinal and takes none
	readAddresses                  // a record renders as its address, for a comparison inside one walk
)

type walker struct {
	opts     walkOptions
	ordinals map[identity]int
	walked   map[identity]bool
	// held keeps every visited record reachable, so no address comes back under another record while the walk
	// runs.
	held []reflect.Value
	// dumping maps each reference on the current dump path to its depth, so a cycle renders as the depth it
	// returns to.
	dumping map[reference]int
	mode    dumpMode
	// iterators counts the iterators on the current path.
	iterators int
	lines     []string
}

type reference struct {
	typ reflect.Type
	ptr uintptr
	len int
}

// referenceOf returns the reference a value holds, if it holds one a cycle can pass through.
func referenceOf(v reflect.Value) (reference, bool) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Map:
		return reference{typ: v.Type(), ptr: v.Pointer()}, !v.IsNil()
	case reflect.Slice:
		return reference{typ: v.Type(), ptr: v.Pointer(), len: v.Len()}, v.Len() > 0
	default:
		return reference{}, false
	}
}

// isHandle reports the handle shape: a struct of one unexported pointer, with IsZero.
func isHandle(t reflect.Type) bool {
	if t.Kind() != reflect.Struct || t.NumField() != 1 {
		return false
	}
	f := t.Field(0)
	if f.IsExported() || f.Type.Kind() != reflect.Pointer {
		return false
	}
	_, ok := t.MethodByName("IsZero")
	return ok
}

func isIterator(t reflect.Type) bool {
	if t.Kind() != reflect.Func || t.NumIn() != 1 || t.NumOut() != 0 {
		return false
	}
	y := t.In(0)
	return y.Kind() == reflect.Func && y.NumOut() == 1 && y.Out(0) == reflect.TypeFor[bool]()
}

func identityOf(v reflect.Value) identity {
	return identity{typ: v.Type(), ptr: v.Field(0).Pointer()}
}

func (w *walker) ordinal(v reflect.Value) int {
	id := identityOf(v)
	n, ok := w.ordinals[id]
	if !ok {
		n = len(w.ordinals) + 1
		w.ordinals[id] = n
		w.held = append(w.held, v)
	}
	return n
}

func (w *walker) emit(path, text string) {
	w.lines = append(w.lines, path+" = "+text)
}

func (w *walker) walk(path string, v reflect.Value) {
	switch {
	case !v.IsValid():
		w.emit(path, "invalid")
	case slices.Contains(w.opts.OmitTypes, v.Type()):
		w.emit(path, typeName(v.Type()))
	case isHandle(v.Type()):
		w.handle(path, v)
	case isIterator(v.Type()):
		if v.IsNil() {
			w.emit(path, "nil iterator")
			return
		}
		w.iterator(path, v)
	case v.Kind() == reflect.Slice && !v.IsNil() && holdsWalkable(v.Type().Elem()):
		w.emit(path, fmt.Sprintf("len %d", v.Len()))
		for i := range v.Len() {
			w.walk(fmt.Sprintf("%s[%d]", path, i), v.Index(i))
		}
	default:
		w.emit(path, w.dump(v, 0))
	}
}

func holdsWalkable(t reflect.Type) bool {
	return isHandle(t) || isIterator(t)
}

func (w *walker) handle(path string, v reflect.Value) {
	field := v.Field(0)
	if field.IsNil() {
		w.emit(path, "zero")
		return
	}
	w.emit(path, fmt.Sprintf("record #%d of %s", w.ordinal(v), typeName(v.Type())))
	id := identityOf(v)
	if w.walked[id] {
		return
	}
	w.walked[id] = true
	t := v.Type()
	for i := range t.NumMethod() {
		m := t.Method(i)
		if m.Name == "IsZero" || m.Type.NumIn() != 1 || m.Type.NumOut() == 0 {
			continue
		}
		if w.opts.SkipMethod != nil && w.opts.SkipMethod(t.Name(), m.Name) {
			continue
		}
		for r, out := range v.Method(i).Call(nil) {
			w.walk(fmt.Sprintf("%s.%s/%d", path, m.Name, r), out)
		}
	}
}

func (w *walker) iterator(path string, v reflect.Value) {
	defer w.enterIterator(v)()
	first, second := rangeOf(v), rangeOf(v)
	if w.addressText(first) != w.addressText(second) {
		panic("record walk: the iterator at " + path + " answered differently on its second range")
	}
	w.emit(path, fmt.Sprintf("yields %d", len(first)))
	for i, args := range first {
		for j, a := range args {
			w.walk(fmt.Sprintf("%s[%d/%d]", path, i, j), a)
		}
	}
}

func rangeOf(v reflect.Value) [][]reflect.Value {
	var out [][]reflect.Value
	v.Call([]reflect.Value{reflect.MakeFunc(v.Type().In(0), func(args []reflect.Value) []reflect.Value {
		out = append(out, args)
		return []reflect.Value{reflect.ValueOf(true)}
	})})
	return out
}

// addressText renders one range of an iterator with each record as its address, so two ranges compare by
// identity and assign no ordinal.
func (w *walker) addressText(answers [][]reflect.Value) string {
	saved := w.mode
	w.mode = readAddresses
	defer func() { w.mode = saved }()
	var b strings.Builder
	for _, args := range answers {
		for _, a := range args {
			b.WriteString(w.dump(a, 0))
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// mapEntries returns the entries of a map in the order of their keys' text. It renders a key before any
// ordinal is assigned, so map iteration order reaches no ordinal.
func (w *walker) mapEntries(v reflect.Value) []mapEntry {
	saved := w.mode
	if w.mode == assignOrdinals {
		w.mode = readOrdinals
	}
	entries := make([]mapEntry, 0, v.Len())
	for it := v.MapRange(); it.Next(); {
		entries = append(entries, mapEntry{text: w.dump(it.Key(), 0), key: it.Key(), value: it.Value()})
	}
	w.mode = saved
	slices.SortFunc(entries, func(a, b mapEntry) int { return strings.Compare(a.text, b.text) })
	for i := 1; i < len(entries); i++ {
		if entries[i].text == entries[i-1].text {
			panic("record walk: a map holds two keys that render as " + entries[i].text + ", so its order is not fixed")
		}
	}
	return entries
}

type mapEntry struct {
	text       string
	key, value reflect.Value
}

// iteratorText renders an iterator that an iterator yielded, for the comparison of two ranges.
func (w *walker) iteratorText(v reflect.Value) string {
	if w.mode != readAddresses || !v.CanInterface() {
		panic("record walk: a " + v.Type().String() + " is held below a value, so its answers are not compared")
	}
	defer w.enterIterator(v)()
	return "[" + w.addressText(rangeOf(v)) + "]"
}

// enterIterator counts one iterator on the current path and returns its exit. A stack overflow cannot be
// recovered and names no path, so an iterator that yields itself must panic first.
func (w *walker) enterIterator(v reflect.Value) func() {
	w.iterators++
	if w.iterators > maxDepth {
		panic(fmt.Sprintf("record walk: a %s is nested deeper than %d iterators, so a difference below it is not compared", v.Type(), maxDepth))
	}
	return func() { w.iterators-- }
}

func (w *walker) handleText(v reflect.Value) string {
	switch {
	case v.Field(0).IsNil():
		return "zero"
	case w.mode == readAddresses:
		return fmt.Sprintf("record at %x of %s", v.Field(0).Pointer(), v.Type())
	case w.mode == readOrdinals:
		if n, ok := w.ordinals[identityOf(v)]; ok {
			return fmt.Sprintf("record #%d", n)
		}
		return "record with no ordinal"
	}
	return fmt.Sprintf("record #%d", w.ordinal(v))
}

// dump renders a value that is not walked. It reads unexported fields, so it calls no method and renders a
// handle as its ordinal.
func (w *walker) dump(v reflect.Value, depth int) string {
	if !v.IsValid() {
		return "invalid"
	}
	t := v.Type()
	if slices.Contains(w.opts.OmitTypes, t) {
		return typeName(t)
	}
	if depth > maxDepth {
		panic(fmt.Sprintf("record walk: a %s is nested deeper than %d levels, so a difference below it is not compared", t, maxDepth))
	}
	if isHandle(t) {
		return w.handleText(v)
	}
	if ref, ok := referenceOf(v); ok {
		if at, onPath := w.dumping[ref]; onPath {
			return fmt.Sprintf("cycle to depth %d", at)
		}
		w.dumping[ref] = depth
		defer delete(w.dumping, ref)
	}
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return "nil"
		}
		return typeName(t) + "(" + w.dump(v.Elem(), depth+1) + ")"
	case reflect.Interface:
		if v.IsNil() {
			return "nil"
		}
		// int64(1) and float64(1) dump alike.
		return typeName(t) + "(" + typeName(v.Elem().Type()) + " " + w.dump(v.Elem(), depth+1) + ")"
	case reflect.Struct:
		if p := t.PkgPath(); p == "sync" || p == "sync/atomic" {
			return typeName(t)
		}
		if t == reflect.TypeFor[immutable.Properties]() {
			// Its other field caches a read's sorted names, so two equal values can differ there.
			return typeName(t) + "{entries:" + w.dump(v.FieldByName("entries"), depth+1) + "}"
		}
		parts := make([]string, 0, t.NumField())
		for i := range t.NumField() {
			parts = append(parts, t.Field(i).Name+":"+w.dump(v.Field(i), depth+1))
		}
		return typeName(t) + "{" + strings.Join(parts, " ") + "}"
	case reflect.Slice:
		if v.IsNil() {
			return "nil slice"
		}
		fallthrough
	case reflect.Array:
		parts := make([]string, 0, v.Len())
		for i := range v.Len() {
			parts = append(parts, w.dump(v.Index(i), depth+1))
		}
		return "[" + strings.Join(parts, " ") + "]"
	case reflect.Map:
		if v.IsNil() {
			return "nil map"
		}
		parts := make([]string, 0, v.Len())
		for _, e := range w.mapEntries(v) {
			parts = append(parts, w.dump(e.key, depth+1)+":"+w.dump(e.value, depth+1))
		}
		return "map[" + strings.Join(parts, " ") + "]"
	case reflect.Func, reflect.Chan, reflect.UnsafePointer:
		if v.IsNil() {
			return "nil " + v.Kind().String()
		}
		if isIterator(t) {
			return w.iteratorText(v)
		}
		panic("record walk: a " + t.String() + " is held below a value, so its answers are not compared")
	case reflect.String:
		return fmt.Sprintf("%q", v.String())
	case reflect.Bool:
		return strconv.FormatBool(v.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(v.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(v.Uint(), 10)
	case reflect.Float32, reflect.Float64:
		return fmt.Sprint(v.Float())
	default:
		return v.Kind().String()
	}
}

func checkCopyIdentity(t *testing.T, label string, snap graph.Snapshot) {
	t.Helper()
	roots := map[graph.Instance]bool{}
	for inst := range snap.Instances() {
		roots[inst] = true
		byKey, ok := snap.InstanceByKey(inst.TypeID(), inst.PrimaryKey().String())
		assert.True(t, ok && byKey == inst, "%s: Instances and InstanceByKey must name one record", label)
	}
	for e := range snap.Edges() {
		assert.True(t, roots[e.Source()], "%s: edge %s's endpoints must be roots of the snapshot", label, e.Relation())
		assert.True(t, roots[e.Target()], "%s: edge %s's endpoints must be roots of the snapshot", label, e.Relation())
		assert.True(t, slices.Contains(slices.Collect(snap.EdgesFrom(e.Source())), e), "%s: EdgesFrom and Edges must name one record", label)
	}
	for u := range snap.Unresolved() {
		assert.True(t, roots[u.Source()], "%s: an unresolved record's source must be a root", label)
	}
	var duplicates int
	for d := range snap.Duplicates() {
		duplicates++
		assert.True(t, roots[d.Conflict()], "%s: a duplicate must conflict with a root", label)
	}
	assert.Equal(t, 2, duplicates, label)
}

func TestCopies_EveryRecordNamesTheRecordsOfItsOwnSnapshot(t *testing.T) {
	ctx := t.Context()
	s, g := copiesGraph(t)
	built := g.Snapshot()
	data := mustMarshal(t, built)
	loaded, err := snapshot.Unmarshal(ctx, data, s)
	require.NoError(t, err)
	imported := func(from graph.Snapshot) graph.Snapshot {
		t.Helper()
		return graph.NewFromSnapshot(from).Snapshot()
	}
	for label, snap := range map[string]graph.Snapshot{
		"built": built, "second": g.Snapshot(), "loaded": loaded,
		"imported": imported(built), "imported loaded": imported(loaded),
	} {
		checkCopyIdentity(t, label, snap)
	}
}

func TestLoad_ADuplicateWithNoProvenanceSortsBeforeAnEmptySourceName(t *testing.T) {
	s, err := schema.LoadString(t.Context(), "schema \"t\"\n\ntype Co {\n\tid String primary\n\tnote String\n}\n", "t.yammm")
	require.NoError(t, err)
	co, ok := s.Type("Co")
	require.True(t, ok, "no type Co")
	key := immutable.WrapKey([]any{"c1"})
	props := immutable.WrapProperties(map[string]any{"id": "c1", "note": "x"})
	part := func(p instance.Provenance) snapparts.Instance {
		return snapparts.Instance{TypeID: co.ID(), PrimaryKey: key, Properties: props, Provenance: p}
	}
	none, empty := instance.Provenance{}, instance.NewProvenance("", path.Root, location.Span{})
	for _, order := range [][]instance.Provenance{{none, empty}, {empty, none}} {
		snap := snappartstest.Loaded(t, s, snapparts.Parts{
			Instances: []snapparts.Instance{part(none)},
			Duplicates: []snapparts.Instance{
				part(order[0]),
				part(order[1]),
			},
		})
		var zero []bool
		for d := range snap.Duplicates() {
			zero = append(zero, d.Instance().Provenance().IsZero())
		}
		yammmtest.Diff(t, []bool{true, false}, zero)
	}
}

// sbWant is one issue a row draws. Under onlyReval the revalidator alone draws it, at the option's severity.
type sbWant struct {
	code      diagnostic.Code
	sev       diagnostic.Severity
	phrase    string
	onlyReval bool
}

func sbError(code diagnostic.Code, phrase string) sbWant {
	return sbWant{code: code, sev: diagnostic.Error, phrase: phrase}
}

// sbRow is one edited document. Stat reports the wants when schemaless is set, and required counts the
// records revalidation warns of, zero meaning the fixture's two.
type sbRow struct {
	name       string
	edits      [][2]string
	want       []sbWant
	schemaless bool
	required   int
}

func sbNestedBoxes(n int) string {
	var b strings.Builder
	for range n {
		b.WriteString(`{"key":null,"type":0,"properties":{"n":2},"composed":{"BOX":[`)
	}
	b.WriteString(sbInnerBox)
	for range n {
		b.WriteString(`]},"provenance":null}`)
	}
	return b.String()
}

// sbOptional is an absent record of the root at source under the optional association MENTOR.
func sbOptional(source string) string {
	return strings.Replace(sbRecord(source, "MENTOR", "absent"), `"required":true`, `"required":false`, 1)
}

// sbRows lists one row per check of the structural pass, then the documents two rules could both claim.
func sbRows() []sbRow {
	malformed := func(phrase string) []sbWant { return []sbWant{sbError(snapshot.E_SNAPSHOT_MALFORMED, phrase)} }
	one := func(code diagnostic.Code, phrase string) []sbWant { return []sbWant{sbError(code, phrase)} }
	revalued := func(code diagnostic.Code, phrase string) []sbWant {
		return []sbWant{{code: code, phrase: phrase, onlyReval: true}}
	}
	edit := func(from, to string) [][2]string { return [][2]string{{from, to}} }
	inP2 := func(edges string) [][2]string {
		return edit(sbP2, `{"key":["p2"],"properties":{"id":"p2"},"edges":{`+edges+`},"provenance":null}`)
	}
	p3 := `{"key":["p3"],"properties":{"id":"p3"},"edges":{"CLIENTS":[{"target_type":1,"target_key":["c1"],"properties":{}}],"EMPLOYER":[{"target_type":1,"target_key":["c1"],"properties":{}}]},"provenance":null}`
	return []sbRow{
		// The groups of the instances section.
		{
			name: "group with no row", edits: edit(sbFirstGroup, sbFirstGroup+`{"type":null,"items":[]},`),
			want: malformed("instances entry 0 carries no types-table row"), schemaless: true,
		},
		{
			name: "group row out of range", edits: edit(sbFirstGroup, sbFirstGroup+`{"type":99,"items":[]},`),
			want: malformed("instances entry 0 references types table row 99"), schemaless: true,
		},
		{
			name: "group row below zero", edits: edit(sbFirstGroup, sbFirstGroup+`{"type":-1,"items":[]},`),
			want: malformed("instances entry 0 references types table row -1"), schemaless: true,
		},
		{
			name: "two groups of one row", edits: edit(sbLastGroup, `}]},{"type":1,"items":[]}],"diagnostics"`),
			want: malformed("both reference types-table row 1"), schemaless: true,
		},
		{
			name: "group of a part type", edits: edit(sbLastGroup, `}]},{"type":6,"items":[]}],"diagnostics"`),
			want: one(snapshot.E_SNAPSHOT_INVALID_ROOT, "is a part type"),
		},
		{
			name: "root of a part type", edits: edit(sbLastGroup, `}]},{"type":6,"items":[{"key":["t7"],"properties":{"code":"t7"},"provenance":null}]}],"diagnostics"`),
			want: one(snapshot.E_SNAPSHOT_INVALID_ROOT, "is a part type"),
		},

		// One instance.
		{
			name: "nesting past the depth limit", edits: edit(sbInnerBox, sbNestedBoxes(instance.MaxComposedDepth-1)),
			want: one(snapshot.E_SNAPSHOT_DEPTH_EXCEEDED, "exceeds limit"), schemaless: true,
		},
		{
			name: "root stating another row", edits: edit(sbP2, `{"key":["p2"],"type":1,"properties":{"id":"p2"},"provenance":null}`),
			want: one(snapshot.E_SNAPSHOT_TYPE_MISMATCH, "declares type row 1"), schemaless: true,
		},
		{
			name: "composed child with edges", edits: edit(sbTagT2, `{"key":["t2"],"type":6,"properties":{"code":"t2"},"edges":{"X":[{"target_type":1,"target_key":["c1"],"properties":{}}]},"provenance":null}`),
			want: one(snapshot.E_SNAPSHOT_INVALID_COMPOSED, "composed children must not carry edges"), schemaless: true,
		},
		{
			name: "stored key component not a scalar", edits: edit(sbP1, `{"key":[["p1"]],"properties":{"age":30,"id":"p1"},"edges":{`),
			want: malformed("whose component 0 is not a scalar"), schemaless: true,
		},
		{
			name: "stored key disagrees with its property", edits: edit(sbP1, `{"key":["px"],"properties":{"age":30,"id":"p1"},"edges":{`),
			want: malformed(`disagrees with property "id"`),
		},
		{
			name: "stored key of another arity", edits: edit(sbP1, `{"key":["p1","x"],"properties":{"age":30,"id":"p1"},"edges":{`),
			want: malformed("has 2 components"),
		},
		{
			name: "undeclared property", edits: edit(sbP2, `{"key":["p2"],"properties":{"ghost":1,"id":"p2"},"provenance":null}`),
			want: malformed(`holds property "ghost"`),
		},
		{
			name: "undeclared property on a composed child", edits: edit(sbTagT2, `{"key":["t2"],"type":6,"properties":{"code":"t2","ghost":1},"provenance":null}`),
			want: malformed(`holds property "ghost"`),
		},
		{
			name: "two roots at one address", edits: edit(sbC2, sbC2+`,`+sbC2),
			want: one(graph.E_DUPLICATE_PK, `duplicate primary key ["c2"]`), schemaless: true,
		},
		{
			name: "value outside its bounds", edits: edit(`"age":30`, `"age":500`),
			want: []sbWant{{code: instance.E_CONSTRAINT_FAIL, phrase: "revalidation of sb#Person", onlyReval: true}},
		},

		// One edge.
		{
			name: "undeclared edge property", edits: edit(sbKnows, `"KNOWS":[{"target_type":4,"target_key":["p2"],"properties":{"ghost":1,"note":"n"}}]`),
			want: malformed(`holds edge property "ghost"`),
		},
		{
			name: "edge with no target row", edits: edit(sbMentor, `"MENTOR":[{"target_type":null,"target_key":["p2"],"properties":{}}]`),
			want: malformed("carries no types-table row"), schemaless: true,
		},
		{
			name: "edge target row out of range under a required association", edits: edit(sbEmployer, `"EMPLOYER":[{"target_type":99,"target_key":["c1"],"properties":{"since":1999}}]`),
			want: malformed("references types table row 99"), schemaless: true,
		},
		{
			name: "edge target key component not a scalar", edits: edit(sbKnows, `"KNOWS":[{"target_type":4,"target_key":[["p2"]],"properties":{"note":"n"}}]`),
			want: malformed("whose component 0 is not a scalar"), schemaless: true,
		},
		{
			name: "edge under an undeclared relation", edits: edit(sbMentor, sbMentor+`,"XA":[{"target_type":1,"target_key":["c1"],"properties":{}}]`),
			want: one(snapshot.E_GRAPH_UNKNOWN_RELATION, `under "XA"`),
		},
		{
			name: "edge to another type", edits: edit(sbMentor, `"MENTOR":[{"target_type":1,"target_key":["c1"],"properties":{}}]`),
			want: one(snapshot.E_SNAPSHOT_TYPE_MISMATCH, "which the association declares as sb#Person"),
		},
		{
			name: "edge to another type whose target key has another arity", edits: edit(sbMentor, `"MENTOR":[{"target_type":1,"target_key":["c1","x"],"properties":{}}]`),
			want: one(snapshot.E_SNAPSHOT_TYPE_MISMATCH, "which the association declares as sb#Person"),
		},
		{
			name: "edge to another type whose target key holds no scalar", edits: edit(sbMentor, `"MENTOR":[{"target_type":1,"target_key":[["c1"]],"properties":{}}]`),
			want: one(snapshot.E_SNAPSHOT_TYPE_MISMATCH, "which the association declares as sb#Person"),
		},
		{
			name: "record of another target type whose target key has another arity", edits: edit(sbMentorLost, strings.Replace(strings.Replace(sbMentorLost, `"target_type":4`, `"target_type":1`, 1), `["p9"]`, `["p9","x"]`, 1)),
			want: one(snapshot.E_SNAPSHOT_TYPE_MISMATCH, "which the association declares as sb#Person"),
		},
		{
			name: "edge target key of another arity", edits: edit(sbMentor, `"MENTOR":[{"target_type":4,"target_key":["p2","x"],"properties":{}}]`),
			want: malformed("carries a 2-part target key"),
		},
		{
			name: "edge to no root", edits: edit(sbMentor, `"MENTOR":[{"target_type":4,"target_key":["p7"],"properties":{}}]`),
			want: one(snapshot.E_SNAPSHOT_DANGLING_REFERENCE, `edge target sb#Person[["p7"]] in sb#Person[["p1"]] names no root instance`), schemaless: true,
		},
		{
			name: "two edges under a (one) association", edits: edit(sbMentor, `"MENTOR":[{"target_type":4,"target_key":["p2"],"properties":{}},{"target_type":4,"target_key":["p1"],"properties":{}}]`),
			want: one(graph.E_GRAPH_CARDINALITY, `(one) association "MENTOR"`),
		},

		// One composition slot.
		{
			name: "children under an undeclared composition", edits: edit(sbSeal, `"NOPE":[{"key":["t9"],"type":6,"properties":{"code":"t9"},"provenance":null}],`+sbSeal),
			want: one(snapshot.E_SNAPSHOT_INVALID_COMPOSED, "does not declare as a composition"),
		},
		{
			name: "two children under a (one) composition", edits: [][2]string{
				{sbSeal, `"SEAL":[{"key":["s1"],"type":5,"properties":{"code":"s1"},"provenance":null},{"key":["s3"],"type":5,"properties":{"code":"s3"},"provenance":null}]`},
			},
			want: one(instance.E_DUPLICATE_COMPOSED_PK, "(one) cardinality violated"),
		},
		{
			name: "two (many) siblings at one key", edits: edit(sbTagT2, sbTagT1),
			want: one(instance.E_DUPLICATE_COMPOSED_PK, "holds children 0 and 1 at key"),
		},
		{
			name: "composed child with no row", edits: edit(sbTagT2, `{"key":["t2"],"type":null,"properties":{"code":"t2"},"provenance":null}`),
			want: malformed("composed child under sb#Order.TAGS carries no types-table row"), schemaless: true,
		},
		{
			name: "composed child of another type", edits: edit(sbTagT2, `{"key":["t2"],"type":5,"properties":{"code":"t2"},"provenance":null}`),
			want: one(snapshot.E_SNAPSHOT_TYPE_MISMATCH, "which the composition declares as sb#Tag"),
		},

		// One duplicate record.
		{
			name: "duplicate with no row", edits: edit(sbRootDup, `{"type":null,"key":["c1"],`+sbDupInstance+`,"conflict":{"type":1,"key":["c1"]}}`),
			want: malformed("duplicate record 0 carries no types-table row"), schemaless: true,
		},
		{
			name: "duplicate instance stating another row", edits: edit(sbDupInstance, `"instance":{"key":["c1"],"type":4,"properties":{"id":"c1"},"provenance":null}`),
			want: one(snapshot.E_SNAPSHOT_TYPE_MISMATCH, "but its record states row 1"), schemaless: true,
		},
		{
			name: "duplicate stating another key than its instance", edits: edit(`{"type":1,"key":["c1"],"instance"`, `{"type":1,"key":["cx"],"instance"`),
			want: malformed("states key"), schemaless: true,
		},
		{
			name: "duplicate instance with an undeclared property", edits: edit(sbDupInstance, `"instance":{"key":["c1"],"properties":{"ghost":1,"id":"c1"},"provenance":null}`),
			want: malformed(`holds property "ghost"`),
		},
		{
			name: "duplicate instance whose key disagrees with its property", edits: edit(sbDupInstance, `"instance":{"key":["c1"],"properties":{"id":"cz"},"provenance":null}`),
			want: malformed(`disagrees with property "id"`),
		},
		{
			name: "duplicate of a part type", edits: edit(sbDups, sbDups+`{"type":6,"key":["t1"],"instance":{"key":["t1"],"properties":{"code":"t1"},"provenance":null},"conflict":{"type":6,"key":["t1"]}},`),
			want: one(snapshot.E_SNAPSHOT_INVALID_ROOT, "duplicate record 0 denotes sb#Tag"),
		},
		{
			name: "duplicate instance with composed children", edits: edit(sbDupInstance, `"instance":{"key":["c1"],"properties":{"id":"c1"},"composed":{"X":[]},"provenance":null}`),
			want: one(snapshot.E_SNAPSHOT_COMPOSED_ON_DUPLICATE, "must not have composed children"), schemaless: true,
		},
		{
			name: "duplicate instance with edges", edits: edit(sbDupInstance, `"instance":{"key":["c1"],"properties":{"id":"c1"},"edges":{"X":[]},"provenance":null}`),
			want: one(snapshot.E_SNAPSHOT_EDGES_ON_DUPLICATE, "must not have edges"), schemaless: true,
		},
		{
			name: "duplicate with no conflict block", edits: edit(sbDupInstance+`,"conflict":{"type":1,"key":["c1"]}`, sbDupInstance+`,"conflict":null`),
			want: malformed("carries no conflict block"), schemaless: true,
		},
		{
			name: "duplicate conflict row out of range", edits: edit(sbDupInstance+`,"conflict":{"type":1,"key":["c1"]}`, sbDupInstance+`,"conflict":{"type":99,"key":["c1"]}`),
			want: malformed("duplicate record 0 conflict references types table row 99"), schemaless: true,
		},
		{
			name: "duplicate stating a parent type", edits: edit(sbDupInstance+`,"conflict":{"type":1,"key":["c1"]}`, sbDupInstance+`,"conflict":{"type":1,"key":["c1"]},"parent_type":3`),
			want: malformed("states a parent or a relation"), schemaless: true,
		},
		{
			name: "duplicate stating a parent key", edits: edit(sbDupInstance+`,"conflict":{"type":1,"key":["c1"]}`, sbDupInstance+`,"conflict":{"type":1,"key":["c1"]},"parent_key":["o1"]`),
			want: malformed("states a parent or a relation"), schemaless: true,
		},
		{
			name: "duplicate stating a relation", edits: edit(sbDupInstance+`,"conflict":{"type":1,"key":["c1"]}`, sbDupInstance+`,"conflict":{"type":1,"key":["c1"]},"relation":"TAGS"`),
			want: malformed("states a parent or a relation"), schemaless: true,
		},
		{
			name: "duplicate of a part at its parent", edits: edit(sbDups, sbDups+sbTagDup+`,`),
			want: malformed("states a parent or a relation"), schemaless: true,
		},
		{
			name: "duplicate whose conflict is another root", edits: edit(sbDupInstance+`,"conflict":{"type":1,"key":["c1"]}`, sbDupInstance+`,"conflict":{"type":1,"key":["c2"]}`),
			want: malformed("a duplicate's conflict is the root at its own type and key"), schemaless: true,
		},

		// One unresolved record.
		{
			name: "record with an undocumented reason", edits: edit(sbMentorLost, strings.Replace(sbMentorLost, "target_missing", "bogus", 1)),
			want: malformed(`states reason "bogus"`), schemaless: true,
		},
		{
			name: "absent record with a target key", edits: edit(sbAbsent, strings.Replace(sbAbsent, `"target_key":null`, `"target_key":["c1"]`, 1)),
			want: malformed("but carries a target key"), schemaless: true, required: 1,
		},
		{
			name: "absent record with edge properties", edits: edit(sbAbsent, strings.Replace(sbAbsent, `"reason":"absent"`, `"reason":"absent","properties":{"since":1}`, 1)),
			want: malformed("but carries edge properties"), schemaless: true, required: 1,
		},
		{
			name: "record with no source row", edits: edit(sbKnowsLost, strings.Replace(sbKnowsLost, `"source_type":4`, `"source_type":null`, 1)),
			want: malformed("unresolved record 2 source carries no types-table row"), schemaless: true,
		},
		{
			name: "absent record with no source row, under a required association", edits: edit(sbAbsent, strings.Replace(sbAbsent, `"source_type":4`, `"source_type":null`, 1)),
			want: malformed("source carries no types-table row"), schemaless: true, required: 1,
		},
		{
			name: "record with no source row under one association, beside a root holding nothing under another", edits: [][2]string{
				{sbKnowsLost, strings.Replace(sbKnowsLost, `"source_type":4`, `"source_type":null`, 1)},
				{sbAbsent + `,`, ``},
			},
			want: []sbWant{
				sbError(snapshot.E_SNAPSHOT_MALFORMED, "source carries no types-table row"),
				sbError(snapshot.E_SNAPSHOT_MALFORMED, `holds no edge and no record under the required association "EMPLOYER"`),
			}, required: 1,
		},
		{
			name: "record with no source row at one key, beside another root holding nothing under its association", edits: [][2]string{
				{sbAbsent, strings.Replace(sbAbsent, `"source_type":4`, `"source_type":null`, 1)},
				{sbEmployer + `,`, ``},
			},
			want: []sbWant{
				sbError(snapshot.E_SNAPSHOT_MALFORMED, "source carries no types-table row"),
				sbError(snapshot.E_SNAPSHOT_MALFORMED, `p1"]] holds no edge and no record under the required association "EMPLOYER"`),
			}, required: 1,
		},
		{
			name: "record with an undeclared edge property", edits: edit(sbKnowsLost, strings.Replace(sbKnowsLost, `{"note":"m"}`, `{"ghost":1,"note":"m"}`, 1)),
			want: malformed(`holds edge property "ghost"`),
		},
		{
			name: "record under an undeclared relation", edits: edit(sbMentorLost, strings.Replace(sbMentorLost, "MENTOR", "NOPE", 1)),
			want: one(snapshot.E_GRAPH_UNKNOWN_RELATION, `under "NOPE"`),
		},
		{
			name: "record of another target type", edits: edit(sbMentorLost, strings.Replace(sbMentorLost, `"target_type":4`, `"target_type":1`, 1)),
			want: one(snapshot.E_SNAPSHOT_TYPE_MISMATCH, "which the association declares as sb#Person"),
		},
		{
			name: "record target key of another arity", edits: edit(sbMentorLost, strings.Replace(sbMentorLost, `["p9"]`, `["p9","x"]`, 1)),
			want: malformed("carries a 2-part target key"),
		},
		{
			name: "record target key component not a scalar", edits: edit(sbMentorLost, strings.Replace(sbMentorLost, `["p9"]`, `[["p9"]]`, 1)),
			want: malformed("whose component 0 is not a scalar"), schemaless: true,
		},
		{
			name: "record sourced at no root", edits: edit(sbMentorLost, strings.Replace(sbMentorLost, `["p2"]`, `["p7"]`, 1)),
			want: one(snapshot.E_SNAPSHOT_DANGLING_REFERENCE, "unresolved edge source"), schemaless: true,
		},
		{
			name: "record source row out of range", edits: edit(sbMentorLost, strings.Replace(sbMentorLost, `"source_type":4`, `"source_type":99`, 1)),
			want: malformed("unresolved record 3 source references types table row 99"), schemaless: true,
		},
		{
			name: "record target row out of range", edits: edit(sbMentorLost, strings.Replace(sbMentorLost, `"target_type":4`, `"target_type":99`, 1)),
			want: malformed("unresolved record 3 target references types table row 99"), schemaless: true,
		},

		// One unresolved record's values, which the revalidator judges as an edge's.
		{
			name: "record edge property outside its bounds", edits: edit(sbAbsent, sbLost("p2", "EMPLOYER", 1, `["c9"]`, `{"since":9999}`)),
			want: revalued(instance.E_CONSTRAINT_FAIL, `revalidation of sb#Person[["p2"]]: edge property "since"`),
		},
		{
			name: "record edge property of another kind under a (many) association", edits: edit(sbKnowsLost, strings.Replace(sbKnowsLost, `{"note":"m"}`, `{"note":7}`, 1)),
			want: revalued(instance.E_TYPE_MISMATCH, `revalidation of sb#Person[["p2"]]: edge property "note"`),
		},
		{
			name: "record edge property of another kind beside an edge", edits: edit(sbUnresolved, sbUnresolved+sbLost("p1", "KNOWS", 4, `["p8"]`, `{"note":7}`)+`,`),
			want: revalued(instance.E_TYPE_MISMATCH, `revalidation of sb#Person[["p1"]]: edge property "note"`),
		},
		{name: "record edge property within its bounds", edits: edit(sbAbsent, sbLost("p2", "EMPLOYER", 1, `["c9"]`, `{"since":3000}`))},
		{
			name: "record edge property outside its bounds beside an undeclared one", edits: edit(sbAbsent, sbLost("p2", "EMPLOYER", 1, `["c9"]`, `{"ghost":1,"since":9999}`)),
			want: malformed(`holds edge property "ghost"`), required: 1,
		},
		{
			name: "record of another arity with an edge property outside its bounds", edits: edit(sbAbsent, sbLost("p2", "EMPLOYER", 1, `["c9","x"]`, `{"since":9999}`)),
			want: malformed("carries a 2-part target key"), required: 1,
		},
		{
			name: "record with no target key and an edge property outside its bounds", edits: edit(sbAbsent, sbLost("p2", "EMPLOYER", 1, `[]`, `{"since":9999}`)),
			want: malformed("carries a 0-part target key"), required: 1,
		},
		{
			name: "record under an undeclared relation with an edge property", edits: edit(sbUnresolved, sbUnresolved+sbLost("p2", "NOPE", 1, `["c9"]`, `{"since":9999}`)+`,`),
			want: one(snapshot.E_GRAPH_UNKNOWN_RELATION, `under "NOPE"`),
		},
		{
			name: "record under a composition with an edge property", edits: edit(sbUnresolved, sbUnresolved+sbLost("o1", "TAGS", 6, `["t9"]`, `{"since":9999}`)+`,`),
			want: one(snapshot.E_GRAPH_UNKNOWN_RELATION, `under "TAGS"`),
		},
		{
			name: "record of another target type with an edge property of another kind", edits: edit(sbUnresolved, sbUnresolved+sbLost("p2", "KNOWS", 1, `["c9"]`, `{"note":7}`)+`,`),
			want: one(snapshot.E_SNAPSHOT_TYPE_MISMATCH, "which the association declares as sb#Person"),
		},
		{
			name: "record with an undocumented reason and an edge property outside its bounds", edits: edit(sbAbsent, strings.Replace(sbLost("p2", "EMPLOYER", 1, `["c9"]`, `{"since":9999}`), "target_missing", "bogus", 1)),
			want: malformed(`states reason "bogus"`), schemaless: true, required: 1,
		},
		{
			name: "record outside its bounds beside an edge under a (one) association", edits: edit(sbUnresolved, sbUnresolved+sbLost("p1", "EMPLOYER", 1, `["c9"]`, `{"since":9999}`)+`,`),
			want: one(graph.E_GRAPH_CARDINALITY, `(one) association "EMPLOYER"`), required: 3,
		},
		{
			name: "record outside its bounds of a root the walk refused", edits: [][2]string{
				{sbP2, `{"key":["p2"],"properties":{"ghost":1,"id":"p2"},"provenance":null}`},
				{sbAbsent, sbLost("p2", "EMPLOYER", 1, `["c9"]`, `{"since":9999}`)},
			},
			want: malformed(`holds property "ghost"`),
		},
		{
			name: "two records outside their bounds under a (one) association", edits: edit(sbAbsent, sbLost("p2", "EMPLOYER", 1, `["c8"]`, `{"since":8888}`)+`,`+sbLost("p2", "EMPLOYER", 1, `["c9"]`, `{"since":9999}`)),
			want: []sbWant{sbError(graph.E_GRAPH_CARDINALITY, `(one) association "EMPLOYER"`)}, required: 3,
		},

		// The records together.
		{
			name: "absent record under an optional association", edits: edit(sbMentorLost, strings.Replace(strings.Replace(sbMentorLost, "target_missing", "absent", 1), `["p9"]`, `null`, 1)),
			want: malformed("which is optional"),
		},
		{
			name: "empty record under a (one) association", edits: edit(sbAbsent, strings.Replace(sbAbsent, `"absent"`, `"empty"`, 1)),
			want: malformed(`states reason "empty" under (one) association "EMPLOYER"`), required: 1,
		},
		{
			name: "empty record twice under a (many) association", edits: edit(sbEmpty, sbEmpty+`,`+sbEmpty),
			want: malformed("holds an empty record beside another record"), required: 1,
		},
		{
			name: "target_missing record naming a root", edits: edit(sbMentorLost, strings.Replace(sbMentorLost, `["p9"]`, `["p1"]`, 1)),
			want: malformed("which a root holds"),
		},
		{
			name: "root with no record under a required association", edits: edit(sbAbsent+`,`, ``),
			want: malformed(`holds no edge and no record under the required association "EMPLOYER"`), required: 1,
		},

		// One break that two rules could claim.
		{
			name: "refused edge whose target is no root", edits: edit(sbMentor, sbMentor+`,"XA":[{"target_type":1,"target_key":["gone"],"properties":{}}]`),
			want: one(snapshot.E_GRAPH_UNKNOWN_RELATION, `under "XA"`),
		},
		{
			name: "edge target key of another arity holding a non-scalar", edits: edit(sbMentor, `"MENTOR":[{"target_type":4,"target_key":[["x"],"y"],"properties":{}}]`),
			want: malformed("carries a 2-part target key"),
		},
		{
			name: "required record whose source names no root beside the fixture's", edits: edit(sbAbsent, sbAbsent+`,`+sbRecord("p77", "EMPLOYER", "absent")),
			want: one(snapshot.E_SNAPSHOT_DANGLING_REFERENCE, `p77`), schemaless: true,
		},
		{
			name: "absent record with no target row under a required association", edits: edit(sbAbsent, strings.Replace(sbAbsent, `"target_type":1`, `"target_type":null`, 1)),
			want: malformed("target carries no types-table row"), required: 1, schemaless: true,
		},
		{
			name: "required record of another target type", edits: edit(sbAbsent, sbLost("p2", "EMPLOYER", 4, `["c9"]`, `{}`)),
			want: one(snapshot.E_SNAPSHOT_TYPE_MISMATCH, `EMPLOYER`), required: 1,
		},
		{
			name: "required record naming a non-scalar target key", edits: edit(sbAbsent, sbLost("p2", "EMPLOYER", 1, `[["c9"]]`, `{}`)),
			want: malformed("target key"), required: 1, schemaless: true,
		},
		{
			name: "absent record with a non-scalar target key", edits: edit(sbAbsent, strings.Replace(sbAbsent, `"target_key":null`, `"target_key":[[1]]`, 1)),
			want: malformed("but carries a target key"), schemaless: true, required: 1,
		},
		{
			name: "record under an undeclared relation with a non-scalar target key", edits: edit(sbMentorLost, strings.Replace(strings.Replace(sbMentorLost, "MENTOR", "NOPE", 1), `["p9"]`, `[["p9"]]`, 1)),
			want: one(snapshot.E_GRAPH_UNKNOWN_RELATION, `under "NOPE"`),
		},
		{
			name: "two children of a (one) composition at one key", edits: [][2]string{
				{sbSeal, `"SEAL":[{"key":["s1"],"type":5,"properties":{"code":"s1"},"provenance":null},{"key":["s1"],"type":5,"properties":{"code":"s1"},"provenance":null}]`},
			},
			want: one(instance.E_DUPLICATE_COMPOSED_PK, "(one) cardinality violated"),
		},
		{
			name: "duplicate whose conflict is no root", edits: edit(sbDupInstance+`,"conflict":{"type":1,"key":["c1"]}`, sbDupInstance+`,"conflict":{"type":1,"key":["zz"]}`),
			want: one(snapshot.E_SNAPSHOT_DANGLING_REFERENCE, "duplicate conflict"), schemaless: true,
		},
		{
			name: "duplicate whose conflict key is empty", edits: edit(sbDupInstance+`,"conflict":{"type":1,"key":["c1"]}`, sbDupInstance+`,"conflict":{"type":1,"key":[]}`),
			want: one(snapshot.E_SNAPSHOT_DANGLING_REFERENCE, "duplicate conflict"), schemaless: true,
		},
		{
			name: "duplicate whose conflict key has another arity", edits: edit(sbDupInstance+`,"conflict":{"type":1,"key":["c1"]}`, sbDupInstance+`,"conflict":{"type":1,"key":["c1","x"]}`),
			want: one(snapshot.E_SNAPSHOT_DANGLING_REFERENCE, "duplicate conflict"), schemaless: true,
		},
		{
			name: "absent record beside an edge under a (one) association", edits: edit(sbUnresolved, sbUnresolved+sbRecord("p1", "EMPLOYER", "absent")+`,`),
			want: malformed("holds an absent record beside another record"),
		},
		{
			name: "absent record twice under a (one) association", edits: edit(sbAbsent, sbAbsent+`,`+sbAbsent),
			want: malformed("holds an absent record beside another record"), required: 1,
		},
		{
			name: "absent record twice beside an edge under a (one) association", edits: edit(sbUnresolved, sbUnresolved+sbRecord("p1", "EMPLOYER", "absent")+`,`+sbRecord("p1", "EMPLOYER", "absent")+`,`),
			want: malformed("holds an absent record beside another record"),
		},

		// The record fact refuses the absent or empty records alone, so the records beside them still
		// overflow.
		{
			name: "absent record beside two edges under a (one) association", edits: [][2]string{
				{sbEmployer, sbEmployerTwice},
				{sbUnresolved, sbUnresolved + sbRecord("p1", "EMPLOYER", "absent") + `,`},
			},
			want: []sbWant{
				sbError(snapshot.E_SNAPSHOT_MALFORMED, "holds an absent record beside another record"),
				sbError(graph.E_GRAPH_CARDINALITY, `(one) association "EMPLOYER" of sb#Person[["p1"]] holds 2 records`),
			},
		},
		{
			name: "empty record under a (one) association beside an edge and a target_missing record", edits: edit(sbUnresolved,
				sbUnresolved+sbLost("p1", "EMPLOYER", 1, `["c9"]`, `{"since":1999}`)+`,`+sbRecord("p1", "EMPLOYER", "empty")+`,`),
			want: []sbWant{
				sbError(snapshot.E_SNAPSHOT_MALFORMED, `states reason "empty" under (one) association "EMPLOYER"`),
				sbError(graph.E_GRAPH_CARDINALITY, `(one) association "EMPLOYER" of sb#Person[["p1"]] holds 2 records`),
			}, required: 3,
		},
		{
			name: "absent record twice beside two edges under a (one) association", edits: [][2]string{
				{sbEmployer, sbEmployerTwice},
				{sbUnresolved, sbUnresolved + sbRecord("p1", "EMPLOYER", "absent") + `,` + sbRecord("p1", "EMPLOYER", "absent") + `,`},
			},
			want: []sbWant{
				sbError(snapshot.E_SNAPSHOT_MALFORMED, "holds an absent record beside another record"),
				sbError(graph.E_GRAPH_CARDINALITY, `(one) association "EMPLOYER" of sb#Person[["p1"]] holds 2 records`),
			},
		},

		// A record a fact refuses is no (one) count and no record beside an absent one.
		{
			name: "absent record under an optional (one) association beside an edge", edits: edit(sbUnresolved, sbUnresolved+sbOptional("p1")+`,`),
			want: malformed("which is optional"),
		},
		{
			name: "absent record under an optional (one) association beside two edges", edits: [][2]string{
				{sbMentor, `"MENTOR":[{"target_type":4,"target_key":["p2"],"properties":{}},{"target_type":4,"target_key":["p1"],"properties":{}}]`},
				{sbUnresolved, sbUnresolved + sbOptional("p1") + `,`},
			},
			want: []sbWant{
				sbError(snapshot.E_SNAPSHOT_MALFORMED, "which is optional"),
				sbError(graph.E_GRAPH_CARDINALITY, `(one) association "MENTOR" of sb#Person[["p1"]] holds 2 records`),
			},
		},
		{
			name: "absent record twice under an optional (one) association", edits: edit(sbMentorLost, sbOptional("p2")+`,`+sbOptional("p2")),
			want: []sbWant{
				sbError(snapshot.E_SNAPSHOT_MALFORMED, "which is optional"),
				sbError(snapshot.E_SNAPSHOT_MALFORMED, "which is optional"),
			},
		},
		{
			name: "target_missing record naming a root beside an edge under an optional (one) association", edits: edit(sbUnresolved, sbUnresolved+sbLost("p1", "MENTOR", 4, `["p2"]`, `{}`)+`,`),
			want: malformed("which a root holds"),
		},
		{
			name: "target_missing record naming a root beside an edge under a required (one) association", edits: edit(sbUnresolved, sbUnresolved+sbLost("p1", "EMPLOYER", 1, `["c2"]`, `{"since":1999}`)+`,`),
			want: malformed("which a root holds"),
		},
		{
			name: "absent record beside a target_missing record naming a root", edits: edit(sbAbsent, sbAbsent+`,`+sbLost("p2", "EMPLOYER", 1, `["c1"]`, `{"since":1999}`)),
			want: malformed("which a root holds"),
		},
		{
			name: "refused absent record beside an absent record and two edges under a (one) association", edits: [][2]string{
				{sbEmployer, sbEmployerTwice},
				{sbUnresolved, sbUnresolved + strings.Replace(sbRecord("p1", "EMPLOYER", "absent"), `"target_key":null`, `"target_key":["c1"]`, 1) + `,` + sbRecord("p1", "EMPLOYER", "absent") + `,`},
			},
			want: []sbWant{
				sbError(snapshot.E_SNAPSHOT_MALFORMED, "but carries a target key"),
				sbError(snapshot.E_SNAPSHOT_MALFORMED, "holds an absent record beside another record"),
				sbError(graph.E_GRAPH_CARDINALITY, `(one) association "EMPLOYER" of sb#Person[["p1"]] holds 2 records`),
			},
		},
		{
			name: "two roots at one address each with a (one) edge", edits: edit(sbP2, sbP2+`,`+p3+`,`+p3),
			want: one(graph.E_DUPLICATE_PK, `duplicate primary key ["p3"]`), schemaless: true,
		},
		{
			name: "record with an undocumented reason and no target key", edits: edit(sbAbsent, strings.Replace(sbAbsent, `"absent"`, `"bogus"`, 1)),
			want: malformed(`states reason "bogus"`), schemaless: true, required: 1,
		},
		{
			name: "(many) sibling whose key is its neighbour's and not its property's", edits: edit(sbTagT2, `{"key":["t1"],"type":6,"properties":{"code":"t2"},"provenance":null}`),
			want: malformed(`disagrees with property "code"`),
		},

		{
			name: "two children of a keyless (one) composition", edits: edit(sbOuterBox, `"BOX":[{"key":null,"type":0,"properties":{"n":7},"provenance":null},`+sbOuterBox[len(`"BOX":[`):]),
			want: one(instance.E_DUPLICATE_COMPOSED_PK, "(one) cardinality violated"),
		},
		{
			name: "two roots at one address, the second holding a child", edits: edit(sbLastOrder, `,"provenance":null},{"key":["o1"],"properties":{"id":"o1"},"composed":{"BOX":[{"key":null,"type":0,"properties":{"n":9},"provenance":null}]},"provenance":null}]},{"type":4,"items":[`),
			want: one(graph.E_DUPLICATE_PK, `duplicate primary key ["o1"]`), schemaless: true,
		},
		{
			name: "two roots at one address, the second holding an edge the first has an absent record for", edits: edit(sbP2, sbP2+`,{"key":["p2"],"properties":{"id":"p2"},"edges":{"EMPLOYER":[{"target_type":1,"target_key":["c1"],"properties":{}}]},"provenance":null}`),
			want: one(graph.E_DUPLICATE_PK, `duplicate primary key ["p2"]`), schemaless: true,
		},
		{
			name: "refused record that names a root", edits: edit(sbKnowsLost, strings.Replace(strings.Replace(sbKnowsLost, `{"note":"m"}`, `{"ghost":1,"note":"m"}`, 1), `["p8"]`, `["p1"]`, 1)),
			want: malformed(`holds edge property "ghost"`),
		},

		{
			name: "(many) sibling at the key of one whose key is not its property's", edits: [][2]string{
				{sbTagT1, `{"key":["t2"],"type":6,"properties":{"code":"t1"},"provenance":null}`},
			},
			want: malformed(`disagrees with property "code"`),
		},
		{
			name: "record with an undocumented reason beside an edge under a (one) association", edits: edit(sbUnresolved, sbUnresolved+`{"source_type":4,"source_key":["p1"],"relation":"EMPLOYER","target_type":1,"target_key":["c9"],"required":true,"reason":"bogus"},`),
			want: malformed(`states reason "bogus"`), schemaless: true,
		},

		// An element that states nothing is one break.
		{
			name: "unresolved element that is null", edits: edit(sbUnresolved, sbUnresolved+`null,`),
			want: malformed("states nothing"), schemaless: true,
		},
		{
			name: "unresolved element that is an empty object", edits: edit(sbUnresolved, sbUnresolved+`{},`),
			want: malformed("states nothing"), schemaless: true,
		},
		{
			name: "duplicate element that is null", edits: edit(sbDups, sbDups+`null,`),
			want: malformed("states nothing"), schemaless: true,
		},
		{
			name: "duplicate element that is an empty object", edits: edit(sbDups, sbDups+`{},`),
			want: malformed("states nothing"), schemaless: true,
		},
		{
			name: "record with a null reason", edits: edit(sbKnowsLost, strings.Replace(sbKnowsLost, `"reason":"target_missing"`, `"reason":null`, 1)),
			want: malformed("states no reason"), schemaless: true,
		},
		{
			name: "record with a null reason and a null target key", edits: edit(sbKnowsLost, strings.Replace(strings.Replace(sbKnowsLost, `"reason":"target_missing"`, `"reason":null`, 1), `"target_key":["p8"]`, `"target_key":null`, 1)),
			want: malformed("states no reason"), schemaless: true,
		},
		{
			name: "absent record with a null reason", edits: edit(sbAbsent, strings.Replace(sbAbsent, `"reason":"absent"`, `"reason":null`, 1)),
			want: malformed("states no reason"), required: 1, schemaless: true,
		},

		// A child's row is judged wherever it sits in its slot.
		{
			name: "composed child with a row out of range", edits: edit(sbTagT1, `{"key":["t1"],"type":99,"properties":{"code":"t1"},"provenance":null}`),
			want: malformed("references types table row 99"), schemaless: true,
		},
		{
			name: "(one) composed child with no row", edits: edit(sbSeal, `"SEAL":[{"key":["s1"],"type":null,"properties":{"code":"s1"},"provenance":null}]`),
			want: malformed("composed child under sb#Order.SEAL carries no types-table row"), schemaless: true,
		},

		// Every reference check runs before the (one) count and the record facts.
		{
			name: "edge to no root beside an accepted one under a (one) association", edits: edit(sbMentor, `"MENTOR":[{"target_type":4,"target_key":["p2"],"properties":{}},{"target_type":4,"target_key":["p7"],"properties":{}}]`),
			want: one(snapshot.E_SNAPSHOT_DANGLING_REFERENCE, `edge target sb#Person[["p7"]]`), schemaless: true,
		},
		{
			name: "edge to no root beside an absent record", edits: [][2]string{
				{sbEmployer, `"EMPLOYER":[{"target_type":1,"target_key":["c7"],"properties":{"since":1999}}]`},
				{sbUnresolved, sbUnresolved + sbRecord("p1", "EMPLOYER", "absent") + `,`},
			},
			want: one(snapshot.E_SNAPSHOT_DANGLING_REFERENCE, `edge target sb#Company[["c7"]]`), required: 3, schemaless: true,
		},
		{
			name: "edge to a refused root's stated address beside an accepted one under a (one) association", edits: [][2]string{
				{sbC2, `{"key":["cx"],"properties":{"id":"c2"},"provenance":null}`},
				{sbEmployer, sbEmployerTwice},
			},
			want: []sbWant{
				sbError(snapshot.E_SNAPSHOT_MALFORMED, `disagrees with property "id"`),
				sbError(graph.E_GRAPH_CARDINALITY, `(one) association "EMPLOYER"`),
			},
		},

		// Two breaks, each reported once.
		{
			name: "two (many) siblings at the key of one whose key is not its property's", edits: [][2]string{
				{sbTagT1, `{"key":["t2"],"type":6,"properties":{"code":"t1"},"provenance":null},` + sbTagT2},
			},
			want: []sbWant{
				sbError(snapshot.E_SNAPSHOT_MALFORMED, `disagrees with property "code"`),
				sbError(instance.E_DUPLICATE_COMPOSED_PK, "holds children 1 and 2 at key"),
			},
		},
		{
			name: "two roots at one address with no record under their required associations", edits: edit(sbP2, sbP2+`,`+sbP4+`,`+sbP4),
			want: []sbWant{
				sbError(graph.E_DUPLICATE_PK, `duplicate primary key ["p4"]`),
				sbError(snapshot.E_SNAPSHOT_MALFORMED, `holds no edge and no record under the required association "CLIENTS"`),
				sbError(snapshot.E_SNAPSHOT_MALFORMED, `holds no edge and no record under the required association "EMPLOYER"`),
			},
		},
		{
			name: "two roots with empty keys", edits: edit(sbC2, sbC2+`,{"key":[],"properties":{"id":"c8"},"provenance":null},{"key":[],"properties":{"id":"c9"},"provenance":null}`),
			want: []sbWant{
				sbError(snapshot.E_SNAPSHOT_MALFORMED, "which is empty"),
				sbError(snapshot.E_SNAPSHOT_MALFORMED, "which is empty"),
			},
		},
		{
			name: "two (many) siblings with empty keys", edits: [][2]string{
				{sbTags, `"TAGS":[{"key":[],"type":6,"properties":{"code":"t1"},"provenance":null},{"key":[],"type":6,"properties":{"code":"t2"},"provenance":null}]`},
			},
			want: []sbWant{
				sbError(snapshot.E_SNAPSHOT_MALFORMED, "which is empty"),
				sbError(snapshot.E_SNAPSHOT_MALFORMED, "which is empty"),
			},
		},
		{
			// The refused edge is held, so the association is not empty, and it is no record beside the empty
			// one.
			name: "edge with an unresolvable target row beside an empty record", edits: inP2(`"CLIENTS":[{"target_type":99,"target_key":["c1"],"properties":{}}]`),
			want: malformed("references types table row 99"), schemaless: true,
		},
		{
			name: "refused edge beside an accepted one under a (one) association", edits: edit(sbMentor, `"MENTOR":[{"target_type":4,"target_key":["p2"],"properties":{}},{"target_type":4,"target_key":["p1","x"],"properties":{}}]`),
			want: malformed("carries a 2-part target key"),
		},
	}
}

type sbMode struct {
	name  string
	reval bool
	sev   diagnostic.Severity
	opts  []snapshot.Option
}

func sbModes() []sbMode {
	return []sbMode{
		{name: "plain", opts: []snapshot.Option{snapshot.WithIssueLimit(0)}},
		{name: "revalidate at Warning", reval: true, sev: diagnostic.Warning, opts: []snapshot.Option{snapshot.WithIssueLimit(0), snapshot.WithRevalidation(diagnostic.Warning)}},
		{name: "revalidate at Error", reval: true, sev: diagnostic.Error, opts: []snapshot.Option{snapshot.WithIssueLimit(0), snapshot.WithRevalidation(diagnostic.Error)}},
	}
}

// sbCheck fails unless res holds exactly the wanted issues, and under revalidation one
// W_SNAPSHOT_UNRESOLVED_REQUIRED per required record.
func TestRead_OneElementDrawsEachOfItsBreaks(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	for name, c := range map[string]struct {
		from, to string
		want     map[diagnostic.Code]int
	}{
		"a duplicate instance with edges and composed children": {
			sbDupInstance, `"instance":{"key":["c1"],"properties":{"id":"c1"},"edges":{"X":[]},"composed":{"X":[]},"provenance":null}`,
			map[diagnostic.Code]int{snapshot.E_SNAPSHOT_EDGES_ON_DUPLICATE: 1, snapshot.E_SNAPSHOT_COMPOSED_ON_DUPLICATE: 1},
		},
		"a duplicate of a part type with an undeclared property": {
			sbDups, sbDups + `{"type":6,"key":["t1"],"instance":{"key":["t1"],"properties":{"code":"t1","ghost":1},"provenance":null},"conflict":{"type":6,"key":["t1"]}},`,
			map[diagnostic.Code]int{snapshot.E_SNAPSHOT_INVALID_ROOT: 1, snapshot.E_SNAPSHOT_MALFORMED: 1},
		},
		"a composed child of another type with an undeclared property": {
			sbTagT2, `{"key":["t2"],"type":5,"properties":{"code":"t2","ghost":1},"provenance":null}`,
			map[diagnostic.Code]int{snapshot.E_SNAPSHOT_TYPE_MISMATCH: 1, snapshot.E_SNAPSHOT_MALFORMED: 1},
		},
	} {
		for surface, res := range readBoth(t, s, editOnce(t, doc, c.from, c.to)) {
			assert.Equal(t, c.want, errorCodes(res), "%s, %s: %s", name, surface, res)
		}
	}
}

func sbCheck(t *testing.T, res diagnostic.Result, want []sbWant, mode sbMode, required int) {
	t.Helper()
	var got []diagnostic.Issue
	byRule := 0
	for issue := range res.Issues() {
		if mode.reval && issue.Code() == snapshot.W_SNAPSHOT_UNRESOLVED_REQUIRED && issue.Severity() == mode.sev {
			byRule++
			continue
		}
		got = append(got, issue)
	}
	if mode.reval {
		assert.Equal(t, required, byRule, "W_SNAPSHOT_UNRESOLVED_REQUIRED issues in %s", res)
	}
	matched := make([]bool, len(got))
	wanted := 0
	for _, w := range want {
		sev := w.sev
		if w.onlyReval {
			if !mode.reval {
				continue
			}
			sev = mode.sev
		}
		wanted++
		found := false
		for i, issue := range got {
			if !matched[i] && issue.Code() == w.code && issue.Severity() == sev && strings.Contains(issue.Message(), w.phrase) {
				matched[i], found = true, true
				break
			}
		}
		assert.True(t, found, "no %s %s naming %q:\n%s", sev, w.code, w.phrase, res)
	}
	assert.Len(t, got, wanted, "%s", res)
}

func TestRead_TheFixtureIsClean(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	for _, mode := range sbModes() {
		sbCheck(t, verifyIssues(t, rehashDocument(t, doc), s, mode.opts...), nil, mode, 2)
		_, res := loadIssues(t, rehashDocument(t, doc), s, mode.opts...)
		sbCheck(t, res, nil, mode, 2)
	}
	_, res := statIssues(t, rehashDocument(t, doc))
	sbCheck(t, res, nil, sbMode{}, 0)
}

// Each row edits a document Marshal wrote so it breaks the facts the row names. Load and Verify report exactly
// those issues in every revalidation mode, and Stat does where the fact needs no schema.
func TestRead_OneBreakDrawsOneIssue(t *testing.T) {
	t.Parallel()
	s, doc := singleBreakDoc(t)
	for _, row := range sbRows() {
		edited := doc
		for _, e := range row.edits {
			edited = editOnce(t, edited, e[0], e[1])
		}
		required := row.required
		if required == 0 {
			required = 2
		}
		for _, mode := range sbModes() {
			t.Run(row.name+"/Verify/"+mode.name, func(t *testing.T) {
				t.Parallel()
				sbCheck(t, verifyIssues(t, rehashDocument(t, edited), s, mode.opts...), row.want, mode, required)
			})
			t.Run(row.name+"/Load/"+mode.name, func(t *testing.T) {
				t.Parallel()
				_, res := loadIssues(t, rehashDocument(t, edited), s, mode.opts...)
				sbCheck(t, res, row.want, mode, required)
			})
		}
		t.Run(row.name+"/Info", func(t *testing.T) {
			t.Parallel()
			_, res := statIssues(t, rehashDocument(t, edited))
			if row.schemaless {
				sbCheck(t, res, row.want, sbMode{}, 0)
				return
			}
			// Without a schema Stat reads the break as another fact or as none, and still reports it once at
			// most.
			assert.LessOrEqual(t, failureCount(res), len(row.want), "%s", res)
		})
	}
}

func TestRead_ACappedReadKeepsTheSameIssues(t *testing.T) {
	t.Parallel()
	// Each document is read on one goroutine, and the detector multiplies each read.
	raceskip.Skip(t)
	s, doc := singleBreakDoc(t)
	for name, edits := range map[string][][2]string{
		"undeclared relations": {{sbMentor, sbMentor + `,"XA":[{"target_type":1,"target_key":["c1"],"properties":{}}],"XB":[{"target_type":1,"target_key":["c1"],"properties":{}}],"XC":[{"target_type":1,"target_key":["c1"],"properties":{}}],"XD":[{"target_type":1,"target_key":["c1"],"properties":{}}]`}},
		"edges to no root": {
			{sbMentor, `"MENTOR":[{"target_type":4,"target_key":["p7"],"properties":{}}]`},
			{sbKnows, `"KNOWS":[{"target_type":4,"target_key":["p6"],"properties":{"note":"n"}}]`},
			{sbEmployer, `"EMPLOYER":[{"target_type":1,"target_key":["c7"],"properties":{"since":1999}}]`},
		},
		"undeclared compositions": {{sbSeal, `"NA":[],"NB":[],"NC":[],"ND":[],` + sbSeal}},
		"two (one) associations over": {
			{sbMentor, `"MENTOR":[{"target_type":4,"target_key":["p2"],"properties":{}},{"target_type":4,"target_key":["p1"],"properties":{}}]`},
			{sbEmployer, `"EMPLOYER":[{"target_type":1,"target_key":["c1"],"properties":{"since":1999}},{"target_type":1,"target_key":["c2"],"properties":{}}]`},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			edited := doc
			for _, e := range edits {
				edited = editOnce(t, edited, e[0], e[1])
			}
			read := func() string {
				return verifyIssues(t, rehashDocument(t, edited), s, snapshot.WithIssueLimit(1)).String()
			}
			first := read()
			require.Contains(t, first, "E_")
			for i := range 200 {
				require.Equal(t, first, read(), "read %d", i+1)
			}
		})
	}
}

func TestUnmarshal_AStoredNullIsTheMemberLeftOut(t *testing.T) {
	t.Parallel()
	s, doc := storedNullDoc(t)
	doc = editOnce(t, doc, `"s":"x"`, `"s":null`)
	doc = editOnce(t, doc, `"n":7`, `"n":null`)
	doc = editOnce(t, doc, `"w":"y"`, `"w":null`)

	snap, err := snapshot.Unmarshal(t.Context(), []byte(doc), s, snapshot.WithIntegrityCheck(false))
	require.NoError(t, err)
	for inst := range snap.Instances() {
		if inst.TypeName() != "T" {
			continue
		}
		for _, name := range []string{"s", "n"} {
			v, ok := inst.Properties().Get(name)
			assert.False(t, ok, "property %s stored null reads as %#v, want it left out", name, v.Any())
		}
	}
	for e := range snap.Edges() {
		v, ok := e.Properties().Get("w")
		assert.False(t, ok, "edge property w stored null reads as %#v, want it left out", v.Any())
	}

	out := mustMarshal(t, snap)
	for _, member := range []string{`"s":`, `"n":`, `"w":`} {
		assert.NotContains(t, string(out), member)
	}
}

// revision is one point of the class: each field moves one structural fact of the schema rev, and 0 keeps it.
type revision struct {
	audit int // 1: Audit is not declared (identity)
	// 1: Company's key is code (key moved); 2: id and region (arity); 3: vat, which the data does not hold
	// (key property absent)
	key      int
	badges   int // 1: BADGES targets Note (slot retargeted); 2: renamed TOKENS
	nickname int // 1: Person declares no nickname (undeclared property)
	since    int // 1: WORKS_AT declares no since (undeclared edge property)
	works    int // 1: WORKS_AT is not declared; 2: WORKS_AT targets Office
	mentors  int // 1: MENTORS is (one) and holds two records
	widened  bool
}

func (r revision) legal() bool {
	return r.audit == 0 && r.key == 0 && r.badges == 0 && r.nickname == 0 && r.since == 0 && r.works == 0 && r.mentors == 0
}

func (r revision) String() string {
	return fmt.Sprintf("audit%d_key%d_badges%d_nickname%d_since%d_works%d_mentors%d_widened%v",
		r.audit, r.key, r.badges, r.nickname, r.since, r.works, r.mentors, r.widened)
}

func (r revision) source() string {
	var b strings.Builder
	b.WriteString("schema \"rev\"\n\n")
	if r.audit == 0 {
		b.WriteString("type Audit {\n\tid String primary\n}\n\n")
	}
	switch r.key {
	case 0:
		b.WriteString("type Company {\n\tid String primary\n\tcode String\n\tregion String\n}\n\n")
	case 1:
		b.WriteString("type Company {\n\tid String\n\tcode String primary\n\tregion String\n}\n\n")
	case 2:
		b.WriteString("type Company {\n\tid String primary\n\tcode String\n\tregion String primary\n}\n\n")
	case 3:
		b.WriteString("type Company {\n\tid String\n\tcode String\n\tregion String\n\tvat String primary\n}\n\n")
	}
	b.WriteString("part type Badge {\n\tcode String primary\n}\n\npart type Note {\n\tcode String primary\n}\n\n")
	b.WriteString("type Office {\n\tid String primary\n}\n\n")
	b.WriteString("type Person {\n\tid String primary\n")
	if r.nickname == 0 {
		b.WriteString("\tnickname String\n")
	}
	if r.widened {
		b.WriteString("\temail String\n")
	}
	if r.works != 1 {
		target := "Company"
		if r.works == 2 {
			target = "Office"
		}
		b.WriteString("\t--> WORKS_AT (_:one) " + target + " {\n")
		if r.since == 0 {
			b.WriteString("\t\tsince Integer\n")
		}
		if r.widened || r.since != 0 {
			b.WriteString("\t\tnote String\n")
		}
		b.WriteString("\t}\n")
	}
	if r.mentors == 0 {
		b.WriteString("\t--> MENTORS (_:many) Person\n")
	} else {
		b.WriteString("\t--> MENTORS (_:one) Person\n")
	}
	switch r.badges {
	case 0:
		b.WriteString("\t*-> BADGES (many) Badge\n")
	case 1:
		b.WriteString("\t*-> BADGES (many) Note\n")
	case 2:
		b.WriteString("\t*-> TOKENS (many) Badge\n")
	}
	b.WriteString("}\n")
	if r.widened {
		b.WriteString("\ntype Extra {\n\tid String primary\n}\n")
	}
	return b.String()
}

// revisions returns every combination of the seven moves, and the legal revision widened by unused
// declarations.
func revisions() []revision {
	var out []revision
	for audit := range 2 {
		for key := range 4 {
			for badges := range 3 {
				for nickname := range 2 {
					for since := range 2 {
						for works := range 3 {
							for mentors := range 2 {
								out = append(out, revision{
									audit: audit, key: key, badges: badges, nickname: nickname,
									since: since, works: works, mentors: mentors,
								})
							}
						}
					}
				}
			}
		}
	}
	return append(out, revision{widened: true})
}

func loadRevisionSchema(t *testing.T, src string) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), src, "rev.yammm")
	require.NoError(t, err, src)
	return s
}

// revisionGraph is a legal graph under the schema rev holding each fact at every position that stores it. The
// (many) association holds an edge and an unresolved record of one source.
func revisionGraph(t *testing.T, s schema.Schema) graph.Snapshot {
	t.Helper()
	ctx := t.Context()
	v := instance.NewValidator(s)
	g := graph.New(s)
	add := func(typeName string, props map[string]any, wantOK bool) {
		vi, err := v.ValidateOne(ctx, typeName, instance.RawInstance{Properties: props})
		require.NoError(t, err, typeName)
		require.Equal(t, wantOK, g.Add(ctx, vi) == nil, typeName)
	}
	add("Audit", map[string]any{"id": "a1"}, true)
	add("Company", map[string]any{"id": "c1", "code": "k1", "region": "eu"}, true)
	add("Office", map[string]any{"id": "o1"}, true)
	add("Person", map[string]any{
		"id": "p1", "nickname": "x",
		"works_at": map[string]any{"_target_id": "c1", "since": 2020},
		"mentors":  []any{map[string]any{"_target_id": "p2"}, map[string]any{"_target_id": "p9"}},
		"badges":   []any{map[string]any{"code": "b1"}},
	}, true)
	add("Person", map[string]any{
		"id": "p2", "nickname": "y",
		"works_at": map[string]any{"_target_id": "c9", "since": 2021},
	}, true)
	add("Person", map[string]any{"id": "p1", "nickname": "z"}, false)
	snap := g.Snapshot()
	require.Len(t, slices.Collect(snap.Edges()), 2)
	require.Len(t, slices.Collect(snap.Unresolved()), 2)
	require.Len(t, slices.Collect(snap.Duplicates()), 1)
	return snap
}

var schemaHashField = regexp.MustCompile(`"schema_hash":"[^"]*"`)

// The header names s's hash and the integrity hash is not checked, so a refusal comes from the document's
// contents.
func loadClaimingSchema(t *testing.T, s schema.Schema, snap graph.Snapshot) diagnostic.Result {
	t.Helper()
	data := mustMarshal(t, snap)
	require.Len(t, schemaHashField.FindAllIndex(data, -1), 1)
	data = schemaHashField.ReplaceAll(data, fmt.Appendf(nil, `"schema_hash":%q`, schema.StructuralHash(s)))
	_, res := loadIssues(t, data, s, snapshot.WithIntegrityCheck(false))
	require.False(t, res.HasCode(snapshot.E_SNAPSHOT_INCOMPATIBLE_SCHEMA), "Load refused the header, not the contents: %s", res)
	require.False(t, res.HasCode(snapshot.E_SNAPSHOT_INTEGRITY_MISMATCH), "Load refused the header, not the contents: %s", res)
	return res
}

// rule is a refusal by its code and a phrase of its message.
type rule struct {
	code   diagnostic.Code
	phrase string
}

// wantRules lists what each moved fact must draw from snapshot.Unmarshal.
func wantRules(r revision) []rule {
	var want []rule
	// An undeclared types-table row stops the decoder before the body, so the body's rules are judged only
	// where every row resolves.
	load := func(code diagnostic.Code, phrase string) {
		if r.audit == 0 {
			want = append(want, rule{code, phrase})
		}
	}
	switch r.key {
	case 1:
		load(snapshot.E_SNAPSHOT_MALFORMED, `component 0 disagrees with property "code"`)
	case 2:
		load(snapshot.E_SNAPSHOT_MALFORMED, "has 1 components; the type declares 2")
	case 3:
		load(snapshot.E_SNAPSHOT_MALFORMED, `key property "vat": it is absent or null`)
	}
	if r.key == 2 && r.works == 0 {
		load(snapshot.E_SNAPSHOT_MALFORMED, "carries a 1-part target key; the target declares 2")
	}
	switch r.badges {
	case 1:
		load(snapshot.E_SNAPSHOT_TYPE_MISMATCH, "which the composition declares as")
	case 2:
		load(snapshot.E_SNAPSHOT_INVALID_COMPOSED, "which the type does not declare as a composition")
	}
	if r.nickname == 1 {
		load(snapshot.E_SNAPSHOT_MALFORMED, `holds property "nickname", which its type does not declare`)
	}
	if r.since == 1 && r.works != 1 {
		load(snapshot.E_SNAPSHOT_MALFORMED, `holds edge property "since", which the association does not declare`)
	}
	switch r.works {
	case 1:
		load(snapshot.E_GRAPH_UNKNOWN_RELATION, `under "WORKS_AT", which the type does not declare as an association`)
	case 2:
		load(snapshot.E_SNAPSHOT_TYPE_MISMATCH, "which the association declares as")
	}
	if r.mentors == 1 {
		load(graph.E_GRAPH_CARDINALITY, `(one) association "MENTORS"`)
	}
	return want
}

func TestStructuralFacts_AnUndeclaredPropertyIsNamedInTheDetails(t *testing.T) {
	t.Parallel()
	base := loadRevisionSchema(t, schemaText("rev"))
	r := revision{nickname: 1, since: 1}
	target := loadRevisionSchema(t, r.source())
	res := loadClaimingSchema(t, target, revisionGraph(t, base))
	person := diagnostic.Detail{Key: diagnostic.DetailKeyType, Value: target.Name() + "#Person"}
	for phrase, want := range map[string][]diagnostic.Detail{
		`holds property "nickname"`:   {person, {Key: diagnostic.DetailKeyProperty, Value: "nickname"}},
		`holds edge property "since"`: {person, {Key: diagnostic.DetailKeyRelation, Value: "WORKS_AT"}, {Key: diagnostic.DetailKeyProperty, Value: "since"}},
	} {
		seen := false
		for issue := range res.Issues() {
			if strings.Contains(issue.Message(), phrase) {
				seen = true
				assert.Equal(t, want, issue.Details(), phrase)
			}
		}
		assert.True(t, seen, "no issue says %s: %s", phrase, res)
	}
}

func TestStructuralFacts_TheReaderJudgesEveryRevision(t *testing.T) {
	t.Parallel()
	// Each revision is read on one goroutine, and the detector multiplies each load.
	raceskip.Skip(t)
	base := loadRevisionSchema(t, schemaText("rev"))
	snap := revisionGraph(t, base)
	var accepted, refused int
	for _, r := range revisions() {
		if r.legal() {
			accepted++
		} else {
			refused++
		}
		t.Run(r.String(), func(t *testing.T) {
			t.Parallel()
			res := loadClaimingSchema(t, loadRevisionSchema(t, r.source()), snap)
			assert.Equal(t, r.legal(), diagnostictest.Err(res) == nil, "%s", res)
			for _, w := range wantRules(r) {
				assert.True(t, drew(res, w.code, w.phrase), "no %s naming %q: %s", w.code, w.phrase, res)
			}
		})
	}
	t.Logf("%d legal revisions, %d illegal", accepted, refused)
}

// sbUnderCount names why a document holding a break of a and one of b draws fewer issues than the two draw
// apart.
type sbUnderCount struct {
	cause string
	a, b  []string
}

var sbUnderCounts = []sbUnderCount{
	{
		cause: "One schema change fixes every position that names a type, so a type that cannot hold a root is one break.",
		a:     []string{"group of a part type", "root of a part type"},
		b:     []string{"duplicate of a part type"},
	},
	{
		cause: "A refused stored key is that one break, so a record's key is not compared with it.",
		a:     []string{"duplicate instance whose key disagrees with its property"},
		b:     []string{"duplicate stating another key than its instance"},
	},
	{
		cause: "A root whose key a check refused holds no (one) count and no record fact.",
		a: []string{
			"stored key component not a scalar",
			"stored key disagrees with its property",
			"stored key of another arity",
		},
		b: []string{
			"absent record beside an edge under a (one) association",
			"absent record beside two edges under a (one) association",
			"absent record twice beside an edge under a (one) association",
			"absent record twice beside two edges under a (one) association",
			"absent record under an optional (one) association beside two edges",
			"edge to a refused root's stated address beside an accepted one under a (one) association",
			"empty record under a (one) association beside an edge and a target_missing record",
			"record outside its bounds beside an edge under a (one) association",
			"record with no source row at one key, beside another root holding nothing under its association",
			"refused absent record beside an absent record and two edges under a (one) association",
			"target_missing record naming a root",
			"two edges under a (one) association",
		},
	},
	{
		cause: "No check judges the records at an address two roots stand at.",
		a: []string{
			"absent record twice under a (one) association",
			"empty record twice under a (many) association",
			"record with no source row under one association, beside a root holding nothing under another",
			"root with no record under a required association",
			"two records outside their bounds under a (one) association",
		},
		b: []string{
			"two roots at one address, the second holding an edge the first has an absent record for",
		},
	},
	{
		cause: "One association reports each record fact and its (one) count once, and the two rows edit its records.",
		a: []string{
			"record with no source row at one key, beside another root holding nothing under its association",
		},
		b: []string{
			"absent record beside an edge under a (one) association",
			"absent record twice beside an edge under a (one) association",
			"empty record under a (one) association beside an edge and a target_missing record",
			"record outside its bounds beside an edge under a (one) association",
			"record with an undocumented reason beside an edge under a (one) association",
			"target_missing record naming a root beside an edge under a required (one) association",
		},
	},
	{
		cause: "One association reports each record fact and its (one) count once, and the two rows edit its records.",
		a: []string{
			"absent record beside an edge under a (one) association",
		},
		b: []string{
			"absent record beside two edges under a (one) association",
			"absent record twice beside an edge under a (one) association",
			"absent record twice beside two edges under a (one) association",
			"refused absent record beside an absent record and two edges under a (one) association",
		},
	},
	{
		cause: "One association reports each record fact and its (one) count once, and the two rows edit its records.",
		a: []string{
			"record outside its bounds beside an edge under a (one) association",
		},
		b: []string{
			"absent record beside two edges under a (one) association",
			"absent record twice beside two edges under a (one) association",
			"edge to a refused root's stated address beside an accepted one under a (one) association",
			"empty record under a (one) association beside an edge and a target_missing record",
			"refused absent record beside an absent record and two edges under a (one) association",
		},
	},
	{
		cause: "One association reports each record fact and its (one) count once, and the two rows edit its records.",
		a: []string{
			"absent record twice beside an edge under a (one) association",
		},
		b: []string{
			"absent record beside two edges under a (one) association",
			"absent record twice beside two edges under a (one) association",
			"refused absent record beside an absent record and two edges under a (one) association",
		},
	},
	{
		cause: "One association reports each record fact and its (one) count once, and the two rows edit its records.",
		a: []string{
			"empty record under a (one) association beside an edge and a target_missing record",
		},
		b: []string{
			"absent record twice beside two edges under a (one) association",
			"edge to a refused root's stated address beside an accepted one under a (one) association",
			"refused absent record beside an absent record and two edges under a (one) association",
		},
	},
	{
		cause: "One association reports each record fact and its (one) count once, and the two rows edit its records.",
		a: []string{
			"absent record beside two edges under a (one) association",
		},
		b: []string{
			"empty record under a (one) association beside an edge and a target_missing record",
		},
	},
	{
		cause: "One association reports each record fact and its (one) count once, and the two rows edit its records.",
		a: []string{
			"target_missing record naming a root beside an edge under a required (one) association",
		},
		b: []string{
			"edge to a refused root's stated address beside an accepted one under a (one) association",
		},
	},
	{
		cause: "An edge a check refused is no (one) count and no record beside another.",
		a: []string{
			"edge target row out of range under a required association",
		},
		b: []string{
			"absent record beside an edge under a (one) association",
			"empty record under a (one) association beside an edge and a target_missing record",
			"record outside its bounds beside an edge under a (one) association",
		},
	},
	{
		cause: "A duplicate record a check refused resolves no conflict.",
		a: []string{
			"duplicate stating a parent type",
			"duplicate stating a parent key",
			"duplicate stating a relation",
		},
		b: []string{
			"duplicate whose conflict is another root",
			"duplicate whose conflict is no root",
			"duplicate whose conflict key is empty",
			"duplicate whose conflict key has another arity",
		},
	},
	{
		cause: "A record states a parent once, whichever of its fields say so.",
		a: []string{
			"duplicate stating a parent key",
		},
		b: []string{
			"duplicate stating a relation",
		},
	},
	{
		cause: "A record states a parent once, whichever of its fields say so.",
		a: []string{
			"duplicate stating a parent type",
		},
		b: []string{
			"duplicate stating a parent key",
			"duplicate stating a relation",
		},
	},
	{
		cause: "A duplicate record a check refused resolves no conflict.",
		a: []string{
			"duplicate with no row",
		},
		b: []string{
			"duplicate instance stating another row",
			"duplicate instance whose key disagrees with its property",
			"duplicate instance with an undeclared property",
			"duplicate whose conflict is another root",
		},
	},
	{
		cause: "The two rows edit one child, so the siblings no longer share a key.",
		a: []string{
			"(many) sibling whose key is its neighbour's and not its property's",
			"composed child of another type",
			"composed child with no row",
		},
		b: []string{
			"two (many) siblings at the key of one whose key is not its property's",
		},
	},
	{
		cause: "The two rows state one member of one object, which is one break.",
		a: []string{
			"edge under an undeclared relation",
		},
		b: []string{
			"refused edge whose target is no root",
		},
	},
}

func (u sbUnderCount) names(a, b string) bool {
	return slices.Contains(u.a, a) && slices.Contains(u.b, b) || slices.Contains(u.a, b) && slices.Contains(u.b, a)
}

func sbUnderCause(a, b string) (string, bool) {
	for _, u := range sbUnderCounts {
		if u.names(a, b) {
			return u.cause, true
		}
	}
	return "", false
}

// sbJudged counts the failures of a read beside the required record's warning, which each record draws alone
// under revalidation.
func sbJudged(res diagnostic.Result) int {
	n := 0
	for issue := range res.Issues() {
		if (issue.Severity() == diagnostic.Fatal || issue.Severity() == diagnostic.Error) && issue.Code() != snapshot.W_SNAPSHOT_UNRESOLVED_REQUIRED {
			n++
		}
	}
	return n
}

// sbApply applies each list of edits, and reports false where an edit no longer matches once: the two rows
// then write to one place.
func sbApply(doc string, edits ...[][2]string) (string, bool) {
	for _, list := range edits {
		for _, e := range list {
			if strings.Count(doc, e[0]) != 1 {
				return "", false
			}
			doc = strings.Replace(doc, e[0], e[1], 1)
		}
	}
	return doc, true
}

func sbRevalidated(row sbRow) int {
	n := 0
	for _, w := range row.want {
		if w.onlyReval {
			n++
		}
	}
	return n
}

// The pair draws the sum, or less for a cause [sbUnderCounts] names or where a refused root is not
// revalidated. The table is exact: every pair it names draws less.
func TestRead_TwoBreaksDrawTheIssuesOfEach(t *testing.T) {
	t.Parallel()
	// The race detector multiplies the cost of each Verify.
	raceskip.Skip(t)
	s, doc := singleBreakDoc(t)
	rows := sbRows()
	verify := func(mode sbMode, text string) int {
		return sbJudged(verifyIssues(t, rehashDocument(t, text), s, mode.opts...))
	}
	apart := make([]int, len(rows))
	var plain map[[2]int]int
	for _, mode := range sbModes() {
		for i, row := range rows {
			text, ok := sbApply(doc, row.edits)
			require.True(t, ok, "row %q does not apply", row.name)
			apart[i] = verify(mode, text)
		}
		pairs := make(map[[2]int]int)
		for i, a := range rows {
			for j := i + 1; j < len(rows); j++ {
				b := rows[j]
				text, ok := sbApply(doc, a.edits, b.edits)
				if !ok {
					continue
				}
				n := verify(mode, text)
				pairs[[2]int{i, j}] = n
				sum := apart[i] + apart[j]
				cause, named := sbUnderCause(a.name, b.name)
				switch {
				case n > sum:
					t.Errorf("%s: %q and %q draw %d issues, more than their %d apart", mode.name, a.name, b.name, n, sum)
				case n < sum && !named && !sbLostToRevalidation(mode, plain[[2]int{i, j}], n, sbRevalidated(a)+sbRevalidated(b)):
					t.Errorf("%s: %q and %q draw %d issues of their %d apart, for no named cause", mode.name, a.name, b.name, n, sum)
				case n == sum && named && !mode.reval:
					t.Errorf("%s: %q and %q draw all %d issues, and the table names %q", mode.name, a.name, b.name, n, cause)
				}
			}
		}
		if !mode.reval {
			plain = pairs
		}
	}
}

// sbLostToRevalidation reports whether a pair's count holds every issue its plain read draws and at most
// revalued findings beside them.
func sbLostToRevalidation(mode sbMode, plain, n, revalued int) bool {
	return mode.reval && revalued > 0 && n >= plain && n <= plain+revalued
}

// It leaves two records the validator reads as one, whichever the document writes first. A lone one is read
// as the data it is.
func TestRead_ADanglingEdgeBesideAnotherRecordStopsRevalidation(t *testing.T) {
	t.Parallel()
	const (
		sound    = `{"target_type":1,"target_key":["c1"],"properties":{"since":99999}}`
		dangling = `{"target_type":1,"target_key":["c7"],"properties":{"since":1999}}`
		other    = `{"target_type":1,"target_key":["c8"],"properties":{"since":99999}}`
	)
	s, doc := singleBreakDoc(t)
	for _, c := range []struct {
		name   string
		edges  string
		record string
		want   []diagnostic.Code
	}{
		{"the sound edge first", sound + `,` + dangling, "", []diagnostic.Code{snapshot.E_SNAPSHOT_DANGLING_REFERENCE}},
		{"the sound edge last", dangling + `,` + sound, "", []diagnostic.Code{snapshot.E_SNAPSHOT_DANGLING_REFERENCE}},
		{"two edges that name no root", dangling + `,` + other, "", []diagnostic.Code{snapshot.E_SNAPSHOT_DANGLING_REFERENCE, snapshot.E_SNAPSHOT_DANGLING_REFERENCE}},
		{"one edge that names no root beside a record", dangling, sbLost("p1", "EMPLOYER", 1, `["c9"]`, `{"since":99999}`), []diagnostic.Code{snapshot.E_SNAPSHOT_DANGLING_REFERENCE, snapshot.W_SNAPSHOT_UNRESOLVED_REQUIRED}},
		{"one edge that names no root", other, "", []diagnostic.Code{snapshot.E_SNAPSHOT_DANGLING_REFERENCE, instance.E_CONSTRAINT_FAIL}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			edited := editOnce(t, doc, sbEmployer, `"EMPLOYER":[`+c.edges+`]`)
			if c.record != "" {
				edited = editOnce(t, edited, sbUnresolved, sbUnresolved+c.record+`,`)
			}
			res := verifyIssues(t, rehashDocument(t, edited), s, snapshot.WithRevalidation(diagnostic.Error), snapshot.WithIssueLimit(0))
			// The document's two required records at p2 draw their warning at this severity.
			assert.Equal(t, len(c.want), failureCount(res)-2, "%s", res)
			for _, code := range c.want {
				assert.True(t, res.HasCode(code), "no %s: %s", code, res)
			}
		})
	}
}

func TestLoad_KeepsARootTheEntrySchemaCannotNameApartFromItsNamesake(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, deep, entryBeacon, deepBeacon := unnameableFixture(t)
	g := graph.New(s)
	for _, valid := range []instance.ValidInstance{
		schematest.Valid(t, s, "Beacon", map[string]any{"id": "d1", "label": "lamp"}),
		schematest.Valid(t, deep, "Beacon", map[string]any{"id": "d1", "power": float64(2)}),
	} {
		require.NoError(t, g.Add(ctx, valid))
	}
	data := mustMarshal(t, g.Snapshot())
	for name, opts := range map[string][]snapshot.Option{
		"plain":                   nil,
		"revalidation at Warning": {snapshot.WithRevalidation(diagnostic.Warning)},
		"revalidation at Error":   {snapshot.WithRevalidation(diagnostic.Error)},
	} {
		snap, res := loadIssues(t, data, s, opts...)
		if !assert.Zero(t, res.Len(), "%s: %s", name, res) {
			continue
		}
		for _, id := range []schema.TypeID{entryBeacon, deepBeacon} {
			assert.Len(t, slices.Collect(snap.InstancesOf(id)), 1, "%s %s", name, id)
		}
	}
	assert.Zero(t, verifyIssues(t, data, s, snapshot.WithRevalidation(diagnostic.Error)).Len())
}

func TestLoad_KeepsAnEmptyGroupOfATypeTheEntrySchemaCannotName(t *testing.T) {
	t.Parallel()
	s, _, _, deepBeacon := unnameableFixture(t)
	doc := snappartstest.Document(t, s, snapparts.Parts{Types: []schema.TypeID{deepBeacon}})
	snap, res := loadIssues(t, doc, s)
	require.Zero(t, res.Len())
	assert.Equal(t, []schema.TypeID{deepBeacon}, snap.Types())
}

func TestLoad_ADuplicateKeepsItsConflictThroughTwoGenerations(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "test_comp")
	first := mustMarshal(t, duplicateOfAComposingRoot(t))
	loaded, err := snapshot.Unmarshal(t.Context(), first, s)
	require.NoError(t, err)
	second := mustMarshal(t, loaded)
	assert.Equal(t, string(first), string(second))
	again, err := snapshot.Unmarshal(t.Context(), second, s)
	require.NoError(t, err)
	duplicates := slices.Collect(again.Duplicates())
	require.Len(t, duplicates, 1)
	conflict := duplicates[0].Conflict()
	require.False(t, conflict.IsZero())
	assert.Equal(t, mustTypeID(t, s, "Parent"), conflict.TypeID())
	assert.Equal(t, `["p1"]`, conflict.PrimaryKey().String())
}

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

func TestRoundTrip_ResolvedEdgeToImportedTypeTarget(t *testing.T) {
	t.Parallel()
	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
			"entry.yammm": []byte(crossSchemaEdgeEntry),
			"base.yammm":  []byte(crossSchemaEdgeBase),
		}, "entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."), schema.WithWarnings(warn))
	})
	require.NoError(t, diagnostictest.Err(result))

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
	data := mustMarshal(t, built)
	loaded, result := loadIssues(t, data, s)
	require.NoError(t, diagnostictest.Err(result))

	anchor, ok := loaded.InstanceByKey(anchorID, graph.FormatKey("a1"))
	require.True(t, ok, "anchor missing after round trip")
	edges := slices.Collect(loaded.EdgesFrom(anchor))
	require.Len(t, edges, 1)
	target := edges[0].Target()
	assert.Equal(t, basinID, target.TypeID())
	assert.Equal(t, graph.FormatKey("b1"), target.PrimaryKey().String())
}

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
	ctx := t.Context()
	s, loadErr := schema.LoadString(t.Context(), parallelEdgeSchema, "parallel.yammm")
	require.NoError(t, loadErr)
	typ, ok := s.Type("Node")
	require.True(t, ok, "Node missing")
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
	require.Len(t, slices.Collect(built.Edges()), len(edges))

	first := mustMarshal(t, built)
	for i := range 16 {
		loaded, readErr := snapshot.Unmarshal(ctx, first, s)
		require.NoError(t, readErr)
		again := mustMarshal(t, loaded)
		require.Equal(t, string(first), string(again), "read %d", i)
	}
}
