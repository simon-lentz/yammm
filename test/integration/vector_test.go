//go:build neo4j_integration

package integration

import (
	"context"
	"math"
	"testing"

	neo4jdriver "github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/neo4j/neo4j-go-driver/v6/neo4j/dbtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	n4j "github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

func TestNodeQueries_AVectorIsStoredExactlyAndFoundByItsIndex(t *testing.T) {
	ctx := context.Background()
	d := driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	a := newConfig(t, ctx, cypher.Config{})
	s := loadRoundTripSchema(t)
	applySchemaDDL(t, ctx, a, s)

	elems := []float64{0.1, -1.0 / 3, math.SmallestNonzeroFloat64, 1 << 53}
	writeOne(t, ctx, a, s, "Document", map[string]any{
		"doc_id": "d1", "title": "t", "first_seen": "2024-01-02T03:04:05Z", "embedding": elems,
	})
	stored := single(t, ctx, "MATCH (n:rt__Document) RETURN n.embedding AS v, valueType(n.embedding) AS t")
	assert.Equal(t, dbtype.Vector[float64]{Elems: elems}, stored["v"])
	assert.Equal(t, "VECTOR<FLOAT NOT NULL>(4) NOT NULL", stored["t"])

	document, ok := s.Type("Document")
	require.True(t, ok)
	params, err := n4j.CoerceParams(map[string]any{"embedding": elems}, n4j.ParamTypesForType(document))
	require.NoError(t, err)
	found, err := neo4jdriver.ExecuteQuery(ctx, d,
		"CALL db.index.vector.queryNodes('rt__Document_embedding_vector_idx', 1, $embedding) YIELD node RETURN node.doc_id AS id",
		params, neo4jdriver.EagerResultTransformer)
	require.NoError(t, err)
	require.Len(t, found.Records, 1)
	assert.Equal(t, "d1", found.Records[0].AsMap()["id"])
}

// The steps are those of neo4j's Applying a Plan section, over a vector that the database holds as a list.
func TestDiff_AListOfFloatsConvertsToAVector(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	s, err := schema.LoadString(ctx, `schema "vl"

type Item {
	id        String primary
	embedding Vector[3] @vector(cosine)
}
`, "vl.yammm")
	require.NoError(t, err)
	a := newConfig(t, ctx, cypher.Config{})
	run(t, ctx, "CREATE (:vl__Item {id: 'a', embedding: [1.0, 2.0, 0.1]}), (:vl__Item {id: 'b'})")
	var reasons []string
	if a.Edition == cypher.Enterprise {
		run(t, ctx, "CREATE CONSTRAINT vl__Item_embedding_type FOR (n:vl__Item) REQUIRE n.embedding IS :: LIST<FLOAT NOT NULL>")
		reasons = []string{"property type mismatch: schema VECTOR<FLOAT NOT NULL>(3), database LIST<FLOAT NOT NULL>"}
	}

	var got []string
	for _, drift := range liveDiff(t, ctx, a, s).Constraints.Drift {
		got = append(got, drift.Reason)
		for _, blocker := range drift.Blockers.Constraints {
			run(t, ctx, cypher.DropConstraintStatement(blocker.Name))
		}
	}
	assert.Equal(t, reasons, got)
	for range 2 {
		run(t, ctx, "CYPHER 25 MATCH (n:`vl__Item`) WHERE valueType(n.embedding) STARTS WITH 'LIST' "+
			"SET n.embedding = vector(n.embedding, 3, FLOAT64)")
	}
	applyPlan(t, ctx, liveDiff(t, ctx, a, s))
	requireCleanPlan(t, liveDiff(t, ctx, a, s))
	stored := single(t, ctx, "MATCH (n:vl__Item {id: 'a'}) RETURN n.embedding AS v")
	assert.Equal(t, dbtype.Vector[float64]{Elems: []float64{1, 2, 0.1}}, stored["v"])
}
