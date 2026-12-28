package neo4j

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

type call struct{ database, query string }

// reply is what a server answers one query with.
type reply struct {
	rows []map[string]any
	err  error
}

// server answers the two queries of a diff and keeps each call.
type server struct {
	constraints, indexes reply
	calls                []call
}

func (s *server) run(_ context.Context, database, query string) ([]map[string]any, error) {
	s.calls = append(s.calls, call{database, query})
	switch query {
	case neo4j.ShowConstraints:
		return s.constraints.rows, s.constraints.err
	case neo4j.ShowIndexes:
		return s.indexes.rows, s.indexes.err
	}
	return nil, fmt.Errorf("unexpected query %q", query)
}

// diffAgainst diffs the schema the CLI's tests share, in database "analytics" of s, and closes the sink as
// the command does.
func diffAgainst(t *testing.T, s *server, c cypher.Config, format cli.OutputFormat, stdout, stderr io.Writer) error {
	t.Helper()
	schemaOf, err := schema.Load(t.Context(), "../testdata/valid.yammm")
	require.NoError(t, err)
	return writeAgainst(t, s, c, schemaOf, format, stdout, stderr, reportPlan)
}

func writeAgainst(t *testing.T, s *server, c cypher.Config, schemaOf schema.Schema, format cli.OutputFormat, stdout, stderr io.Writer,
	write func(io.Writer, neo4j.Plan) error,
) error {
	t.Helper()
	connect := func(context.Context) (queryRunner, error) { return s.run, nil }
	sink := cli.NewDiagnosticSink(stderr, format, true, false)
	return sink.Close(diffSchema(t.Context(), stdout, sink, connect, "analytics", c, schemaOf, write))
}

func nodeRow(name, typ, label, property string) map[string]any {
	return map[string]any{
		"name": name, "type": typ, "entityType": "NODE",
		"labelsOrTypes": []any{label}, "properties": []any{property}, "state": "ONLINE", "classification": "undesignated",
	}
}

// inSync is the constraint rows of a database that holds the shared schema, and one row of another.
func inSync() []map[string]any {
	rule := func(typ, property, propertyType string) map[string]any {
		row := nodeRow("constraint_"+typ+property, typ, "test__Person", property)
		row["classification"], row["propertyType"] = "dependent", propertyType
		return row
	}
	return []map[string]any{
		nodeRow("test__Person_id_unique", "NODE_PROPERTY_UNIQUENESS", "test__Person", "id"),
		rule("NODE_PROPERTY_EXISTENCE", "id", ""), rule("NODE_PROPERTY_TYPE", "id", "STRING"),
		rule("NODE_PROPERTY_EXISTENCE", "name", ""), rule("NODE_PROPERTY_TYPE", "name", "STRING"),
		rule("NODE_PROPERTY_TYPE", "age", "INTEGER"),
		{
			"name": "WRITTEN_BY_since", "type": "RELATIONSHIP_PROPERTY_EXISTENCE", "entityType": "RELATIONSHIP",
			"labelsOrTypes": []any{"WRITTEN_BY"}, "properties": []any{"since"}, "classification": "independent",
		},
	}
}

const (
	noConstraints = "\nsummary: 0 matched, 0 drifted, 0 to create, 0 to drop (total: 0)\n"
	noIndexes     = "\nindex summary: 0 matched, 0 drifted, 0 to create, 0 to drop, 0 unverified, 0 served by a constraint (total: 0)\n"

	noElements = "\ngraph type summary: 0 matched, 0 drifted, 0 to create, 0 to drop (total: 0)\n"

	omitted = "warning[W_NEO4J_EDITION_CONSTRAINT_OMITTED]: the target Neo4j edition has no graph type; omitting 1 element(s)\n"

	addPerson = "CYPHER 25 ALTER CURRENT GRAPH TYPE ADD { (:`test__Person` => {`id` :: STRING NOT NULL, `name` :: STRING NOT NULL, `age` :: INTEGER}) }"
	personKey = "CREATE CONSTRAINT `test__Person_id_unique` IF NOT EXISTS FOR (n:`test__Person`) REQUIRE n.`id` IS UNIQUE"
)

func TestDiffSchema_ADatabaseInSync(t *testing.T) {
	t.Parallel()
	backing := nodeRow("test__Person_id_unique", "RANGE", "test__Person", "id")
	backing["owningConstraint"] = "test__Person_id_unique"
	s := &server{
		constraints: reply{rows: inSync()},
		indexes: reply{rows: []map[string]any{
			backing,
			nodeRow("a", "RANGE", "other__U", "q"),
			nodeRow("b", "VECTOR", "other__U", "q"),
			nodeRow("c", "TEXT", "other__U", "q"),
			nodeRow("d", "POINT", "other__U", "q"),
			nodeRow("e", "FULLTEXT", "other__U", "q"),
			{"name": "f", "type": "LOOKUP", "entityType": "NODE", "labelsOrTypes": nil, "properties": nil, "state": "ONLINE"},
		}},
	}
	var stdout, stderr bytes.Buffer
	require.NoError(t, diffAgainst(t, s, cypher.Config{}, cli.FormatText, &stdout, &stderr))
	assert.Equal(t, `matched: 1 elements

graph type summary: 1 matched, 0 drifted, 0 to create, 0 to drop (total: 1)
matched: 1 constraints

summary: 1 matched, 0 drifted, 0 to create, 0 to drop (total: 1)
note: 1 database constraint(s) were not compared — on a label or relationship type this schema does not declare, or of a kind it cannot express
`+noIndexes+`index note: 7 database index(es) were not compared — on a label this schema does not declare, of a kind it cannot express, or backing a constraint
`, stdout.String())
	assert.Empty(t, stderr.String())
	assert.Equal(t, []call{{"analytics", neo4j.ShowConstraints}, {"analytics", neo4j.ShowIndexes}}, s.calls)
}

func TestDiffSchema_WritesEachWarningOnceBeforeThePlan(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	err := diffAgainst(t, &server{}, cypher.Config{Edition: cypher.Community}, cli.FormatText, &out, &out)
	assert.Equal(t, cli.ExitValidation, cli.ExitForError(err))
	assert.Equal(t, omitted+noElements+"create: "+personKey+"\n"+
		"\nsummary: 0 matched, 0 drifted, 1 to create, 0 to drop (total: 1)\n"+noIndexes, out.String())
}

// cypher-shell runs a statement outside :begin and :commit in a transaction of its own.
func TestDiffSchema_WritesThePlanAsAScript(t *testing.T) {
	t.Parallel()
	typed := nodeRow("age", "NODE_PROPERTY_TYPE", "test__Person", "age")
	typed["classification"], typed["propertyType"] = "independent", "INTEGER"
	hostile := nodeRow("x\x1b[2J", "NODE_PROPERTY_UNIQUENESS", "test__Person", "age")
	const use = ":use `my-db.v1`\n"
	for _, tt := range []struct {
		name           string
		constraints    []map[string]any
		code           int
		stdout, stderr string
	}{
		{"nothing to change", inSync(), cli.ExitOK, "", ""},
		{"a new database", nil, cli.ExitValidation, use + addPerson + ";\n" + personKey + ";\n", ""},
		{
			"several changes in one transaction",
			[]map[string]any{typed},
			cli.ExitValidation,
			use + ":begin\nDROP CONSTRAINT `age` IF EXISTS;\n" + addPerson + ";\n:commit\n" + personKey + ";\n", "",
		},
		{
			"a name that could act on the terminal, after a transaction that holds none",
			[]map[string]any{hostile},
			cli.ExitRuntime,
			"", "error: no script can hold a name that could act on the terminal: DROP CONSTRAINT `x␛[2J` IF EXISTS;\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			s, err := schema.Load(t.Context(), "../testdata/valid.yammm")
			require.NoError(t, err)
			err = writeAgainst(t, &server{constraints: reply{rows: tt.constraints}}, cypher.Config{}, s, cli.FormatText, &stdout, &stderr,
				scriptWriter(&stderr, cli.FormatText, "my-db.v1"))
			assert.Equal(t, tt.code, cli.ExitForError(err))
			if err != nil {
				cli.ReportError(&stderr, err)
			}
			assert.Equal(t, tt.stdout, stdout.String())
			assert.Equal(t, tt.stderr, stderr.String())
		})
	}
}

// cypher-shell takes the backticks off the name after :use, and does not read it as Cypher.
func TestPlanScript_NamesTheDatabaseForTheShell(t *testing.T) {
	t.Parallel()
	plan := neo4j.Plan{Constraints: neo4j.ConstraintDiff{Create: []cypher.Constraint{{Statement: "CREATE K"}}}}
	for _, name := range []string{"neo4j", "my-db.v1", "a`b", `a\b`} {
		script, err := planScript(name, plan)
		require.NoError(t, err)
		assert.Equal(t, ":use `"+name+"`\nCREATE K;\n", script)
	}
	for _, name := range []string{"a b", "a\tb", "a\x1b[2Jb"} {
		script, err := planScript(name, plan)
		require.Error(t, err, "%q", name)
		assert.Empty(t, script)
	}
}

// A script states no unverified index, and exit 3 alone does not say what failed.
func TestDiffSchema_AScriptNamesEachUnverifiedIndexOnStandardError(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), "schema \"v\"\n\ntype D {\n\tid String primary\n\tembedding Vector[3] @vector(cosine)\n}\n", "v.yammm")
	require.NoError(t, err)
	populating := nodeRow("v__D_embedding_vector", "VECTOR", "v__D", "embedding")
	populating["state"] = "POPULATING"
	key := nodeRow("v__D_id_unique", "NODE_PROPERTY_UNIQUENESS", "v__D", "id")
	run := func(format cli.OutputFormat, constraints ...map[string]any) (code int, stdout, stderr string) {
		var out, errs bytes.Buffer
		db := &server{constraints: reply{rows: constraints}, indexes: reply{rows: []map[string]any{populating}}}
		err := writeAgainst(t, db, cypher.Config{Edition: cypher.Community}, s, format, &out, &errs, scriptWriter(&errs, format, "neo4j"))
		return cli.ExitForError(err), out.String(), errs.String()
	}
	const line = "index unverified: v__D_embedding_vector ("

	code, stdout, stderr := run(cli.FormatText, key)
	assert.Equal(t, cli.ExitRuntime, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, line)

	code, stdout, stderr = run(cli.FormatText)
	assert.Equal(t, cli.ExitValidation, code)
	assert.Contains(t, stdout, "CREATE CONSTRAINT `v__D_id_unique`")
	assert.Contains(t, stderr, line)

	_, _, stderr = run(cli.FormatJSON)
	assert.True(t, json.Valid([]byte(stderr)), stderr)
	assert.Contains(t, stderr, "the index v__D_embedding_vector could not be verified")
}

// No diagnostic states the drift, so the document must.
func TestDiffSchema_TheJSONDocumentStatesTheDrift(t *testing.T) {
	t.Parallel()
	var stdout, stderr bytes.Buffer
	err := diffAgainst(t, &server{}, cypher.Config{}, cli.FormatJSON, &stdout, &stderr)
	assert.Equal(t, cli.ExitValidation, cli.ExitForError(err))
	assert.JSONEq(t, `{"issues": [{
		"severity": "error",
		"code": "E_COMMAND_FAILED",
		"message": "the database differs from the schema: 1 graph type, 1 constraint and 0 index change(s) in the plan",
		"details": [{"key": "exit_code", "value": "1"}]
	}]}`, stderr.String())
}

// Two index rows under one name is an answer that gives no plan.
func TestDiffSchema_ReportsARemoteRowThatGivesNoPlan(t *testing.T) {
	t.Parallel()
	row := nodeRow("y", "RANGE", "other__U", "q")
	s := &server{indexes: reply{rows: []map[string]any{row, row}}}
	var stdout, stderr bytes.Buffer
	err := diffAgainst(t, s, cypher.Config{Edition: cypher.Community}, cli.FormatText, &stdout, &stderr)
	assert.Equal(t, cli.ExitRuntime, cli.ExitForError(err))
	assert.Equal(t, omitted+"error[E_NEO4J_INVALID_REMOTE_OBJECT]: remote indexes 0 and 1 share the name \"y\"\n", stderr.String())
	assert.Empty(t, stdout.String())
}

func TestDiffSchema_AFailedReadExitsRuntime(t *testing.T) {
	t.Parallel()
	gone := errors.New("server gone")
	typed, untyped := nodeRow("a", "SOMETHING", "A", "x"), nodeRow("b", "", "A", "x")
	for _, tt := range []struct {
		name    string
		server  server
		queries int
		stderr  string
	}{
		{"the constraint query fails", server{constraints: reply{err: gone}}, 1, "error: fetch constraints: server gone\n"},
		{
			"a constraint has no name",
			server{constraints: reply{rows: []map[string]any{{"type": "NODE_PROPERTY_UNIQUENESS"}}}},
			1, "error: parse constraints: record 0: missing constraint name\n",
		},
		{
			"a constraint has no type",
			server{constraints: reply{rows: []map[string]any{typed, untyped}}},
			1, "error: parse constraints: record 1: constraint \"b\" reports no type\n",
		},
		{"the index query fails", server{indexes: reply{err: gone}}, 2, "error: fetch indexes: server gone\n"},
		{
			"an index has no name",
			server{indexes: reply{rows: []map[string]any{{"type": "RANGE"}}}},
			2, "error: parse indexes: record 0: missing index name\n",
		},
		{
			"an index has no type",
			server{indexes: reply{rows: []map[string]any{typed, untyped}}},
			2, "error: parse indexes: record 1: index \"b\" reports no type\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			err := diffAgainst(t, &tt.server, cypher.Config{}, cli.FormatText, &stdout, &stderr)
			assert.Equal(t, cli.ExitRuntime, cli.ExitForError(err))
			cli.ReportError(&stderr, err)
			assert.Equal(t, tt.stderr, stderr.String())
			assert.Empty(t, stdout.String())
			assert.Len(t, tt.server.calls, tt.queries)
		})
	}
}

func TestDiffExit_AndItsReason(t *testing.T) {
	t.Parallel()
	unverified := []neo4j.IndexUnverified{{Actual: neo4j.RemoteIndex{Name: "i1"}, Reason: "r1"}, {Actual: neo4j.RemoteIndex{Name: "i2"}, Reason: "r2"}}
	changes := func(elements, constraints, indexes int) string {
		return fmt.Sprintf("the database differs from the schema: %d graph type, %d constraint and %d index change(s) in the plan", elements, constraints, indexes)
	}
	for _, tt := range []struct {
		name   string
		plan   neo4j.Plan
		code   int
		reason string // "" for a plan that exits 0, whose reason nothing reads
	}{
		{"an empty plan", neo4j.Plan{}, cli.ExitOK, ""},
		{
			"excluded objects alone",
			neo4j.Plan{GraphType: neo4j.GraphTypeDiff{Excluded: make([]neo4j.RemoteElement, 1)}, Constraints: neo4j.ConstraintDiff{Excluded: make([]neo4j.RemoteConstraint, 2)}, Indexes: neo4j.IndexDiff{Excluded: make([]neo4j.RemoteIndex, 3)}},
			cli.ExitOK, "",
		},
		{"an element drift", neo4j.Plan{GraphType: neo4j.GraphTypeDiff{Drift: []neo4j.ElementDrift{{}}}}, cli.ExitValidation, changes(1, 0, 0)},
		{"an element create", neo4j.Plan{GraphType: neo4j.GraphTypeDiff{Create: []cypher.Element{{}}}}, cli.ExitValidation, changes(1, 0, 0)},
		{"an element drop", neo4j.Plan{GraphType: neo4j.GraphTypeDiff{Drop: []neo4j.RemoteElement{{}}}}, cli.ExitValidation, changes(1, 0, 0)},
		{"a constraint drift", neo4j.Plan{Constraints: neo4j.ConstraintDiff{Drift: []neo4j.ConstraintDrift{{}}}}, cli.ExitValidation, changes(0, 1, 0)},
		{"a constraint create", neo4j.Plan{Constraints: neo4j.ConstraintDiff{Create: []cypher.Constraint{{}}}}, cli.ExitValidation, changes(0, 1, 0)},
		{"a constraint drop", neo4j.Plan{Constraints: neo4j.ConstraintDiff{Drop: []neo4j.RemoteConstraint{{}}}}, cli.ExitValidation, changes(0, 1, 0)},
		{"an index drift", neo4j.Plan{Indexes: neo4j.IndexDiff{Drift: []neo4j.IndexDrift{{}}}}, cli.ExitValidation, changes(0, 0, 1)},
		{"an index create", neo4j.Plan{Indexes: neo4j.IndexDiff{Create: []cypher.Index{{}}}}, cli.ExitValidation, changes(0, 0, 1)},
		{"an index drop", neo4j.Plan{Indexes: neo4j.IndexDiff{Drop: []neo4j.RemoteIndex{{}}}}, cli.ExitValidation, changes(0, 0, 1)},
		{
			"unverified indexes",
			neo4j.Plan{Indexes: neo4j.IndexDiff{Unverified: unverified}},
			cli.ExitRuntime, "the index i1 could not be verified (r1); the index i2 could not be verified (r2)",
		},
		{
			"changes in both halves outrank an unverified index",
			neo4j.Plan{
				Constraints: neo4j.ConstraintDiff{Create: []cypher.Constraint{{}, {}}, Drop: []neo4j.RemoteConstraint{{}}},
				Indexes:     neo4j.IndexDiff{Drift: []neo4j.IndexDrift{{}}, Unverified: unverified[:1]},
			},
			cli.ExitValidation, changes(0, 3, 1) + "; the index i1 could not be verified (r1)",
		},
		{
			"a constraint drift outranks an unverified index",
			neo4j.Plan{
				Constraints: neo4j.ConstraintDiff{Drift: []neo4j.ConstraintDrift{{}}},
				Indexes:     neo4j.IndexDiff{Unverified: unverified[:1]},
			},
			cli.ExitValidation, changes(0, 1, 0) + "; the index i1 could not be verified (r1)",
		},
		{
			"an index drop outranks an unverified index",
			neo4j.Plan{Indexes: neo4j.IndexDiff{Drop: []neo4j.RemoteIndex{{}}, Unverified: unverified[:1]}},
			cli.ExitValidation, changes(0, 0, 1) + "; the index i1 could not be verified (r1)",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.code, diffExit(tt.plan))
			if tt.code != cli.ExitOK {
				assert.Equal(t, tt.reason, diffReason(tt.plan))
			}
		})
	}
}

func TestReportPlan(t *testing.T) {
	t.Parallel()
	node := func(name, typ string, properties ...string) neo4j.RemoteConstraint {
		return neo4j.RemoteConstraint{Name: name, Type: typ, EntityType: "NODE", LabelsOrTypes: []string{"app__T"}, Properties: properties}
	}
	index := func(name, typ string, labels []string, properties ...string) neo4j.RemoteIndex {
		return neo4j.RemoteIndex{Name: name, Type: typ, EntityType: "NODE", LabelsOrTypes: labels, Properties: properties}
	}
	backing := index("k", "RANGE", []string{"app__T"}, "a", "b")
	backing.OwningConstraint = "k"
	one, two := []string{"app__T"}, []string{"app__T", "app__U"}
	const hostile = "x\x1b[2J\nforged: line"

	for _, tt := range []struct {
		name string
		plan neo4j.Plan
		want string
	}{
		{"an empty plan", neo4j.Plan{}, noElements + noConstraints + noIndexes},
		{
			"every bucket",
			neo4j.Plan{
				GraphType: neo4j.GraphTypeDiff{
					Match: []cypher.Element{{}},
					Drift: []neo4j.ElementDrift{
						{Desired: cypher.Element{EntityType: "NODE", LabelOrType: "app__T"}, Reason: "the type of x is STRING"},
						{Desired: cypher.Element{EntityType: "RELATIONSHIP", LabelOrType: "R"}, Reason: "blocked", Blockers: neo4j.Blockers{
							Constraints: []neo4j.RemoteConstraint{{Name: "r", Type: "RELATIONSHIP_PROPERTY_TYPE", EntityType: "RELATIONSHIP", LabelsOrTypes: []string{"R"}, Properties: []string{"x"}}},
							Elements:    []neo4j.RemoteElement{{EntityType: "NODE", LabelOrType: "other"}, {EntityType: "RELATIONSHIP", LabelOrType: "S"}},
						}},
					},
					Create:   []cypher.Element{{Statement: "ADD e"}},
					Drop:     []neo4j.RemoteElement{{EntityType: "RELATIONSHIP", LabelOrType: "Q"}},
					Excluded: make([]neo4j.RemoteElement, 3),
				},
				Constraints: neo4j.ConstraintDiff{
					Match:    []neo4j.ConstraintMatch{{Desired: cypher.Constraint{Name: "c1"}}},
					Drift:    []neo4j.ConstraintDrift{{Desired: cypher.Constraint{Name: "c2"}, Reason: "type mismatch", Blockers: neo4j.Blockers{Constraints: []neo4j.RemoteConstraint{node("c2", "NODE_PROPERTY_TYPE", "x")}}}},
					Create:   []cypher.Constraint{{Statement: "CREATE CONSTRAINT c3"}, {Statement: "CREATE CONSTRAINT c4"}},
					Drop:     []neo4j.RemoteConstraint{{Name: "c5", CreateStatement: "CREATE CONSTRAINT c5"}},
					Excluded: make([]neo4j.RemoteConstraint, 1),
				},
				Indexes: neo4j.IndexDiff{
					Match:  []neo4j.IndexMatch{{Desired: cypher.Index{Name: "i1"}}},
					Drift:  []neo4j.IndexDrift{{Desired: cypher.Index{Name: "i2"}, Reason: "vector dimension mismatch", Blockers: neo4j.Blockers{Indexes: []neo4j.RemoteIndex{index("i2", "VECTOR", one, "v")}}}},
					Create: []cypher.Index{{Statement: "CREATE INDEX i3"}},
					Drop:   []neo4j.RemoteIndex{index("i4", "RANGE", one)},
					Unverified: []neo4j.IndexUnverified{
						{Actual: index("i5", "VECTOR", one, "v"), Reason: "no vector configuration"},
						{Actual: index("i6", "RANGE", one, "v"), Reason: "still populating"},
					},
					Served:   []neo4j.IndexServed{{Desired: cypher.Index{Name: "i7"}, Constraint: cypher.Constraint{Name: "c1"}}},
					Excluded: make([]neo4j.RemoteIndex, 2),
				},
			},
			`matched: 1 elements
graph type drift: app__T (the type of x is STRING)
graph type drift: relationship type R (blocked)
  graph type blocker: RELATIONSHIP_PROPERTY_TYPE constraint "r" on relationship type R(x)
  graph type blocker: element on other
  graph type blocker: element on relationship type S
graph type create: ADD e
graph type drop: relationship type Q

graph type summary: 1 matched, 2 drifted, 1 to create, 1 to drop (total: 5)
graph type note: 3 database element(s) were not compared — on a label or relationship type this schema does not declare, or under --edition community
matched: 1 constraints
drift: c2 (type mismatch)
  blocker: NODE_PROPERTY_TYPE constraint "c2" on app__T(x)
create: CREATE CONSTRAINT c3
create: CREATE CONSTRAINT c4
drop: CREATE CONSTRAINT c5 (name: c5)

summary: 1 matched, 1 drifted, 2 to create, 1 to drop (total: 5)
note: 1 database constraint(s) were not compared — on a label or relationship type this schema does not declare, or of a kind it cannot express
matched: 1 indexes
index drift: i2 (vector dimension mismatch)
  index blocker: VECTOR index "i2" on app__T(v)
index create: CREATE INDEX i3
index drop: i4 (RANGE on app__T)
index unverified: i5 (no vector configuration)
index unverified: i6 (still populating)
index served: i7 (by constraint c1)

index summary: 1 matched, 1 drifted, 1 to create, 1 to drop, 2 unverified, 1 served by a constraint (total: 7)
index note: 2 database index(es) were not compared — on a label this schema does not declare, of a kind it cannot express, or backing a constraint
index note: 2 index(es) could not be fully verified
`,
		},
		{
			"blockers follow their drift, the constraints first",
			neo4j.Plan{
				Constraints: neo4j.ConstraintDiff{Drift: []neo4j.ConstraintDrift{
					{Desired: cypher.Constraint{Name: "c1"}, Reason: "r1", Blockers: neo4j.Blockers{
						Constraints: []neo4j.RemoteConstraint{node("c1", "NODE_KEY", "a", "b")},
						Indexes:     []neo4j.RemoteIndex{index("multi", "FULLTEXT", two, "a"), backing},
					}},
					{Desired: cypher.Constraint{Name: "c2"}, Reason: "r2", Blockers: neo4j.Blockers{
						Constraints: []neo4j.RemoteConstraint{node("c2", "NODE_PROPERTY_TYPE", "b")},
					}},
				}},
				Indexes: neo4j.IndexDiff{Drift: []neo4j.IndexDrift{
					{Desired: cypher.Index{Name: "i1"}, Reason: "r3", Blockers: neo4j.Blockers{
						Indexes: []neo4j.RemoteIndex{index("i1", "VECTOR", one, "v"), backing, index("multi", "FULLTEXT", two, "a")},
					}},
					{Desired: cypher.Index{Name: "i2"}, Reason: "r4", Blockers: neo4j.Blockers{
						Constraints: []neo4j.RemoteConstraint{node("i2", "NODE_PROPERTY_EXISTENCE", "v")},
						Indexes:     []neo4j.RemoteIndex{index("text", "TEXT", one, "v")},
					}},
				}},
			},
			noElements + `drift: c1 (r1)
  blocker: NODE_KEY constraint "c1" on app__T(a, b)
  blocker: FULLTEXT index "multi" on app__T|app__U(a)
  blocker: RANGE index "k" on app__T(a, b), which backs constraint "k": drop the constraint
drift: c2 (r2)
  blocker: NODE_PROPERTY_TYPE constraint "c2" on app__T(b)

summary: 0 matched, 2 drifted, 0 to create, 0 to drop (total: 2)
index drift: i1 (r3)
  index blocker: VECTOR index "i1" on app__T(v)
  index blocker: RANGE index "k" on app__T(a, b), which backs constraint "k": drop the constraint
  index blocker: FULLTEXT index "multi" on app__T|app__U(a)
index drift: i2 (r4)
  index blocker: NODE_PROPERTY_EXISTENCE constraint "i2" on app__T(v)
  index blocker: TEXT index "text" on app__T(v)

index summary: 0 matched, 2 drifted, 0 to create, 0 to drop, 0 unverified, 0 served by a constraint (total: 2)
`,
		},
		{
			// A LOOKUP index names no label, and a relationship's object names its type.
			"blockers on no label and on a relationship",
			neo4j.Plan{Constraints: neo4j.ConstraintDiff{Drift: []neo4j.ConstraintDrift{{
				Desired: cypher.Constraint{Name: "c1"}, Reason: "r",
				Blockers: neo4j.Blockers{
					Constraints: []neo4j.RemoteConstraint{
						{Name: "key", Type: "NODE_KEY", EntityType: "NODE", Properties: []string{"a"}},
						{Name: "rel", Type: "RELATIONSHIP_PROPERTY_TYPE", EntityType: "RELATIONSHIP", LabelsOrTypes: []string{"OTHER"}, Properties: []string{"title"}},
					},
					Indexes: []neo4j.RemoteIndex{
						{Name: "lookup", Type: "LOOKUP", EntityType: "NODE"},
						{Name: "since", Type: "RANGE", EntityType: "relationship", Properties: []string{"since"}},
					},
				},
			}}}},
			noElements + `drift: c1 (r)
  blocker: NODE_KEY constraint "key" on no label(a)
  blocker: RELATIONSHIP_PROPERTY_TYPE constraint "rel" on relationship type OTHER(title)
  blocker: LOOKUP index "lookup" on no label()
  blocker: RANGE index "since" on no relationship type(since)

summary: 0 matched, 1 drifted, 0 to create, 0 to drop (total: 1)
` + noIndexes,
		},
		{
			"the server's text cannot act on the terminal",
			neo4j.Plan{
				Constraints: neo4j.ConstraintDiff{
					Drift: []neo4j.ConstraintDrift{{Desired: cypher.Constraint{Name: "c1"}, Reason: hostile, Blockers: neo4j.Blockers{
						Constraints: []neo4j.RemoteConstraint{{Name: hostile, Type: "NODE_PROPERTY_UNIQUENESS", EntityType: "NODE", LabelsOrTypes: []string{hostile}, Properties: []string{"id"}}},
					}}},
					Drop: []neo4j.RemoteConstraint{{Name: hostile, CreateStatement: hostile}},
				},
				Indexes: neo4j.IndexDiff{
					Drift: []neo4j.IndexDrift{{Desired: cypher.Index{Name: "i1"}, Reason: hostile, Blockers: neo4j.Blockers{
						Indexes: []neo4j.RemoteIndex{index("b", hostile, []string{hostile}, hostile)},
					}}},
					Drop:       []neo4j.RemoteIndex{index(hostile, "RANGE", one)},
					Unverified: []neo4j.IndexUnverified{{Actual: index(hostile, "RANGE", one), Reason: hostile}},
				},
			},
			noElements + `drift: c1 (x␛[2J␊forged: line)
  blocker: NODE_PROPERTY_UNIQUENESS constraint "x\x1b[2J\nforged: line" on x␛[2J␊forged: line(id)
drop: x␛[2J␊forged: line (name: x␛[2J␊forged: line)

summary: 0 matched, 1 drifted, 0 to create, 1 to drop (total: 2)
index drift: i1 (x␛[2J␊forged: line)
  index blocker: x␛[2J␊forged: line index "b" on x␛[2J␊forged: line(x␛[2J␊forged: line)
index drop: x␛[2J␊forged: line (RANGE on app__T)
index unverified: x␛[2J␊forged: line (x␛[2J␊forged: line)

index summary: 0 matched, 1 drifted, 0 to create, 1 to drop, 1 unverified, 0 served by a constraint (total: 3)
index note: 1 index(es) could not be fully verified
`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			require.NoError(t, reportPlan(&out, tt.plan))
			assert.Equal(t, tt.want, out.String())
		})
	}
}
