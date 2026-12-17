package snapshottest_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/instancetest"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot/snapshottest"
)

func testSchema(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), `schema "snapshottest_self"

type Person {
	id String primary
	name String required
	--> EMPLOYER (one) Company
}

type Company {
	id String primary
}
`, "snapshottest_self.yammm")
	if err != nil {
		t.Fatalf("testSchema: %v", err)
	}
	return s
}

func buildSnapshot(t *testing.T, s schema.Schema, instances ...instance.ValidInstance) graph.Snapshot {
	t.Helper()
	return snapshottest.BuildSnapshot(t, s, instances...)
}

func typeID(t *testing.T, s schema.Schema, name string) schema.TypeID {
	t.Helper()
	typ, ok := s.Type(name)
	if !ok {
		t.Fatalf("%s type missing", name)
	}
	return typ.ID()
}

// compositionSchema declares a two-level composition, so the projection's depth shows.
func compositionSchema(t *testing.T) schema.Schema {
	t.Helper()
	const src = `schema "snaptest"

part type Card {
	last4 String primary
}

part type Account {
	number String primary
	*-> CARDS (_:many) Card
}

type Holder {
	id String primary
	*-> ACCOUNTS (_:many) Account
}
`
	s, err := schema.LoadString(context.Background(), src, "snaptest.yammm")
	if err != nil {
		t.Fatalf("compositionSchema: %v", err)
	}
	return s
}

func company(t *testing.T, s schema.Schema, id string) instance.ValidInstance {
	t.Helper()
	return instancetest.Valid(t, s, "Company", map[string]any{"id": id})
}

func person(t *testing.T, s schema.Schema, id, name, target string) instance.ValidInstance {
	t.Helper()
	return instancetest.Valid(t, s, "Person", map[string]any{
		"id": id, "name": name, "employer": map[string]any{"_target_id": target},
	})
}

// The resolved edge needs its target in the snapshot, or it would land in Unresolved.
func TestRoundTripHelpers(t *testing.T) {
	s := testSchema(t)
	snap := buildSnapshot(
		t, s,
		company(t, s, "c1"),
		person(t, s, "p1", "Alice", "c1"),
		person(t, s, "p2", "Bob", "c-missing"),
	)

	snapshottest.AssertRoundTrip(t, snap)
	snapshottest.AssertDeterministic(t, snap)
	snapshottest.DiffSnapshots(t, snap, snap)
}

// A projection that dropped the edges would drop them from both sides, so every round-trip test would stay
// green.
func TestDiffSnapshots_DetectsEdgeDifference(t *testing.T) {
	s := testSchema(t)
	a := buildSnapshot(
		t, s,
		company(t, s, "c1"), company(t, s, "c2"),
		person(t, s, "p1", "Alice", "c1"),
	)
	b := buildSnapshot(
		t, s,
		company(t, s, "c1"), company(t, s, "c2"),
		person(t, s, "p1", "Alice", "c2"),
	)

	probe := &testing.T{}
	snapshottest.DiffSnapshots(probe, a, b)
	if !probe.Failed() {
		t.Error("DiffSnapshots did not fail on snapshots whose edges differ")
	}
}

func TestDiffSnapshots_DetectsDifference(t *testing.T) {
	s := testSchema(t)
	a := buildSnapshot(t, s, instancetest.Valid(t, s, "Person", map[string]any{"id": "p1", "name": "Alice"}))
	b := buildSnapshot(t, s, instancetest.Valid(t, s, "Person", map[string]any{"id": "p1", "name": "Bob"}))

	probe := &testing.T{}
	snapshottest.DiffSnapshots(probe, a, b)
	if !probe.Failed() {
		t.Error("DiffSnapshots did not fail on differing snapshots")
	}
}

// Two int64 values that differ by 1 above 2^53 are one float64. An int64 and a float64 of equal value differ
// too, since a round trip keeps the dynamic type.
func TestDiffSnapshots_ComparesNumbersExactly(t *testing.T) {
	s := testSchema(t)
	personID := typeID(t, s, "Person")
	key := immutable.WrapKey([]any{"p1"})
	person := func(code any) graph.Snapshot {
		return snappartstest.Loaded(t, s, snapparts.Parts{
			Instances: []snapparts.Instance{{
				TypeID: personID, PrimaryKey: key, Properties: immutable.WrapProperties(map[string]any{"id": "p1", "name": code}),
			}},
			Unresolved: []snapparts.Unresolved{{SourceType: personID, SourceKey: key, Relation: "EMPLOYER", Reason: "absent"}},
		})
	}

	probe := &testing.T{}
	snapshottest.DiffSnapshots(probe, person(int64(1<<53+1)), person(int64(1<<53)))
	if !probe.Failed() {
		t.Error("DiffSnapshots must detect a ±1 corruption of an int64 property above 2^53")
	}

	probe = &testing.T{}
	snapshottest.DiffSnapshots(probe, person(int64(1)), person(float64(1)))
	if !probe.Failed() {
		t.Error("DiffSnapshots must reject an int64/float64 dynamic-type mismatch")
	}
}

// One instance has a provenance with an empty source name, and the other has none.
func TestDiffSnapshots_DistinguishesProvenancePresence(t *testing.T) {
	s := testSchema(t)
	person := func(prov instance.Provenance) graph.Snapshot {
		return buildSnapshot(t, s, instancetest.ValidRaw(t, s, "Person", instance.RawInstance{
			Properties: map[string]any{"id": "p1", "name": "Alice"},
			Provenance: prov,
		}))
	}

	with := person(instance.NewProvenance("", path.Root, location.Span{}))
	without := person(instance.Provenance{})

	probe := &testing.T{}
	snapshottest.DiffSnapshots(probe, with, without)
	if !probe.Failed() {
		t.Error("DiffSnapshots must distinguish empty-named provenance from no provenance")
	}
}

// Only the instance the unresolved edge hangs off differs.
func TestDiffSnapshots_SeparatesUnresolvedBySource(t *testing.T) {
	s := testSchema(t)
	personParts := func(key string) snapparts.Instance {
		return snapparts.Instance{
			TypeID:     typeID(t, s, "Person"),
			PrimaryKey: immutable.WrapKey([]any{key}),
			Properties: immutable.WrapProperties(map[string]any{"id": key}),
		}
	}
	withSource := func(sourceKey, other string) graph.Snapshot {
		return snappartstest.Loaded(t, s, snapparts.Parts{
			Types: []schema.TypeID{typeID(t, s, "Person")},
			Instances: []snapparts.Instance{
				personParts("p1"),
				personParts("p2"),
			},
			Unresolved: []snapparts.Unresolved{{
				SourceType: typeID(t, s, "Person"),
				SourceKey:  immutable.WrapKey([]any{sourceKey}),
				Relation:   "EMPLOYER",
				TargetKey:  immutable.WrapKey([]any{"c99"}),
				Reason:     "target_missing",
			}, {
				SourceType: typeID(t, s, "Person"),
				SourceKey:  immutable.WrapKey([]any{other}),
				Relation:   "EMPLOYER",
				Reason:     "absent",
			}},
		})
	}

	probe := &testing.T{}
	snapshottest.DiffSnapshots(probe, withSource("p1", "p2"), withSource("p2", "p1"))
	if !probe.Failed() {
		t.Error("DiffSnapshots must detect an unresolved edge that moved to a different source instance")
	}
}

func TestDiffSnapshots_SeesAReasonDifference(t *testing.T) {
	s, err := schema.LoadString(t.Context(), "schema \"reasons\"\ntype Person {\n\tid String primary\n\t--> CLIENTS (one:many) Company\n}\ntype Company {\n\tid String primary\n}\n", "reasons.yammm")
	if err != nil {
		t.Fatalf("schema: %s", err)
	}
	withReason := func(reason string) graph.Snapshot {
		return snappartstest.Loaded(t, s, snapparts.Parts{
			Types: []schema.TypeID{typeID(t, s, "Person")},
			Instances: []snapparts.Instance{{
				TypeID:     typeID(t, s, "Person"),
				PrimaryKey: immutable.WrapKey([]any{"p1"}),
				Properties: immutable.WrapProperties(map[string]any{"id": "p1"}),
			}},
			Unresolved: []snapparts.Unresolved{{
				SourceType: typeID(t, s, "Person"),
				SourceKey:  immutable.WrapKey([]any{"p1"}),
				Relation:   "CLIENTS",
				Reason:     reason,
			}},
		})
	}

	probe := &testing.T{}
	snapshottest.DiffSnapshots(probe, withReason("absent"), withReason("empty"))
	if !probe.Failed() {
		t.Error("DiffSnapshots passed two snapshots whose one record differs in its reason")
	}
	probe = &testing.T{}
	snapshottest.DiffSnapshots(probe, withReason("absent"), withReason("absent"))
	if probe.Failed() {
		t.Error("DiffSnapshots reported a difference between identical snapshots")
	}
}

func TestDiffSnapshots_ComparesProvenancePaths(t *testing.T) {
	s := testSchema(t)
	person := func(p path.Path) graph.Snapshot {
		return buildSnapshot(t, s, instancetest.ValidRaw(t, s, "Person", instance.RawInstance{
			Properties: map[string]any{"id": "p1", "name": "Alice"},
			Provenance: instance.NewProvenance("feed", p, location.Span{}),
		}))
	}

	probe := &testing.T{}
	snapshottest.DiffSnapshots(probe, person(path.Root.Key("first")), person(path.Root.Key("second")))
	if !probe.Failed() {
		t.Error("DiffSnapshots must detect two instances whose provenance paths differ")
	}
}

func TestDiffSnapshots_ComparesComposedTreesRecursively(t *testing.T) {
	s := compositionSchema(t)
	// A validator gives a child its root's provenance, so a child that alone holds one comes from a document.
	holder := func(withCard bool, accountProv instance.Provenance) graph.Snapshot {
		account := snapparts.Instance{
			TypeID: typeID(t, s, "Account"), PrimaryKey: immutable.WrapKey([]any{"a1"}),
			Properties: immutable.WrapProperties(map[string]any{"number": "a1"}),
			Provenance: accountProv,
		}
		if withCard {
			account.Composed = map[string][]snapparts.Instance{"CARDS": {{
				TypeID: typeID(t, s, "Card"), PrimaryKey: immutable.WrapKey([]any{"4242"}),
				Properties: immutable.WrapProperties(map[string]any{"last4": "4242"}),
			}}}
		}
		return snappartstest.Loaded(t, s, snapparts.Parts{Instances: []snapparts.Instance{{
			TypeID: typeID(t, s, "Holder"), PrimaryKey: immutable.WrapKey([]any{"h1"}),
			Properties: immutable.WrapProperties(map[string]any{"id": "h1"}),
			Composed:   map[string][]snapparts.Instance{"ACCOUNTS": {account}},
		}}})
	}

	probe := &testing.T{}
	snapshottest.DiffSnapshots(probe, holder(true, instance.Provenance{}), holder(false, instance.Provenance{}))
	if !probe.Failed() {
		t.Error("DiffSnapshots must detect loss of a composed child's own children")
	}

	probe = &testing.T{}
	prov := instance.NewProvenance("feed", path.Root, location.Span{})
	snapshottest.DiffSnapshots(probe, holder(false, prov), holder(false, instance.Provenance{}))
	if !probe.Failed() {
		t.Error("DiffSnapshots must detect loss of a composed child's provenance")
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

func TestBuildSnapshot_FailsOnARefusalButADuplicate(t *testing.T) {
	t.Parallel()
	s := testSchema(t)
	holder, err := schema.LoadString(t.Context(), `schema "holder"

part type P {
	id String primary
}

type H {
	id String primary
	*-> PS (many) P
}
`, "holder.yammm")
	if err != nil {
		t.Fatalf("load the holder: %s", err)
	}
	refused := &recordingTB{TB: t}
	var child instance.ValidInstance
	for c := range instancetest.Valid(t, holder, "H", map[string]any{"id": "h", "ps": []any{map[string]any{"id": "p"}}}).Composed("PS") {
		child = c
	}
	snapshottest.BuildSnapshot(refused, holder, child)
	if len(refused.fatals) != 1 || !strings.Contains(refused.fatals[0], "instance 0 was refused") {
		t.Errorf("a refused fixture: fatals = %q, want one naming instance 0", refused.fatals)
	}

	dup := &recordingTB{TB: t}
	first := instancetest.Valid(t, s, "Person", map[string]any{"id": "p1", "name": "Alice"})
	snap := snapshottest.BuildSnapshot(dup, s, first, first)
	if len(dup.fatals) != 0 || len(slices.Collect(snap.Duplicates())) != 1 {
		t.Errorf("a duplicate fixture: fatals = %q, %d duplicates; want none and one", dup.fatals, len(slices.Collect(snap.Duplicates())))
	}
}
