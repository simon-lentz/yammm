package graph_test

import (
	"errors"
	"iter"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot/snapshottest"
)

// staffGraph holds two of each record: p1 names held and missing companies and composes two notes, and p2
// is added three times.
func staffGraph(t *testing.T) (schema.Schema, *graph.Graph) {
	t.Helper()
	s := loadSchema(t, "people")
	g := graph.New(s)
	addValid(t, g, s, "Company", object{"id": "c2"}, object{"id": "c1"})
	addValid(
		t, g, s, "Person",
		object{"id": "p2", "employer": to("c2")},
		object{
			"id": "p1", "employer": to("c1"), "clients": toAll("gone2", "c2", "gone1", "c1"),
			"notes": []any{object{"id": "a"}, object{"id": "b"}},
		},
	)
	for range 2 {
		require.ErrorIs(t, g.Add(t.Context(), schematest.Valid(t, s, "Person", object{"id": "p2", "employer": to("c2")})), diag.E_DUPLICATE_PK)
	}
	return s, g
}

func TestSnapshot_YieldsEachCollectionInOrder(t *testing.T) {
	t.Parallel()
	s, g := staffGraph(t)
	snap := g.Snapshot()
	assert.Equal(t, []schema.TypeID{mustTypeID(t, s, "Company"), mustTypeID(t, s, "Person")}, snap.Types())
	assert.Equal(t, []string{`Company["c1"]`, `Company["c2"]`, `Person["p1"]`, `Person["p2"]`}, instancesOf(snap))
	// CLIENTS sorts before EMPLOYER, which the schema declares first.
	assert.Equal(t, []string{
		`Person["p1"] CLIENTS Company["c1"]`,
		`Person["p1"] CLIENTS Company["c2"]`,
		`Person["p1"] EMPLOYER Company["c1"]`,
		`Person["p2"] EMPLOYER Company["c2"]`,
	}, edgesOf(snap))
	assert.Equal(t, []string{
		`Person["p1"] CLIENTS Company["gone1"] target_missing`,
		`Person["p1"] CLIENTS Company["gone2"] target_missing`,
	}, unresolvedOf(snap))
	assert.Equal(t, []string{`Person["p2"] of Person["p2"]`, `Person["p2"] of Person["p2"]`}, duplicatesOf(snap))

	var byType []graph.Instance
	for _, id := range snap.Types() {
		byType = slices.AppendSeq(byType, snap.InstancesOf(id))
	}
	assert.True(t, slices.Equal(byType, slices.Collect(snap.Instances())), "Instances holds another order than Types and InstancesOf")

	persons := slices.Collect(snap.InstancesOf(mustTypeID(t, s, "Person")))
	require.Len(t, persons, 2)
	edges := slices.Collect(snap.Edges())
	assert.True(t, slices.Equal(edges[:3], slices.Collect(snap.EdgesFrom(persons[0]))), "EdgesFrom holds another order than Edges")
	companies := slices.Collect(snap.InstancesOf(mustTypeID(t, s, "Company")))
	assert.Empty(t, slices.Collect(snap.EdgesFrom(companies[0])))
}

// wantRestarts checks that a second range over seq yields the same records, and that a break stops it.
func wantRestarts[T comparable](t *testing.T, name string, seq iter.Seq[T], want int) {
	t.Helper()
	first := slices.Collect(seq)
	require.Len(t, first, want, name)
	assert.True(t, slices.Equal(first, slices.Collect(seq)), "%s answered differently on its second range", name)
	ranged := 0
	for range seq {
		ranged++
		break
	}
	assert.Equal(t, 1, ranged, "%s after a break", name)
}

func TestRecordIterators_RestartAndStopAtABreak(t *testing.T) {
	t.Parallel()
	s, g := staffGraph(t)
	snap := g.Snapshot()
	persons := mustTypeID(t, s, "Person")
	p1 := slices.Collect(snap.InstancesOf(persons))[0]
	wantRestarts(t, "InstancesOf", snap.InstancesOf(persons), 2)
	wantRestarts(t, "Instances", snap.Instances(), 4)
	wantRestarts(t, "Edges", snap.Edges(), 4)
	wantRestarts(t, "EdgesFrom", snap.EdgesFrom(p1), 3)
	wantRestarts(t, "Composed", p1.Composed("NOTES"), 2)
	wantRestarts(t, "Duplicates", snap.Duplicates(), 2)
	wantRestarts(t, "Unresolved", snap.Unresolved(), 2)
}

var rangeCount int

// A writer ranges these once per record.
func TestRecordIterators_ARangeAllocatesNothing(t *testing.T) {
	s := loadSchema(t, "people")
	g := graph.New(s)
	company := schematest.Valid(t, s, "Company", object{"id": "c1"})
	mustAdd(t, g, company)
	snap := g.Snapshot()
	id := mustTypeID(t, s, "Company")
	inst := slices.Collect(snap.InstancesOf(id))[0]
	var targets instance.ValidEdgeData
	for name, ranged := range map[string]func(){
		"Snapshot.InstancesOf": func() {
			n := 0
			for range snap.InstancesOf(id) {
				n++
			}
			rangeCount = n
		},
		"Snapshot.Edges": func() {
			n := 0
			for range snap.Edges() {
				n++
			}
			rangeCount = n
		},
		"Snapshot.EdgesFrom": func() {
			n := 0
			for range snap.EdgesFrom(inst) {
				n++
			}
			rangeCount = n
		},
		"Snapshot.Duplicates": func() {
			n := 0
			for range snap.Duplicates() {
				n++
			}
			rangeCount = n
		},
		"Snapshot.Unresolved": func() {
			n := 0
			for range snap.Unresolved() {
				n++
			}
			rangeCount = n
		},
		"Instance.Composed": func() {
			n := 0
			for range inst.Composed("NONE") {
				n++
			}
			rangeCount = n
		},
		"ValidEdgeData.Targets": func() {
			n := 0
			for range targets.Targets() {
				n++
			}
			rangeCount = n
		},
		"ValidInstance.Edges": func() {
			n := 0
			for range company.Edges() {
				n++
			}
			rangeCount = n
		},
	} {
		assert.Zero(t, testing.AllocsPerRun(10, ranged), name)
	}
}

// The keys, the relation names and the source paths all run against the type order, so another order reads
// otherwise.
func TestSnapshot_ClosureOrdersBySchemaNameThenTypeName(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"z/main.yammm": []byte(`schema "app"

import "lib/item" as x

type Item {
	id String primary
	--> ALSO (_:many) x.Item
	--> ZED (_:many) Item
}

type Zed {
	id String primary
	--> TO (_:many) Item
}
`),
		"lib/item.yammm": []byte(`schema "lib"

type Item {
	id String primary
	--> AAA (_:many) Item
}
`),
	}, "z/main.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("/project"))
	require.NoError(t, err)
	g := graph.New(s)
	for _, add := range []struct {
		typeName string
		props    object
	}{
		{"x.Item", object{"id": "k", "aaa": toAll("k", "gone")}},
		{"x.Item", object{"id": "k", "aaa": toAll("gone")}},
		{"Zed", object{"id": "b", "to": toAll("missing")}},
		{"Zed", object{"id": "b"}},
		{"Zed", object{"id": "a", "to": toAll("z", "missing")}},
		{"Zed", object{"id": "a"}},
		{"Item", object{"id": "z", "also": toAll("k", "gone"), "zed": toAll("z", "gone")}},
		{"Item", object{"id": "z"}},
	} {
		if err := g.Add(t.Context(), schematest.Valid(t, s, add.typeName, add.props)); !errors.Is(err, diag.E_DUPLICATE_PK) {
			require.NoError(t, err, "%s %v", add.typeName, add.props)
		}
	}
	snap := g.Snapshot()
	assert.Equal(t, []schema.TypeID{mustTypeID(t, s, "Item"), mustTypeID(t, s, "Zed"), mustTypeID(t, s, "x.Item")}, snap.Types())
	assert.Equal(t, []string{
		`Item["z"] ALSO x.Item["k"]`,
		`Item["z"] ZED Item["z"]`,
		`Zed["a"] TO Item["z"]`,
		`x.Item["k"] AAA x.Item["k"]`,
	}, edgesOf(snap))
	assert.Equal(t, []string{
		`Item["z"] ALSO x.Item["gone"] target_missing`,
		`Item["z"] ZED Item["gone"] target_missing`,
		`Zed["a"] TO Item["missing"] target_missing`,
		`Zed["b"] TO Item["missing"] target_missing`,
		`x.Item["k"] AAA x.Item["gone"] target_missing`,
	}, unresolvedOf(snap))
	assert.Equal(t, []string{
		`Item["z"] of Item["z"]`,
		`Zed["a"] of Zed["a"]`,
		`Zed["b"] of Zed["b"]`,
		`x.Item["k"] of x.Item["k"]`,
	}, duplicatesOf(snap))
}

// The records tie on type and key, and the graph takes them in both orders.
func TestSnapshot_OrdersTheDuplicatesOfOneKey(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "people")
	at := func(span location.Span) instance.Provenance { return instance.NewProvenance("a", path.Root, span) }
	source := func(name string) location.Span {
		return location.Span{Source: yammmtest.Must(location.NewSourceID("test://" + name))}
	}
	line := func(n int) location.Span { return location.Span{Start: location.Position{Line: n}} }
	type refused struct {
		name string
		from instance.Provenance
	}
	for name, tt := range map[string]struct{ before, after refused }{
		"a property before the provenance": {refused{"alice", instance.NewProvenance("b", path.Root, line(9))}, refused{"bob", at(line(1))}},
		"no provenance before one":         {refused{}, refused{from: instance.NewProvenance("", path.Root, location.Span{})}},
		"the source name before the path":  {refused{from: instance.NewProvenance("a", path.Root.Index(2), line(0))}, refused{from: instance.NewProvenance("b", path.Root.Index(1), line(0))}},
		"the path before the span":         {refused{from: instance.NewProvenance("a", path.Root.Index(1), line(9))}, refused{from: instance.NewProvenance("a", path.Root.Index(2), line(1))}},
		"a path as it is written":          {refused{from: instance.NewProvenance("a", "x", line(0))}, refused{from: instance.NewProvenance("a", "y", line(0))}},
		"the span's start":                 {refused{from: at(line(1))}, refused{from: at(line(2))}},
		"the span's end":                   {refused{from: at(location.Span{End: location.Position{Column: 1}})}, refused{from: at(location.Span{End: location.Position{Column: 2}})}},
		"the span's start byte":            {refused{from: at(location.Span{Start: location.Position{Offset: 1}})}, refused{from: at(location.Span{Start: location.Position{Offset: 2}})}},
		"the span's source":                {refused{from: at(source("a"))}, refused{from: at(source("b"))}},
	} {
		for _, order := range [][]refused{{tt.before, tt.after}, {tt.after, tt.before}} {
			g := graph.New(s)
			addValid(t, g, s, "Company", object{"id": "c"})
			for _, r := range order {
				require.ErrorIs(t, g.Add(t.Context(), validAt(t, s, "Company", r.from, object{"id": "c", "name": r.name})), diag.E_DUPLICATE_PK)
			}
			var got []refused
			for d := range g.Snapshot().Duplicates() {
				title, _ := d.Instance().Property("name")
				got = append(got, refused{title.Any().(string), d.Instance().Provenance()})
			}
			assert.Equal(t, []refused{tt.before, tt.after}, got, name)
			snapshottest.AssertRoundTrip(t, g.Snapshot())
		}
	}
}

func TestSnapshot_TypesIsAFreshSlice(t *testing.T) {
	t.Parallel()
	_, g := staffGraph(t)
	snap := g.Snapshot()
	want := slices.Clone(snap.Types())
	snap.Types()[0] = schema.TypeID{}
	assert.Equal(t, want, snap.Types())
}

// heldRecords returns every instance record snap answers with.
func heldRecords(snap graph.Snapshot) map[graph.Instance]bool {
	held := map[graph.Instance]bool{}
	for inst := range snap.Instances() {
		held[inst] = true
		for _, relation := range inst.ComposedRelations() {
			for child := range inst.Composed(relation) {
				held[child] = true
			}
		}
	}
	for e := range snap.Edges() {
		held[e.Source()], held[e.Target()] = true, true
	}
	for d := range snap.Duplicates() {
		held[d.Instance()], held[d.Conflict()] = true, true
	}
	for u := range snap.Unresolved() {
		held[u.Source()] = true
	}
	return held
}

func TestSnapshot_SharesNoRecordWithAnother(t *testing.T) {
	t.Parallel()
	_, g := staffGraph(t)
	first := g.Snapshot()
	held := heldRecords(first)
	// Four roots, two children and two duplicates: an edge's ends, a conflict and a source are roots.
	require.Len(t, held, 8)
	for name, other := range map[string]graph.Snapshot{
		"a second snapshot of the graph": g.Snapshot(),
		"a snapshot of an import":        graph.NewFromSnapshot(first).Snapshot(),
	} {
		snapshottest.DiffSnapshots(t, first, other)
		for record := range heldRecords(other) {
			assert.False(t, held[record], "%s holds the first one's record at %s", name, place(record))
		}
	}
}

// The index uses record identity.
func TestSnapshot_EdgesFromMissesAnotherSnapshotsInstance(t *testing.T) {
	t.Parallel()
	s, g := staffGraph(t)
	person, ok := g.Snapshot().InstanceByKey(mustTypeID(t, s, "Person"), `["p1"]`)
	require.True(t, ok)
	assert.Empty(t, slices.Collect(g.Snapshot().EdgesFrom(person)))
}

func TestSnapshot_AttestsWhatItsInstancesProve(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "people")
	employed := graph.New(s)
	addValid(t, employed, s, "Company", object{"id": "c1"})
	addValid(t, employed, s, "Person", object{"id": "p1", "employer": to("c1")})
	for inst := range employed.Snapshot().Instances() {
		assert.True(t, inst.Validated(), place(inst))
	}
	unemployed := graph.New(s)
	addValid(t, unemployed, s, "Person", object{"id": "p1"})
	seeded := func(claim graph.Snapshot) *graph.Graph {
		g := graph.NewFromSnapshot(claim)
		addValid(t, g, s, "Company", object{"id": "c9"})
		return g
	}
	loaded := func(claim *snapparts.Attestation) graph.Snapshot {
		return snappartstest.Loaded(t, s, snapparts.Parts{
			Instances:   []snapparts.Instance{{TypeID: mustTypeID(t, s, "Company"), PrimaryKey: wrapKey("c3"), Properties: wrapProps(object{"id": "c3"})}},
			Attestation: claim,
		})
	}
	for name, tt := range map[string]struct {
		g    *graph.Graph
		want graph.Attestation
	}{
		"validated instances":                        {employed, graph.Attestation{Values: true, Associations: true}},
		"a required association with no edge":        {unemployed, graph.Attestation{Values: true}},
		"no instance, which proves no value":         {graph.New(s), graph.Attestation{Associations: true}},
		"a true claim and a validated instance":      {seeded(employed.Snapshot()), graph.Attestation{Values: true, Associations: true}},
		"a false claim and a validated instance":     {seeded(loaded(&snapparts.Attestation{Associations: true})), graph.Attestation{Associations: true}},
		"no claim and a validated instance":          {seeded(loaded(nil)), graph.Attestation{Associations: true}},
		"an empty snapshot and a validated instance": {seeded(graph.New(s).Snapshot()), graph.Attestation{Values: true, Associations: true}},
	} {
		assert.Equal(t, &tt.want, tt.g.Snapshot().Attestation(), name)
	}
}

// The fields are exported, so a shared pointer would let one caller rewrite another's claim.
func TestSnapshot_AttestationIsACopy(t *testing.T) {
	t.Parallel()
	_, g := staffGraph(t)
	snap := g.Snapshot()
	first := snap.Attestation()
	want := *first
	first.Values = !first.Values
	first.Associations = !first.Associations
	assert.Equal(t, &want, snap.Attestation())
}

// The key is found by its stored text and by another spelling, in a snapshot Add built and in one read from
// a document.
func TestSnapshot_InstanceByKeyFindsEverySpelling(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "runs")
	run := mustTypeID(t, s, "Run")
	added := graph.New(s)
	addValid(t, added, s, "Run", object{"at": rawInstant})
	for name, snap := range map[string]graph.Snapshot{
		"Add": added.Snapshot(),
		"load": snappartstest.Loaded(t, s, snapparts.Parts{Instances: []snapparts.Instance{
			{TypeID: run, PrimaryKey: wrapKey(canonInstant), Properties: wrapProps(object{"at": canonInstant})},
		}}),
	} {
		for _, spelling := range []string{canonInstant, rawInstant} {
			inst, ok := snap.InstanceByKey(run, graph.FormatKey(spelling))
			if assert.True(t, ok, "%s: %s", name, spelling) {
				assert.Equal(t, graph.FormatKey(canonInstant), inst.PrimaryKey().String(), "%s: %s", name, spelling)
			}
		}
	}
}

// A string ParseKey refuses addresses nothing, for a canonicalizing key and a String key alike.
func TestSnapshot_InstanceByKeyMissesOnARefusedAddress(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "runs")
	g := graph.New(s)
	addValid(t, g, s, "Run", object{"at": rawInstant})
	addValid(t, g, s, "Tag", object{"name": "t1"})
	snap := g.Snapshot()
	require.Equal(t, []string{`Run["2020-01-02T03:04:05Z"]`, `Tag["t1"]`}, instancesOf(snap))
	for _, name := range []string{"Run", "Tag"} {
		inst, ok := snap.InstanceByKey(mustTypeID(t, s, name), "not an address")
		assert.False(t, ok, name)
		assert.True(t, inst.IsZero(), name)
	}
}

// An address of a String key has one spelling, so a miss reads no component. AllocsPerRun refuses a parallel
// test.
func TestSnapshot_InstanceByKeyTakesAStringKeyAsSpelled(t *testing.T) {
	s := loadSchema(t, "runs")
	g := graph.New(s)
	addValid(t, g, s, "Tag", object{"name": "t1"})
	snap, tag := g.Snapshot(), mustTypeID(t, s, "Tag")
	assert.Zero(t, testing.AllocsPerRun(100, func() { _, _ = snap.InstanceByKey(tag, `["absent"]`) }))
	_, ok := snap.InstanceByKey(tag, `[ "t1" ]`)
	assert.False(t, ok)
}

func TestZeroHandles_ReportZeroAndAnswerAsHoldingNothing(t *testing.T) {
	t.Parallel()
	var (
		snap graph.Snapshot
		inst graph.Instance
		edge graph.Edge
		dup  graph.Duplicate
		unr  graph.UnresolvedEdge
	)
	for name, zero := range map[string]bool{
		"Snapshot":                  snap.IsZero(),
		"Snapshot.Schema":           snap.Schema().IsZero(),
		"Instance":                  inst.IsZero(),
		"Instance.TypeID":           inst.TypeID().IsZero(),
		"Instance.Provenance":       inst.Provenance().IsZero(),
		"Edge":                      edge.IsZero(),
		"Edge.Source":               edge.Source().IsZero(),
		"Edge.Target":               edge.Target().IsZero(),
		"Duplicate":                 dup.IsZero(),
		"Duplicate.Instance":        dup.Instance().IsZero(),
		"Duplicate.Conflict":        dup.Conflict().IsZero(),
		"UnresolvedEdge":            unr.IsZero(),
		"UnresolvedEdge.Source":     unr.Source().IsZero(),
		"UnresolvedEdge.TargetType": unr.TargetType().IsZero(),
	} {
		assert.True(t, zero, name)
	}

	assert.Empty(t, slices.Collect(snap.Instances()))
	assert.Empty(t, slices.Collect(snap.InstancesOf(schema.TypeID{})))
	assert.Empty(t, slices.Collect(snap.Edges()))
	assert.Empty(t, slices.Collect(snap.EdgesFrom(inst)))
	assert.Empty(t, slices.Collect(snap.Duplicates()))
	assert.Empty(t, slices.Collect(snap.Unresolved()))
	assert.Empty(t, snap.Types())
	assert.Nil(t, snap.Attestation())
	found, ok := snap.InstanceByKey(schema.TypeID{}, "k")
	assert.False(t, ok)
	assert.True(t, found.IsZero())

	assert.Empty(t, inst.TypeName())
	assert.Zero(t, inst.PrimaryKey().Len())
	assert.Zero(t, inst.Properties().Len())
	_, ok = inst.Property("name")
	assert.False(t, ok)
	assert.Empty(t, slices.Collect(inst.Composed("R")))
	assert.Zero(t, inst.ComposedCount("R"))
	assert.Empty(t, inst.ComposedRelations())
	assert.False(t, inst.Validated())

	assert.Empty(t, edge.Relation())
	assert.Zero(t, edge.Properties().Len())
	_, ok = edge.Property("since")
	assert.False(t, ok)
	assert.False(t, edge.HasProperties())

	assert.Empty(t, unr.Relation())
	assert.Empty(t, unr.TargetKey())
	assert.False(t, unr.Required())
	assert.Zero(t, unr.Reason())
	assert.Zero(t, unr.Properties().Len())
	_, ok = unr.Property("since")
	assert.False(t, ok)

	_, g := staffGraph(t)
	held := g.Snapshot()
	assert.False(t, held.IsZero())
	assert.False(t, held.Schema().IsZero())
	assert.Empty(t, slices.Collect(held.EdgesFrom(inst)))
	assert.Empty(t, slices.Collect(snap.EdgesFrom(slices.Collect(held.Edges())[0].Source())))
}
