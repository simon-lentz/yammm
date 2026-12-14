//go:build neo4j_integration

package integration

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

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
	if res != nil {
		t.Fatalf("loading the round-trip schema: %v", res)
	}
	return s
}

// applySchemaDDL executes every constraint and index the schema declares, then waits for population to
// finish.
func applySchemaDDL(t *testing.T, ctx context.Context, a cypher.Config, s schema.Schema) {
	t.Helper()
	constraints, cRes := a.Constraints(s)
	if cRes != nil {
		t.Fatalf("emitting constraints: %v", cRes)
	}
	indexes, iRes := a.Indexes(s)
	if iRes != nil {
		t.Fatalf("emitting indexes: %v", iRes)
	}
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
	if !sawVector {
		t.Error("no VECTOR index exists after applying the schema's DDL")
	}
	if !sawFulltext {
		t.Error("no FULLTEXT index exists after applying the schema's DDL")
	}
}

// everyTypeExpression is every Neo4j type expression the library emits for a TYPE constraint. It is written
// by hand, since a list derived from the library's own mapping would prove nothing about the server.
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
}

// assertEveryTypeExpressionExercised fails when the fixture and [everyTypeExpression] differ in either
// direction. Community holds no TYPE constraint, so it checks nothing there.
func assertEveryTypeExpressionExercised(t *testing.T, ctx context.Context, desired []cypher.Constraint) {
	t.Helper()
	if !isEnterprise(t, ctx) {
		return
	}

	emitted := make(map[string]bool, len(desired))
	for _, c := range desired {
		if c.TypeExpr != "" {
			emitted[c.TypeExpr] = true
		}
	}
	for _, want := range everyTypeExpression {
		if !emitted[want] {
			t.Errorf("no fixture property emits the type expression %q; add one to testdata/roundtrip.yammm so it is applied to a real server", want)
		}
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

	desiredConstraints, _ := a.Constraints(s)
	assertEveryTypeExpressionExercised(t, ctx, desiredConstraints)

	actualConstraints, err := n4j.ParseConstraints(query(t, ctx, n4j.ShowConstraints))
	if err != nil {
		t.Fatalf("parsing constraints: %v", err)
	}
	desiredIndexes, _ := a.Indexes(s)
	actualIndexes, err := n4j.ParseIndexes(query(t, ctx, n4j.ShowIndexes))
	if err != nil {
		t.Fatalf("parsing indexes: %v", err)
	}
	plan := planAgainst(t, a, s, actualConstraints, actualIndexes)

	cd := &plan.Constraints
	if len(cd.Match) != len(desiredConstraints) {
		t.Errorf("constraints: matched %d of %d", len(cd.Match), len(desiredConstraints))
	}
	for _, unwanted := range []struct {
		name string
		n    int
	}{
		{"drift", len(cd.Drift)},
		{"create", len(cd.Create)},
		{"drop", len(cd.Drop)},
	} {
		if unwanted.n != 0 {
			t.Errorf("constraints: %d %s, want 0", unwanted.n, unwanted.name)
		}
	}
	for _, d := range cd.Drift {
		t.Logf("  constraint drift: %s", d.Reason)
	}
	for _, c := range cd.Create {
		t.Logf("  constraint create: %s", c.Statement)
	}
	for _, d := range cd.Drop {
		t.Logf("  constraint drop: %s", d.Name)
	}

	id := &plan.Indexes
	if len(id.Match) != len(desiredIndexes) {
		t.Errorf("indexes: matched %d of %d", len(id.Match), len(desiredIndexes))
	}
	for _, unwanted := range []struct {
		name string
		n    int
	}{
		{"drift", len(id.Drift)},
		{"create", len(id.Create)},
		{"drop", len(id.Drop)},
		{"unverified", len(id.Unverified)},
	} {
		if unwanted.n != 0 {
			t.Errorf("indexes: %d %s, want 0", unwanted.n, unwanted.name)
		}
	}
	for _, d := range id.Drift {
		t.Logf("  index drift: %s", d.Reason)
	}
	for _, c := range id.Create {
		t.Logf("  index create: %s", c.Statement)
	}
	for _, d := range id.Drop {
		t.Logf("  index drop: %s (%s)", d.Name, d.Type)
	}
	for _, u := range id.Unverified {
		t.Logf("  index unverified: %s", u.Reason)
	}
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
	if len(records) == 0 {
		t.Fatal("the introspection query returned no rows for a schema that just created indexes")
	}

	for _, rec := range records {
		for _, col := range []string{"name", "type", "entityType", "labelsOrTypes", "properties", "options", "state", "owningConstraint"} {
			if _, present := rec[col]; !present {
				t.Errorf("column %q is absent from the yielded record; the query and the parser disagree", col)
			}
		}
		assertType[string](t, rec, "name")
		assertType[string](t, rec, "type")
		assertType[string](t, rec, "entityType")
		assertType[string](t, rec, "state")
		// A LOOKUP index reports null labels and properties, which the parser reads as none.
		if rec["type"] == "LOOKUP" {
			if rec["labelsOrTypes"] != nil || rec["properties"] != nil {
				t.Errorf("LOOKUP index %v reports labels %v and properties %v, want null", rec["name"], rec["labelsOrTypes"], rec["properties"])
			}
		} else {
			assertSliceOfString(t, rec, "labelsOrTypes")
			assertSliceOfString(t, rec, "properties")
		}
		if _, ok := rec["options"].(map[string]any); !ok {
			t.Errorf("options is %T, but parseMapField asserts map[string]any", rec["options"])
		}
	}

	parsed, err := n4j.ParseIndexes(records)
	if err != nil {
		t.Fatalf("ParseIndexes on live records: %v", err)
	}
	if len(parsed) != len(records) {
		t.Errorf("parsed %d of %d live records", len(parsed), len(records))
	}
	for _, ri := range parsed {
		lookup := ri.Type == "LOOKUP"
		if ri.Name == "" || ri.Type == "" || lookup != (len(ri.LabelsOrTypes) == 0) || lookup != (len(ri.Properties) == 0) {
			t.Errorf("a live index parsed with empty fields, or a LOOKUP index with labels or properties: %+v", ri)
		}
		if ri.State == "" {
			t.Errorf("index %q parsed with no State; IsOnline() would treat it as online", ri.Name)
		}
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
	if err != nil {
		t.Fatalf("ParseIndexes: %v", err)
	}

	var found bool
	for _, ri := range parsed {
		if ri.Type != "VECTOR" {
			continue
		}
		found = true

		dim, ok := ri.VectorDimensions()
		if !ok {
			t.Errorf("index %q: VectorDimensions() unreadable from live options %#v", ri.Name, ri.Options)
		} else if dim != 4 {
			t.Errorf("index %q: dimension = %d, want 4 (the schema's Vector[4])", ri.Name, dim)
		}

		sim, ok := ri.VectorSimilarity()
		if !ok {
			t.Errorf("index %q: VectorSimilarity() unreadable from live options %#v", ri.Name, ri.Options)
			continue
		}
		t.Logf("server reports vector.similarity_function as %q (schema declares %q)", sim, "cosine")
		if !strings.EqualFold(sim, "cosine") {
			t.Errorf("similarity = %q; want cosine ignoring case", sim)
		}
		if sim == "cosine" {
			t.Logf("NOTE: the server echoed the similarity in the schema's own casing; " +
				"vectorDrift's EqualFold is then belt-and-braces rather than load-bearing")
		}
	}
	if !found {
		t.Fatal("no VECTOR index was introspected")
	}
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
	if len(records) == 0 {
		t.Fatal("no constraint-backing index exists; the schema's UNIQUE constraints should have created one")
	}

	parsed, err := n4j.ParseIndexes(records)
	if err != nil {
		t.Fatalf("ParseIndexes: %v", err)
	}
	for _, ri := range parsed {
		if ri.OwningConstraint == "" {
			t.Errorf("index %q backs a constraint but parsed OwningConstraint empty", ri.Name)
		}
	}

	diff := planAgainst(t, a, s, readConstraints(t, ctx), parsed).Indexes
	if len(diff.Drop) != 0 {
		t.Errorf("%d constraint-backing index(es) reported as drops; dropping one removes a primary key's index",
			len(diff.Drop))
	}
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
	if err != nil {
		t.Fatalf("ParseIndexes: %v", err)
	}
	for _, ri := range parsed {
		if !strings.EqualFold(ri.State, "ONLINE") {
			t.Errorf("index %q is in state %q after awaiting population; want ONLINE", ri.Name, ri.State)
		}
		if !ri.IsOnline() {
			t.Errorf("index %q: IsOnline() false for state %q", ri.Name, ri.State)
		}
	}
}

func TestShowConstraints_ShapeIsAsParsed(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)
	applySchemaDDL(t, ctx, a, s)

	records := query(t, ctx, n4j.ShowConstraints)
	if len(records) == 0 {
		t.Fatal("no constraints were introspected")
	}
	for _, rec := range records {
		for _, col := range []string{"name", "type", "entityType", "labelsOrTypes", "properties", "propertyType", "createStatement"} {
			if _, present := rec[col]; !present {
				t.Errorf("column %q absent from ShowConstraints' record; ParseConstraints reads it", col)
			}
		}
		// The parser reads a column of another Go type as its zero value, with no error.
		assertType[string](t, rec, "name")
		assertType[string](t, rec, "type")
		assertType[string](t, rec, "entityType")
		assertType[string](t, rec, "createStatement")
		assertSliceOfString(t, rec, "labelsOrTypes")
		assertSliceOfString(t, rec, "properties")
		// Null for every constraint that is no TYPE constraint.
		if v := rec["propertyType"]; v != nil {
			assertType[string](t, rec, "propertyType")
		}
	}

	parsed, err := n4j.ParseConstraints(records)
	if err != nil {
		t.Fatalf("ParseConstraints on live records: %v", err)
	}
	if len(parsed) != len(records) {
		t.Errorf("parsed %d of %d live records", len(parsed), len(records))
	}
	for _, rc := range parsed {
		if rc.Name == "" || rc.Type == "" || len(rc.LabelsOrTypes) == 0 {
			t.Errorf("a live constraint parsed with empty fields: %+v", rc)
		}
		if rc.CreateStatement == "" {
			t.Errorf("constraint %q parsed with no CreateStatement; the CLI prints it on a drop line", rc.Name)
		}
	}
}

func assertType[T any](t *testing.T, rec map[string]any, col string) {
	t.Helper()
	if _, ok := rec[col].(T); !ok {
		var want T
		t.Errorf("column %q is %T, but the parser asserts %T", col, rec[col], want)
	}
}

func assertSliceOfString(t *testing.T, rec map[string]any, col string) {
	t.Helper()
	raw, ok := rec[col].([]any)
	if !ok {
		t.Errorf("column %q is %T, but parseStringSliceField asserts []any", col, rec[col])
		return
	}
	for i, v := range raw {
		if _, ok := v.(string); !ok {
			t.Errorf("column %q element %d is %T, but parseStringSliceField asserts string", col, i, v)
		}
	}
}
