package graph_test

import (
	"iter"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/schema"
)

const recordIteratorsSource = `schema "iterators"

part type Line {
	sku String primary
}

type Company {
	id String primary
}

type Person {
	id String primary
	--> EMPLOYER (_:many) Company
	--> BOSS (_:one) Company
	*-> LINES (_:many) Line
}
`

func recordIteratorsGraph(t *testing.T, s schema.Schema) *graph.Graph {
	t.Helper()
	ctx := t.Context()
	v := instance.NewValidator(s)
	g := graph.New(s)
	add := func(typeName string, props map[string]any) {
		t.Helper()
		inst, err := v.ValidateOne(ctx, typeName, instance.RawInstance{Properties: props})
		if err != nil {
			t.Fatal(err)
		}
		if err := g.Add(ctx, inst); err != nil {
			t.Fatal(err)
		}
	}
	add("Company", map[string]any{"id": "c1"})
	add("Company", map[string]any{"id": "c2"})
	edges := func(ids ...string) []any {
		out := make([]any, 0, len(ids))
		for _, id := range ids {
			out = append(out, map[string]any{"_target_id": id})
		}
		return out
	}
	lines := []any{map[string]any{"sku": "a"}, map[string]any{"sku": "b"}}
	add("Person", map[string]any{"id": "p1", "employer": edges("c1", "c2", "gone1", "gone2"), "boss": edges("c1")[0], "lines": lines})
	add("Person", map[string]any{"id": "p2"})
	repeated, err := v.ValidateOne(ctx, "Person", instance.RawInstance{Properties: map[string]any{"id": "p2"}})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := g.Add(ctx, repeated); err == nil {
			t.Fatal("a repeated key was accepted")
		}
	}
	return g
}

// wantAscending checks that seq restarts, stops at a break and yields want records whose keys ascend.
func wantAscending[T comparable](t *testing.T, name string, seq iter.Seq[T], key func(T) immutable.Key, want int) {
	t.Helper()
	first := slices.Collect(seq)
	if len(first) != want {
		t.Fatalf("%s yielded %d records, want %d", name, len(first), want)
	}
	if !slices.Equal(first, slices.Collect(seq)) {
		t.Errorf("%s answered differently on its second range", name)
	}
	if !slices.IsSortedFunc(first, func(a, b T) int { return strings.Compare(key(a).String(), key(b).String()) }) {
		t.Errorf("%s yielded its records out of order", name)
	}
	ranged := 0
	for range seq {
		ranged++
		break
	}
	if ranged != 1 {
		t.Errorf("%s ranged %d times after a break, want 1", name, ranged)
	}
}

func TestRecordIterators_RestartStopAtABreakAndYieldInKeyOrder(t *testing.T) {
	s, err := schema.LoadString(t.Context(), recordIteratorsSource, "iterators.yammm")
	if err != nil {
		t.Fatal(err)
	}
	snap := recordIteratorsGraph(t, s).Snapshot()
	instanceKey := func(i graph.Instance) immutable.Key { return i.PrimaryKey() }
	edgeKey := func(e graph.Edge) immutable.Key { return e.Target().PrimaryKey() }

	persons := mustTypeID(t, s, "Person")
	wantAscending(t, "InstancesOf", snap.InstancesOf(persons), instanceKey, 2)
	wantAscending(t, "Instances", snap.Instances(), instanceKey, 4)
	// BOSS sorts before EMPLOYER, which the schema declares first.
	wantAscending(t, "Edges", snap.Edges(), edgeKey, 3)
	p1 := slices.Collect(snap.InstancesOf(persons))[0]
	wantAscending(t, "EdgesFrom", snap.EdgesFrom(p1), edgeKey, 3)
	wantAscending(t, "Composed", p1.Composed("LINES"), instanceKey, 2)
	wantAscending(t, "Duplicates", snap.Duplicates(), func(d graph.Duplicate) immutable.Key { return d.Instance().PrimaryKey() }, 2)
	wantAscending(t, "Unresolved", snap.Unresolved(), func(u graph.UnresolvedEdge) immutable.Key {
		return immutable.WrapKey([]any{u.TargetKey()})
	}, 2)

	var byType []graph.Instance
	for _, id := range snap.Types() {
		byType = slices.AppendSeq(byType, snap.InstancesOf(id))
	}
	assert.True(t, slices.Equal(byType, slices.Collect(snap.Instances())), "Instances holds another order than Types and InstancesOf")
}

func TestSnapshot_SharesNoDuplicateRecordWithAnother(t *testing.T) {
	s, err := schema.LoadString(t.Context(), recordIteratorsSource, "iterators.yammm")
	require.NoError(t, err)
	g := recordIteratorsGraph(t, s)
	first := g.Snapshot()
	for name, other := range map[string]graph.Snapshot{
		"a second snapshot of the graph": g.Snapshot(),
		"a snapshot of an import":        graph.NewFromSnapshot(first).Snapshot(),
	} {
		held := map[graph.Instance]bool{}
		for d := range other.Duplicates() {
			held[d.Instance()], held[d.Conflict()] = true, true
		}
		require.NotEmpty(t, held, name)
		for d := range first.Duplicates() {
			assert.False(t, held[d.Instance()] || held[d.Conflict()], "%s holds the record at %s", name, d.Instance().PrimaryKey())
		}
	}
}

func TestAdd_AnEdgeWithNoPropertyHoldsTheZeroProperties(t *testing.T) {
	for name, s := range map[string]schema.Schema{
		"an association that declares none": testSchemaWithAssociation(t),
		"an edge that states none":          testSchemaWithEdgeProperties(t),
	} {
		g := graph.New(s)
		require.NoError(t, g.Add(t.Context(), schematest.Valid(t, s, "Company", map[string]any{"id": "c1", "name": "n"})))
		require.NoError(t, g.Add(t.Context(), schematest.Valid(t, s, "Person", map[string]any{
			"id": "p1", "name": "n", "employer": map[string]any{"_target_id": "c1"},
		})))
		edges := slices.Collect(g.Snapshot().Edges())
		require.Len(t, edges, 1, name)
		assert.True(t, immutable.IsNilContainer(edges[0].Properties()), name)
	}
}

func TestRebuild_AnUnresolvedEdgeWithNoPropertyHoldsTheZeroProperties(t *testing.T) {
	for name, extra := range map[string]string{
		"a schema with no value to canonicalize": "",
		"a schema with a value to canonicalize":  "at Timestamp\n",
	} {
		t.Run(name, func(t *testing.T) {
			s, err := schema.LoadString(t.Context(), `schema "empty"
type Company {
	id String primary
}
type Person {
	id String primary
	`+extra+`
	--> EMPLOYER (_:many) Company
}
`, "empty.yammm")
			if err != nil {
				t.Fatal(err)
			}
			person := mustTypeID(t, s, "Person")
			snap := rebuild(s, snapparts.Parts{
				Types: []schema.TypeID{person},
				Instances: []snapparts.Instance{{
					TypeID:     person,
					PrimaryKey: immutable.WrapKey([]any{"p1"}),
					Properties: immutable.WrapProperties(map[string]any{"id": "p1"}),
				}},
				Unresolved: []snapparts.Unresolved{{
					SourceType: person,
					SourceKey:  immutable.WrapKey([]any{"p1"}),
					Relation:   "EMPLOYER",
					TargetKey:  immutable.WrapKey([]any{"gone"}),
					Reason:     "target_missing",
					Properties: immutable.WrapProperties(map[string]any{}),
				}},
			})
			held := slices.Collect(snap.Unresolved())
			if len(held) != 1 {
				t.Fatalf("Unresolved yielded %d records, want 1", len(held))
			}
			if !immutable.IsNilContainer(held[0].Properties()) {
				t.Error("the record holds an empty container, want the zero Properties")
			}
		})
	}
}
