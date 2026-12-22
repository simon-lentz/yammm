package graph_test

import (
	"context"
	"fmt"
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot/snapshottest"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// addMethods are the methods that take an instance, by the name their panics and messages carry.
var addMethods = map[string]func(*graph.Graph, context.Context, instance.ValidInstance) error{
	"graph.Add": (*graph.Graph).Add,
	"graph.AddOrMerge": func(g *graph.Graph, ctx context.Context, inst instance.ValidInstance) error {
		_, err := g.AddOrMerge(ctx, inst)
		return err
	},
}

func TestNew_AZeroSchemaPanics(t *testing.T) {
	t.Parallel()
	assert.PanicsWithValue(t, "graph.New: zero Schema", func() { graph.New(schema.Schema{}) })
}

// A type's handle belongs to one load, so the same text loaded twice is two loads. A cancelled context hides
// no programmer error.
func TestGraph_PanicsOnAProgrammerError(t *testing.T) {
	t.Parallel()
	const anotherLoad = ": instance was validated under another schema load, or its type is outside this schema's import closure"
	entry, base, _ := loadClosure(t)
	s := loadSchema(t, "people")
	valid := schematest.Valid(t, s, "Company", object{"id": "c"})
	load := func(text, name string) schema.Schema {
		return yammmtest.Must(schema.LoadString(t.Context(), text, name))
	}
	peopleText := string(yammmtest.Must(schemaFiles.ReadFile("testdata/schemas/people.yammm")))
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()

	for name, add := range addMethods {
		for _, ctx := range []context.Context{t.Context(), cancelled} {
			for call, tt := range map[string]struct {
				over schema.Schema
				inst instance.ValidInstance
				want string
			}{
				"a zero instance":               {s, instance.ValidInstance{}, ": zero ValidInstance"},
				"the same text loaded again":    {s, schematest.Valid(t, loadSchema(t, "people"), "Company", object{"id": "c"}), anotherLoad},
				"another text at the same path": {s, schematest.Valid(t, load("schema \"people\"\n\ntype Company {\n\tid String primary\n}\n", "people.yammm"), "Company", object{"id": "c"}), anotherLoad},
				"the same text at another path": {s, schematest.Valid(t, load(peopleText, "elsewhere.yammm"), "Company", object{"id": "c"}), anotherLoad},
				"the importing schema's type":   {base, schematest.Valid(t, entry, "Beacon", object{"id": "e"}), anotherLoad},
			} {
				g := graph.New(tt.over)
				assert.PanicsWithValue(t, name+tt.want, func() { _ = add(g, ctx, tt.inst) }, call)
				assert.Empty(t, instancesOf(g.Snapshot()), "%s: %s", name, call)
			}
		}
		assert.PanicsWithValue(t, name+": nil *Graph receiver", func() { _ = add(nil, t.Context(), valid) })
		assert.PanicsWithValue(t, name+": nil context", func() { _ = add(graph.New(s), nil, valid) })
	}
	var none *graph.Graph
	assert.PanicsWithValue(t, "graph.Check: nil *Graph receiver", func() { _ = none.Check(t.Context()) })
	assert.PanicsWithValue(t, "graph.Check: nil context", func() { _ = graph.New(s).Check(nil) }) //nolint:staticcheck // a nil context is the case
	assert.True(t, none.Snapshot().IsZero())
}

func TestGraph_ACancelledCallReportsTheCancellationAlone(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "people")
	inst := schematest.Valid(t, s, "Person", object{"id": "p"})
	calls := map[string]func(*graph.Graph, context.Context) error{"graph.Check": (*graph.Graph).Check}
	for name, add := range addMethods {
		calls[name] = func(g *graph.Graph, ctx context.Context) error { return add(g, ctx, inst) }
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	for name, call := range calls {
		g := graph.New(s)
		issue := onlyIssue(t, call(g, cancelled), diagnostic.E_CONTEXT_CANCELLED)
		assert.Equal(t, diagnostic.Fatal, issue.Severity(), name)
		assert.Equal(t, name+" cancelled: context canceled", issue.Message())
		assert.Empty(t, instancesOf(g.Snapshot()), name)
		yammmtest.AssertCancelledCallsUnwrap(t, func(ctx context.Context) error { return call(graph.New(s), ctx) })
	}
}

// A load holds one handle per type, however many imports reach it.
func TestAdd_TakesAnInstanceOfAnyMemberOfOneLoad(t *testing.T) {
	t.Parallel()
	a, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"a.yammm": []byte(`schema "a"

import "b" as b
import "c" as c

type Top {
	id String primary
	*-> SUB (many) c.Part
}
`),
		"b.yammm": []byte(`schema "b"

import "d" as d

type Mid {
	id String primary
	*-> DEEP (many) d.Leaf
}
`),
		"c.yammm": []byte(`schema "c"

import "d" as d

part type Part {
	id String primary
	*-> DEEP (_:many) d.Leaf
}
`),
		"d.yammm": []byte(`schema "d"

part type Leaf {
	id String primary
}

type Root {
	id String primary
}
`),
	}, "a.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	require.NoError(t, err)
	imported := func(s schema.Schema, alias string) schema.Schema {
		imp, ok := s.ImportByAlias(alias)
		require.True(t, ok, alias)
		return imp.Schema()
	}
	b := imported(a, "b")
	d := imported(b, "d")
	leaves := []any{object{"id": "l"}}
	for _, tt := range []struct {
		name, typeName  string
		validated, over schema.Schema
		props           object
		want            string
	}{
		{"a child two imports reach", "Top", a, a, object{"id": "x", "sub": []any{object{"id": "p", "deep": leaves}}}, `Top["x"]`},
		{"the entry's validator", "b.Mid", a, a, object{"id": "x", "deep": leaves}, `b.Mid["x"]`},
		{"a member's validator", "Mid", b, a, object{"id": "x", "deep": leaves}, `b.Mid["x"]`},
		{"the entry's validator and a member's graph", "b.Mid", a, b, object{"id": "x", "deep": leaves}, `Mid["x"]`},
		{"a root only other members import", "Root", d, a, object{"id": "x"}, `d#Root["x"]`},
	} {
		g := graph.New(tt.over)
		mustAdd(t, g, schematest.Valid(t, tt.validated, tt.typeName, tt.props))
		assert.Equal(t, []string{tt.want}, instancesOf(g.Snapshot()), tt.name)
	}
}

// Two Beacons hold one key, and the entry schema can name one of them.
func TestAdd_KeepsRootsOfOneNameApart(t *testing.T) {
	t.Parallel()
	entry, base, deep := loadClosure(t)
	near := schematest.Valid(t, entry, "Beacon", object{"id": "k"})
	basin := schematest.Valid(t, base, "Basin", object{"id": "b"})
	for name, far := range map[string]instance.ValidInstance{
		"base's validator": schematest.Valid(t, base, "deep.Beacon", object{"id": "k"}),
		"deep's validator": schematest.Valid(t, deep, "Beacon", object{"id": "k"}),
	} {
		g := graph.New(entry)
		mustAdd(t, g, near, far, basin)
		for _, snap := range []graph.Snapshot{g.Snapshot(), graph.NewFromSnapshot(g.Snapshot()).Snapshot()} {
			assert.Equal(t, []string{`geo.Basin["b"]`, `deep#Beacon["k"]`, `Beacon["k"]`}, instancesOf(snap), name)
			for id, want := range map[schema.TypeID]string{
				mustTypeID(t, entry, "Beacon"): `Beacon["k"]`,
				mustTypeID(t, deep, "Beacon"):  `deep#Beacon["k"]`,
			} {
				inst, ok := snap.InstanceByKey(id, `["k"]`)
				require.True(t, ok, "%s: %s", name, id)
				assert.Equal(t, want, place(inst), name)
			}
			_, ok := snap.InstanceByKey(mustTypeID(t, base, "Basin"), `["k"]`)
			assert.False(t, ok, name)
		}
		for want, again := range map[string]instance.ValidInstance{"Beacon": near, "deep#Beacon": far, "geo.Basin": basin} {
			issue := onlyIssue(t, g.Add(t.Context(), again), graph.E_DUPLICATE_PK)
			assert.Equal(t, want, detailsOf(t, issue)[diagnostic.DetailKeyType], name)
		}
	}
}

// U+FFFD is a character.
func TestAdd_FilesEachStringKeyApart(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "runs")
	tag := mustTypeID(t, s, "Tag")
	g := graph.New(s)
	keys := []string{
		"hello world", "with\"quote", "with'single", "with[bracket]", "path/to/thing", "email@example.com", "special!@#$%",
		"unicode-κόσμος", "tab\there", "", "  leading-space", "trailing-space  ", "a" + string(utf8.RuneError) + "b",
		"日本語", "한국어", "中文", "العربية", "עברית", "Ελληνικά", "Кириллица", "🎉🚀🌍", "مرحبا-世界-Hello",
	}
	for _, key := range keys {
		addValid(t, g, s, "Tag", object{"name": key})
	}
	snap := g.Snapshot()
	assert.Len(t, instancesOf(snap), len(keys))
	for _, key := range keys {
		inst, ok := snap.InstanceByKey(tag, graph.FormatKey(key))
		require.True(t, ok, "%q", key)
		assert.Equal(t, object{"name": key}, inst.Properties().Clone())
		components, err := graph.ParseKey(inst.PrimaryKey().String())
		require.NoError(t, err, "%q", key)
		assert.Equal(t, []any{key}, components)
	}
}

func TestAdd_FilesEachCompositeKeyApart(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), "schema \"records\"\n\ntype Record {\n\tregion String primary\n\tat Timestamp primary\n\tvalue String\n}\n", "records.yammm")
	require.NoError(t, err)
	record := mustTypeID(t, s, "Record")
	g := graph.New(s)
	regions, instants := []string{"us-east", "us-west", "eu-west"}, []string{"2020-01-02T03:04:05+00:00", "2020-01-02T03:04:06+00:00"}
	for _, region := range regions {
		for _, at := range instants {
			addValid(t, g, s, "Record", object{"region": region, "at": at, "value": region + at})
		}
	}
	snap := g.Snapshot()
	assert.Len(t, instancesOf(snap), len(regions)*len(instants))
	for _, region := range regions {
		for _, at := range instants {
			inst, ok := snap.InstanceByKey(record, graph.FormatKey(region, at))
			require.True(t, ok, "%s %s", region, at)
			value, _ := inst.Property("value")
			assert.Equal(t, region+at, value.Any())
		}
	}
	for _, miss := range []string{graph.FormatKey("us-east"), graph.FormatKey("us-east", "not a time"), graph.FormatKey("us-east", instants[0], "more")} {
		_, ok := snap.InstanceByKey(record, miss)
		assert.False(t, ok, miss)
	}
}

// A key's kind decides which spellings name one value.
func TestAdd_FilesOneValueUnderOneKeyInEverySpelling(t *testing.T) {
	t.Parallel()
	noon := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	half := noon.Add(500 * time.Millisecond)
	for _, tt := range []struct {
		kind, want string
		spellings  []any
		other      any
	}{
		{"UUID", lowerUUID, []any{
			uuid.MustParse(lowerUUID), lowerUUID, upperUUID, "{" + lowerUUID + "}", "urn:uuid:" + lowerUUID, strings.ReplaceAll(lowerUUID, "-", ""),
		}, "f" + lowerUUID[1:]},
		{"Timestamp", "2026-08-19T12:00:00Z", []any{noon, "2026-08-19T12:00:00Z", "2026-08-19T12:00:00+00:00", "2026-08-19T12:00:00.000Z"}, "2026-08-19T12:00:00.500Z"},
		{"Timestamp", "2026-08-19T12:00:00.5Z", []any{half, "2026-08-19T12:00:00.500Z", "2026-08-19T12:00:00.5Z"}, noon},
		{"Date", "2026-08-19", []any{noon, "2026-08-19"}, "2026-08-20"},
	} {
		s, err := schema.LoadString(t.Context(), "schema \"identity\"\n\ntype Item {\n\tid "+tt.kind+" primary\n}\n", "identity.yammm")
		require.NoError(t, err)
		g := graph.New(s)
		addValid(t, g, s, "Item", object{"id": tt.spellings[0]}, object{"id": tt.other})
		for _, spelling := range tt.spellings[1:] {
			require.ErrorIs(t, g.Add(t.Context(), schematest.Valid(t, s, "Item", object{"id": spelling})), graph.E_DUPLICATE_PK, "%s %v", tt.kind, spelling)
		}
		snap := g.Snapshot()
		assert.Len(t, instancesOf(snap), 2, tt.kind)
		assert.Contains(t, instancesOf(snap), "Item"+graph.FormatKey(tt.want))
		assert.Len(t, duplicatesOf(snap), len(tt.spellings)-1, tt.kind)
	}
}

// A refused root's record holds the stored key and property, and none of its children.
func TestAdd_RefusesADuplicateRoot(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "runs")
	g := graph.New(s)
	mustAdd(t, g, validAt(t, s, "Run", rowAt(3), object{"at": canonInstant}))
	issue := onlyIssue(t, g.Add(t.Context(), validAt(t, s, "Run", rowAt(4), object{"at": rawInstant, "steps": []any{object{"at": rawInstant}}})), graph.E_DUPLICATE_PK)
	assertPlacedAt(t, issue, rowAt(4))
	assert.Equal(t, "Run", detailsOf(t, issue)[diagnostic.DetailKeyType])
	assert.Equal(t, graph.FormatKey(canonInstant), detailsOf(t, issue)[diagnostic.DetailKeyPK])

	snap := g.Snapshot()
	require.Equal(t, []string{"Run" + graph.FormatKey(canonInstant) + " of Run" + graph.FormatKey(canonInstant)}, duplicatesOf(snap))
	dup := slices.Collect(snap.Duplicates())[0]
	held := slices.Collect(snap.Instances())[0]
	assert.True(t, dup.Conflict() == held, "the conflict is not the held root's record") //nolint:testifylint // a handle's identity is the claim
	assert.Equal(t, object{"at": canonInstant}, dup.Instance().Properties().Clone())
	assert.Equal(t, rowAt(4), dup.Instance().Provenance())
	assert.Equal(t, rowAt(3), dup.Conflict().Provenance())
	assert.True(t, dup.Instance().Validated())
	assert.Empty(t, dup.Instance().ComposedRelations())

	// A call reports its own issues alone.
	assert.NoError(t, g.Add(t.Context(), schematest.Valid(t, s, "Tag", object{"name": "t"})))
}

func TestAdd_RelatesADuplicateToTheHeldRootsPlace(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "people")
	spanless := instance.NewProvenance("people.json", path.Root.Key("Person").Index(3), location.Span{})
	for name, tt := range map[string]struct {
		held instance.Provenance
		want []diagnostic.RelatedInfo
	}{
		"a span":        {rowAt(3), []diagnostic.RelatedInfo{{Span: rowAt(3).Span(), SourceName: "people.json", Path: "$.Person[3]", Message: "first declared here"}}},
		"no span":       {spanless, []diagnostic.RelatedInfo{{SourceName: "people.json", Path: "$.Person[3]", Message: "first declared here"}}},
		"no provenance": {instance.Provenance{}, nil},
	} {
		g := graph.New(s)
		mustAdd(t, g, validAt(t, s, "Company", tt.held, object{"id": "c"}))
		issue := onlyIssue(t, g.Add(t.Context(), validAt(t, s, "Company", rowAt(4), object{"id": "c"})), graph.E_DUPLICATE_PK)
		assert.Equal(t, tt.want, issue.Related(), name)
	}
}

// A validator refuses a part type at a root, so the one route to Add is a child read out of
// [instance.ValidInstance.Composed].
func TestAdd_RefusesAComposedChildAsARoot(t *testing.T) {
	t.Parallel()
	entry, base, _ := loadClosure(t)
	basin := validAt(t, base, "Basin", rowAt(1), object{"id": "b", "marks": []any{object{"note": "n"}}, "pieces": []any{object{"name": "s"}}})
	for relation, want := range map[string]struct {
		code     diagnostic.Code
		typeName string
	}{
		"MARKS":  {graph.E_GRAPH_MISSING_PK, "deep#Mark"},
		"PIECES": {graph.E_GRAPH_INVALID_COMPOSITION, "deep#Shard"},
	} {
		child := slices.Collect(basin.Composed(relation))[0]
		require.NotEqual(t, basin.Provenance().Path(), child.Provenance().Path(), relation)
		g := graph.New(entry)
		issue := onlyIssue(t, g.Add(t.Context(), child), want.code)
		assert.Equal(t, map[string]string{diagnostic.DetailKeyType: want.typeName}, detailsOf(t, issue))
		assertPlacedAt(t, issue, child.Provenance())
		assert.Empty(t, instancesOf(g.Snapshot()), relation)
	}
}

// A keyless child's position is its identity, so children keep the order the data gives them.
func TestAdd_KeepsEachComposedChildInItsPlace(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "composed")
	g := graph.New(s)
	order := func(id string, sections ...any) object {
		return object{
			"order_id": id, "customer": "c", "sections": sections,
			"invoice": []any{object{"invoice_id": "inv", "amount": "10"}},
			"stamp":   []any{object{"mark": "paid"}},
		}
	}
	section := func(id string, notes ...any) object {
		return object{"section_id": id, "heading": "h", "notes": notes}
	}
	addValid(
		t, g, s, "Order",
		order("o1", section("s3"), section("s1", object{"note_id": "n2", "body": "b2"}, object{"note_id": "n1", "body": "b1"}), section("s2")),
		order("o2", section("s1")),
		order("o3"),
	)
	addValid(t, g, s, "Run", object{"at": rawInstant, "steps": []any{
		object{"step_id": "s", "summary": []any{object{"label": "L", "marks": []any{object{"mark": "m2"}, object{"mark": "m1"}, object{"mark": "m2"}}}}},
	}})
	snap := g.Snapshot()
	require.Equal(t, []string{`Order["o1"]`, `Order["o2"]`, `Order["o3"]`, "Run" + graph.FormatKey(canonInstant)}, instancesOf(snap))
	roots := slices.Collect(snap.Instances())
	o1, o2, o3, run := roots[0], roots[1], roots[2], roots[3]

	assert.Equal(t, []string{`Section["s3"]`, `Section["s1"]`, `Section["s2"]`}, childrenOf(o1, "SECTIONS"))
	assert.Equal(t, []string{`Invoice["inv"]`}, childrenOf(o1, "INVOICE"))
	assert.Equal(t, []string{"Stamp[]"}, childrenOf(o1, "STAMP"))
	assert.Equal(t, 3, o1.ComposedCount("SECTIONS"))
	assert.Equal(t, 1, o1.ComposedCount("STAMP"))
	s1 := slices.Collect(o1.Composed("SECTIONS"))[1]
	assert.Equal(t, []string{`Note["n2"]`, `Note["n1"]`}, childrenOf(s1, "NOTES"))
	assert.Equal(t, object{"note_id": "n2", "body": "b2"}, slices.Collect(s1.Composed("NOTES"))[0].Properties().Clone())

	assert.Equal(t, []string{`Section["s1"]`}, childrenOf(o2, "SECTIONS"), "one key under two parents")
	assert.Zero(t, o3.ComposedCount("SECTIONS"), "an empty array")

	summary := slices.Collect(slices.Collect(run.Composed("STEPS"))[0].Composed("SUMMARY"))[0]
	var marks []any
	for child := range summary.Composed("MARKS") {
		marks = append(marks, child.Properties().Clone())
	}
	assert.Equal(t, []any{object{"mark": "m2"}, object{"mark": "m1"}, object{"mark": "m2"}}, marks, "two children that differ in nothing")
	snapshottest.AssertRoundTrip(t, snap)
}

func TestAdd_ResolvesAnAssociationWhicheverEndComesFirst(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "people")
	var persons []object
	for _, id := range []string{"alice", "bob", "carol"} {
		persons = append(persons, object{"id": id, "employer": object{"_target_id": "acme", "role": "Engineer", "since": 2020}})
	}
	edges := []string{
		`Person["alice"] EMPLOYER Company["acme"] map[role:Engineer since:2020]`,
		`Person["bob"] EMPLOYER Company["acme"] map[role:Engineer since:2020]`,
		`Person["carol"] EMPLOYER Company["acme"] map[role:Engineer since:2020]`,
	}
	wantProps := object{"role": "Engineer", "since": int64(2020)}

	forward := graph.New(s)
	addValid(t, forward, s, "Person", persons...)
	waiting := forward.Snapshot()
	assert.Empty(t, edgesOf(waiting))
	assert.Equal(t, []string{
		`Person["alice"] EMPLOYER Company["acme"] target_missing required map[role:Engineer since:2020]`,
		`Person["bob"] EMPLOYER Company["acme"] target_missing required map[role:Engineer since:2020]`,
		`Person["carol"] EMPLOYER Company["acme"] target_missing required map[role:Engineer since:2020]`,
	}, unresolvedOf(waiting))
	record := slices.Collect(waiting.Unresolved())[0]
	assert.Equal(t, graph.ReasonTargetMissing, record.Reason())
	assert.Equal(t, wantProps, record.Properties().Clone())
	role, ok := record.Property("role")
	assert.True(t, ok)
	assert.Equal(t, "Engineer", role.Any())
	addValid(t, forward, s, "Company", object{"id": "acme"})

	backward := graph.New(s)
	addValid(t, backward, s, "Company", object{"id": "acme"})
	assert.Empty(t, unresolvedOf(backward.Snapshot()))
	assert.Empty(t, edgesOf(backward.Snapshot()))
	addValid(t, backward, s, "Person", persons...)

	for name, snap := range map[string]graph.Snapshot{"the source first": forward.Snapshot(), "the target first": backward.Snapshot()} {
		assert.Equal(t, edges, edgesOf(snap), name)
		assert.Empty(t, unresolvedOf(snap), name)
		edge := slices.Collect(snap.Edges())[0]
		assert.True(t, edge.HasProperties(), name)
		assert.Equal(t, wantProps, edge.Properties().Clone(), name)
		role, ok := edge.Property("role")
		assert.True(t, ok, name)
		assert.Equal(t, "Engineer", role.Any(), name)
	}
}

func TestAdd_ResolvesACycle(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), `schema "cycle"

type A {
	id String primary
	--> TO_B (one) B
}

type B {
	id String primary
	--> TO_C (one) C
}

type C {
	id String primary
	--> TO_A (one) A
}
`, "cycle.yammm")
	require.NoError(t, err)
	g := graph.New(s)
	ab, bc, ca := `A["a"] TO_B B["b"]`, `B["b"] TO_C C["c"]`, `C["c"] TO_A A["a"]`
	for _, step := range []struct {
		typeName          string
		props             object
		edges, unresolved []string
	}{
		{"A", object{"id": "a", "to_b": to("b")}, nil, []string{ab + " target_missing required"}},
		{"B", object{"id": "b", "to_c": to("c")}, []string{ab}, []string{bc + " target_missing required"}},
		{"C", object{"id": "c", "to_a": to("a")}, []string{ab, bc, ca}, nil},
	} {
		addValid(t, g, s, step.typeName, step.props)
		assert.Equal(t, step.edges, edgesOf(g.Snapshot()), step.typeName)
		assert.Equal(t, step.unresolved, unresolvedOf(g.Snapshot()), step.typeName)
	}
	assert.NoError(t, g.Check(t.Context()))
}

func TestAdd_ResolvesAnAssociationAcrossSchemas(t *testing.T) {
	t.Parallel()
	entry, _, _ := loadClosure(t)
	g := graph.New(entry)
	addValid(t, g, entry, "Visit", object{"id": "v", "basin": to("b")})
	assert.Equal(t, []string{`Visit["v"] BASIN geo.Basin["b"] target_missing`}, unresolvedOf(g.Snapshot()))
	addValid(t, g, entry, "geo.Basin", object{"id": "b"})
	assert.Equal(t, []string{`Visit["v"] BASIN geo.Basin["b"]`}, edgesOf(g.Snapshot()))
	assert.Empty(t, unresolvedOf(g.Snapshot()))
}

// The target is validated as a time, and each reference as text.
func TestAdd_ResolvesAReferenceInAnotherSpelling(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "runs")
	g := graph.New(s)
	addValid(
		t, g, s, "Run",
		object{"at": yammmtest.Must(time.Parse(time.RFC3339, canonInstant))},
		object{"at": "2021-01-01T00:00:00Z", "previous": []any{
			object{"_target_at": rawInstant, "noted": rawInstant}, object{"_target_at": "2019-01-01T00:00:00+00:00", "noted": rawInstant},
		}},
	)
	snap := g.Snapshot()
	assert.Equal(t, []string{`Run["2021-01-01T00:00:00Z"] PREVIOUS Run["2020-01-02T03:04:05Z"] map[noted:2020-01-02T03:04:05Z]`}, edgesOf(snap))
	assert.Equal(t, []string{`Run["2021-01-01T00:00:00Z"] PREVIOUS Run["2019-01-01T00:00:00Z"] target_missing map[noted:2020-01-02T03:04:05Z]`}, unresolvedOf(snap))
}

func TestAdd_ReadsANullAssociationAsAbsent(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "issues")
	for name, props := range map[string]object{
		"left out":              {"id": "i"},
		"null":                  {"id": "i", "home": nil, "listed_on": nil, "lead": nil},
		"nil map and nil slice": {"id": "i", "home": object(nil), "listed_on": []any(nil)},
		"null one":              {"id": "i", "home": nil},
		"null many":             {"id": "i", "listed_on": nil},
	} {
		g := graph.New(s)
		addValid(t, g, s, "Issue", props)
		assert.Equal(t, []string{`Issue["i"] HOME Page absent required`, `Issue["i"] LISTED_ON Page absent required`}, unresolvedOf(g.Snapshot()), name)
		issues := sortedIssues(t, g.Check(t.Context()))
		require.Len(t, issues, 2, name)
		for _, issue := range issues {
			assert.Equal(t, "absent", detailsOf(t, issue)[diagnostic.DetailKeyReason], name)
		}
	}
}

func TestCheck_ReportsEachUnresolvedRequiredAssociation(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "issues")
	g := graph.New(s)
	addValid(t, g, s, "Page", object{"id": "p"})
	mustAdd(
		t, g,
		validAt(t, s, "Issue", rowAt(0), object{"id": "i0", "home": to("gone"), "listed_on": []any{}, "lead": to("gone")}),
		validAt(t, s, "Issue", rowAt(1), object{"id": "i1", "listed_on": toAll("p")}),
		validAt(t, s, "Issue", rowAt(2), object{"id": "i2", "home": to("gone"), "listed_on": toAll("p", "gone")}),
		validAt(t, s, "Issue", rowAt(3), object{"id": "i3", "home": to("p"), "listed_on": toAll("p"), "lead": to("gone")}),
	)
	unresolved := func(i int, relation, field, reason string, target ...string) map[string]string {
		details := map[string]string{
			diagnostic.DetailKeyType: "Issue", diagnostic.DetailKeyPK: fmt.Sprintf(`["i%d"]`, i),
			diagnostic.DetailKeyRelation: relation, diagnostic.DetailKeyJSONField: field, diagnostic.DetailKeyReason: reason,
		}
		if len(target) > 0 {
			details[diagnostic.DetailKeyTargetType], details[diagnostic.DetailKeyTargetPK] = "Page", target[0]
		}
		return details
	}
	want := []struct {
		message string
		row     int
		details map[string]string
	}{
		{`required association "HOME" of Issue[["i0"]] is unresolved: target Page[["gone"]] not found`, 0, unresolved(0, "HOME", "home", "target_missing", `["gone"]`)},
		{`required association "HOME" of Issue[["i1"]] is unresolved: association field is absent`, 1, unresolved(1, "HOME", "home", "absent")},
		{`required association "HOME" of Issue[["i2"]] is unresolved: target Page[["gone"]] not found`, 2, unresolved(2, "HOME", "home", "target_missing", `["gone"]`)},
		{`required association "LISTED_ON" of Issue[["i0"]] is unresolved: association array is empty`, 0, unresolved(0, "LISTED_ON", "listed_on", "empty")},
		{`required association "LISTED_ON" of Issue[["i2"]] is unresolved: target Page[["gone"]] not found`, 2, unresolved(2, "LISTED_ON", "listed_on", "target_missing", `["gone"]`)},
	}
	for name, checked := range map[string]error{
		"the graph":       g.Check(t.Context()),
		"the graph again": g.Check(t.Context()),
		"its import":      graph.NewFromSnapshot(g.Snapshot()).Check(t.Context()),
	} {
		issues := sortedIssues(t, checked)
		require.Len(t, issues, len(want), name)
		for i, issue := range issues {
			assert.Equal(t, graph.E_UNRESOLVED_REQUIRED, issue.Code(), name)
			assert.Equal(t, diagnostic.Error, issue.Severity(), name)
			assert.Equal(t, want[i].message, issue.Message(), name)
			assert.Equal(t, want[i].details, detailsOf(t, issue), name)
			assertPlacedAt(t, issue, rowAt(want[i].row))
		}
	}
}

func TestCheck_TakesAnOptionalAssociationUnresolved(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "issues")
	g := graph.New(s)
	addValid(t, g, s, "Page", object{"id": "p"})
	addValid(t, g, s, "Issue", object{"id": "i", "home": to("p"), "listed_on": toAll("p"), "lead": to("gone"), "issued_by": toAll("gone")})
	require.Len(t, unresolvedOf(g.Snapshot()), 2)
	assert.NoError(t, g.Check(t.Context()))
}

func TestCheck_NamesARootAndATargetTheEntrySchemaCannotName(t *testing.T) {
	t.Parallel()
	entry, _, deep := loadClosure(t)
	g := graph.New(entry)
	addValid(t, g, deep, "Beacon", object{"id": "b", "mate": to("gone")})
	for _, checked := range []*graph.Graph{g, graph.NewFromSnapshot(g.Snapshot())} {
		issue := onlyIssue(t, checked.Check(t.Context()), graph.E_UNRESOLVED_REQUIRED)
		assert.Equal(t, `required association "MATE" of deep#Beacon[["b"]] is unresolved: target deep#Peer[["gone"]] not found`, issue.Message())
		details := detailsOf(t, issue)
		assert.Equal(t, "deep#Beacon", details[diagnostic.DetailKeyType])
		assert.Equal(t, "deep#Peer", details[diagnostic.DetailKeyTargetType])
		assert.Equal(t, "mate", details[diagnostic.DetailKeyJSONField])
	}
}

// The message cuts a long key, and the details hold it whole.
func TestCheck_CutsALongKey(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "people")
	long := strings.Repeat("k", 5000)
	for _, keys := range [][2]string{{long, "gone"}, {"p", long}} {
		g := graph.New(s)
		addValid(t, g, s, "Person", object{"id": keys[0], "employer": to(keys[1])})
		issue := onlyIssue(t, g.Check(t.Context()), graph.E_UNRESOLVED_REQUIRED)
		root, target := graph.FormatKey(keys[0]), graph.FormatKey(keys[1])
		assert.Equal(t, `required association "EMPLOYER" of Person[`+diagnostic.CutValue(root)+`] is unresolved: target Company[`+diagnostic.CutValue(target)+`] not found`, issue.Message())
		assert.Less(t, len(issue.Message()), 2000)
		assert.Equal(t, root, detailsOf(t, issue)[diagnostic.DetailKeyPK])
		assert.Equal(t, target, detailsOf(t, issue)[diagnostic.DetailKeyTargetPK])
	}
}

// Every worker adds its own records and one shared key, while readers take snapshots and check the graph.
func TestGraph_ConcurrentCallsKeepEveryRecord(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "people")
	g := graph.New(s)
	const workers, each = 20, 25
	var refused atomic.Int64
	var wg sync.WaitGroup
	for w := range workers {
		var own []instance.ValidInstance
		for i := range each {
			id := fmt.Sprintf("%02d-%02d", w, i)
			own = append(
				own,
				schematest.Valid(t, s, "Person", object{"id": id, "employer": to("acme"), "clients": toAll(id)}),
				schematest.Valid(t, s, "Company", object{"id": id}),
			)
		}
		shared := schematest.Valid(t, s, "Company", object{"id": "acme", "name": strconv.Itoa(w)})
		wg.Go(func() {
			for _, inst := range own {
				assert.NoError(t, g.Add(t.Context(), inst)) //nolint:testifylint // require stops only the test's goroutine
			}
			if err := g.Add(t.Context(), shared); err != nil {
				assert.ErrorIs(t, err, graph.E_DUPLICATE_PK)
				refused.Add(1)
			}
		})
		wg.Go(func() {
			for range each {
				assert.False(t, diagnostictest.Failures(t, g.Check(t.Context())).HasFatal())
				snap := g.Snapshot()
				for _, id := range snap.Types() {
					for inst := range snap.InstancesOf(id) {
						assert.Equal(t, id, inst.TypeID())
					}
				}
				for e := range snap.Edges() {
					source, ok := snap.InstanceByKey(e.Source().TypeID(), e.Source().PrimaryKey().String())
					assert.True(t, ok && source == e.Source(), "a snapshot holds an edge and not its source")
				}
			}
		})
	}
	wg.Wait()

	var instances, edges []string
	for w := range workers {
		for i := range each {
			id := graph.FormatKey(fmt.Sprintf("%02d-%02d", w, i))
			instances = append(instances, "Company"+id, "Person"+id)
			edges = append(edges, "Person"+id+" CLIENTS Company"+id, "Person"+id+` EMPLOYER Company["acme"]`)
		}
	}
	instances = append(instances, `Company["acme"]`)
	slices.Sort(instances)
	slices.Sort(edges)
	snap := g.Snapshot()
	assert.Equal(t, instances, instancesOf(snap))
	assert.Equal(t, edges, edgesOf(snap))
	assert.Empty(t, unresolvedOf(snap))
	assert.Len(t, duplicatesOf(snap), workers-1)
	assert.EqualValues(t, workers-1, refused.Load())
	assert.NoError(t, g.Check(t.Context()))
}

func FuzzGraph_ConcurrentOperations(f *testing.F) {
	f.Add(int64(0), 10, 5)
	f.Add(int64(42), 20, 10)
	f.Add(int64(12345), 50, 20)
	f.Add(int64(-1), 60, 30)
	f.Fuzz(func(t *testing.T, seed int64, workers, ops int) {
		workers, ops = min(max(workers, 1), 100), min(max(ops, 1), 50)
		s := loadSchema(t, "people")
		g := graph.New(s)
		addValid(t, g, s, "Company", object{"id": "acme"})
		var wg sync.WaitGroup
		for w := range workers {
			run := operations(t, g, s, rand.New(rand.NewSource(seed+int64(w))), w, ops) //nolint:gosec // a seeded sequence repeats
			wg.Go(func() {
				for _, operation := range run {
					operation()
				}
			})
		}
		wg.Wait()

		snap := g.Snapshot()
		held := func(inst graph.Instance) bool {
			found, ok := snap.InstanceByKey(inst.TypeID(), inst.PrimaryKey().String())
			return ok && found == inst
		}
		for inst := range snap.Instances() {
			assert.True(t, held(inst), "no lookup finds %s", place(inst))
		}
		for e := range snap.Edges() {
			assert.True(t, held(e.Source()) && held(e.Target()), "an end of %s is not held", e.Relation())
		}
		for u := range snap.Unresolved() {
			assert.True(t, held(u.Source()), "the source of %s is not held", u.Relation())
			_, ok := snap.InstanceByKey(u.TargetType(), u.TargetKey())
			assert.False(t, ok, "%s names a held target as missing", u.Relation())
		}
	})
}

// operations returns n calls over g: Persons added, half of them naming mentors, between snapshots, checks and
// lookups.
func operations(t *testing.T, g *graph.Graph, s schema.Schema, r *rand.Rand, worker, n int) []func() {
	t.Helper()
	key := func() string { return fmt.Sprintf("p%d-%d", worker%26, r.Intn(10)) }
	person := mustTypeID(t, s, "Person")
	out := make([]func(), n)
	for i := range out {
		switch r.Intn(4) {
		case 0:
			props := object{"id": key(), "employer": to("acme")}
			if r.Intn(2) == 0 {
				props["mentors"] = toAll(key())
			}
			inst := schematest.Valid(t, s, "Person", props)
			out[i] = func() {
				if err := g.Add(t.Context(), inst); err != nil {
					assert.ErrorIs(t, err, graph.E_DUPLICATE_PK)
				}
			}
		case 1:
			out[i] = func() {
				snap := g.Snapshot()
				_, _, _ = snap.Types(), slices.Collect(snap.Edges()), slices.Collect(snap.Unresolved())
			}
		case 2:
			out[i] = func() { _ = g.Check(t.Context()) }
		case 3:
			address := graph.FormatKey(key())
			out[i] = func() { _, _ = g.Snapshot().InstanceByKey(person, address) }
		}
	}
	return out
}

func FuzzGraph_AddSequence(f *testing.F) {
	f.Add(int64(0))
	f.Add(int64(42))
	f.Add(int64(1234567890))
	f.Fuzz(func(t *testing.T, seed int64) {
		s := loadSchema(t, "people")
		g := graph.New(s)
		r := rand.New(rand.NewSource(seed)) //nolint:gosec // a seeded sequence repeats
		unique := map[string]bool{}
		for range 20 {
			id := strconv.Itoa(r.Intn(10))
			err := g.Add(t.Context(), schematest.Valid(t, s, "Person", object{"id": id}))
			if unique[id] {
				require.ErrorIs(t, err, graph.E_DUPLICATE_PK)
			} else {
				require.NoError(t, err)
			}
			unique[id] = true
		}
		assert.Len(t, instancesOf(g.Snapshot()), len(unique))
	})
}
