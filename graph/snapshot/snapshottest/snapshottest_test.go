package snapshottest_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot/snapshottest"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

func peopleSchema(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.Load(t.Context(), "testdata/people.yammm")
	require.NoError(t, err)
	return s
}

// part is an instance of typeName at key, whose one property keyed keyName holds it.
func part(t *testing.T, s schema.Schema, typeName, keyName, key string) snapparts.Instance {
	t.Helper()
	typ, ok := s.Type(typeName)
	require.True(t, ok, typeName)
	return snapparts.Instance{
		TypeID: typ.ID(), PrimaryKey: immutable.WrapKey([]any{key}),
		Properties: immutable.WrapProperties(map[string]any{keyName: key}),
	}
}

// recordingTB records Fatalf and Errorf in place of failing the test.
type recordingTB struct {
	testing.TB

	fatals []string
	errors []string
}

func (r *recordingTB) Helper() {}

func (r *recordingTB) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}

func (r *recordingTB) Fatalf(format string, args ...any) {
	r.fatals = append(r.fatals, fmt.Sprintf(format, args...))
}

// The resolved edge needs its target in the snapshot, or it would land in Unresolved.
func TestAssertions_AcceptASnapshotThatRoundTrips(t *testing.T) {
	t.Parallel()
	s := peopleSchema(t)
	person := func(id, employer string) instance.ValidInstance {
		return schematest.Valid(t, s, "Person", map[string]any{"id": id, "name": "n", "employer": map[string]any{"_target_id": employer}})
	}
	snap := snapshottest.BuildSnapshot(t, s,
		schematest.Valid(t, s, "Company", map[string]any{"id": "c1"}), person("p1", "c1"), person("p2", "missing"),
		schematest.Valid(t, s, "Holder", map[string]any{"id": "h1", "accounts": []any{map[string]any{"number": "a1"}}}))
	require.Len(t, slices.Collect(snap.Edges()), 1)
	require.Len(t, slices.Collect(snap.Unresolved()), 1)

	snapshottest.AssertRoundTrip(t, snap)
	snapshottest.AssertDeterministic(t, snap)
	snapshottest.DiffSnapshots(t, snap, snap)
}

func TestDiffSnapshots_SeesEachDifference(t *testing.T) {
	t.Parallel()
	s := peopleSchema(t)
	built := func(instances ...instance.ValidInstance) graph.Snapshot {
		return snapshottest.BuildSnapshot(t, s, instances...)
	}
	person := func(name string, prov instance.Provenance) instance.ValidInstance {
		return schematest.ValidRaw(t, s, "Person", instance.RawInstance{Properties: map[string]any{"id": "p1", "name": name}, Provenance: prov})
	}
	employed := func(employer string) graph.Snapshot {
		return built(schematest.Valid(t, s, "Company", map[string]any{"id": "c1"}), schematest.Valid(t, s, "Company", map[string]any{"id": "c2"}),
			schematest.Valid(t, s, "Person", map[string]any{"id": "p1", "name": "n", "employer": map[string]any{"_target_id": employer}}))
	}
	named := func(name any) graph.Snapshot {
		p1 := part(t, s, "Person", "id", "p1")
		p1.Properties = immutable.WrapProperties(map[string]any{"id": "p1", "name": name})
		return snappartstest.Loaded(t, s, snapparts.Parts{
			Instances:  []snapparts.Instance{p1},
			Unresolved: []snapparts.Unresolved{{SourceType: p1.TypeID, SourceKey: p1.PrimaryKey, Relation: "EMPLOYER", Reason: "absent"}},
		})
	}
	lost := func(missing, absent string) graph.Snapshot {
		m, a := part(t, s, "Person", "id", missing), part(t, s, "Person", "id", absent)
		return snappartstest.Loaded(t, s, snapparts.Parts{
			Instances: []snapparts.Instance{part(t, s, "Person", "id", "p1"), part(t, s, "Person", "id", "p2")},
			Unresolved: []snapparts.Unresolved{
				{SourceType: m.TypeID, SourceKey: m.PrimaryKey, Relation: "EMPLOYER", TargetKey: immutable.WrapKey([]any{"c9"}), Reason: "target_missing"},
				{SourceType: a.TypeID, SourceKey: a.PrimaryKey, Relation: "EMPLOYER", Reason: "absent"},
			},
		})
	}
	reason := func(reason string) graph.Snapshot {
		agency := part(t, s, "Agency", "id", "a1")
		return snappartstest.Loaded(t, s, snapparts.Parts{
			Instances:  []snapparts.Instance{agency},
			Unresolved: []snapparts.Unresolved{{SourceType: agency.TypeID, SourceKey: agency.PrimaryKey, Relation: "CLIENTS", Reason: reason}},
		})
	}
	// A validator gives a child its root's provenance, so a child that alone holds one comes from a document.
	holder := func(withCard bool, prov instance.Provenance) graph.Snapshot {
		root, account := part(t, s, "Holder", "id", "h1"), part(t, s, "Account", "number", "a1")
		account.Provenance = prov
		if withCard {
			account.Composed = map[string][]snapparts.Instance{"CARDS": {part(t, s, "Card", "last4", "4242")}}
		}
		root.Composed = map[string][]snapparts.Instance{"ACCOUNTS": {account}}
		return snappartstest.Loaded(t, s, snapparts.Parts{Instances: []snapparts.Instance{root}})
	}
	none := instance.Provenance{}
	at := func(p path.Path) instance.Provenance { return instance.NewProvenance("feed", p, location.Span{}) }

	for name, pair := range map[string]func() (a, b graph.Snapshot){
		"a property": func() (a, b graph.Snapshot) {
			return built(person("Alice", none)), built(person("Bob", none))
		},
		"an edge's target": func() (a, b graph.Snapshot) {
			return employed("c1"), employed("c2")
		},
		"two integers that are one float64": func() (a, b graph.Snapshot) {
			return named(int64(1<<53 + 1)), named(int64(1 << 53))
		},
		"an integer and an equal float": func() (a, b graph.Snapshot) {
			return named(int64(1)), named(float64(1))
		},
		"a provenance with an empty source name and none": func() (a, b graph.Snapshot) {
			return built(person("Alice", instance.NewProvenance("", path.Root, location.Span{}))), built(person("Alice", none))
		},
		"a provenance's path": func() (a, b graph.Snapshot) {
			return built(person("Alice", at(path.Root.Key("first")))), built(person("Alice", at(path.Root.Key("second"))))
		},
		"the source of an unresolved record": func() (a, b graph.Snapshot) {
			return lost("p1", "p2"), lost("p2", "p1")
		},
		"the reason of an unresolved record": func() (a, b graph.Snapshot) {
			return reason("absent"), reason("empty")
		},
		"a duplicate's property": func() (a, b graph.Snapshot) {
			return built(person("Alice", none), person("Bob", none)), built(person("Alice", none), person("Carol", none))
		},
		"a composed child's own children": func() (a, b graph.Snapshot) {
			return holder(true, none), holder(false, none)
		},
		"a composed child's provenance": func() (a, b graph.Snapshot) {
			return holder(false, at(path.Root)), holder(false, none)
		},
	} {
		a, b := pair()
		again, _ := pair()
		snapshottest.DiffSnapshots(t, a, again)
		probe := &recordingTB{TB: t}
		snapshottest.DiffSnapshots(probe, a, b)
		assert.Len(t, probe.errors, 1, name)
	}
}

func TestBuildSnapshot_FailsOnARefusalButADuplicate(t *testing.T) {
	t.Parallel()
	s := peopleSchema(t)
	refused := &recordingTB{TB: t}
	holder := schematest.Valid(t, s, "Holder", map[string]any{"id": "h1", "accounts": []any{map[string]any{"number": "a1"}}})
	snapshottest.BuildSnapshot(refused, s, slices.Collect(holder.Composed("ACCOUNTS"))...)
	require.Len(t, refused.fatals, 1)
	assert.Contains(t, refused.fatals[0], "instance 0 was refused")

	twice := &recordingTB{TB: t}
	person := schematest.Valid(t, s, "Person", map[string]any{"id": "p1", "name": "Alice"})
	snap := snapshottest.BuildSnapshot(twice, s, person, person)
	assert.Empty(t, twice.fatals)
	assert.Len(t, slices.Collect(snap.Duplicates()), 1)
}
