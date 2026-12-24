//go:build neo4j_integration

package integration

import (
	"context"
	"path/filepath"
	"testing"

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

// Only a server can check the statement and the spelling of a type, a union's member order included.
func TestRelationshipElements_ExecuteAndReadBackInSync(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRelationshipSchema(t)
	applySchemaDDL(t, ctx, a, s)

	plan := liveDiff(t, ctx, a, s)
	requireCleanPlan(t, plan)
	if !isEnterprise(t, ctx) {
		assert.Empty(t, plan.GraphType.Match)
		return
	}
	assert.Len(t, plan.GraphType.Match, 9)
	funds := named(t, n4j.RemoteElements(readConstraints(t, ctx)), func(e n4j.RemoteElement) bool { return e.LabelOrType == "FUNDS" })
	assert.Equal(t, []cypher.ElementProperty{
		{Name: "amount", TypeExpr: "BOOLEAN | STRING | INTEGER | FLOAT | DATE | ZONED DATETIME", Required: true},
	}, funds.Properties)
	assert.Equal(t, [2]string{"", "rc__Person"}, [2]string{funds.Source, funds.Target}, "six types write FUNDS")
}

// The FUNDS edges of Company and Bank fit one union of types. An edge that breaks one rule is refused, and
// its copy between the declared types is not.
func TestRelationshipElements_HoldTheWritePathsEdges(t *testing.T) {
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

	const (
		edge   = "MATCH (from:rc__Company)-[r:EMPLOYS]->(to:rc__Person) "
		copied = " SET e = properties(r)"
	)
	run(t, ctx, edge+"CREATE (from)-[e:EMPLOYS]->(to)"+copied)
	for _, broken := range []string{
		edge + "CREATE (to)-[e:EMPLOYS]->(to)" + copied,
		edge + "CREATE (from)-[e:EMPLOYS]->(from)" + copied,
		edge + "REMOVE r.role",
		edge + "SET r.grade = 'three'",
	} {
		require.ErrorContains(t, answer(t, ctx, broken), "ConstraintValidationFailed", broken)
	}
}
