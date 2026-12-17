package graph_test

import (
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/instancetest"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/schema"
)

// The key is found by its stored text and by another spelling, in a snapshot Add built and in one rebuilt
// from a document's parts.
func TestInstanceByKey_AnySpellingOnEveryPath(t *testing.T) {
	t.Parallel()
	s := callerSpellingSchema(t)
	runID := mustTypeID(t, s, "Run")
	want := graph.FormatKey(canonInstant)

	g := graph.New(s)
	if err := g.Add(t.Context(), runInstance(t, s, rawInstant, "")); err != nil {
		t.Fatalf("add: %s", err)
	}
	built := g.Snapshot()

	rebuilt := rebuild(s, snapparts.Parts{
		Types: []schema.TypeID{runID},
		Instances: []snapparts.Instance{
			{
				TypeID: runID, PrimaryKey: immutable.WrapKey([]any{canonInstant}),
				Properties: immutable.WrapProperties(map[string]any{"at": rawInstant}),
			},
		},
	})

	paths := []struct {
		name string
		snap graph.Snapshot
	}{{"Add", built}, {"rebuild", rebuilt}}
	for _, path := range paths {
		own := slices.Collect(path.snap.InstancesOf(runID))[0].PrimaryKey().String()
		spellings := []struct {
			name, key string
		}{
			{"the instance's own key", own},
			{"FormatKey(canonical)", want},
			{"FormatKey(raw)", graph.FormatKey(rawInstant)},
		}
		for _, sp := range spellings {
			inst, ok := path.snap.InstanceByKey(runID, sp.key)
			if !ok {
				t.Errorf("%s path: InstanceByKey by %s (%s) missed", path.name, sp.name, sp.key)
				continue
			}
			if got := inst.PrimaryKey().String(); got != want {
				t.Errorf("%s path: InstanceByKey by %s found %s, want %s", path.name, sp.name, got, want)
			}
		}
	}
}

// A string ParseKey refuses addresses nothing, for a canonicalizing key and a String key alike.
func TestInstanceByKey_RefusedAddressMisses(t *testing.T) {
	t.Parallel()
	s := callerSpellingSchema(t)
	runID := mustTypeID(t, s, "Run")
	// No instance of the part Step reaches the index, so a lookup of it never reaches the address path.
	tagID := mustTypeID(t, s, "Tag")
	g := graph.New(s)
	if err := g.Add(t.Context(), runInstance(t, s, rawInstant, "")); err != nil {
		t.Fatalf("add: %s", err)
	}
	tag := instancetest.Valid(t, s, "Tag", map[string]any{"name": "t1"})
	if err := g.Add(t.Context(), tag); err != nil {
		t.Fatalf("add tag: %s", err)
	}
	snap := g.Snapshot()
	for _, id := range []schema.TypeID{runID, tagID} {
		// A type with no indexed instance returns before the address path.
		if _, ok := snap.InstanceByKey(id, snapshotSomeKeyOf(t, snap, id)); !ok {
			t.Fatalf("type %s has no indexed instance; the unparseable arm would return at the typeIndex guard", id)
		}
		if inst, ok := snap.InstanceByKey(id, "not an address"); ok || !inst.IsZero() {
			t.Errorf("InstanceByKey(%s, unparseable) = %v, %v; want nil, false", id, inst, ok)
		}
	}
}

// snapshotSomeKeyOf returns the rendered key of one indexed instance of id.
func snapshotSomeKeyOf(t *testing.T, snap graph.Snapshot, id schema.TypeID) string {
	t.Helper()
	insts := slices.Collect(snap.InstancesOf(id))
	if len(insts) == 0 {
		t.Fatalf("type %s holds no instance", id)
	}
	return insts[0].PrimaryKey().String()
}
