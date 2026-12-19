package graph_test

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
	"github.com/simon-lentz/yammm/snapshot/snapshottest"
)

func TestRebuild_HoldsEveryRecordAddMakes(t *testing.T) {
	t.Parallel()
	_, g := issuesGraph(t)
	snapshottest.AssertRoundTrip(t, g.Snapshot())
	snapshottest.AssertRoundTrip(t, graph.New(loadSchema(t, "issues")).Snapshot())
}

// The entry schema names base's types through its alias, and deep's through no import of its own.
func TestRebuild_NamesEachInstanceAsAddDoes(t *testing.T) {
	t.Parallel()
	s, base, deep := loadClosure(t)
	g := graph.New(s)
	mustAdd(
		t, g,
		schematest.Valid(t, s, "Beacon", object{"id": "e"}),
		schematest.Valid(t, base, "Basin", object{"id": "b", "marks": []any{object{"note": "n"}}, "pieces": []any{object{"name": "s"}}}),
		schematest.Valid(t, deep, "Beacon", object{"id": "d"}),
	)
	built := g.Snapshot()
	require.Equal(t, []string{`geo.Basin["b"]`, `deep#Beacon["d"]`, `Beacon["e"]`}, instancesOf(built))
	basin := slices.Collect(built.InstancesOf(mustTypeID(t, base, "Basin")))[0]
	piece := slices.Collect(basin.Composed("PIECES"))[0]
	assert.Equal(t, `deep#Shard["s"]`, place(piece))
	assert.Equal(t, mustTypeID(t, deep, "Shard"), piece.TypeID())
	snapshottest.AssertRoundTrip(t, built)
	snapshottest.DiffSnapshots(t, built, graph.NewFromSnapshot(built).Snapshot())
}

// The records come back in the snapshot's order, not the document's.
func TestRebuild_SortsTheRecords(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "people")
	company, person := mustTypeID(t, s, "Company"), mustTypeID(t, s, "Person")
	root := func(id schema.TypeID, key string) snapparts.Instance {
		return snapparts.Instance{TypeID: id, PrimaryKey: wrapKey(key), Properties: wrapProps(object{"id": key})}
	}
	client := func(source, target string) snapparts.Edge {
		return snapparts.Edge{Relation: "CLIENTS", SourceType: person, SourceKey: wrapKey(source), TargetKey: wrapKey(target)}
	}
	absent := func(source string) snapparts.Unresolved {
		return snapparts.Unresolved{SourceType: person, SourceKey: wrapKey(source), Relation: "EMPLOYER", Reason: "absent"}
	}
	snap := snappartstest.Loaded(t, s, snapparts.Parts{
		Types:      []schema.TypeID{person, company},
		Instances:  []snapparts.Instance{root(person, "p2"), root(company, "c3"), root(person, "p1"), root(company, "c1"), root(company, "c2")},
		Edges:      []snapparts.Edge{client("p2", "c1"), client("p1", "c3"), client("p1", "c2")},
		Duplicates: []snapparts.Instance{root(company, "c3"), root(company, "c1"), root(company, "c2")},
		Unresolved: []snapparts.Unresolved{absent("p2"), absent("p1")},
	})
	assert.Equal(t, []schema.TypeID{company, person}, snap.Types())
	assert.Equal(t, []string{`Company["c1"]`, `Company["c2"]`, `Company["c3"]`, `Person["p1"]`, `Person["p2"]`}, instancesOf(snap))
	assert.Equal(t, []string{
		`Person["p1"] CLIENTS Company["c2"]`,
		`Person["p1"] CLIENTS Company["c3"]`,
		`Person["p2"] CLIENTS Company["c1"]`,
	}, edgesOf(snap))
	assert.Equal(t, []string{`Company["c1"] of Company["c1"]`, `Company["c2"] of Company["c2"]`, `Company["c3"] of Company["c3"]`}, duplicatesOf(snap))
	assert.Equal(t, []string{`Person["p1"] EMPLOYER Company absent required`, `Person["p2"] EMPLOYER Company absent required`}, unresolvedOf(snap))
}

func TestRebuild_HoldsATypeNoRootHas(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "people")
	company := mustTypeID(t, s, "Company")
	snap := snappartstest.Loaded(t, s, snapparts.Parts{Types: []schema.TypeID{company}})
	assert.Equal(t, []schema.TypeID{company}, snap.Types())
	assert.Empty(t, instancesOf(snap))
}

const (
	upperUUID = "6BA7B810-9DAD-11D1-80B4-00C04FD430C8"
	lowerUUID = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
)

// A read runs no validation, so the canonicalizer is what rewrites a document's spelling.
func TestRebuild_HoldsEachPropertyInTheFormAddStores(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "runs")
	run, step := mustTypeID(t, s, "Run"), mustTypeID(t, s, "Step")
	const later, laterCanonical = "2021-01-01T00:00:00+00:00", "2021-01-01T00:00:00Z"
	parsed, err := time.Parse(time.RFC3339, rawInstant)
	require.NoError(t, err)

	g := graph.New(s)
	addValid(
		t, g, s, "Run",
		object{"at": later},
		object{
			"at": rawInstant, "seen": parsed, "day": "2020-01-02", "trace": upperUUID,
			"words": []any{"w"}, "stamps": []any{rawInstant}, "days": []any{"2020-01-02"}, "traces": []any{upperUUID},
			"previous": []any{object{"_target_at": later, "noted": rawInstant}, object{"_target_at": "2022-01-01T00:00:00+00:00", "noted": rawInstant}},
			"steps":    []any{object{"at": rawInstant, "seen": parsed}},
		},
	)
	require.ErrorIs(t, g.Add(t.Context(), schematest.Valid(t, s, "Run", object{"at": rawInstant, "seen": rawInstant})), diag.E_DUPLICATE_PK)
	added := g.Snapshot()

	key := wrapKey(canonInstant)
	noted := wrapProps(object{"noted": rawInstant})
	loaded := snappartstest.Loaded(t, s, snapparts.Parts{
		Instances: []snapparts.Instance{
			{TypeID: run, PrimaryKey: wrapKey(laterCanonical), Properties: wrapProps(object{"at": later})},
			{
				TypeID: run, PrimaryKey: key,
				Properties: wrapProps(object{
					"at": rawInstant, "seen": rawInstant, "day": "2020-01-02", "trace": upperUUID,
					"words": []any{"w"}, "stamps": []any{rawInstant}, "days": []any{"2020-01-02"}, "traces": []any{upperUUID},
				}),
				Composed: map[string][]snapparts.Instance{"STEPS": {{
					TypeID: step, PrimaryKey: key, Properties: wrapProps(object{"at": rawInstant, "seen": rawInstant}),
				}}},
			},
		},
		Edges: []snapparts.Edge{{Relation: "PREVIOUS", SourceType: run, SourceKey: key, TargetKey: wrapKey(laterCanonical), Properties: noted}},
		Duplicates: []snapparts.Instance{
			{TypeID: run, PrimaryKey: key, Properties: wrapProps(object{"at": rawInstant, "seen": rawInstant})},
		},
		Unresolved: []snapparts.Unresolved{{
			SourceType: run, SourceKey: key, Relation: "PREVIOUS", TargetKey: wrapKey("2022-01-01T00:00:00Z"),
			Reason: "target_missing", Properties: noted,
		}},
		Attestation: &snapparts.Attestation{Values: true, Associations: true},
	})
	snapshottest.DiffSnapshots(t, added, loaded)

	root, ok := loaded.InstanceByKey(run, graph.FormatKey(canonInstant))
	require.True(t, ok)
	assert.Equal(t, object{
		"at": canonInstant, "seen": canonInstant, "day": "2020-01-02", "trace": lowerUUID,
		"words": []any{"w"}, "stamps": []any{canonInstant}, "days": []any{"2020-01-02"}, "traces": []any{lowerUUID},
	}, root.Properties().Clone())
	child := slices.Collect(root.Composed("STEPS"))[0]
	assert.Equal(t, graph.FormatKey(canonInstant), child.PrimaryKey().String())
	assert.Equal(t, object{"at": canonInstant, "seen": canonInstant}, child.Properties().Clone())
	assert.Equal(t, object{"noted": canonInstant}, slices.Collect(loaded.Edges())[0].Properties().Clone())
	assert.Equal(t, object{"noted": canonInstant}, slices.Collect(loaded.Unresolved())[0].Properties().Clone())
	assert.Equal(t, object{"at": canonInstant, "seen": canonInstant}, slices.Collect(loaded.Duplicates())[0].Instance().Properties().Clone())
}

// The edge property is the schema's one canonicalizing kind.
func TestRebuild_CanonicalizesWhereOnlyAnEdgePropertyHasAForm(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), `schema "cited"

type Note {
	id String primary
	--> CITES (many) Note {
		seen_at Timestamp
	}
}
`, "cited.yammm")
	require.NoError(t, err)
	note := mustTypeID(t, s, "Note")
	snap := snappartstest.Loaded(t, s, snapparts.Parts{
		Instances: []snapparts.Instance{{TypeID: note, PrimaryKey: wrapKey("n"), Properties: wrapProps(object{"id": "n"})}},
		Edges: []snapparts.Edge{{
			Relation: "CITES", SourceType: note, SourceKey: wrapKey("n"), TargetKey: wrapKey("n"), Properties: wrapProps(object{"seen_at": rawInstant}),
		}},
	})
	assert.Equal(t, []string{`Note["n"] CITES Note["n"] map[seen_at:` + canonInstant + `]`}, edgesOf(snap))
}

// A read does not validate a document, so one that holds what no validator stores must load.
func TestRebuild_KeepsWhatItCannotRender(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "runs")
	run := mustTypeID(t, s, "Run")
	props := object{"at": "not a time", "seen": "not a time either", "trace": "not a UUID"}
	snap := snappartstest.Loaded(t, s, snapparts.Parts{Instances: []snapparts.Instance{
		{TypeID: run, PrimaryKey: wrapKey("not a time"), Properties: wrapProps(props)},
	}})
	inst, ok := snap.InstanceByKey(run, `["not a time"]`)
	require.True(t, ok)
	assert.Equal(t, props, inst.Properties().Clone())
}

// A component after one its constraint cannot render is still held to the text its kind stores.
func TestRebuild_JudgesTheKeyComponentsAfterOneItCannotRender(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), "schema \"m\"\n\ntype C {\n\tb Timestamp primary\n\tc UUID primary\n}\n", "m.yammm")
	require.NoError(t, err)
	parts := func(id string) snapparts.Parts {
		return snapparts.Parts{Instances: []snapparts.Instance{{
			TypeID: mustTypeID(t, s, "C"), PrimaryKey: wrapKey("not a time", id), Properties: wrapProps(object{"b": "not a time", "c": upperUUID}),
		}}}
	}
	assert.Equal(t, []string{`C["not a time","` + lowerUUID + `"]`}, instancesOf(snappartstest.Loaded(t, s, parts(lowerUUID))))
	_, err = snapshot.Unmarshal(t.Context(), snappartstest.Document(t, s, parts(upperUUID)), s)
	assert.ErrorIs(t, err, diag.E_SNAPSHOT_MALFORMED)
}

// A document's {} cannot say which empty value the writer held. Only runs has a value to canonicalize.
func TestRebuild_AnEdgeWithNoPropertyHoldsTheZeroProperties(t *testing.T) {
	t.Parallel()
	people, runs := loadSchema(t, "people"), loadSchema(t, "runs")
	for name, inst := range map[string]instance.ValidInstance{
		"people": schematest.Valid(t, people, "Person", object{"id": "p", "mentors": toAll("p", "gone")}),
		"runs":   schematest.Valid(t, runs, "Run", object{"at": rawInstant, "previous": []any{object{"_target_at": rawInstant}, object{"_target_at": "2021-01-01T00:00:00Z"}}}),
	} {
		g := graph.New(map[string]schema.Schema{"people": people, "runs": runs}[name])
		mustAdd(t, g, inst)
		added := g.Snapshot()
		data, err := snapshot.Marshal(t.Context(), added)
		require.NoError(t, err)
		loaded, err := snapshot.Unmarshal(t.Context(), data, added.Schema())
		require.NoError(t, err)
		for _, snap := range []graph.Snapshot{added, loaded} {
			require.Len(t, edgesOf(snap), 1, name)
			require.NotEmpty(t, unresolvedOf(snap), name)
			for e := range snap.Edges() {
				assert.True(t, immutable.IsNilContainer(e.Properties()), name)
			}
			for u := range snap.Unresolved() {
				assert.True(t, immutable.IsNilContainer(u.Properties()), name)
			}
		}
	}
}

func TestRebuild_DuplicatesCostLinearly(t *testing.T) {
	s := loadSchema(t, "runs")
	allocations := func(k int) float64 {
		parts := snapparts.Parts{}
		for i := range k {
			at := time.Unix(int64(i), 0).UTC().Format(time.RFC3339)
			parts.Instances = append(parts.Instances, snapparts.Instance{
				TypeID: mustTypeID(t, s, "Run"), PrimaryKey: wrapKey(at), Properties: wrapProps(object{"at": at}),
			})
		}
		parts.Duplicates = parts.Instances
		doc := snappartstest.Document(t, s, parts)
		return testing.AllocsPerRun(1, func() {
			_, err := snapshot.Unmarshal(t.Context(), doc, s)
			require.NoError(t, err)
		})
	}
	assert.LessOrEqual(t, allocations(400), 6*allocations(100), "allocations at 400 duplicates, where growth near 4 times is linear")
}
