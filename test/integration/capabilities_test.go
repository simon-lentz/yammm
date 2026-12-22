//go:build neo4j_integration

package integration

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	neo4jdriver "github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	n4j "github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// isEnterprise reports whether the running server supports the Enterprise-only constraint kinds.
func isEnterprise(t *testing.T, ctx context.Context) bool {
	t.Helper()
	for _, rec := range query(t, ctx, "CALL dbms.components() YIELD edition") {
		if edition, _ := rec["edition"].(string); strings.EqualFold(edition, "enterprise") {
			return true
		}
	}
	return false
}

func requireEnterprise(t *testing.T, ctx context.Context) {
	t.Helper()
	if !isEnterprise(t, ctx) {
		t.Skip("Enterprise-only capability; set YAMMM_NEO4J_TEST_IMAGE back to an Enterprise image")
	}
}

// [TestRelationshipConstraints_ExecuteAndReadBackInSync] covers the relationship kinds.
func TestAllConstraintKindsExecute(t *testing.T) {
	ctx := context.Background()
	driver(t)
	requireEnterprise(t, ctx)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{NodeKeys: true})
	s := loadRoundTripSchema(t)

	constraints, res := a.Constraints(s)
	require.NoError(t, res)
	for _, c := range constraints {
		run(t, ctx, c.Statement)
	}
	awaitIndexes(t, ctx)

	emitted := map[cypher.ConstraintKind]bool{}
	for _, c := range constraints {
		emitted[c.Kind] = true
	}
	live := map[string]bool{}
	for _, rec := range query(t, ctx, "SHOW CONSTRAINTS YIELD type") {
		typ, _ := rec["type"].(string)
		live[typ] = true
	}
	// A kind must be emitted before it is asserted live, or the server check passes for a kind no longer
	// emitted.
	for kind, want := range map[cypher.ConstraintKind]string{
		cypher.ConstraintNotNull: "NODE_PROPERTY_EXISTENCE",
		cypher.ConstraintType:    "NODE_PROPERTY_TYPE",
		cypher.ConstraintNodeKey: "NODE_KEY",
	} {
		if assert.True(t, emitted[kind], "the library emitted no %v constraint", kind) {
			assert.True(t, live[want], "the library emitted %v but no %s constraint exists on the server", kind, want)
		}
	}
	t.Logf("constraint kinds live on the server: %v", slices.Sorted(maps.Keys(live)))
}

// It runs on both editions by design: the primary key must be enforced as NODE KEY where the edition holds
// one, and as UNIQUE on Community, whose server refuses a NODE KEY.
func TestNodeKeyRequest_EnforcesPrimaryKeyOnEitherEdition(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	enterprise := isEnterprise(t, ctx)
	a := newConfig(t, ctx, cypher.Config{NodeKeys: true})
	s := loadRoundTripSchema(t)

	var warnings []diagnostic.Issue
	constraints, err := a.Constraints(s, cypher.WithWarnings(func(w diagnostic.Issue) { warnings = append(warnings, w) }))
	require.NoError(t, err)

	gotWarning := slices.ContainsFunc(warnings, func(w diagnostic.Issue) bool { return w.Code() == cypher.W_NEO4J_NODE_KEY_UNSUPPORTED })
	assert.Equal(t, !enterprise, gotWarning, "only Community substitutes UNIQUE for NODE KEY; warnings %v", warnings)

	wantKind := cypher.ConstraintNodeKey
	if !enterprise {
		wantKind = cypher.ConstraintUnique
	}

	var emittedPK int
	for _, c := range constraints {
		if c.Kind == wantKind {
			emittedPK++
		}
		if !enterprise {
			assert.NotEqual(t, cypher.ConstraintNodeKey, c.Kind, "Community cannot hold it: %s", c.Statement)
		}
		run(t, ctx, c.Statement)
	}
	awaitIndexes(t, ctx)

	require.NotZero(t, emittedPK, "no %v constraint emitted: primary keys are unenforced", wantKind)

	// The library's diff judges liveness, since a server's type name follows the Cypher language.
	actual, err := n4j.ParseConstraints(query(t, ctx, n4j.ShowConstraints))
	require.NoError(t, err)
	cd := planAgainst(t, a, s, actual, readIndexes(t, ctx)).Constraints
	assert.Len(t, cd.Match, len(constraints), "drift %+v, create %+v, drop %+v", cd.Drift, cd.Create, cd.Drop)
}

// Community holds no TYPE constraint, so this runs on Enterprise alone.
func TestTypeConstraint_PropertyTypeRoundTrips(t *testing.T) {
	ctx := context.Background()
	driver(t)
	requireEnterprise(t, ctx)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)
	applySchemaDDL(t, ctx, a, s)

	desired, _ := a.Constraints(s)
	var wantType int
	for _, c := range desired {
		if c.Kind == cypher.ConstraintType {
			wantType++
		}
	}
	require.NotZero(t, wantType, "the fixture emitted no TYPE constraints; this test would prove nothing")

	records := query(t, ctx, n4j.ShowConstraints)
	parsed, err := n4j.ParseConstraints(records)
	require.NoError(t, err)
	var withPropertyType int
	for _, rc := range parsed {
		if rc.Type == "NODE_PROPERTY_TYPE" && rc.PropertyType != "" {
			withPropertyType++
		}
	}
	assert.Equal(t, wantType, withPropertyType)

	diff := planAgainst(t, a, s, parsed, readIndexes(t, ctx)).Constraints
	for _, d := range diff.Drift {
		t.Errorf("drift on a constraint the library itself applied: %s (%s)", d.Desired.Name, d.Reason)
	}
}

func TestTypeConstraint_DriftIsDetected(t *testing.T) {
	ctx := context.Background()
	driver(t)
	requireEnterprise(t, ctx)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)
	desired, _ := a.Constraints(s)

	var target cypher.Constraint
	for _, c := range desired {
		if c.Kind == cypher.ConstraintType && c.TypeExpr != "STRING" && len(c.Properties) == 1 {
			target = c
			break
		}
	}
	if target.Name == "" {
		t.Skip("no single-property non-STRING TYPE constraint in the fixture")
	}
	run(t, ctx, fmt.Sprintf(
		"CREATE CONSTRAINT %s IF NOT EXISTS FOR (n:%s) REQUIRE n.%s IS :: STRING",
		target.Name, target.LabelOrType, target.Properties[0],
	))

	parsed, err := n4j.ParseConstraints(query(t, ctx, n4j.ShowConstraints))
	require.NoError(t, err)
	diff := planAgainst(t, a, s, parsed, readIndexes(t, ctx)).Constraints
	require.Len(t, diff.Drift, 1, "the schema declares %s and the database enforces STRING", target.TypeExpr)
	t.Logf("drift reason: %s", diff.Drift[0].Reason)
	assert.Contains(t, diff.Drift[0].Reason, target.TypeExpr)
}

func TestParseConstraints_RefusesALiveTypeRecordWithNoPropertyType(t *testing.T) {
	ctx := context.Background()
	driver(t)
	requireEnterprise(t, ctx)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)
	applySchemaDDL(t, ctx, a, s)

	desired, _ := a.Constraints(s)
	var typeConstraints []cypher.Constraint
	for _, c := range desired {
		if c.Kind == cypher.ConstraintType {
			typeConstraints = append(typeConstraints, c)
		}
	}
	if len(typeConstraints) == 0 {
		t.Skip("no TYPE constraints in the fixture")
	}

	records := query(t, ctx,
		"SHOW CONSTRAINTS YIELD name, type, entityType, labelsOrTypes, properties, createStatement")
	parsed, err := n4j.ParseConstraints(records)
	require.ErrorContains(t, err, "reports no propertyType")
	assert.Empty(t, parsed)
}

// A single-label FULLTEXT is declarable, so the fulltext shape here is the multi-label form.
func TestUndeclarableIndexKinds_AreNotDropped(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)
	applySchemaDDL(t, ctx, a, s)

	run(t, ctx, "CREATE FULLTEXT INDEX rt_ft IF NOT EXISTS FOR (n:rt__Document|rt__Note) ON EACH [n.body]")
	run(t, ctx, "CREATE TEXT INDEX rt_text IF NOT EXISTS FOR (n:rt__Document) ON (n.state)")
	run(t, ctx, "CREATE POINT INDEX rt_point IF NOT EXISTS FOR (n:rt__Document) ON (n.location)")
	awaitIndexes(t, ctx)

	desired, _ := a.Indexes(s)
	parsed, err := n4j.ParseIndexes(query(t, ctx, n4j.ShowIndexes))
	require.NoError(t, err)
	diff := planAgainst(t, a, s, readConstraints(t, ctx), parsed).Indexes
	for _, d := range diff.Drop {
		t.Errorf("index %q (%s) reported as a drop; the schema cannot declare that kind", d.Name, d.Type)
	}
	assert.Len(t, diff.Match, len(desired))
}

// IF NOT EXISTS matches on the name, so a create over a name another index kind holds gives no declared
// index.
func TestNameHeldByAnotherKind_ServerBehavior(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)
	desired, res := a.Indexes(s)
	require.NoError(t, res)
	var rangeIdx cypher.Index
	for _, d := range desired {
		if d.Kind == cypher.IndexRange && len(d.Properties) == 1 {
			rangeIdx = d
			break
		}
	}
	require.NotEmpty(t, rangeIdx.Name, "no single-property range index in the fixture")

	run(t, ctx, fmt.Sprintf("CREATE FULLTEXT INDEX %s IF NOT EXISTS FOR (n:%s) ON EACH [n.%s]",
		rangeIdx.Name, rangeIdx.Label, rangeIdx.Properties[0]))
	awaitIndexes(t, ctx)

	// The server may refuse or silently no-op; either way the declared index must not exist afterwards.
	_, err := neo4jdriver.ExecuteQuery(ctx, driver(t), rangeIdx.Statement, nil,
		neo4jdriver.EagerResultTransformer)
	if err != nil {
		t.Logf("server REJECTS a CREATE over a name another kind holds: %v", err)
	} else {
		t.Log("server silently accepts the CREATE (IF NOT EXISTS matched on name)")
	}

	var kind string
	for _, rec := range query(t, ctx, "SHOW INDEXES YIELD name, type") {
		if n, _ := rec["name"].(string); n == rangeIdx.Name {
			kind, _ = rec["type"].(string)
		}
	}
	assert.Equal(t, "FULLTEXT", kind, "the FULLTEXT holder should still own the name %q", rangeIdx.Name)

	parsed, err := n4j.ParseIndexes(query(t, ctx, n4j.ShowIndexes))
	require.NoError(t, err)
	diff := planAgainst(t, a, s, readConstraints(t, ctx), parsed).Indexes
	for _, c := range diff.Create {
		assert.NotEqual(t, rangeIdx.Name, c.Name, "the database already holds the name, so the plan cannot converge")
	}
	require.Len(t, diff.Drift, 1)
	t.Logf("drift reason: %s", diff.Drift[0].Reason)
}

// LabelsOrTypes holds a relationship type on such a row, here one spelled like a label the schema owns.
func TestRelationshipObjects_AreNotClaimed(t *testing.T) {
	ctx := context.Background()
	driver(t)
	requireEnterprise(t, ctx)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)
	applySchemaDDL(t, ctx, a, s)

	run(t, ctx, "CREATE INDEX rt_rel_idx IF NOT EXISTS FOR ()-[r:rt__Document]-() ON (r.since)")
	run(t, ctx, "CREATE CONSTRAINT rt_rel_exists IF NOT EXISTS FOR ()-[r:rt__Document]-() REQUIRE r.since IS NOT NULL")
	awaitIndexes(t, ctx)

	parsedIdx, err := n4j.ParseIndexes(query(t, ctx, n4j.ShowIndexes))
	require.NoError(t, err)
	for _, d := range planAgainst(t, a, s, readConstraints(t, ctx), parsedIdx).Indexes.Drop {
		assert.NotEqual(t, "RELATIONSHIP", d.EntityType, d.Name)
	}

	parsedCons, err := n4j.ParseConstraints(query(t, ctx, n4j.ShowConstraints))
	require.NoError(t, err)
	for _, d := range planAgainst(t, a, s, parsedCons, readIndexes(t, ctx)).Constraints.Drop {
		assert.NotEqual(t, "RELATIONSHIP", d.EntityType, d.Name)
	}
}

// Node and relationship indexes occupy separate namespaces. The schema's DDL is not applied, since the node
// index must be absent for the plan to create it.
func TestRelationshipIndex_DoesNotBlockNodeIndexCreate(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)

	// The relationship type is spelled like the label that the schema's @index on `state` sits on.
	run(t, ctx, "CREATE INDEX rt_rel_state_idx IF NOT EXISTS FOR ()-[r:rt__Document]-() ON (r.state)")
	awaitIndexes(t, ctx)

	_, res := a.Indexes(s)
	require.NoError(t, res)
	parsed, err := n4j.ParseIndexes(query(t, ctx, n4j.ShowIndexes))
	require.NoError(t, err)

	diff := planAgainst(t, a, s, readConstraints(t, ctx), parsed).Indexes
	var created bool
	for _, c := range diff.Create {
		if c.Label == "rt__Document" && slices.Equal(c.Properties, []string{"state"}) {
			created = true
		}
	}
	assert.True(t, created, "the declared node index on rt__Document(state) was not a Create; drift %+v, create %+v", diff.Drift, diff.Create)
	// The precondition: the server holds the relationship index.
	var sawRel bool
	for _, ri := range parsed {
		if ri.Name == "rt_rel_state_idx" && ri.EntityType == "RELATIONSHIP" {
			sawRel = true
		}
	}
	assert.True(t, sawRel, "the relationship index was not introspected; this test proved nothing")
}

func TestUndeclaredSchemaOwnedIndex_IsDropped(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)
	applySchemaDDL(t, ctx, a, s)

	run(t, ctx, "CREATE INDEX rt_adhoc IF NOT EXISTS FOR (n:rt__Document) ON (n.title)")
	awaitIndexes(t, ctx)

	parsed, err := n4j.ParseIndexes(query(t, ctx, n4j.ShowIndexes))
	require.NoError(t, err)
	diff := planAgainst(t, a, s, readConstraints(t, ctx), parsed).Indexes
	if assert.Len(t, diff.Drop, 1) {
		assert.Equal(t, "rt_adhoc", diff.Drop[0].Name)
	}
}

func TestSiblingSchemaInSameDatabase_IsNotClaimed(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)
	applySchemaDDL(t, ctx, a, s)

	// A lowercase-leading segment, an uppercase-leading one, and one that extends a label this schema owns.
	for i, label := range []string{"rt__legacy__Foo", "rt__Core__Widget", "rt__Document__Nested"} {
		run(t, ctx, fmt.Sprintf("CREATE INDEX rt_sibling_%d IF NOT EXISTS FOR (n:%s) ON (n.x)", i, label))
	}
	awaitIndexes(t, ctx)

	parsed, err := n4j.ParseIndexes(query(t, ctx, n4j.ShowIndexes))
	require.NoError(t, err)
	diff := planAgainst(t, a, s, readConstraints(t, ctx), parsed).Indexes
	assert.Empty(t, diff.Drop, "another schema's index was reported as a drop")
}

func TestNodeIndex_ReportsExactlyOneLabel(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)
	applySchemaDDL(t, ctx, a, s)

	// Only a FULLTEXT index spans labels, so the single-label assertion below needs one to be falsifiable.
	run(t, ctx, "CREATE FULLTEXT INDEX rt_multi_ft IF NOT EXISTS FOR (n:rt__Document|rt__Note) ON EACH [n.title]")
	awaitIndexes(t, ctx)

	var sawMulti bool
	for _, rec := range query(t, ctx, n4j.ShowIndexes) {
		labels, _ := rec["labelsOrTypes"].([]any)
		entity, _ := rec["entityType"].(string)
		typ, _ := rec["type"].(string)
		if entity != "NODE" {
			continue
		}
		if typ == "FULLTEXT" {
			if len(labels) > 1 {
				sawMulti = true
			}
			continue
		}
		// A LOOKUP index covers every label and reports none.
		if typ == "LOOKUP" {
			assert.Nil(t, rec["labelsOrTypes"], "%v", rec["name"])
			continue
		}
		assert.Len(t, labels, 1, "%s %v", typ, rec["name"])
	}
	assert.True(t, sawMulti, "no multi-label index was observed; the single-label assertion above proved nothing")
}

func TestYieldStarCaller_ConstraintIndexesNotDropped(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)
	applySchemaDDL(t, ctx, a, s)

	records := query(t, ctx, "SHOW INDEXES YIELD *")
	parsed, err := n4j.ParseIndexes(records)
	require.NoError(t, err)
	var backing int
	for _, ri := range parsed {
		if ri.OwningConstraint != "" {
			backing++
		}
	}
	require.NotZero(t, backing, "YIELD * produced no constraint-backing index; the assertion would be vacuous")

	desired, _ := a.Indexes(s)
	diff := planAgainst(t, a, s, readConstraints(t, ctx), parsed).Indexes
	assert.Empty(t, diff.Drop)
	assert.Len(t, diff.Match, len(desired))
}

// The index covers enough nodes that its population is observable.
func TestPopulatingIndex_IsUnverified(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() {
		run(t, ctx, "MATCH (n:pop__Bulk) DETACH DELETE n")
		dropAll(t, ctx)
	})

	run(t, ctx, "MATCH (n:pop__Bulk) DETACH DELETE n")
	run(t, ctx, "UNWIND range(1, 200000) AS i CREATE (:pop__Bulk {v: toString(i)})")

	const name = "pop__Bulk_v_idx"
	run(t, ctx, fmt.Sprintf("CREATE INDEX %s IF NOT EXISTS FOR (n:pop__Bulk) ON (n.v)", name))

	a := newConfig(t, ctx, cypher.Config{})
	s, res := schema.LoadString(ctx, "schema \"pop\"\n\ntype Bulk {\n\tid String primary\n\tv String @index\n}\n", "pop.yammm")
	require.NoError(t, res)
	desired, _ := a.Indexes(s)
	require.Len(t, desired, 1)
	require.Equal(t, name, desired[0].Name)

	// Paced, so the queries do not compete with the population they observe.
	deadline := time.Now().Add(30 * time.Second)
	var sawPopulating bool
	for time.Now().Before(deadline) {
		parsed, err := n4j.ParseIndexes(query(t, ctx, n4j.ShowIndexes))
		require.NoError(t, err)
		var state string
		for _, ri := range parsed {
			if ri.Name == name {
				state = ri.State
			}
		}
		if strings.EqualFold(state, "POPULATING") {
			sawPopulating = true
			diff := planAgainst(t, a, s, readConstraints(t, ctx), parsed).Indexes
			if assert.Len(t, diff.Unverified, 1, "match %+v, drift %+v", diff.Match, diff.Drift) {
				t.Logf("POPULATING classified as unverified: %s", diff.Unverified[0].Reason)
			}
			break
		}
		// Any other state ends the watch: the POPULATING window has closed or will never open.
		if state != "" && !strings.EqualFold(state, "POPULATING") {
			t.Logf("index %q reached state %q without an observed POPULATING window", name, state)
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	// No skip: the ONLINE check below does not depend on the window.
	if !sawPopulating {
		t.Log("the index came online too fast to observe POPULATING on this machine; the ONLINE assertion still runs")
	}

	awaitIndexes(t, ctx)
	parsed, err := n4j.ParseIndexes(query(t, ctx, n4j.ShowIndexes))
	require.NoError(t, err)
	assert.Len(t, planAgainst(t, a, s, readConstraints(t, ctx), parsed).Indexes.Match, 1)
}

// Index names are global, so a name held on an unowned label still makes the emitted create a silent no-op.
func TestNameHeldOnForeignLabel_BlocksCreate(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)
	desired, res := a.Indexes(s)
	require.NoError(t, res)
	var target cypher.Index
	for _, d := range desired {
		if d.Kind == cypher.IndexRange && len(d.Properties) == 1 {
			target = d
			break
		}
	}
	require.NotEmpty(t, target.Name, "no single-property range index in the fixture")

	run(t, ctx, fmt.Sprintf("CREATE INDEX %s IF NOT EXISTS FOR (n:foreign__Thing) ON (n.x)", target.Name))
	awaitIndexes(t, ctx)

	// The server accepts the library's create and does nothing.
	run(t, ctx, target.Statement)
	for _, rec := range query(t, ctx, "SHOW INDEXES YIELD name, labelsOrTypes") {
		if n, _ := rec["name"].(string); n == target.Name {
			labels, _ := rec["labelsOrTypes"].([]any)
			if assert.Len(t, labels, 1, n) {
				assert.Equal(t, "foreign__Thing", labels[0], n)
			}
		}
	}

	parsed, err := n4j.ParseIndexes(query(t, ctx, n4j.ShowIndexes))
	require.NoError(t, err)
	diff := planAgainst(t, a, s, readConstraints(t, ctx), parsed).Indexes
	for _, c := range diff.Create {
		assert.NotEqual(t, target.Name, c.Name, "a foreign label already holds the name, so the plan cannot converge")
	}
	require.Len(t, diff.Drift, 1)
	t.Logf("drift reason: %s", diff.Drift[0].Reason)
}

// One @@index reaches Doc, keyed on doc_id, and Rev, keyed on (doc_id, rev). The server never creates Doc's
// index, since the key constraint's backing index serves its definition, and the plan files it as Served.
func TestDefinitionServedByConstraintIndex_IsSatisfied(t *testing.T) {
	ctx := context.Background()
	driver(t)
	t.Cleanup(func() { dropAll(t, ctx) })

	s, res := schema.LoadString(ctx, `schema "pk"
abstract type Base { doc_id String primary
                     @@index(doc_id) }
type Doc extends Base { }
type Rev extends Base { rev String primary }
`, "pk.yammm")
	require.NoError(t, res)

	for _, tc := range []struct {
		name    string
		nodeKey bool
	}{
		{"UNIQUE", false},
		{"NODE KEY", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.nodeKey {
				requireEnterprise(t, ctx)
			}
			dropAll(t, ctx)
			a := newConfig(t, ctx, cypher.Config{NodeKeys: tc.nodeKey})
			applySchemaDDL(t, ctx, a, s)

			desired, _ := a.Indexes(s)
			doc, _ := s.Type("Doc")
			rev, _ := s.Type("Rev")
			docLabel, revLabel := a.Label(doc), a.Label(rev)
			byLabel := map[string]cypher.Index{}
			for _, ix := range desired {
				byLabel[ix.Label] = ix
			}
			require.Len(t, desired, 2)
			require.NotEmpty(t, byLabel[docLabel].Name)
			require.NotEmpty(t, byLabel[revLabel].Name)
			created := map[string]bool{}
			for _, rec := range query(t, ctx, "SHOW INDEXES YIELD name") {
				if n, ok := rec["name"].(string); ok {
					created[n] = true
				}
			}
			n := byLabel[docLabel].Name
			require.False(t, created[n], "the server created %s beside the constraint's backing index", n)
			n = byLabel[revLabel].Name
			require.True(t, created[n], "the server did not create %s, which no backing index serves", n)

			parsed, err := n4j.ParseIndexes(query(t, ctx, n4j.ShowIndexes))
			require.NoError(t, err)
			diff := planAgainst(t, a, s, readConstraints(t, ctx), parsed).Indexes
			assert.Empty(t, diff.Create)
			assert.Empty(t, diff.Drift)
			if assert.Len(t, diff.Served, 1) {
				assert.Equal(t, docLabel, diff.Served[0].Desired.Label)
				assert.Equal(t, docLabel, diff.Served[0].Constraint.LabelOrType)
			}
			require.Len(t, diff.Match, 1)
			m := diff.Match[0]
			assert.Equal(t, revLabel, m.Desired.Label)
			assert.Empty(t, m.Actual.OwningConstraint)
			assert.Equal(t, m.Desired.Name, m.Actual.Name)
		})
	}
}

// Without distinct names the server skips the second constraint silently.
func TestConstraintNameCollision_BothAreEnforced(t *testing.T) {
	ctx := context.Background()
	driver(t)
	requireEnterprise(t, ctx)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	s, res := schema.LoadString(ctx, `schema "cc"
type Item { item_id String primary
            a_b String required }
type Item_a { item_a_id String primary
              b String required }
`, "cc.yammm")
	require.NoError(t, res)

	a := newConfig(t, ctx, cypher.Config{})
	constraints, cRes := a.Constraints(s)
	require.NoError(t, cRes)
	names := map[string]int{}
	for _, c := range constraints {
		names[c.Name]++
	}
	for n, k := range names {
		assert.Equal(t, 1, k, "the server would skip the second CREATE of %q", n)
	}

	for _, c := range constraints {
		run(t, ctx, c.Statement)
	}
	awaitIndexes(t, ctx)

	live := len(query(t, ctx, "SHOW CONSTRAINTS YIELD name"))
	assert.Equal(t, len(constraints), live)

	t.Cleanup(func() { run(t, ctx, "MATCH (n:cc__Item_a) DETACH DELETE n") })
	_, err := neo4jdriver.ExecuteQuery(ctx, driver(t),
		"CREATE (n:cc__Item_a {item_a_id: 'x'})", nil, neo4jdriver.EagerResultTransformer)
	require.Error(t, err, "Item_a.b is not NOT NULL-enforced")
}

func TestHandNamedFulltextIndex_IsClaimedByIdentity(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)

	run(t, ctx, "CREATE FULLTEXT INDEX legacy_title_ft IF NOT EXISTS FOR (n:rt__Document) ON EACH [n.title]")
	awaitIndexes(t, ctx)

	desired, res := a.Indexes(s)
	require.NoError(t, res)
	var ft cypher.Index
	for _, d := range desired {
		if d.Kind == cypher.IndexFulltext && len(d.Properties) == 1 && d.Properties[0] == "title" {
			ft = d
			break
		}
	}
	require.NotEmpty(t, ft.Name, "no single-property fulltext declaration in the fixture")

	parsed, err := n4j.ParseIndexes(query(t, ctx, n4j.ShowIndexes))
	require.NoError(t, err)
	diff := planAgainst(t, a, s, readConstraints(t, ctx), parsed).Indexes
	require.Len(t, diff.Match, 1)
	require.Equal(t, ft.Name, diff.Match[0].Desired.Name)
	assert.Equal(t, "legacy_title_ft", diff.Match[0].Actual.Name)
	for _, c := range diff.Create {
		assert.NotEqual(t, ft.Name, c.Name)
	}
	assert.Empty(t, diff.Drift)
	assert.Empty(t, diff.Drop)
}

func TestUndeclaredFulltextIndex_IsDropped(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)
	applySchemaDDL(t, ctx, a, s)

	// The schema declares fulltext over [title] and [title, state], and not over [state] alone.
	run(t, ctx, "CREATE FULLTEXT INDEX rt_adhoc_ft IF NOT EXISTS FOR (n:rt__Document) ON EACH [n.state]")
	awaitIndexes(t, ctx)

	parsed, err := n4j.ParseIndexes(query(t, ctx, n4j.ShowIndexes))
	require.NoError(t, err)
	diff := planAgainst(t, a, s, readConstraints(t, ctx), parsed).Indexes
	if assert.Len(t, diff.Drop, 1) {
		assert.Equal(t, "rt_adhoc_ft", diff.Drop[0].Name)
	}
}

// The diff leaves a multi-label row out of the definitions that block a create, which is safe only while the
// server creates the single-label index beside it.
func TestMultiLabelFulltext_DoesNotBlockSingleLabelCreate(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)

	desired, res := a.Indexes(s)
	require.NoError(t, res)
	var ft cypher.Index
	for _, d := range desired {
		if d.Kind == cypher.IndexFulltext && len(d.Properties) == 1 && d.Properties[0] == "title" {
			ft = d
			break
		}
	}
	require.NotEmpty(t, ft.Name, "no single-property fulltext declaration in the fixture")

	run(t, ctx, "CREATE FULLTEXT INDEX rt_multi_ft IF NOT EXISTS FOR (n:rt__Document|rt__Note) ON EACH [n.title]")
	run(t, ctx, ft.Statement)
	awaitIndexes(t, ctx)

	present := make(map[string]bool)
	for _, rec := range query(t, ctx, "SHOW INDEXES YIELD name, type") {
		if name, _ := rec["name"].(string); name != "" {
			present[name] = true
		}
	}
	require.True(t, present["rt_multi_ft"], "want both the multi-label index and the declared one to exist; got %v", present)
	require.True(t, present[ft.Name], "want both the multi-label index and the declared one to exist; got %v", present)

	parsed, err := n4j.ParseIndexes(query(t, ctx, n4j.ShowIndexes))
	require.NoError(t, err)
	diff := planAgainst(t, a, s, readConstraints(t, ctx), parsed).Indexes
	assert.Len(t, diff.Match, 1)
	assert.Empty(t, diff.Drop, "the multi-label index is excluded, not dropped")
	lookups := 0
	for _, ri := range parsed {
		if ri.Type == "LOOKUP" {
			lookups++
		}
	}
	assert.Equal(t, 1+lookups, diff.Excluded, "want the multi-label row and the LOOKUP rows counted")
}

// IF NOT EXISTS answers for a name of its own kind alone: over the other kind's name the server refuses the
// statement.
func TestNameHeldAcrossKinds_ServerResponse(t *testing.T) {
	ctx := context.Background()
	driver(t)
	t.Cleanup(func() { dropAll(t, ctx) })

	const (
		uniqueOnA  = "CREATE CONSTRAINT held FOR (n:A) REQUIRE n.x IS UNIQUE"
		notNullOnA = "CREATE CONSTRAINT held FOR (n:A) REQUIRE n.x IS NOT NULL"
		typeOnA    = "CREATE CONSTRAINT held FOR (n:A) REQUIRE n.x IS :: STRING"
		indexOnA   = "CREATE INDEX held FOR (n:A) ON (n.x)"
		indexOnB   = "CREATE INDEX held IF NOT EXISTS FOR (n:B) ON (n.y)"
		uniqueOnB  = "CREATE CONSTRAINT held IF NOT EXISTS FOR (n:B) REQUIRE n.y IS UNIQUE"
		notNullOnB = "CREATE CONSTRAINT held IF NOT EXISTS FOR (n:B) REQUIRE n.y IS NOT NULL"
		nodeKeyOnA = "CREATE CONSTRAINT held FOR (n:A) REQUIRE n.x IS NODE KEY"
		nodeKeyOnB = "CREATE CONSTRAINT held IF NOT EXISTS FOR (n:B) REQUIRE n.y IS NODE KEY"
	)
	tests := []struct {
		name       string
		holder     string
		statement  string
		enterprise bool
		wantCode   string
	}{
		{name: "index over a backing index's name", holder: uniqueOnA, statement: indexOnB},
		{name: "index over a not-null constraint's name", holder: notNullOnA, statement: indexOnB, enterprise: true, wantCode: "ConstraintWithNameAlreadyExists"},
		{name: "index over a type constraint's name", holder: typeOnA, statement: indexOnB, enterprise: true, wantCode: "ConstraintWithNameAlreadyExists"},
		{name: "constraint over a constraint's name", holder: notNullOnA, statement: uniqueOnB, enterprise: true},
		{name: "unique constraint over an index's name", holder: indexOnA, statement: uniqueOnB, wantCode: "IndexWithNameAlreadyExists"},
		{name: "not-null constraint over an index's name", holder: indexOnA, statement: notNullOnB, enterprise: true, wantCode: "IndexWithNameAlreadyExists"},
		{name: "index over a node key's backing index's name", holder: nodeKeyOnA, statement: indexOnB, enterprise: true},
		{name: "node key constraint over an index's name", holder: indexOnA, statement: nodeKeyOnB, enterprise: true, wantCode: "IndexWithNameAlreadyExists"},
		{name: "node key constraint over a unique constraint's name", holder: uniqueOnA, statement: nodeKeyOnB, enterprise: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.enterprise {
				requireEnterprise(t, ctx)
			}
			dropAll(t, ctx)
			_, err := neo4jdriver.ExecuteQuery(ctx, driver(t), tt.holder, nil, neo4jdriver.EagerResultTransformer)
			require.NoError(t, err)
			_, err = neo4jdriver.ExecuteQuery(ctx, driver(t), tt.statement, nil, neo4jdriver.EagerResultTransformer)
			if tt.wantCode == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.wantCode)
			}
			for _, show := range []string{"SHOW INDEXES YIELD name, labelsOrTypes", "SHOW CONSTRAINTS YIELD name, labelsOrTypes"} {
				for _, rec := range query(t, ctx, show) {
					labels, _ := rec["labelsOrTypes"].([]any)
					if rec["name"] == "held" {
						assert.Contains(t, labels, "A", "%s: the name moved off its holder", show)
					}
				}
			}
		})
	}
}

// The server refuses a key constraint only over a plain RANGE node index in the same property order.
func TestConstraintBesideAnIndex_ServerResponse(t *testing.T) {
	ctx := context.Background()
	driver(t)
	t.Cleanup(func() { dropAll(t, ctx) })

	const (
		uniqueX  = "CREATE CONSTRAINT c FOR (n:A) REQUIRE n.x IS UNIQUE"
		uniqueXY = "CREATE CONSTRAINT c FOR (n:A) REQUIRE (n.x, n.y) IS UNIQUE"
		uniqueYX = "CREATE CONSTRAINT c FOR (n:A) REQUIRE (n.y, n.x) IS UNIQUE"
	)
	tests := []struct {
		name       string
		index      string
		constraint string
		wantCode   string
	}{
		{name: "RANGE", index: "CREATE INDEX i FOR (n:A) ON (n.x)", constraint: uniqueX, wantCode: "IndexAlreadyExists"},
		{name: "RANGE in the same property order", index: "CREATE INDEX i FOR (n:A) ON (n.x, n.y)", constraint: uniqueXY, wantCode: "IndexAlreadyExists"},
		{name: "RANGE in the reversed property order", index: "CREATE INDEX i FOR (n:A) ON (n.x, n.y)", constraint: uniqueYX},
		{name: "TEXT", index: "CREATE TEXT INDEX i FOR (n:A) ON (n.x)", constraint: uniqueX},
		{name: "POINT", index: "CREATE POINT INDEX i FOR (n:A) ON (n.x)", constraint: uniqueX},
		{name: "FULLTEXT", index: "CREATE FULLTEXT INDEX i FOR (n:A) ON EACH [n.x]", constraint: uniqueX},
		{name: "VECTOR", index: "CREATE VECTOR INDEX i FOR (n:A) ON (n.x)", constraint: uniqueX},
		{name: "relationship RANGE", index: "CREATE INDEX i FOR ()-[r:A]-() ON (r.x)", constraint: uniqueX},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dropAll(t, ctx)
			_, err := neo4jdriver.ExecuteQuery(ctx, driver(t), tt.index, nil, neo4jdriver.EagerResultTransformer)
			require.NoError(t, err)
			_, err = neo4jdriver.ExecuteQuery(ctx, driver(t), tt.constraint, nil, neo4jdriver.EagerResultTransformer)
			if tt.wantCode == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.wantCode)
			}
		})
	}
}
