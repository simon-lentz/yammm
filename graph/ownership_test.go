package graph_test

import (
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/graph"
)

func TestGraph_SnapshotIsolation(t *testing.T) {
	s := testSchemaWithComposition(t)
	g := graph.New(s)
	ctx := t.Context()

	child1 := partData(t, s, "Child",
		[]any{"c1"}, map[string]any{"name": "Child 1"})
	child2 := partData(t, s, "Child",
		[]any{"c2"}, map[string]any{"name": "Child 2"})
	parent := parentWith(t, s, "Parent", []any{"p1"}, map[string]any{"name": "Parent 1"}, "CHILDREN", child1, child2)
	if err := g.Add(ctx, parent); err != nil {
		t.Fatalf("Add should succeed: %v", err)
	}

	snap1 := g.Snapshot()
	snap2 := g.Snapshot()

	parents1 := slices.Collect(snap1.InstancesOf(mustTypeID(t, s, "Parent")))
	parents2 := slices.Collect(snap2.InstancesOf(mustTypeID(t, s, "Parent")))

	if len(parents1) != 1 || len(parents2) != 1 {
		t.Fatalf("Expected 1 parent in each snapshot, got %d and %d", len(parents1), len(parents2))
	}

	if parents1[0] == parents2[0] {
		t.Error("Different snapshots should NOT share instance pointers")
	}

	if parents1[0].PrimaryKey().String() != parents2[0].PrimaryKey().String() {
		t.Error("Instances should have equivalent primary keys")
	}
	if parents1[0].TypeName() != parents2[0].TypeName() {
		t.Error("Instances should have equivalent type names")
	}

	parents1Again := slices.Collect(snap1.InstancesOf(mustTypeID(t, s, "Parent")))
	if parents1[0] != parents1Again[0] {
		t.Error("Same snapshot should return same instance pointer")
	}

	nameVal, ok := parents1[0].Property("name")
	if !ok {
		t.Fatal("Expected name property on parent")
	}
	name, ok := nameVal.AsString()
	if !ok || name != "Parent 1" {
		t.Errorf("Expected parent name 'Parent 1', got %q", name)
	}

	children := slices.Collect(parents1[0].Composed("CHILDREN"))
	if children == nil {
		t.Fatal("Expected children composition on parent")
	}
	if len(children) != 2 {
		t.Errorf("Expected 2 children, got %d", len(children))
	}
}

func TestGraph_ComposedChildAccess(t *testing.T) {
	s := testSchemaWithComposition(t)
	g := graph.New(s)
	ctx := t.Context()

	child1 := partData(t, s, "Child",
		[]any{"c1"}, map[string]any{"name": "First Child"})
	child2 := partData(t, s, "Child",
		[]any{"c2"}, map[string]any{"name": "Second Child"})
	child3 := partData(t, s, "Child",
		[]any{"c3"}, map[string]any{"name": "Third Child"})

	parent := parentWith(t, s, "Parent", []any{"p1"}, map[string]any{"name": "Parent 1"}, "CHILDREN", child1, child2, child3)
	if err := g.Add(ctx, parent); err != nil {
		t.Errorf("Add should succeed: %v", err)
	}

	snap := g.Snapshot()
	parents := slices.Collect(snap.InstancesOf(mustTypeID(t, s, "Parent")))
	if len(parents) != 1 {
		t.Fatalf("Expected 1 parent, got %d", len(parents))
	}

	children := slices.Collect(parents[0].Composed("CHILDREN"))
	if children == nil {
		t.Fatal("Expected children composition")
	}
	if len(children) != 3 {
		t.Fatalf("Expected 3 children, got %d", len(children))
	}

	expectedNames := map[string]string{
		"c1": "First Child",
		"c2": "Second Child",
		"c3": "Third Child",
	}

	for _, child := range children {
		pkStr := child.PrimaryKey().String()

		nameVal, ok := child.Property("name")
		if !ok {
			t.Errorf("Child %s missing name property", pkStr)
			continue
		}
		name, ok := nameVal.AsString()
		if !ok {
			t.Errorf("Child %s name is not a string", pkStr)
			continue
		}

		var expectedName string
		for key, expected := range expectedNames {
			if pkStr == graph.FormatKey(key) {
				expectedName = expected
				break
			}
		}

		if name != expectedName {
			t.Errorf("Child %s: expected name %q, got %q", pkStr, expectedName, name)
		}
	}
}

func TestGraph_InstanceReferencePreservation(t *testing.T) {
	s := testSchema(t)
	g := graph.New(s)
	ctx := t.Context()

	person := mustValidInstance(t, s, "Person",
		[]any{"alice"}, map[string]any{"name": "Alice"})

	if err := g.Add(ctx, person); err != nil {
		t.Errorf("Add: %v", err)
	}

	snap := g.Snapshot()
	instances1 := slices.Collect(snap.InstancesOf(mustTypeID(t, s, "Person")))
	instances2 := slices.Collect(snap.InstancesOf(mustTypeID(t, s, "Person")))

	if len(instances1) != 1 || len(instances2) != 1 {
		t.Fatalf("Expected 1 instance each time, got %d and %d", len(instances1), len(instances2))
	}

	if instances1[0] != instances2[0] {
		t.Error("Expected same instance reference from multiple InstancesOf calls on same snapshot")
	}

	snap2 := g.Snapshot()
	instances3 := slices.Collect(snap2.InstancesOf(mustTypeID(t, s, "Person")))
	if instances1[0] == instances3[0] {
		t.Error("Different snapshots should NOT share instance pointers")
	}

	if instances1[0].PrimaryKey().String() != instances3[0].PrimaryKey().String() {
		t.Error("Instances should have equivalent primary keys")
	}

	nameVal, ok := instances1[0].Property("name")
	if !ok {
		t.Fatal("Expected name property")
	}
	name, ok := nameVal.AsString()
	if !ok || name != "Alice" {
		t.Errorf("Expected name 'Alice', got %q", name)
	}
}

// An edge's ends are the records [Snapshot.InstanceByKey] returns.
func TestSnapshot_EdgeInstanceConsistency(t *testing.T) {
	s := testSchemaWithAssociation(t)
	g := graph.New(s)
	ctx := t.Context()

	company := mustValidInstance(t, s, "Company",
		[]any{"acme"}, map[string]any{"name": "ACME Corp"})
	if err := g.Add(ctx, company); err != nil {
		t.Errorf("Add: %v", err)
	}

	person := mustValidInstanceWithEdge(t, s, "Person",
		[]any{"alice"}, map[string]any{"name": "Alice"},
		"EMPLOYER", [][]any{{"acme"}})
	if err := g.Add(ctx, person); err != nil {
		t.Errorf("Add: %v", err)
	}

	snap := g.Snapshot()

	company1, ok := snap.InstanceByKey(mustTypeID(t, s, "Company"), graph.FormatKey("acme"))
	if !ok {
		t.Fatal("Expected to find Company by key")
	}
	person1, ok := snap.InstanceByKey(mustTypeID(t, s, "Person"), graph.FormatKey("alice"))
	if !ok {
		t.Fatal("Expected to find Person by key")
	}

	edges := slices.Collect(snap.Edges())
	if len(edges) != 1 {
		t.Fatalf("Expected 1 edge, got %d", len(edges))
	}

	edge := edges[0]

	if edge.Source() != person1 {
		t.Error("Edge source should be same pointer as InstanceByKey result")
	}
	if edge.Target() != company1 {
		t.Error("Edge target should be same pointer as InstanceByKey result")
	}

	snap2 := g.Snapshot()
	edges2 := slices.Collect(snap2.Edges())
	if len(edges2) != 1 {
		t.Fatalf("Expected 1 edge in snap2, got %d", len(edges2))
	}

	if edges[0].Source() == edges2[0].Source() {
		t.Error("Different snapshots should NOT share edge source pointers")
	}
	if edges[0].Target() == edges2[0].Target() {
		t.Error("Different snapshots should NOT share edge target pointers")
	}
}
