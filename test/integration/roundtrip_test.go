//go:build neo4j_integration

package integration

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	n4j "github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// newConfig returns c with the edition of the server under test.
func newConfig(t *testing.T, ctx context.Context, c cypher.Config) cypher.Config {
	t.Helper()
	c.Edition = cypher.Enterprise
	if !isEnterprise(t, ctx) {
		c.Edition = cypher.Community
	}
	return c
}

func loadRoundTripSchema(t *testing.T) schema.Schema {
	t.Helper()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)
	s, res := schema.Load(context.Background(), filepath.Join("testdata", "roundtrip.yammm"))
	require.NoError(t, res)
	return s
}

// applySchemaDDL executes every element, constraint and index the schema declares, then waits for population
// to finish.
func applySchemaDDL(t *testing.T, ctx context.Context, a cypher.Config, s schema.Schema) {
	t.Helper()
	elements, err := a.GraphType(s)
	require.NoError(t, err)
	for _, e := range elements {
		run(t, ctx, e.Statement)
	}
	constraints, cRes := a.Constraints(s)
	require.NoError(t, cRes)
	indexes, iRes := a.Indexes(s)
	require.NoError(t, iRes)
	for _, c := range constraints {
		run(t, ctx, c.Statement)
	}
	for _, i := range indexes {
		run(t, ctx, i.Statement)
	}
	awaitIndexes(t, ctx)
}

func TestEmittedDDLExecutes(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)
	applySchemaDDL(t, ctx, a, s)

	var sawVector, sawFulltext bool
	for _, rec := range query(t, ctx, "SHOW INDEXES YIELD name, type") {
		switch typ, _ := rec["type"].(string); typ {
		case "VECTOR":
			sawVector = true
		case "FULLTEXT":
			sawFulltext = true
		}
	}
	assert.True(t, sawVector, "no VECTOR index exists after applying the schema's DDL")
	assert.True(t, sawFulltext, "no FULLTEXT index exists after applying the schema's DDL")
}

// everyTypeExpression is every Neo4j type expression the library emits for one property of an element. It is
// written by hand, since a list derived from the library's own mapping would prove nothing about the server.
var everyTypeExpression = []string{
	"BOOLEAN",
	"DATE",
	"FLOAT",
	"INTEGER",
	"STRING",
	"ZONED DATETIME",
	"LIST<BOOLEAN NOT NULL>",
	"LIST<DATE NOT NULL>",
	"LIST<FLOAT NOT NULL>",
	"LIST<INTEGER NOT NULL>",
	"LIST<STRING NOT NULL>",
	"LIST<ZONED DATETIME NOT NULL>",
	"VECTOR<FLOAT NOT NULL>(4)",
}

// assertEveryTypeExpressionExercised fails when the fixture and [everyTypeExpression] differ in either
// direction. Community has no graph type, so it checks nothing there.
func assertEveryTypeExpressionExercised(t *testing.T, ctx context.Context, elements []cypher.Element) {
	t.Helper()
	if !isEnterprise(t, ctx) {
		return
	}

	emitted := make(map[string]bool)
	for _, e := range elements {
		for _, p := range e.Properties {
			emitted[p.TypeExpr] = true
		}
	}
	for _, want := range everyTypeExpression {
		assert.True(t, emitted[want], "no fixture property emits the type expression %q; add one to testdata/roundtrip.yammm so it is applied to a real server", want)
		delete(emitted, want)
	}
	for extra := range emitted {
		t.Errorf("fixture emits type expression %q, which is not in everyTypeExpression; add it there once it is confirmed against a server", extra)
	}
}

func TestRoundTripDiffIsClean(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)
	applySchemaDDL(t, ctx, a, s)

	elements, _ := a.GraphType(s)
	assertEveryTypeExpressionExercised(t, ctx, elements)
	desiredConstraints, _ := a.Constraints(s)
	desiredIndexes, _ := a.Indexes(s)
	plan := liveDiff(t, ctx, a, s)

	assert.Len(t, plan.GraphType.Match, len(elements))
	assert.Len(t, plan.Constraints.Match, len(desiredConstraints))
	assert.Len(t, plan.Indexes.Match, len(desiredIndexes))
	requireCleanPlan(t, plan)
}

// A derived name joins a label or a relationship type to its property keys, so it is longer than any of them.
func TestLongestNames_ExecuteAndReadBackInSync(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	const longest = 16383
	typeName := "T" + strings.Repeat("a", longest-len("s__T"))
	key, other := "k"+strings.Repeat("a", longest-1), "o"+strings.Repeat("a", longest-1)
	s, err := schema.LoadString(ctx, fmt.Sprintf("schema \"s\"\n\ntype %[1]s {\n\t%[2]s String primary\n\t%[3]s String @index\n\t--> %[4]s (one) %[1]s {\n\t\t%[2]s String required\n\t}\n\t@@index(%[3]s, %[2]s)\n}\n",
		typeName, key, other, strings.Repeat("R", longest)), "s.yammm")
	require.NoError(t, err)
	a := newConfig(t, ctx, cypher.Config{})
	applySchemaDDL(t, ctx, a, s)

	indexes, err := a.Indexes(s)
	require.NoError(t, err)
	require.True(t, slices.ContainsFunc(indexes, func(i cypher.Index) bool { return len(i.Name) > 3*longest }), "no index name joins three names at the bound")
	requireCleanPlan(t, liveDiff(t, ctx, a, s))
}

// Cypher 5 has no graph type and no VECTOR type, and names the uniqueness type otherwise. So a statement or a
// query that took the database's language would be refused, or would read a constraint in place as drift.
func TestSchemaDDL_IgnoresTheDatabasesDefaultLanguage(t *testing.T) {
	ctx := context.Background()
	requireEnterprise(t, ctx)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a, s := newConfig(t, ctx, cypher.Config{}), loadRoundTripSchema(t)
	run(t, ctx, "ALTER DATABASE neo4j SET DEFAULT LANGUAGE CYPHER 5 WAIT")
	t.Cleanup(func() { run(t, ctx, "ALTER DATABASE neo4j SET DEFAULT LANGUAGE CYPHER 25 WAIT") })

	applyPlan(t, ctx, liveDiff(t, ctx, a, s))
	requireCleanPlan(t, liveDiff(t, ctx, a, s))
}

// A wrong column name or type degrades silently: the field reads as its zero value and the diff stops
// comparing it.
func TestShowIndexes_ShapeIsAsParsed(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)
	applySchemaDDL(t, ctx, a, s)

	records := query(t, ctx, n4j.ShowIndexes)
	require.NotEmpty(t, records, "the introspection query returned no rows for a schema that just created indexes")

	for _, rec := range records {
		for _, col := range []string{"name", "type", "entityType", "labelsOrTypes", "properties", "options", "state", "owningConstraint"} {
			_, present := rec[col]
			assert.True(t, present, "column %q is absent from the yielded record; the query and the parser disagree", col)
		}
		assertType[string](t, rec, "name")
		assertType[string](t, rec, "type")
		assertType[string](t, rec, "entityType")
		assertType[string](t, rec, "state")
		// A LOOKUP index reports null labels and properties, which the parser reads as none.
		if rec["type"] == "LOOKUP" {
			assert.Nil(t, rec["labelsOrTypes"], "%v", rec["name"])
			assert.Nil(t, rec["properties"], "%v", rec["name"])
		} else {
			assertSliceOfString(t, rec, "labelsOrTypes")
			assertSliceOfString(t, rec, "properties")
		}
		_, ok := rec["options"].(map[string]any)
		assert.True(t, ok, "options is %T, but parseMapField asserts map[string]any", rec["options"])
	}

	parsed, err := n4j.ParseIndexes(records)
	require.NoError(t, err)
	assert.Len(t, parsed, len(records))
	for _, ri := range parsed {
		lookup := ri.Type == "LOOKUP"
		assert.NotEmpty(t, ri.Name)
		assert.NotEmpty(t, ri.Type)
		assert.Equal(t, lookup, len(ri.LabelsOrTypes) == 0, "%+v", ri)
		assert.Equal(t, lookup, len(ri.Properties) == 0, "%+v", ri)
		assert.NotEmpty(t, ri.State, "IsOnline would read %s as online", ri.Name)
	}
}

// The diff folds the similarity function's case because the server reports it in upper case.
func TestVectorIndexConfig_TypesAndCasing(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)
	applySchemaDDL(t, ctx, a, s)

	parsed, err := n4j.ParseIndexes(query(t, ctx, n4j.ShowIndexes))
	require.NoError(t, err)

	var found bool
	for _, ri := range parsed {
		if ri.Type != "VECTOR" {
			continue
		}
		found = true

		dim, ok := ri.VectorDimensions()
		if assert.True(t, ok, "index %q: VectorDimensions() unreadable from live options %#v", ri.Name, ri.Options) {
			assert.Equal(t, 4, dim, ri.Name)
		}

		sim, ok := ri.VectorSimilarity()
		if !assert.True(t, ok, "index %q: VectorSimilarity() unreadable from live options %#v", ri.Name, ri.Options) {
			continue
		}
		t.Logf("server reports vector.similarity_function as %q (schema declares %q)", sim, "cosine")
		assert.True(t, strings.EqualFold(sim, "cosine"), "similarity = %q; want cosine ignoring case", sim)
		if sim == "cosine" {
			t.Logf("NOTE: the server echoed the similarity in the schema's own casing; " +
				"vectorDrift's EqualFold is then belt-and-braces rather than load-bearing")
		}
	}
	require.True(t, found, "no VECTOR index was introspected")
}

// owningConstraint is what lets RemoteIndex.Declarable keep a backing index out of the diff's drops.
func TestConstraintBackedIndex_CarriesOwningConstraint(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)
	applySchemaDDL(t, ctx, a, s)

	records := query(t, ctx,
		"SHOW INDEXES YIELD name, type, entityType, labelsOrTypes, properties, options, state, owningConstraint "+
			"WHERE owningConstraint IS NOT NULL")
	require.NotEmpty(t, records, "no constraint-backing index exists; the schema's UNIQUE constraints should have created one")

	parsed, err := n4j.ParseIndexes(records)
	require.NoError(t, err)
	for _, ri := range parsed {
		assert.NotEmpty(t, ri.OwningConstraint, ri.Name)
	}

	diff := planAgainst(t, a, s, readConstraints(t, ctx), parsed).Indexes
	assert.Empty(t, diff.Drop, "dropping a backing index removes a primary key's index")
}

func TestIndexState_ReportsOnline(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)
	applySchemaDDL(t, ctx, a, s)

	parsed, err := n4j.ParseIndexes(query(t, ctx, n4j.ShowIndexes))
	require.NoError(t, err)
	for _, ri := range parsed {
		assert.True(t, strings.EqualFold(ri.State, "ONLINE"), "index %q is in state %q after awaiting population; want ONLINE", ri.Name, ri.State)
		assert.True(t, ri.IsOnline(), "index %q: IsOnline() false for state %q", ri.Name, ri.State)
	}
}

func TestShowConstraints_ShapeIsAsParsed(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	applySchemaDDL(t, ctx, a, loadRoundTripSchema(t))
	applySchemaDDL(t, ctx, a, loadRelationshipSchema(t))

	records := query(t, ctx, n4j.ShowConstraints)
	require.NotEmpty(t, records, "no constraints were introspected")
	labelRules := 0
	for _, rec := range records {
		for _, col := range []string{"name", "type", "entityType", "labelsOrTypes", "properties", "propertyType", "createStatement", "enforcedLabel", "classification"} {
			_, present := rec[col]
			assert.True(t, present, "column %q absent from ShowConstraints' record; ParseConstraints reads it", col)
		}
		// The parser reads a column of another Go type as its zero value, with no error.
		assertType[string](t, rec, "name")
		assertType[string](t, rec, "type")
		assertType[string](t, rec, "entityType")
		assertType[string](t, rec, "classification")
		assertSliceOfString(t, rec, "labelsOrTypes")
		// A rule of an element has no statement of its own.
		if rec["classification"] == "dependent" {
			assert.Nil(t, rec["createStatement"], "%v", rec["name"])
		} else {
			assertType[string](t, rec, "createStatement")
		}
		// A rule on a label names that label and no property.
		if rec["enforcedLabel"] == nil {
			assertSliceOfString(t, rec, "properties")
		} else {
			labelRules++
			assertType[string](t, rec, "enforcedLabel")
			assert.Nil(t, rec["properties"], "%v", rec["name"])
		}
		// Null for every rule that states no type.
		if v := rec["propertyType"]; v != nil {
			assertType[string](t, rec, "propertyType")
		}
	}
	assert.Equal(t, isEnterprise(t, ctx), labelRules > 0, "%d rules on a label", labelRules)

	parsed, err := n4j.ParseConstraints(records)
	require.NoError(t, err)
	assert.Len(t, parsed, len(records))
	for _, rc := range parsed {
		assert.NotEmpty(t, rc.Name)
		assert.NotEmpty(t, rc.Type)
		assert.NotEmpty(t, rc.LabelsOrTypes)
		assert.Equal(t, rc.Classification == "dependent", rc.CreateStatement == "", rc.Name)
	}
}

func assertType[T any](t *testing.T, rec map[string]any, col string) {
	t.Helper()
	assert.IsType(t, *new(T), rec[col], col)
}

func assertSliceOfString(t *testing.T, rec map[string]any, col string) {
	t.Helper()
	raw, ok := rec[col].([]any)
	assert.True(t, ok, "column %q is %T, but parseStringSliceField asserts []any", col, rec[col])
	for i, v := range raw {
		assert.IsType(t, "", v, "column %q element %d", col, i)
	}
}
