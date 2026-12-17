package graph_test

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot/snapshottest"
)

func importTestSchema(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), `schema "import_test"

type Person {
	id String primary
	name String required
	--> EMPLOYER (_:one) Company
}

type Company {
	id String primary
	title String required
}
`, "import.yammm")
	if err != nil {
		t.Fatalf("importTestSchema: %s", err)
	}
	return s
}

func importTestSchemaRequired(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), `schema "import_test_req"

type Person {
	id String primary
	name String required
	--> EMPLOYER (one) Company
}

type Company {
	id String primary
	title String required
}
`, "import_req.yammm")
	if err != nil {
		t.Fatalf("importTestSchemaRequired: %s", err)
	}
	return s
}

func buildSnapshot(t *testing.T, s schema.Schema, instances ...instance.ValidInstance) graph.Snapshot {
	t.Helper()
	return snapshottest.BuildSnapshot(t, s, instances...)
}

func TestNewFromSnapshot_AZeroSnapshotPanics(t *testing.T) {
	t.Parallel()
	if got := yammmtest.AssertPanics(t, func() { graph.NewFromSnapshot(graph.Snapshot{}) }); got != "graph.NewFromSnapshot: zero Snapshot" {
		t.Errorf("panic = %v, want the zero Snapshot message", got)
	}
}

func TestNewFromSnapshot_EmptySnapshot(t *testing.T) {
	t.Parallel()
	s := importTestSchema(t)
	snap := buildSnapshot(t, s)

	g := graph.NewFromSnapshot(snap)
	ctx := context.Background()

	company := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"})
	err := g.Add(ctx, company)
	require.NoError(t, err)

	reSnap := g.Snapshot()
	assert.Len(t, slices.Collect(reSnap.InstancesOf(mustTypeID(t, s, "Company"))), 1)
}

func TestNewFromSnapshot_InstancesIndexed(t *testing.T) {
	t.Parallel()
	s := importTestSchema(t)
	company := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"})
	person := mustValidInstance(t, s, "Person", []any{"p1"}, map[string]any{"id": "p1", "name": "Alice"})
	snap := buildSnapshot(t, s, company, person)

	g := graph.NewFromSnapshot(snap)
	reSnap := g.Snapshot()

	assert.Len(t, slices.Collect(reSnap.InstancesOf(mustTypeID(t, s, "Company"))), 1)
	assert.Len(t, slices.Collect(reSnap.InstancesOf(mustTypeID(t, s, "Person"))), 1)

	inst, ok := reSnap.InstanceByKey(mustTypeID(t, s, "Company"), `["c1"]`)
	require.True(t, ok)
	assert.Equal(t, "Company", inst.TypeName())
}

func TestNewFromSnapshot_EdgesPreserved(t *testing.T) {
	t.Parallel()
	s := importTestSchema(t)
	company := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"})
	person := mustValidInstanceWithEdge(t, s, "Person", []any{"p1"}, map[string]any{"id": "p1", "name": "Alice"}, "EMPLOYER", [][]any{{"c1"}})
	snap := buildSnapshot(t, s, company, person)

	require.Len(t, slices.Collect(snap.Edges()), 1)

	g := graph.NewFromSnapshot(snap)
	reSnap := g.Snapshot()

	require.Len(t, slices.Collect(reSnap.Edges()), 1)
	edge := slices.Collect(reSnap.Edges())[0]
	assert.Equal(t, "EMPLOYER", edge.Relation())
	assert.Equal(t, "Person", edge.Source().TypeName())
	assert.Equal(t, "Company", edge.Target().TypeName())

	personInst, ok := reSnap.InstanceByKey(mustTypeID(t, s, "Person"), `["p1"]`)
	require.True(t, ok)
	edges := slices.Collect(reSnap.EdgesFrom(personInst))
	assert.Len(t, edges, 1)
}

func TestNewFromSnapshot_UnresolvedTargetMissing(t *testing.T) {
	t.Parallel()
	s := importTestSchema(t)

	person := mustValidInstanceWithEdge(t, s, "Person", []any{"p1"}, map[string]any{"id": "p1", "name": "Alice"}, "EMPLOYER", [][]any{{"c1"}})
	snap := buildSnapshot(t, s, person)
	require.Len(t, slices.Collect(snap.Unresolved()), 1)
	assert.Equal(t, graph.ReasonTargetMissing, slices.Collect(snap.Unresolved())[0].Reason())

	g := graph.NewFromSnapshot(snap)
	ctx := context.Background()
	company := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"})
	err := g.Add(ctx, company)
	require.NoError(t, err)

	reSnap := g.Snapshot()

	assert.Len(t, slices.Collect(reSnap.Edges()), 1)
	assert.Empty(t, slices.Collect(reSnap.Unresolved()))
}

func TestNewFromSnapshot_UnresolvedAbsentEmpty(t *testing.T) {
	t.Parallel()
	s := importTestSchemaRequired(t)

	person := mustValidInstance(t, s, "Person", []any{"p1"}, map[string]any{"id": "p1", "name": "Alice"})
	snap := buildSnapshot(t, s, person)
	require.GreaterOrEqual(t, len(slices.Collect(snap.Unresolved())), 1)

	var absentFound bool
	for u := range snap.Unresolved() {
		if u.Reason() == graph.ReasonAbsent || u.Reason() == graph.ReasonEmpty {
			absentFound = true
		}
	}
	require.True(t, absentFound, "expected absent or empty unresolved edge")

	g := graph.NewFromSnapshot(snap)
	reSnap := g.Snapshot()

	var reAbsentFound bool
	for u := range reSnap.Unresolved() {
		if u.Reason() == graph.ReasonAbsent || u.Reason() == graph.ReasonEmpty {
			reAbsentFound = true
		}
	}
	assert.True(t, reAbsentFound, "absent/empty unresolved should survive import round-trip")
}

func TestNewFromSnapshot_DuplicatesPreserved(t *testing.T) {
	t.Parallel()
	s := importTestSchema(t)

	c1a := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"})
	c1b := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Beta"})
	snap := buildSnapshot(t, s, c1a, c1b)
	require.Len(t, slices.Collect(snap.Duplicates()), 1)

	g := graph.NewFromSnapshot(snap)
	reSnap := g.Snapshot()

	assert.Len(t, slices.Collect(reSnap.Duplicates()), 1)
	assert.Equal(t, "Company", slices.Collect(reSnap.Duplicates())[0].Instance().TypeName())
}

func TestNewFromSnapshot_AddAfterImport_NewType(t *testing.T) {
	t.Parallel()
	s := importTestSchema(t)

	person := mustValidInstance(t, s, "Person", []any{"p1"}, map[string]any{"id": "p1", "name": "Alice"})
	snap := buildSnapshot(t, s, person)

	g := graph.NewFromSnapshot(snap)
	ctx := context.Background()

	company := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"})
	err := g.Add(ctx, company)
	require.NoError(t, err)

	reSnap := g.Snapshot()
	assert.Len(t, slices.Collect(reSnap.InstancesOf(mustTypeID(t, s, "Person"))), 1)
	assert.Len(t, slices.Collect(reSnap.InstancesOf(mustTypeID(t, s, "Company"))), 1)
}

func TestNewFromSnapshot_AddAfterImport_DuplicatePK(t *testing.T) {
	t.Parallel()
	s := importTestSchema(t)

	company := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"})
	snap := buildSnapshot(t, s, company)

	g := graph.NewFromSnapshot(snap)
	ctx := context.Background()

	dup := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Beta"})
	err := g.Add(ctx, dup)
	require.Error(t, err)

	reSnap := g.Snapshot()
	assert.Len(t, slices.Collect(reSnap.InstancesOf(mustTypeID(t, s, "Company"))), 1)
	assert.Len(t, slices.Collect(reSnap.Duplicates()), 1)
}

func TestNewFromSnapshot_AddAfterImport_EdgeResolution(t *testing.T) {
	t.Parallel()
	s := importTestSchema(t)

	company := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"})
	snap := buildSnapshot(t, s, company)

	g := graph.NewFromSnapshot(snap)
	ctx := context.Background()

	person := mustValidInstanceWithEdge(t, s, "Person", []any{"p1"}, map[string]any{"id": "p1", "name": "Alice"}, "EMPLOYER", [][]any{{"c1"}})
	err := g.Add(ctx, person)
	require.NoError(t, err)

	reSnap := g.Snapshot()
	assert.Len(t, slices.Collect(reSnap.Edges()), 1)
	assert.Equal(t, "EMPLOYER", slices.Collect(reSnap.Edges())[0].Relation())
}

func TestNewFromSnapshot_CrossResolution(t *testing.T) {
	t.Parallel()
	s := importTestSchema(t)

	person := mustValidInstanceWithEdge(t, s, "Person", []any{"p1"}, map[string]any{"id": "p1", "name": "Alice"}, "EMPLOYER", [][]any{{"c1"}})
	snap := buildSnapshot(t, s, person)
	require.Len(t, slices.Collect(snap.Unresolved()), 1)
	require.Empty(t, slices.Collect(snap.Edges()))

	g := graph.NewFromSnapshot(snap)
	ctx := context.Background()
	company := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"})
	err := g.Add(ctx, company)
	require.NoError(t, err)

	reSnap := g.Snapshot()
	assert.Len(t, slices.Collect(reSnap.Edges()), 1, "pending edge should be resolved")
	assert.Empty(t, slices.Collect(reSnap.Unresolved()), "no unresolved edges should remain")
	assert.Equal(t, "EMPLOYER", slices.Collect(reSnap.Edges())[0].Relation())
	assert.Equal(t, `["p1"]`, slices.Collect(reSnap.Edges())[0].Source().PrimaryKey().String())
	assert.Equal(t, `["c1"]`, slices.Collect(reSnap.Edges())[0].Target().PrimaryKey().String())
}

func TestNewFromSnapshot_RoundTripFidelity(t *testing.T) {
	t.Parallel()
	s := importTestSchema(t)

	company := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"})
	person := mustValidInstanceWithEdge(t, s, "Person", []any{"p1"}, map[string]any{"id": "p1", "name": "Alice"}, "EMPLOYER", [][]any{{"c1"}})
	original := buildSnapshot(t, s, company, person)

	g := graph.NewFromSnapshot(original)
	reconstructed := g.Snapshot()

	snapshottest.DiffSnapshots(t, original, reconstructed)
}

func TestNewFromSnapshot_Independence(t *testing.T) {
	t.Parallel()
	s := importTestSchema(t)

	company := mustValidInstance(t, s, "Company", []any{"c1"}, map[string]any{"id": "c1", "title": "Acme"})
	snap := buildSnapshot(t, s, company)

	g := graph.NewFromSnapshot(snap)
	ctx := context.Background()

	person := mustValidInstance(t, s, "Person", []any{"p1"}, map[string]any{"id": "p1", "name": "Alice"})
	if err := g.Add(ctx, person); err != nil {
		t.Errorf("Add: %v", err)
	}

	assert.Empty(t, slices.Collect(snap.InstancesOf(mustTypeID(t, s, "Person"))), "original snapshot should not be modified")
	assert.Len(t, slices.Collect(snap.InstancesOf(mustTypeID(t, s, "Company"))), 1)
}
