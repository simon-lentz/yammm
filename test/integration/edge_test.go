//go:build neo4j_integration

package integration

import (
	"context"
	"testing"

	neo4jdriver "github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	n4j "github.com/simon-lentz/yammm/neo4j"
)

// mergeRows runs a relationship-merge template over $rows and returns its matched_rows.
func mergeRows(t *testing.T, ctx context.Context, stmt string, rows []map[string]any) int64 {
	t.Helper()
	result, err := neo4jdriver.ExecuteQuery(ctx, driver(t), stmt,
		map[string]any{"rows": rows}, neo4jdriver.EagerResultTransformer)
	require.NoError(t, err)
	require.Len(t, result.Records, 1)
	matched, ok := result.Records[0].AsMap()["matched_rows"].(int64)
	require.True(t, ok, "matched_rows is %T, want int64", result.Records[0].AsMap()["matched_rows"])
	return matched
}

func countRels(t *testing.T, ctx context.Context, relType string) int64 {
	t.Helper()
	rec := single(t, ctx, "MATCH ()-[r:"+relType+"]->() RETURN count(r) AS n")
	n, ok := rec["n"].(int64)
	require.True(t, ok, "count(r) is %T, want int64", rec["n"])
	return n
}

func seedEndpoints(t *testing.T, ctx context.Context, fromLabel, toLabel string) {
	t.Helper()
	run(t, ctx, "CREATE (:"+fromLabel+" {order_id: 'o1'})")
	run(t, ctx, "CREATE (:"+toLabel+" {sku: 's1'})")
}

// Only a server distinguishes "merged" from "matched nothing": a wrong prefix binds nothing and draws no
// error.
func TestBatchRelationshipMerge_RowPrefixesMatchTemplate(t *testing.T) {
	ctx := context.Background()
	driver(t)

	const (
		fromLabel = "er__Order"
		toLabel   = "er__Item"
		relType   = "er__CONTAINS"
	)
	clean := func() {
		run(t, ctx, "MATCH (n:"+fromLabel+") DETACH DELETE n")
		run(t, ctx, "MATCH (n:"+toLabel+") DETACH DELETE n")
	}
	clean()
	t.Cleanup(clean)
	seedEndpoints(t, ctx, fromLabel, toLabel)

	stmt := n4j.BuildBatchRelationshipMergeQuery(
		fromLabel, []string{"order_id"},
		relType,
		toLabel, []string{"sku"},
		true,
	)

	row := map[string]any{
		n4j.RelFromRowPrefix + "order_id": "o1",
		n4j.RelToRowPrefix + "sku":        "s1",
		"rel_props":                       map[string]any{"quantity": int64(3)},
	}

	assert.Equal(t, int64(1), mergeRows(t, ctx, stmt, []map[string]any{row}))
	require.Equal(t, int64(1), countRels(t, ctx, relType))

	rec := single(t, ctx, "MATCH ()-[r:"+relType+"]->() RETURN r.quantity AS q")
	assert.Equal(t, int64(3), rec["q"], "rel_props did not reach the relationship")

	// MERGE, not CREATE: a second write of the same edge updates in place.
	assert.Equal(t, int64(1), mergeRows(t, ctx, stmt, []map[string]any{row}))
	assert.Equal(t, int64(1), countRels(t, ctx, relType))
}

// matched_rows = 0 is the only signal a consumer can read.
func TestBatchRelationshipMerge_WrongPrefixIsSilentAndReportsZero(t *testing.T) {
	ctx := context.Background()
	driver(t)

	const (
		fromLabel = "er__Src"
		toLabel   = "er__Dst"
		relType   = "er__LINKS"
	)
	clean := func() {
		run(t, ctx, "MATCH (n:"+fromLabel+") DETACH DELETE n")
		run(t, ctx, "MATCH (n:"+toLabel+") DETACH DELETE n")
	}
	clean()
	t.Cleanup(clean)
	run(t, ctx, "CREATE (:"+fromLabel+" {order_id: 'o1'})")
	run(t, ctx, "CREATE (:"+toLabel+" {sku: 's1'})")

	stmt := n4j.BuildBatchRelationshipMergeQuery(
		fromLabel, []string{"order_id"},
		relType,
		toLabel, []string{"sku"},
		false,
	)

	wrong := map[string]any{
		"src_order_id": "o1",
		"dst_sku":      "s1",
	}

	assert.Zero(t, mergeRows(t, ctx, stmt, []map[string]any{wrong}), "matched_rows")
	assert.Zero(t, countRels(t, ctx, relType), "a non-matching row wrote an edge")
}
