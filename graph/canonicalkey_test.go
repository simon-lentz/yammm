package graph_test

import (
	"slices"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/internal/instancetest"
	"github.com/simon-lentz/yammm/schema"
)

// An edge resolves against a target whose Timestamp key is another spelling of the same instant.
func TestGraph_EdgeResolvesAcrossKeySpellings(t *testing.T) {
	s, loadErr := schema.LoadString(t.Context(), `schema "linked"

type Event {
	observed_at Timestamp primary
}

type Note {
	id String primary
	--> ABOUT (one) Event
}
`, "linked.yammm")
	if loadErr != nil {
		t.Fatalf("schema: %s", loadErr)
	}

	parsed, err := time.Parse(time.RFC3339, "2020-01-02T03:04:05Z")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	event := instancetest.Valid(t, s, "Event", map[string]any{"observed_at": parsed})

	note := instancetest.Valid(t, s, "Note", map[string]any{
		"id":    "n1",
		"about": map[string]any{"_target_observed_at": "2020-01-02T03:04:05+00:00"},
	})

	g := graph.New(s)
	if err := g.Add(t.Context(), event); err != nil {
		t.Fatalf("add event: %s", err)
	}
	if err := g.Add(t.Context(), note); err != nil {
		t.Fatalf("add note: %s", err)
	}

	snap := g.Snapshot()
	if n := len(slices.Collect(snap.Unresolved())); n != 0 {
		t.Errorf("the edge did not resolve across two spellings of one instant: %d unresolved", n)
		for u := range snap.Unresolved() {
			t.Logf("  unresolved: %s -> %s reason=%s", u.Relation(), u.TargetKey(), u.Reason())
		}
	}
	if n := len(slices.Collect(snap.Edges())); n != 1 {
		t.Errorf("edges = %d, want 1", n)
	}
}

// A Timestamp is stored as text on a root, on a composed child's key and on its other property.
func TestAdd_HoldsTheStoredFormAtEveryPropertyPosition(t *testing.T) {
	t.Parallel()
	s := loadSchemaAt(t, `schema "composed_spelling"

type Run {
	id String primary
	started_at Timestamp
	*-> SAMPLES (_:many) Sample
}

part type Sample {
	at Timestamp primary
}
`, "composed_spelling.yammm")
	runID := mustTypeID(t, s, "Run")

	const when = "2020-01-02T03:04:05+00:00"
	const wantText = "2020-01-02T03:04:05Z"

	run := instancetest.Valid(t, s, "Run", map[string]any{
		"id":         "r1",
		"started_at": when,
		"samples":    []any{map[string]any{"at": when}},
	})

	g := graph.New(s)
	if err := g.Add(t.Context(), run); err != nil {
		t.Fatalf("add: %s", err)
	}
	snap := g.Snapshot()
	root := slices.Collect(snap.InstancesOf(runID))[0]
	assertProp(t, root.Properties(), "started_at", wantText)
	child := slices.Collect(root.Composed("SAMPLES"))[0]
	assertProp(t, child.Properties(), "at", wantText)
	if got, want := child.PrimaryKey().String(), graph.FormatKey(wantText); got != want {
		t.Errorf("child key = %s, want %s", got, want)
	}
}
