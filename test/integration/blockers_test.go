//go:build neo4j_integration

package integration

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	n4j "github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// applyPlan runs a plan in the order neo4j's Applying a Plan section states.
func applyPlan(t *testing.T, ctx context.Context, plan n4j.Plan) {
	t.Helper()
	dropped := make(map[string]struct{})
	drop := func(stmt string) {
		t.Helper()
		if _, done := dropped[stmt]; done {
			return
		}
		dropped[stmt] = struct{}{}
		run(t, ctx, stmt)
	}
	dropBlockers := func(b n4j.Blockers) {
		for _, rc := range b.Constraints {
			drop(cypher.DropConstraintStatement(rc.Name))
		}
		for _, ri := range b.Indexes {
			if ri.OwningConstraint != "" {
				drop(cypher.DropConstraintStatement(ri.OwningConstraint))
				continue
			}
			drop(cypher.DropIndexStatement(ri.Name))
		}
	}
	for _, d := range plan.Constraints.Drift {
		dropBlockers(d.Blockers)
	}
	for _, d := range plan.Indexes.Drift {
		dropBlockers(d.Blockers)
	}
	for _, rc := range plan.Constraints.Drop {
		drop(cypher.DropConstraintStatement(rc.Name))
	}
	for _, ri := range plan.Indexes.Drop {
		drop(cypher.DropIndexStatement(ri.Name))
	}
	for _, c := range plan.Constraints.Create {
		run(t, ctx, c.Statement)
	}
	for _, d := range plan.Constraints.Drift {
		run(t, ctx, d.Desired.Statement)
	}
	for _, i := range plan.Indexes.Create {
		run(t, ctx, i.Statement)
	}
	for _, d := range plan.Indexes.Drift {
		run(t, ctx, d.Desired.Statement)
	}
	awaitIndexes(t, ctx)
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
	c, i := plan.Constraints, plan.Indexes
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
// from taking effect, so a drift must name both.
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

func TestConstraintDriftWithTwoBlockers_ConvergesInOneApply(t *testing.T) {
	ctx := context.Background()
	driver(t)
	t.Cleanup(func() { dropAll(t, ctx) })
	dropAll(t, ctx)

	s := loadBlockerSchema(t, ctx, "schema \"blk\"\n\ntype Doc {\n\tid String primary\n}\n")
	a := cypher.Config{Edition: cypher.Community}
	desired, res := a.Constraints(s)
	require.NoError(t, res)
	key := named(t, desired, func(c cypher.Constraint) bool { return c.Kind == cypher.ConstraintUnique })
	run(t, ctx, "CREATE INDEX "+key.Name+" FOR (n:"+key.LabelOrType+") ON (n.z)")
	run(t, ctx, "CREATE INDEX blk_range FOR (n:"+key.LabelOrType+") ON (n.id)")
	awaitIndexes(t, ctx)

	plan := liveDiff(t, ctx, a, s)
	d := plan.Constraints.Drift
	require.Len(t, d, 1)
	require.Equal(t, 2, len(d[0].Blockers.Constraints)+len(d[0].Blockers.Indexes), "%+v", d[0].Blockers)
	applyPlan(t, ctx, plan)
	requireCleanPlan(t, liveDiff(t, ctx, a, s))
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

// The holder is an orphan NOT NULL, or the UNIQUE that realises the primary key, which is then created again.
func TestTypeDriftWhoseNameIsHeld_ConvergesInOneApply(t *testing.T) {
	ctx := context.Background()
	driver(t)
	requireEnterprise(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	s := loadBlockerSchema(t, ctx, "schema \"flip\"\n\ntype Doc {\n\tid String primary\n\tz Integer\n}\n")
	for _, tc := range []struct{ name, holder string }{
		{"an orphan NOT NULL", "CREATE CONSTRAINT flip__Doc_z_type FOR (n:flip__Doc) REQUIRE n.q IS NOT NULL"},
		{"the primary key's UNIQUE", "CREATE CONSTRAINT flip__Doc_z_type FOR (n:flip__Doc) REQUIRE n.id IS UNIQUE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dropAll(t, ctx)
			run(t, ctx, "CREATE CONSTRAINT a FOR (n:flip__Doc) REQUIRE n.z IS :: STRING")
			run(t, ctx, tc.holder)

			to := cypher.Config{}
			applyPlan(t, ctx, liveDiff(t, ctx, to, s))
			requireCleanPlan(t, liveDiff(t, ctx, to, s))
		})
	}
}

const crossSideSchema = "schema \"cx\"\n\ntype Doc {\n\tid String primary\n\ttitle String required @index\n\tbody String @index\n\tz Integer\n}\n"

// crossSideNames holds the names crossSideSchema declares.
type crossSideNames struct {
	label, idUnique, titleNotNull, zType, titleIdx, bodyIdx string
}

func readCrossSideNames(t *testing.T, s schema.Schema) crossSideNames {
	t.Helper()
	a := cypher.Config{}
	constraints, res := a.Constraints(s)
	require.NoError(t, res)
	indexes, res := a.Indexes(s)
	require.NoError(t, res)
	on := func(prop string) func([]string) bool {
		return func(props []string) bool { return slices.Equal(props, []string{prop}) }
	}
	notNull := named(t, constraints, func(c cypher.Constraint) bool { return c.Kind == cypher.ConstraintNotNull && on("title")(c.Properties) })
	return crossSideNames{
		label:        notNull.LabelOrType,
		idUnique:     named(t, constraints, func(c cypher.Constraint) bool { return c.Kind == cypher.ConstraintUnique && on("id")(c.Properties) }).Name,
		titleNotNull: notNull.Name,
		zType:        named(t, constraints, func(c cypher.Constraint) bool { return c.Kind == cypher.ConstraintType && on("z")(c.Properties) }).Name,
		titleIdx:     named(t, indexes, func(i cypher.Index) bool { return on("title")(i.Properties) }).Name,
		bodyIdx:      named(t, indexes, func(i cypher.Index) bool { return on("body")(i.Properties) }).Name,
	}
}

func indexIn(indexes []cypher.Index, name string) bool {
	return slices.ContainsFunc(indexes, func(i cypher.Index) bool { return i.Name == name })
}

func indexDriftOn(drift []n4j.IndexDrift, name string) bool {
	return slices.ContainsFunc(drift, func(d n4j.IndexDrift) bool { return d.Desired.Name == name })
}

func constraintDriftOn(drift []n4j.ConstraintDrift, name string) bool {
	return slices.ContainsFunc(drift, func(d n4j.ConstraintDrift) bool { return d.Desired.Name == name })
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
			name:       "a constraint drift's blocker whose backing index serves a declared index",
			enterprise: true,
			state:      "CREATE CONSTRAINT " + n.zType + " FOR (n:" + n.label + ") REQUIRE n.body IS UNIQUE",
			shape: func(p n4j.Plan) bool {
				return constraintDriftOn(p.Constraints.Drift, n.zType) && indexIn(p.Indexes.Create, n.bodyIdx)
			},
		},
		{
			name:       "an index realisation that holds a declared constraint's name",
			enterprise: true,
			state:      "CREATE INDEX " + n.titleNotNull + " FOR (n:" + n.label + ") ON (n.title)",
			shape: func(p n4j.Plan) bool {
				return constraintDriftOn(p.Constraints.Drift, n.titleNotNull) && indexDriftOn(p.Indexes.Drift, n.titleIdx)
			},
		},
		{
			name:       "a NOT NULL realisation that holds a declared index's name",
			enterprise: true,
			state:      "CREATE CONSTRAINT " + n.bodyIdx + " FOR (n:" + n.label + ") REQUIRE n.title IS NOT NULL",
			shape: func(p n4j.Plan) bool {
				return constraintDriftOn(p.Constraints.Drift, n.titleNotNull) && indexDriftOn(p.Indexes.Drift, n.bodyIdx)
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

// A LOOKUP index's name blocks a create as any other index's does. A database holds one node LOOKUP index, so
// each case renames it and the cleanup restores the original.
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
			require.True(t, constraintDriftOn(plan.Constraints.Drift, held) || indexDriftOn(plan.Indexes.Drift, held),
				"the first plan does not drift %s on the LOOKUP index: constraints %+v, indexes %+v", held, plan.Constraints, plan.Indexes)
			applyPlan(t, ctx, plan)
			requireCleanPlan(t, liveDiff(t, ctx, a, s))
		})
	}
}
