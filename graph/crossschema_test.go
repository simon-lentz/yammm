package graph_test

import (
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/internal/instancetest"
	"github.com/simon-lentz/yammm/schema"
)

func TestGraph_StrictResolution_LocalOnly(t *testing.T) {
	mainSchema, commonSchema := testMultiSchemaSetup(t)
	g := graph.New(mainSchema)
	ctx := t.Context()

	user := instancetest.Valid(t, mainSchema, "User", map[string]any{"id": "u1", "username": "alice"})

	addErr := g.Add(ctx, user)
	if err := addErr; err != nil {
		t.Errorf("Add user should succeed: %v", err)
	}

	// Add files an instance by its identity, so an unqualified name does not place it among the main schema's
	// types.
	entityType, _ := commonSchema.Type("Entity")
	entity := instancetest.Valid(t, commonSchema, "Entity", map[string]any{"id": "e1", "name": "Entity 1"})

	if err := g.Add(ctx, entity); err != nil {
		t.Fatalf("Add resolves by identity, so the unqualified name is irrelevant: %s", err)
	}

	snap := g.Snapshot()
	if len(slices.Collect(snap.InstancesOf(tagID(t, mainSchema, "User")))) != 1 {
		t.Errorf("Expected 1 User instance, got %d", len(slices.Collect(snap.InstancesOf(tagID(t, mainSchema, "User")))))
	}
	if n := len(slices.Collect(snap.InstancesOf(entityType.ID()))); n != 1 {
		t.Errorf("Expected the Entity to install under the common schema's identity, got %d", n)
	}
}

func TestGraph_StrictResolution_QualifiedLookup(t *testing.T) {
	mainSchema, _ := testMultiSchemaSetup(t)
	g := graph.New(mainSchema)
	ctx := t.Context()

	entity := instancetest.Valid(t, mainSchema, "c.Entity", map[string]any{"id": "e1", "name": "Entity 1"})

	addErr := g.Add(ctx, entity)
	if err := addErr; err != nil {
		t.Errorf("Add entity should succeed: %v", err)
	}

	snap := g.Snapshot()
	instances := slices.Collect(snap.InstancesOf(tagID(t, mainSchema, "c.Entity")))
	if len(instances) != 1 {
		t.Errorf("Expected 1 c.Entity instance, got %d", len(instances))
	}
}

func TestGraph_InstanceByKey_Qualified(t *testing.T) {
	mainSchema, _ := testMultiSchemaSetup(t)
	g := graph.New(mainSchema)
	ctx := t.Context()

	entity := instancetest.Valid(t, mainSchema, "c.Entity", map[string]any{"id": "e1", "name": "Entity 1"})

	if err := g.Add(ctx, entity); err != nil {
		t.Errorf("Add: %v", err)
	}

	snap := g.Snapshot()

	found, ok := snap.InstanceByKey(tagID(t, mainSchema, "c.Entity"), graph.FormatKey("e1"))
	if !ok {
		t.Error("InstanceByKey should find c.Entity")
	}
	if found.TypeName() != "c.Entity" {
		t.Errorf("Instance type should be c.Entity, got %s", found.TypeName())
	}

	// Another type's identity does not find it.
	_, ok = snap.InstanceByKey(mustTypeID(t, mainSchema, "User"), graph.FormatKey("e1"))
	if ok {
		t.Error("InstanceByKey should not find an instance under another type's identity")
	}
}

func TestGraph_Types_InstanceTagForm(t *testing.T) {
	mainSchema, _ := testMultiSchemaSetup(t)
	g := graph.New(mainSchema)
	ctx := t.Context()

	user := instancetest.Valid(t, mainSchema, "User", map[string]any{"id": "u1", "username": "alice"})

	if err := g.Add(ctx, user); err != nil {
		t.Errorf("Add: %v", err)
	}

	entity := instancetest.Valid(t, mainSchema, "c.Entity", map[string]any{"id": "e1", "name": "Entity 1"})

	if err := g.Add(ctx, entity); err != nil {
		t.Errorf("Add: %v", err)
	}

	snap := g.Snapshot()
	types := snap.Types()

	if len(types) != 2 {
		t.Fatalf("Expected 2 types, got %d: %v", len(types), types)
	}

	got := make([]string, len(types))
	for i, id := range types {
		got[i] = schema.TagForm(mainSchema, id)
	}
	slices.Sort(got)
	want := []string{"User", "c.Entity"}
	if !slices.Equal(got, want) {
		t.Errorf("rendered types = %v, want %v", got, want)
	}
}

func TestGraph_Edge_CrossSchema(t *testing.T) {
	mainSchema, _ := testMultiSchemaSetup(t)
	g := graph.New(mainSchema)
	ctx := t.Context()

	entity := instancetest.Valid(t, mainSchema, "c.Entity", map[string]any{"id": "e1", "name": "Entity 1"})

	if err := g.Add(ctx, entity); err != nil {
		t.Errorf("Add: %v", err)
	}

	user := instancetest.Valid(t, mainSchema, "User", map[string]any{
		"id": "u1", "username": "alice", "entity": map[string]any{"_target_id": "e1"},
	})

	addErr := g.Add(ctx, user)
	if err := addErr; err != nil {
		t.Errorf("Add user should succeed: %v", err)
	}

	snap := g.Snapshot()
	edgeList := slices.Collect(snap.Edges())
	if len(edgeList) != 1 {
		t.Fatalf("Expected 1 edge, got %d", len(edgeList))
	}

	edge := edgeList[0]
	if edge.Source().TypeName() != "User" {
		t.Errorf("Edge source should be User, got %s", edge.Source().TypeName())
	}
	if edge.Target().TypeName() != "c.Entity" {
		t.Errorf("Edge target should be c.Entity, got %s", edge.Target().TypeName())
	}
	if edge.Relation() != "ENTITY" {
		t.Errorf("Edge relation should be entity, got %s", edge.Relation())
	}
}

func TestGraph_MultiImport_Disambiguation(t *testing.T) {
	members := loadClosure(t, "a.yammm", map[string]string{
		"b.yammm": `schema "schema_b"

type Resource {
	id String primary
	nameB String required
}
`,
		"c.yammm": `schema "schema_c"

type Resource {
	id String primary
	nameC String required
}
`,
		"a.yammm": `schema "schema_a"

import "b" as b
import "c" as c

type Container {
	id String primary
}
`,
	})
	schemaA := members["schema_a"]

	g := graph.New(schemaA)
	ctx := t.Context()

	instB := instancetest.Valid(t, schemaA, "b.Resource", map[string]any{"id": "r1", "nameB": "Resource from B"})

	if err := g.Add(ctx, instB); err != nil {
		t.Errorf("Add: %v", err)
	}

	instC := instancetest.Valid(t, schemaA, "c.Resource", map[string]any{"id": "r1", "nameC": "Resource from C"})

	if err := g.Add(ctx, instC); err != nil {
		t.Errorf("Add: %v", err)
	}

	snap := g.Snapshot()

	bInstances := slices.Collect(snap.InstancesOf(tagID(t, schemaA, "b.Resource")))
	if len(bInstances) != 1 {
		t.Errorf("Expected 1 b.Resource, got %d", len(bInstances))
	}

	cInstances := slices.Collect(snap.InstancesOf(tagID(t, schemaA, "c.Resource")))
	if len(cInstances) != 1 {
		t.Errorf("Expected 1 c.Resource, got %d", len(cInstances))
	}

	types := snap.Types()
	if len(types) != 2 {
		t.Errorf("Expected 2 types, got %d: %v", len(types), types)
	}
}
