//go:build neo4j_integration

package integration

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	neo4jdriver "github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	n4j "github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

func loadRelationshipSchema(t *testing.T) schema.Schema {
	t.Helper()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)
	s, res := schema.Load(context.Background(), filepath.Join("testdata", "relationships.yammm"))
	if res != nil {
		t.Fatalf("loading the relationship schema: %v", res)
	}
	return s
}

// isRelationshipKind reports whether k constrains a relationship type.
func isRelationshipKind(k cypher.ConstraintKind) bool {
	return k == cypher.ConstraintRelationshipNotNull || k == cypher.ConstraintRelationshipType
}

// Every relationship constraint the adapter emits executes, SHOW CONSTRAINTS
// reports it as a RELATIONSHIP row of its kind with the type expression the
// adapter wrote, a union's members in the order written, and the diff then
// reads the database as in sync. The statement and the propertyType spelling
// are claims only a server can check, under CYPHER 5 on 5.26 and CYPHER 25 on
// 2026.05.
func TestRelationshipConstraints_ExecuteAndReadBackInSync(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRelationshipSchema(t)
	applySchemaDDL(t, ctx, a, s)

	desired, err := a.Constraints(s)
	if err != nil {
		t.Fatalf("Constraints: %v", err)
	}
	var rel []cypher.Constraint
	for _, c := range desired {
		if isRelationshipKind(c.Kind) {
			rel = append(rel, c)
		}
	}
	if !isEnterprise(t, ctx) {
		if len(rel) != 0 {
			t.Errorf("Community emitted %d relationship constraints", len(rel))
		}
		requireCleanPlan(t, liveDiff(t, ctx, a, s))
		return
	}
	if len(rel) != 18 {
		t.Fatalf("emitted %d relationship constraints, want a NOT NULL and a type constraint for each of 9 properties", len(rel))
	}
	if i := slices.IndexFunc(rel, func(c cypher.Constraint) bool { return c.Name == "FUNDS_amount_rel_type" }); i < 0 || rel[i].TypeExpr != "STRING | INTEGER" {
		t.Errorf("no FUNDS_amount_rel_type over STRING | INTEGER in %+v", rel)
	}

	rows := readConstraints(t, ctx)
	for _, c := range rel {
		i := slices.IndexFunc(rows, func(rc n4j.RemoteConstraint) bool { return rc.Name == c.Name })
		if i < 0 {
			t.Errorf("SHOW CONSTRAINTS reports no row named %s", c.Name)
			continue
		}
		rc := rows[i]
		if rc.EntityType != "RELATIONSHIP" || !slices.Equal(rc.LabelsOrTypes, []string{c.LabelOrType}) || !slices.Equal(rc.Properties, c.Properties) {
			t.Errorf("%s: row %+v, want a RELATIONSHIP row on %s(%v)", c.Name, rc, c.LabelOrType, c.Properties)
		}
		if rc.Type != c.Kind.String() {
			t.Errorf("%s: SHOW CONSTRAINTS type %q, want %q", c.Name, rc.Type, c.Kind.String())
		}
		if c.Kind == cypher.ConstraintRelationshipType && rc.PropertyType != c.TypeExpr {
			t.Errorf("%s: propertyType %q, want %q", c.Name, rc.PropertyType, c.TypeExpr)
		}
	}
	requireCleanPlan(t, liveDiff(t, ctx, a, s))
}

// An edge the write path writes holds every relationship constraint: each
// coerced edge property is stored as the type its constraint names, and the
// FUNDS edges of Company and Bank hold one union over INTEGER and STRING. A NOT NULL
// whose property an edge lacks is refused, the precondition the neo4j package
// doc's Applying a Plan section states.
func TestRelationshipConstraints_HoldTheWritePathsEdges(t *testing.T) {
	ctx := context.Background()
	driver(t)
	requireEnterprise(t, ctx)
	clean := func() {
		run(t, ctx, "MATCH (n) WHERE any(l IN labels(n) WHERE l STARTS WITH 'rc__') DETACH DELETE n")
	}
	clean()
	dropAll(t, ctx)
	t.Cleanup(func() { clean(); dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRelationshipSchema(t)
	applySchemaDDL(t, ctx, a, s)

	v := instance.NewValidator(s)
	g := graph.New(s)
	for typ, props := range map[string]map[string]any{
		"Person": {"person_id": "p1"},
		"Company": {"company_id": "c1", "employs": []any{map[string]any{
			"_target_person_id": "p1",
			"role":              "engineer",
			"grade":             3,
			"rate":              1.5,
			"active":            true,
			"since":             "2024-01-02",
			"hired_at":          "2024-01-02T03:04:05Z",
			"badge":             "6f1c5d1e-8a5b-4c1d-9a2e-0b6c1f3d2e4a",
			"level":             "a",
		}}, "funds": []any{map[string]any{"_target_person_id": "p1", "amount": 10}}},
		"Bank": {"bank_id": "b1", "funds": []any{map[string]any{"_target_person_id": "p1", "amount": "ten"}}},
	} {
		valid, err := v.ValidateOne(ctx, typ, instance.RawInstance{Properties: props})
		if err != nil {
			t.Fatalf("validate %s: %v", typ, err)
		}
		if err := g.Add(ctx, valid); err != nil {
			t.Fatalf("graph.Add %s: %v", typ, err)
		}
	}
	snap := g.Snapshot()
	nodes, err := n4j.NodeQueries(ctx, a, snap)
	if err != nil {
		t.Fatalf("NodeQueries: %v", err)
	}
	for _, q := range nodes {
		execWithParams(t, ctx, q.Statement, q.Params)
	}
	edges, err := n4j.EdgeQueries(ctx, a, snap)
	if err != nil {
		t.Fatalf("EdgeQueries: %v", err)
	}
	for _, q := range edges {
		execWithParams(t, ctx, q.Statement, q.Params)
	}
	if n := countRels(t, ctx, "EMPLOYS"); n != 1 {
		t.Fatalf("wrote %d EMPLOYS edges, want 1", n)
	}
	if n := countRels(t, ctx, "FUNDS"); n != 2 {
		t.Fatalf("wrote %d FUNDS edges, want Company's and Bank's", n)
	}

	desired, err := a.Constraints(s)
	if err != nil {
		t.Fatalf("Constraints: %v", err)
	}
	i := slices.IndexFunc(desired, func(c cypher.Constraint) bool { return c.Name == "EMPLOYS_role_rel_not_null" })
	if i < 0 {
		t.Fatal("the schema emitted no EMPLOYS_role_rel_not_null")
	}
	run(t, ctx, cypher.DropConstraintStatement(desired[i].Name))
	run(t, ctx, "MATCH ()-[r:EMPLOYS]->() REMOVE r.role")
	_, err = neo4jdriver.ExecuteQuery(ctx, driver(t), desired[i].Statement, nil, neo4jdriver.EagerResultTransformer)
	if err == nil {
		t.Fatalf("the server created %s while an EMPLOYS edge lacks role", desired[i].Name)
	}
}
