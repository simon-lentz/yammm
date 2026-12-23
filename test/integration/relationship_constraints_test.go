//go:build neo4j_integration

package integration

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	neo4jdriver "github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
	require.NoError(t, res)
	return s
}

func isRelationshipKind(k cypher.ConstraintKind) bool {
	return k == cypher.ConstraintRelationshipNotNull || k == cypher.ConstraintRelationshipType
}

// Only a server can check the statement and the propertyType spelling, a union's member order included.
func TestRelationshipConstraints_ExecuteAndReadBackInSync(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRelationshipSchema(t)
	applySchemaDDL(t, ctx, a, s)

	desired, err := a.Constraints(s)
	require.NoError(t, err)
	var rel []cypher.Constraint
	for _, c := range desired {
		if isRelationshipKind(c.Kind) {
			rel = append(rel, c)
		}
	}
	if !isEnterprise(t, ctx) {
		assert.Empty(t, rel)
		requireCleanPlan(t, liveDiff(t, ctx, a, s))
		return
	}
	require.Len(t, rel, 18)
	i := slices.IndexFunc(rel, func(c cypher.Constraint) bool { return c.Name == "FUNDS_amount_rel_type" })
	require.GreaterOrEqual(t, i, 0, "the schema emitted no FUNDS_amount_rel_type")
	assert.Equal(t, "BOOLEAN | STRING | INTEGER | FLOAT | DATE | ZONED DATETIME", rel[i].TypeExpr)

	rows := readConstraints(t, ctx)
	for _, c := range rel {
		i := slices.IndexFunc(rows, func(rc n4j.RemoteConstraint) bool { return rc.Name == c.Name })
		if !assert.GreaterOrEqual(t, i, 0, "SHOW CONSTRAINTS reports no row named %s", c.Name) {
			continue
		}
		rc := rows[i]
		assert.Equal(t, "RELATIONSHIP", rc.EntityType, c.Name)
		assert.Equal(t, []string{c.LabelOrType}, rc.LabelsOrTypes, c.Name)
		assert.Equal(t, c.Properties, rc.Properties, c.Name)
		assert.Equal(t, c.Kind.String(), rc.Type, c.Name)
		if c.Kind == cypher.ConstraintRelationshipType {
			assert.Equal(t, c.TypeExpr, rc.PropertyType, c.Name)
		}
	}
	requireCleanPlan(t, liveDiff(t, ctx, a, s))
}

// The FUNDS edges of Company and Bank fit one union of types. A NOT NULL whose property an edge lacks is
// refused.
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
		require.NoError(t, err, typ)
		require.NoError(t, g.Add(ctx, valid), typ)
	}
	snap := g.Snapshot()
	nodes, err := n4j.NodeQueries(ctx, a, snap)
	require.NoError(t, err)
	for _, q := range nodes {
		execWithParams(t, ctx, q.Statement, q.Params)
	}
	edges, err := n4j.EdgeQueries(ctx, a, snap)
	require.NoError(t, err)
	for _, q := range edges {
		execWithParams(t, ctx, q.Statement, q.Params)
	}
	require.Equal(t, int64(1), countRels(t, ctx, "EMPLOYS"))
	require.Equal(t, int64(2), countRels(t, ctx, "FUNDS"))

	desired, err := a.Constraints(s)
	require.NoError(t, err)
	i := slices.IndexFunc(desired, func(c cypher.Constraint) bool { return c.Name == "EMPLOYS_role_rel_not_null" })
	require.GreaterOrEqual(t, i, 0, "the schema emitted no EMPLOYS_role_rel_not_null")
	run(t, ctx, cypher.DropConstraintStatement(desired[i].Name))
	run(t, ctx, "MATCH ()-[r:EMPLOYS]->() REMOVE r.role")
	_, err = neo4jdriver.ExecuteQuery(ctx, driver(t), desired[i].Statement, nil, neo4jdriver.EagerResultTransformer)
	require.Error(t, err, desired[i].Name)
}
