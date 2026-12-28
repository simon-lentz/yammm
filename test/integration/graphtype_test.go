//go:build neo4j_integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	neo4jdriver "github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
	n4j "github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// runSingleConstraints runs a script of testdata/single_constraints, which holds one constraint for each rule
// where the schema now declares an element.
func runSingleConstraints(t *testing.T, ctx context.Context, name string) {
	t.Helper()
	script, err := os.ReadFile(filepath.Join("testdata", "single_constraints", name+".cypher"))
	require.NoError(t, err)
	for statement := range strings.SplitSeq(strings.TrimSpace(string(script)), ";\n") {
		run(t, ctx, strings.TrimSuffix(statement, ";"))
	}
	awaitIndexes(t, ctx)
}

func sortedConstraints(t *testing.T, ctx context.Context) []n4j.RemoteConstraint {
	t.Helper()
	return slices.SortedFunc(slices.Values(readConstraints(t, ctx)), func(a, b n4j.RemoteConstraint) int { return strings.Compare(a.Name, b.Name) })
}

func TestGraphType_ReplacesSingleConstraintsInOneApply(t *testing.T) {
	ctx := context.Background()
	requireEnterprise(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	for script, s := range map[string]schema.Schema{
		"roundtrip":           loadRoundTripSchema(t),
		"roundtrip_node_keys": loadRoundTripSchema(t),
		"relationships":       loadRelationshipSchema(t),
	} {
		t.Run(script, func(t *testing.T) {
			dropAll(t, ctx)
			runSingleConstraints(t, ctx, script)
			before := sortedConstraints(t, ctx)
			var keys []n4j.RemoteConstraint
			for _, rc := range before {
				if rc.Classification == "undesignated" {
					keys = append(keys, rc)
				}
			}
			require.NotEmpty(t, keys)

			applyPlan(t, ctx, liveDiff(t, ctx, a, s))
			requireCleanPlan(t, liveDiff(t, ctx, a, s))
			assert.Equal(t, keys, slices.DeleteFunc(sortedConstraints(t, ctx), func(rc n4j.RemoteConstraint) bool { return rc.Classification == "dependent" }),
				"the keys alone are left beside the graph type, as they were")

			dropElements(t, ctx)
			runSingleConstraints(t, ctx, script)
			assert.Equal(t, before, sortedConstraints(t, ctx), "the way back gives the same constraints")
		})
	}
}

// work counts what a plan creates, drifts and drops: elements, constraints, then indexes.
func work(p n4j.Plan) string {
	g, c, i := p.GraphType, p.Constraints, p.Indexes
	return fmt.Sprintf("%d,%d,%d %d,%d,%d %d,%d,%d", len(g.Create), len(g.Drift), len(g.Drop),
		len(c.Create), len(c.Drift), len(c.Drop), len(i.Create), len(i.Drift), len(i.Drop))
}

func TestGraphType_EachChangeConvergesInOneApply(t *testing.T) {
	ctx := context.Background()
	requireEnterprise(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	const (
		cites = "--> CITES (_:many) Doc { page Integer }\n"
		plain = "title String required\n n Integer\n" + cites
	)
	load := func(t *testing.T, doc, tag, more string) schema.Schema {
		t.Helper()
		s, err := schema.LoadString(ctx, fmt.Sprintf("schema \"gt\"\ntype Doc {\nid String primary\n%s}\ntype Tag {\ntag String primary\n%s}\n%s", doc, tag, more), "gt.yammm")
		require.NoError(t, err)
		return s
	}
	for _, tc := range []struct {
		name string
		// The schema that the database holds before state runs. An empty doc holds none.
		doc, tag, more string
		state          []string
		toDoc, toTag   string
		toMore         string
		want           string
	}{
		{name: "no change", doc: plain, toDoc: plain, want: "0,0,0 0,0,0 0,0,0"},
		{name: "a new database", toDoc: plain, want: "3,0,0 2,0,0 0,0,0"},
		{name: "a property is added", doc: plain, toDoc: "extra Boolean\n" + plain, want: "0,1,0 0,0,0 0,0,0"},
		{name: "a property is dropped", doc: plain, toDoc: "title String required\n" + cites, want: "0,1,0 0,0,0 0,0,0"},
		{name: "a property takes another type", doc: plain, toDoc: "title String required\n n Float\n" + cites, want: "0,1,0 0,0,0 0,0,0"},
		{name: "a property becomes required", doc: plain, toDoc: "title String required\n n Integer required\n" + cites, want: "0,1,0 0,0,0 0,0,0"},
		{name: "a property becomes optional", doc: plain, toDoc: "title String\n n Integer\n" + cites, want: "0,1,0 0,0,0 0,0,0"},
		{name: "a type and a relation are added", doc: plain, toDoc: plain, toMore: "type Note {\nnote String primary\n--> ON (_:one) Doc\n}\n", want: "2,0,0 1,0,0 0,0,0"},
		{name: "a relation takes another target", doc: "--> CITES (_:many) Doc\n", toDoc: "--> CITES (_:many) Tag\n", want: "0,1,0 0,0,0 0,0,0"},
		{name: "a second source opens an end", doc: plain, toDoc: plain, toTag: cites, want: "0,1,0 0,0,0 0,0,0"},
		{name: "one source is left and closes the end", doc: plain, tag: cites, toDoc: plain, want: "0,1,0 0,0,0 0,0,0"},
		{name: "an edge property is dropped", doc: "--> CITES (_:many) Doc { page Integer }\n", toDoc: "--> CITES (_:many) Doc\n", want: "0,1,0 0,0,0 0,0,0"},
		{
			name: "both ends open and no property is left", doc: "--> CITES (_:many) Doc\n",
			toDoc: "--> CITES (_:many) Doc\n", toTag: "--> CITES (_:many) Tag\n", want: "0,0,1 0,0,0 0,0,0",
		},
		{
			name: "a relation with two open ends gains a property", doc: "--> CITES (_:many) Doc\n", tag: "--> CITES (_:many) Tag\n",
			toDoc: "--> CITES (_:many) Doc { page Integer }\n", toTag: "--> CITES (_:many) Tag\n", want: "1,0,0 0,0,0 0,0,0",
		},
		{name: "the primary key moves", doc: "code String required\n", toDoc: "code String required\n", want: "0,0,0 1,0,1 0,0,0", state: []string{
			"DROP CONSTRAINT gt__Doc_id_unique",
			"CREATE CONSTRAINT gt__Doc_id_unique FOR (n:gt__Doc) REQUIRE n.code IS UNIQUE",
		}},
		{name: "a rule of its own on an undeclared property", toDoc: plain, want: "2,1,0 2,0,0 0,0,0", state: []string{
			"CREATE CONSTRAINT own FOR (n:gt__Doc) REQUIRE n.elsewhere IS NOT NULL",
		}},
		{name: "a rule of its own on a relationship type", toDoc: plain, want: "2,1,0 2,0,0 0,0,0", state: []string{
			"CREATE CONSTRAINT own FOR ()-[r:CITES]-() REQUIRE r.page IS :: STRING",
		}},
		{name: "a type constraint that holds a key's name", toDoc: plain, want: "2,1,0 2,0,0 0,0,0", state: []string{
			"CREATE CONSTRAINT gt__Doc_id_unique FOR (n:gt__Doc) REQUIRE n.title IS :: STRING",
		}},
		{name: "an element with a property of any type", toDoc: plain, want: "2,1,0 2,0,0 0,0,0", state: []string{
			"CYPHER 25 ALTER CURRENT GRAPH TYPE ADD { (:gt__Doc => {title :: ANY NOT NULL}) }",
		}},
		{name: "a declared element that implies another", doc: plain, toDoc: plain, want: "2,1,0 0,0,0 0,0,0", state: []string{
			"CYPHER 25 ALTER CURRENT GRAPH TYPE DROP { ()-[:CITES =>]->() }",
			"CYPHER 25 ALTER CURRENT GRAPH TYPE DROP { (:gt__Doc =>) }",
			"CYPHER 25 ALTER CURRENT GRAPH TYPE DROP { (:gt__Tag =>) }",
			"CYPHER 25 ALTER CURRENT GRAPH TYPE ADD { (:gt__Doc => :gt__Tag {id :: STRING NOT NULL, title :: STRING NOT NULL, n :: INTEGER}) }",
		}},
		{name: "another tool's element that implies a declared label", toDoc: plain, want: "2,1,0 2,0,0 0,0,0", state: []string{
			"CYPHER 25 ALTER CURRENT GRAPH TYPE ADD { (:other__Thing => :gt__Doc {x :: STRING}) }",
			"CYPHER 25 ALTER CURRENT GRAPH TYPE ADD { ()-[:OTHER =>]->(:other__Thing =>) }",
		}},
		{name: "a NODE KEY over the declared key", doc: plain, toDoc: plain, want: "0,0,0 0,0,0 0,0,0", state: []string{
			"DROP CONSTRAINT gt__Doc_id_unique",
			"CREATE CONSTRAINT gt__Doc_id_unique FOR (n:gt__Doc) REQUIRE n.id IS NODE KEY",
		}},
		{name: "a NODE KEY over an optional property", doc: plain, toDoc: plain, want: "0,0,0 0,0,1 0,0,0", state: []string{
			"CREATE CONSTRAINT own FOR (n:gt__Doc) REQUIRE n.n IS NODE KEY",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dropAll(t, ctx)
			a := newConfig(t, ctx, cypher.Config{})
			if tc.doc != "" {
				applySchemaDDL(t, ctx, a, load(t, tc.doc, tc.tag, tc.more))
			}
			for _, statement := range tc.state {
				run(t, ctx, statement)
			}
			awaitIndexes(t, ctx)

			s := load(t, tc.toDoc, tc.toTag, tc.toMore)
			plan := liveDiff(t, ctx, a, s)
			assert.Equal(t, tc.want, work(plan), "%+v", plan)
			applyPlan(t, ctx, plan)
			requireCleanPlan(t, liveDiff(t, ctx, a, s))
		})
	}
}

// The declared EMPLOYS edges leave a Company, and this one leaves a Person.
func TestGraphType_AConversionThatTheDataBreaksLeavesTheConstraints(t *testing.T) {
	ctx := context.Background()
	requireEnterprise(t, ctx)
	clean := func() {
		run(t, ctx, "MATCH (n:rc__Person) DETACH DELETE n")
		dropAll(t, ctx)
	}
	clean()
	t.Cleanup(clean)

	runSingleConstraints(t, ctx, "relationships")
	run(t, ctx, "CREATE (:rc__Person {person_id: 'a'})-[:EMPLOYS {role: 'r', grade: 1, rate: 1.0, active: true, since: date('2024-01-02'), "+
		"hired_at: datetime('2024-01-02T03:04:05Z'), badge: 'b', level: 'a'}]->(:rc__Person {person_id: 'b'})")
	before := sortedConstraints(t, ctx)

	a, s := newConfig(t, ctx, cypher.Config{}), loadRelationshipSchema(t)
	plan := liveDiff(t, ctx, a, s)
	require.ErrorContains(t, tryPlan(ctx, neo4jdriver.SessionConfig{}, plan), "EMPLOYS")
	assert.Equal(t, before, sortedConstraints(t, ctx))

	run(t, ctx, "MATCH ()-[r:EMPLOYS]->() DELETE r")
	applyPlan(t, ctx, plan)
	requireCleanPlan(t, liveDiff(t, ctx, a, s))
}

// An element refuses values of a property's new type, and the server refuses the new rule over values of the old.
func TestGraphType_APropertyTakesAnotherTypeThroughBoth(t *testing.T) {
	ctx := context.Background()
	requireEnterprise(t, ctx)
	clean := func() {
		run(t, ctx, "MATCH (n:tc__Doc) DETACH DELETE n")
		dropAll(t, ctx)
	}
	clean()
	t.Cleanup(clean)
	load := func(rank, embedding string) schema.Schema {
		s, err := schema.LoadString(ctx, fmt.Sprintf(`schema "tc"

type Doc {
	id        String primary
	rank      %s required
	embedding %s
	--> CITES (_:many) Doc
}
`, rank, embedding), "tc.yammm")
		require.NoError(t, err)
		return s
	}
	a := newConfig(t, ctx, cypher.Config{})
	applySchemaDDL(t, ctx, a, load("Integer", "List<Float>"))
	run(t, ctx, "CREATE (:tc__Doc {id: 'a', rank: 1, embedding: [1.0, 2.0, 0.1]})-[:CITES]->(:tc__Doc {id: 'b', rank: 2})")

	const convert = "CYPHER 25 MATCH (n:tc__Doc) SET n.rank = toFloat(n.rank), n.embedding = vector(n.embedding, 3, FLOAT64)"
	s := load("Float", "Vector[3]")
	plan := liveDiff(t, ctx, a, s)
	require.ErrorContains(t, tryPlan(ctx, neo4jdriver.SessionConfig{}, plan), "tc__Doc")
	_, err := neo4jdriver.ExecuteQuery(ctx, driver(t), convert, nil, neo4jdriver.EagerResultTransformer)
	require.ErrorContains(t, err, "INTEGER")

	require.Len(t, plan.GraphType.Drift, 1)
	both := plan.GraphType.Drift[0].Desired
	for i, p := range both.Properties {
		if old, changed := map[string]string{"rank": "INTEGER", "embedding": "LIST<FLOAT NOT NULL>"}[p.Name]; changed {
			both.Properties[i].TypeExpr = old + " | " + p.TypeExpr
		}
	}
	run(t, ctx, both.AlterStatement())
	run(t, ctx, convert)
	applyPlan(t, ctx, liveDiff(t, ctx, a, s))
	requireCleanPlan(t, liveDiff(t, ctx, a, s))
	assert.Equal(t, map[string]any{"rank": 1.0, "type": "VECTOR<FLOAT NOT NULL>(3) NOT NULL"},
		single(t, ctx, "CYPHER 25 MATCH (n:tc__Doc {id: 'a'}) RETURN n.rank AS rank, valueType(n.embedding) AS type"))
}

// The names are new to the database, so the role also creates each label, relationship type and property name.
func TestPlan_RunsUnderTheManagementPrivilegesAlone(t *testing.T) {
	ctx := context.Background()
	requireEnterprise(t, ctx)
	dropAll(t, ctx)
	t.Cleanup(func() {
		run(t, ctx, "DROP ROLE migrator IF EXISTS")
		run(t, ctx, "DROP USER migrator IF EXISTS")
		dropAll(t, ctx)
	})
	run(t, ctx, "CREATE USER migrator SET PASSWORD 'migrator-password' CHANGE NOT REQUIRED")
	run(t, ctx, "CREATE ROLE migrator")
	run(t, ctx, "GRANT ROLE migrator TO migrator")
	for _, privilege := range []string{"ACCESS", "CONSTRAINT MANAGEMENT", "INDEX MANAGEMENT", "NAME MANAGEMENT"} {
		run(t, ctx, "GRANT "+privilege+" ON DATABASE neo4j TO migrator")
	}

	s, err := schema.LoadString(ctx, `schema "priv"
type Sender { sender_ref String primary
              --> PRIV_SENDS (_:many) Parcel { priv_sent Date required } }
type Parcel { parcel_ref String primary
              priv_note String @index }
`, "priv.yammm")
	require.NoError(t, err)
	a := newConfig(t, ctx, cypher.Config{})
	run(t, ctx, "CREATE CONSTRAINT priv_own FOR (n:priv__Parcel) REQUIRE n.parcel_ref IS NOT NULL")
	require.NoError(t, tryPlan(ctx, neo4jdriver.SessionConfig{ImpersonatedUser: "migrator"}, liveDiff(t, ctx, a, s)))
	awaitIndexes(t, ctx)
	requireCleanPlan(t, liveDiff(t, ctx, a, s))
}

func TestDiffCommand_ItsScriptConvergesTheDatabase(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	edition := "community"
	if isEnterprise(t, ctx) {
		edition = "enterprise"
		runSingleConstraints(t, ctx, "relationships")
	}
	diff := func(flags ...string) clitest.Result {
		return clitest.Run(t, append([]string{
			"neo4j", "diff", "--uri", shared.uri, "--username", "neo4j", "--password", adminPassword, "--edition", edition,
			filepath.Join("testdata", "relationships.yammm"),
		}, flags...)...)
	}

	script := diff("--script")
	require.Equal(t, cli.ExitValidation, script.Code, script.Stderr)
	runInShell(t, ctx, script.Stdout)
	awaitIndexes(t, ctx)

	report := diff()
	assert.Equal(t, cli.ExitOK, report.Code, report.Stdout+report.Stderr)
}

// An alias takes any character, so its name holds what the shell and Cypher read apart.
func TestDiffCommand_ItsScriptSelectsTheDatabaseThatItRead(t *testing.T) {
	ctx := context.Background()
	requireEnterprise(t, ctx)
	dropAll(t, ctx)
	run(t, ctx, "CREATE DATABASE `plan-target` WAIT")
	t.Cleanup(func() { run(t, ctx, "DROP DATABASE `plan-target` WAIT") })
	const alias = "plan`target.v1"
	run(t, ctx, "CREATE ALIAS "+cypher.QuoteIdentifier(alias)+" FOR DATABASE `plan-target`")
	t.Cleanup(func() { run(t, ctx, "DROP ALIAS "+cypher.QuoteIdentifier(alias)+" FOR DATABASE") })

	diff := func(database string, flags ...string) clitest.Result {
		return clitest.Run(t, append([]string{
			"neo4j", "diff", "--uri", shared.uri, "--username", "neo4j", "--password", adminPassword, "--database", database,
			filepath.Join("testdata", "relationships.yammm"),
		}, flags...)...)
	}
	script := diff(alias, "--script", "--json")
	require.Equal(t, cli.ExitValidation, script.Code, script.Stderr)
	assert.True(t, json.Valid([]byte(script.Stderr)), script.Stderr)
	runInShell(t, ctx, script.Stdout)

	// Exit 3 is an index that still populates.
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		report := diff(alias)
		assert.Equal(c, cli.ExitOK, report.Code, report.Stdout+report.Stderr)
	}, time.Minute, time.Second)
	assert.Equal(t, cli.ExitValidation, diff("neo4j").Code)
}

func runInShell(t *testing.T, ctx context.Context, script string) {
	t.Helper()
	const inContainer = "/tmp/plan.cypher"
	require.NoError(t, shared.container.CopyToContainer(ctx, []byte(script), inContainer, 0o644))
	code, output, err := shared.container.Exec(ctx, []string{"cypher-shell", "-u", "neo4j", "-p", adminPassword, "--fail-fast", "-f", inContainer})
	require.NoError(t, err)
	printed, err := io.ReadAll(output)
	require.NoError(t, err)
	require.Zero(t, code, "%s", printed)
}
