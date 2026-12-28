//go:build neo4j_integration

package integration

import (
	"context"
	"slices"
	"strings"
	"testing"

	neo4jdriver "github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	n4j "github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// applyPlan runs each slice of the plan's transactions in one transaction.
func applyPlan(t *testing.T, ctx context.Context, plan n4j.Plan) {
	t.Helper()
	require.NoError(t, tryPlan(ctx, neo4jdriver.SessionConfig{}, plan))
	awaitIndexes(t, ctx)
}

func tryPlan(ctx context.Context, as neo4jdriver.SessionConfig, plan n4j.Plan) error {
	session := shared.driver.NewSession(ctx, as)
	defer session.Close(ctx)
	for _, statements := range plan.Transactions() {
		_, err := neo4jdriver.ExecuteWrite(ctx, session, func(tx neo4jdriver.ManagedTransaction) (int, error) {
			for _, statement := range statements {
				result, err := tx.Run(ctx, statement, nil)
				if err != nil {
					return 0, err
				}
				if _, err := result.Consume(ctx); err != nil {
					return 0, err
				}
			}
			return len(statements), nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func liveDiff(t *testing.T, ctx context.Context, a cypher.Config, s schema.Schema) n4j.Plan {
	t.Helper()
	return planAgainst(t, a, s, readConstraints(t, ctx), readIndexes(t, ctx))
}

func planAgainst(t *testing.T, c cypher.Config, s schema.Schema, constraints []n4j.RemoteConstraint, indexes []n4j.RemoteIndex) n4j.Plan {
	t.Helper()
	plan, res := n4j.Diff(c, s, constraints, indexes)
	require.NoError(t, res)
	return plan
}

func readConstraints(t *testing.T, ctx context.Context) []n4j.RemoteConstraint {
	t.Helper()
	constraints, err := n4j.ParseConstraints(query(t, ctx, n4j.ShowConstraints))
	require.NoError(t, err)
	return constraints
}

func readIndexes(t *testing.T, ctx context.Context) []n4j.RemoteIndex {
	t.Helper()
	indexes, err := n4j.ParseIndexes(query(t, ctx, n4j.ShowIndexes))
	require.NoError(t, err)
	return indexes
}

func requireCleanPlan(t *testing.T, plan n4j.Plan) {
	t.Helper()
	g, c, i := plan.GraphType, plan.Constraints, plan.Indexes
	assert.Empty(t, g.Drift)
	assert.Empty(t, g.Create)
	assert.Empty(t, g.Drop)
	assert.Empty(t, c.Drift)
	assert.Empty(t, c.Create)
	assert.Empty(t, c.Drop)
	assert.Empty(t, i.Drift)
	assert.Empty(t, i.Create)
	assert.Empty(t, i.Drop)
	assert.Empty(t, i.Unverified)
}

func loadBlockerSchema(t *testing.T, ctx context.Context, src string) schema.Schema {
	t.Helper()
	s, res := schema.LoadString(ctx, src, "blk.yammm")
	require.NoError(t, res)
	return s
}

// named returns the one declaration of kind among desired.
func named[T any](t *testing.T, desired []T, is func(T) bool) T {
	t.Helper()
	i := slices.IndexFunc(desired, is)
	require.GreaterOrEqual(t, i, 0, "no such declaration among %+v", desired)
	return desired[i]
}

// propertiesOf returns the properties SHOW reports for the object called name, and whether one exists.
func propertiesOf(t *testing.T, ctx context.Context, show, name string) ([]string, bool) {
	t.Helper()
	for _, rec := range query(t, ctx, show+" YIELD name, properties") {
		if rec["name"] != name {
			continue
		}
		raw, _ := rec["properties"].([]any)
		props := make([]string, 0, len(raw))
		for _, p := range raw {
			props = append(props, p.(string))
		}
		return props, true
	}
	return nil, false
}

// An index holds the constraint's name and a RANGE index serves its definition. Each alone keeps the create
// from taking effect.
func TestConstraintCreateBesideEitherOfTwoBlockers_ServerResponse(t *testing.T) {
	ctx := context.Background()
	driver(t)
	t.Cleanup(func() { dropAll(t, ctx) })

	const create = "CREATE CONSTRAINT blk_key IF NOT EXISTS FOR (n:blk__Doc) REQUIRE n.id IS UNIQUE"
	for _, tc := range []struct{ name, blocker string }{
		{"an index holding the name", "CREATE INDEX blk_key FOR (n:blk__Doc) ON (n.z)"},
		{"a RANGE index serving the definition", "CREATE INDEX blk_range FOR (n:blk__Doc) ON (n.id)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dropAll(t, ctx)
			run(t, ctx, tc.blocker)
			t.Logf("server answered %v", answer(t, ctx, create))
			_, created := propertiesOf(t, ctx, "SHOW CONSTRAINTS", "blk_key")
			assert.False(t, created, "the server created blk_key beside %s", tc.name)
		})
	}
}

func TestConstraintDriftBesideTheHolderOfItsName_ConvergesInOneApply(t *testing.T) {
	ctx := context.Background()
	driver(t)
	t.Cleanup(func() { dropAll(t, ctx) })
	dropAll(t, ctx)

	s := loadBlockerSchema(t, ctx, "schema \"blk\"\n\ntype Doc {\n\tid String primary\n}\n")
	a := cypher.Config{Edition: cypher.Community}
	desired, res := a.Constraints(s)
	require.NoError(t, res)
	require.Len(t, desired, 1)
	run(t, ctx, "CREATE INDEX "+desired[0].Name+" FOR (n:"+desired[0].Label+") ON (n.z)")
	run(t, ctx, "CREATE INDEX blk_range FOR (n:"+desired[0].Label+") ON (n.id)")
	awaitIndexes(t, ctx)

	plan := liveDiff(t, ctx, a, s)
	d := plan.Constraints.Drift
	require.Len(t, d, 1)
	require.Equal(t, desired[0].Name+"_2", d[0].Desired.Name)
	require.Len(t, d[0].Blockers.Indexes, 1, "%+v", d[0].Blockers)
	applyPlan(t, ctx, plan)
	requireCleanPlan(t, liveDiff(t, ctx, a, s))
}

// Two nodes share the declared key, so the server refuses its create. When one transaction drops a NODE KEY and
// its create is refused, the server keeps an index of the key's name that nothing owns.
func TestPlan_ARefusedCreateLeavesTheOldKey(t *testing.T) {
	ctx := context.Background()
	driver(t)
	rules := []string{"UNIQUE"}
	if isEnterprise(t, ctx) {
		rules = append(rules, "NODE KEY")
	}
	clean := func() {
		run(t, ctx, "MATCH (n:blk__Doc) DETACH DELETE n")
		dropAll(t, ctx)
	}
	t.Cleanup(clean)
	s := loadBlockerSchema(t, ctx, "schema \"blk\"\n\ntype Doc {\n\tid String primary\n}\n")
	c := newConfig(t, ctx, cypher.Config{})
	desired, err := c.Constraints(s)
	require.NoError(t, err)
	require.Len(t, desired, 1)
	for _, tc := range []struct{ name, old string }{
		{"a key that the plan drops", "blk_code"},
		{"a key that holds the declared name", desired[0].Name},
	} {
		for _, rule := range rules {
			t.Run(tc.name+" "+rule, func(t *testing.T) {
				clean()
				run(t, ctx, "CREATE CONSTRAINT "+tc.old+" FOR (n:blk__Doc) REQUIRE n.code IS "+rule)
				run(t, ctx, "CREATE (:blk__Doc {id: 'a', code: '1'}), (:blk__Doc {id: 'a', code: '2'})")
				require.Error(t, tryPlan(ctx, neo4jdriver.SessionConfig{}, liveDiff(t, ctx, c, s)))
				props, _ := propertiesOf(t, ctx, "SHOW CONSTRAINTS", tc.old)
				assert.Equal(t, []string{"code"}, props)

				run(t, ctx, "MATCH (n:blk__Doc {code: '2'}) DELETE n")
				applyPlan(t, ctx, liveDiff(t, ctx, c, s))
				requireCleanPlan(t, liveDiff(t, ctx, c, s))
			})
		}
	}
}

// vectorIndexStatement returns the statement and the name of the one vector index s declares.
func vectorIndexStatement(t *testing.T, a cypher.Config, s schema.Schema) (stmt, name string) {
	t.Helper()
	desired, res := a.Indexes(s)
	require.NoError(t, res)
	idx := named(t, desired, func(i cypher.Index) bool { return i.Kind == cypher.IndexVector })
	return idx.Statement, idx.Name
}

const (
	vectorSchema4 = "schema \"blk\"\n\ntype Doc {\n\tid String primary\n\tv Vector[4] @vector(cosine)\n}\n"
	vectorSchema3 = "schema \"blk\"\n\ntype Doc {\n\tid String primary\n\tv Vector[3] @vector(cosine)\n}\n"
)

// Another index holds the vector index's name, and a vector index of another dimension its definition.
func TestVectorIndexCreateBesideEitherOfTwoBlockers_ServerResponse(t *testing.T) {
	ctx := context.Background()
	driver(t)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := cypher.Config{}
	want, name := vectorIndexStatement(t, a, loadBlockerSchema(t, ctx, vectorSchema4))
	other, otherName := vectorIndexStatement(t, a, loadBlockerSchema(t, ctx, vectorSchema3))
	for _, tc := range []struct{ name, blocker string }{
		{"an index holding the name", "CREATE INDEX " + name + " FOR (n:blk__Doc) ON (n.q)"},
		{"a vector index of another dimension", strings.Replace(other, otherName, "blk_vec3", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dropAll(t, ctx)
			run(t, ctx, tc.blocker)
			awaitIndexes(t, ctx)
			t.Logf("server answered %v", answer(t, ctx, want))
			props, _ := propertiesOf(t, ctx, "SHOW INDEXES", name)
			assert.NotEqual(t, []string{"v"}, props, "the server created %s beside the blocker", name)
		})
	}
}

func TestVectorDriftWithANameHolder_ConvergesInOneApply(t *testing.T) {
	ctx := context.Background()
	driver(t)
	t.Cleanup(func() { dropAll(t, ctx) })
	dropAll(t, ctx)

	a := newConfig(t, ctx, cypher.Config{})
	s := loadBlockerSchema(t, ctx, vectorSchema4)
	_, name := vectorIndexStatement(t, a, s)
	other, otherName := vectorIndexStatement(t, a, loadBlockerSchema(t, ctx, vectorSchema3))
	run(t, ctx, strings.Replace(other, otherName, "blk_vec3", 1))
	run(t, ctx, "CREATE INDEX "+name+" FOR (n:blk__Doc) ON (n.q)")
	awaitIndexes(t, ctx)

	plan := liveDiff(t, ctx, a, s)
	var vector *n4j.IndexDrift
	for i, d := range plan.Indexes.Drift {
		if d.Desired.Name == name {
			vector = &plan.Indexes.Drift[i]
		}
	}
	require.NotNil(t, vector, "no drift of %s in %+v", name, plan.Indexes.Drift)
	require.Equal(t, 2, len(vector.Blockers.Constraints)+len(vector.Blockers.Indexes), "%+v", vector.Blockers)
	applyPlan(t, ctx, plan)
	requireCleanPlan(t, liveDiff(t, ctx, a, s))
}

// The server accepts a VECTOR index created without vector.dimensions and reports no dimension for it.
func TestVectorIndexWithoutADimension_IsUnverified(t *testing.T) {
	ctx := context.Background()
	driver(t)
	t.Cleanup(func() { dropAll(t, ctx) })
	dropAll(t, ctx)

	a := newConfig(t, ctx, cypher.Config{})
	s := loadBlockerSchema(t, ctx, vectorSchema4)
	_, name := vectorIndexStatement(t, a, s)
	run(t, ctx, "CREATE VECTOR INDEX "+name+" FOR (n:blk__Doc) ON (n.v) OPTIONS {indexConfig: {`vector.similarity_function`: 'cosine'}}")
	awaitIndexes(t, ctx)

	plan := liveDiff(t, ctx, a, s)
	var got *n4j.IndexUnverified
	for i, u := range plan.Indexes.Unverified {
		if u.Desired.Name == name {
			got = &plan.Indexes.Unverified[i]
		}
	}
	require.NotNil(t, got, "%s is not among the unverified: %+v", name, plan.Indexes.Unverified)
	dim, ok := got.Actual.VectorDimensions()
	assert.False(t, ok, "VectorDimensions() = %d, true; want the server to report none", dim)
	assert.Equal(t, "database reported no vector dimension; it was not compared", got.Reason)
}

const crossSideSchema = "schema \"cx\"\n\ntype Doc {\n\tid String primary\n\ttitle String required @index\n\tbody String @index\n\tz Integer\n}\n"

// crossSideNames holds the names crossSideSchema declares.
type crossSideNames struct {
	label, idUnique, titleIdx, bodyIdx string
}

func readCrossSideNames(t *testing.T, s schema.Schema) crossSideNames {
	t.Helper()
	a := cypher.Config{}
	constraints, res := a.Constraints(s)
	require.NoError(t, res)
	require.Len(t, constraints, 1)
	indexes, res := a.Indexes(s)
	require.NoError(t, res)
	over := func(prop string) string {
		return named(t, indexes, func(i cypher.Index) bool { return slices.Equal(i.Properties, []string{prop}) }).Name
	}
	return crossSideNames{label: constraints[0].Label, idUnique: constraints[0].Name, titleIdx: over("title"), bodyIdx: over("body")}
}

func indexIn(indexes []cypher.Index, name string) bool {
	return slices.ContainsFunc(indexes, func(i cypher.Index) bool { return i.Name == name })
}

func indexDriftOn(drift []n4j.IndexDrift, name string) bool {
	return slices.ContainsFunc(drift, func(d n4j.IndexDrift) bool { return d.Desired.Name == name })
}

func constraintIn(constraints []cypher.Constraint, name string) bool {
	return slices.ContainsFunc(constraints, func(c cypher.Constraint) bool { return c.Name == name })
}

// A drop one side of the plan needs can remove an object the other side matched, and each case builds such a
// state.
func TestCrossSidePlan_ConvergesInOneApply(t *testing.T) {
	ctx := context.Background()
	driver(t)
	t.Cleanup(func() { dropAll(t, ctx) })

	s := loadBlockerSchema(t, ctx, crossSideSchema)
	n := readCrossSideNames(t, s)
	for _, tc := range []struct {
		name       string
		enterprise bool
		state      string
		// shape reports whether the first plan holds the cross-side move the case exists for.
		shape func(n4j.Plan) bool
	}{
		{
			name:  "a Drop whose backing index serves a declared index",
			state: "CREATE CONSTRAINT cx_orphan FOR (n:" + n.label + ") REQUIRE n.body IS UNIQUE",
			shape: func(p n4j.Plan) bool {
				return len(p.Constraints.Drop) == 1 && indexIn(p.Indexes.Create, n.bodyIdx)
			},
		},
		{
			name:  "a Drop that holds a declared constraint's name and serves a declared index",
			state: "CREATE CONSTRAINT " + n.idUnique + " FOR (n:" + n.label + ") REQUIRE n.body IS UNIQUE",
			shape: func(p n4j.Plan) bool {
				return constraintIn(p.Constraints.Create, n.idUnique+"_2") && indexIn(p.Indexes.Create, n.bodyIdx)
			},
		},
		{
			name:  "an index realisation that holds a declared constraint's name",
			state: "CREATE INDEX " + n.idUnique + " FOR (n:" + n.label + ") ON (n.title)",
			shape: func(p n4j.Plan) bool {
				return constraintIn(p.Constraints.Create, n.idUnique+"_2") && !indexIn(p.Indexes.Create, n.titleIdx) && len(p.Indexes.Drift) == 0
			},
		},
		{
			name:       "an element's blocker that holds a declared index's name",
			enterprise: true,
			state:      "CREATE CONSTRAINT " + n.bodyIdx + " FOR (n:" + n.label + ") REQUIRE n.title IS NOT NULL",
			shape: func(p n4j.Plan) bool {
				return len(p.GraphType.Drift) == 1 && indexDriftOn(p.Indexes.Drift, n.bodyIdx)
			},
		},
		{
			name:  "a UNIQUE realisation that holds a declared index's name",
			state: "CREATE CONSTRAINT " + n.bodyIdx + " FOR (n:" + n.label + ") REQUIRE n.id IS UNIQUE",
			shape: func(p n4j.Plan) bool {
				return len(p.Constraints.Drift) == 1 && indexDriftOn(p.Indexes.Drift, n.bodyIdx)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.enterprise {
				requireEnterprise(t, ctx)
			}
			dropAll(t, ctx)
			run(t, ctx, tc.state)
			awaitIndexes(t, ctx)

			a := newConfig(t, ctx, cypher.Config{})
			plan := liveDiff(t, ctx, a, s)
			require.True(t, tc.shape(plan), "the first plan does not hold the case's move: constraints %+v, indexes %+v", plan.Constraints, plan.Indexes)
			applyPlan(t, ctx, plan)
			requireCleanPlan(t, liveDiff(t, ctx, a, s))
		})
	}
}

// nodeLookupIndex returns the name of the database's node LOOKUP index, or "" when it has none.
func nodeLookupIndex(t *testing.T, ctx context.Context) string {
	t.Helper()
	for _, rec := range query(t, ctx, "SHOW INDEXES YIELD name, type, entityType WHERE type = 'LOOKUP' AND entityType = 'NODE'") {
		if name, _ := rec["name"].(string); name != "" {
			return name
		}
	}
	return ""
}

// A database holds one node LOOKUP index, so each case renames it and the cleanup restores the original.
func TestLookupIndexHoldingADeclaredName_ConvergesInOneApply(t *testing.T) {
	ctx := context.Background()
	driver(t)
	t.Cleanup(func() { dropAll(t, ctx) })

	s := loadBlockerSchema(t, ctx, crossSideSchema)
	n := readCrossSideNames(t, s)
	for _, held := range []string{n.idUnique, n.bodyIdx} {
		t.Run(held, func(t *testing.T) {
			dropAll(t, ctx)
			original := nodeLookupIndex(t, ctx)
			require.NotEmpty(t, original, "the database has no node LOOKUP index")
			t.Cleanup(func() {
				dropAll(t, ctx)
				run(t, ctx, cypher.DropIndexStatement(held))
				if nodeLookupIndex(t, ctx) == "" {
					run(t, ctx, "CREATE LOOKUP INDEX "+cypher.QuoteIdentifier(original)+" FOR (n) ON EACH labels(n)")
				}
			})
			run(t, ctx, cypher.DropIndexStatement(original))
			run(t, ctx, "CREATE LOOKUP INDEX "+cypher.QuoteIdentifier(held)+" FOR (n) ON EACH labels(n)")
			awaitIndexes(t, ctx)

			a := newConfig(t, ctx, cypher.Config{})
			plan := liveDiff(t, ctx, a, s)
			require.True(t, constraintIn(plan.Constraints.Create, held+"_2") || indexDriftOn(plan.Indexes.Drift, held),
				"the first plan does not account for the holder of %s: constraints %+v, indexes %+v", held, plan.Constraints, plan.Indexes)
			applyPlan(t, ctx, plan)
			requireCleanPlan(t, liveDiff(t, ctx, a, s))
		})
	}
}
