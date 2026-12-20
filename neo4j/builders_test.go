package neo4j_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/neo4j"
)

// No name a caller gives can end its quoted form or the pattern that holds it.
func TestBuildBatchRelationshipMergeQuery(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		from, rel, to    string
		fromKeys, toKeys []string
		hasProps         bool
		want             string
	}{
		"single keys": {
			"A", "KNOWS", "B",
			[]string{"x"},
			[]string{"y"},
			false,
			"UNWIND $rows AS row\n" +
				"MATCH (from:`A` {`x`: row.`from_x`})\n" +
				"MATCH (to:`B` {`y`: row.`to_y`})\n" +
				"MERGE (from)-[r:`KNOWS`]->(to)\n" +
				"RETURN count(*) AS matched_rows",
		},
		"composite keys and properties": {
			"A", "KNOWS", "B",
			[]string{"a", "b"},
			[]string{"x", "y"},
			true,
			"UNWIND $rows AS row\n" +
				"MATCH (from:`A` {`a`: row.`from_a`, `b`: row.`from_b`})\n" +
				"MATCH (to:`B` {`x`: row.`to_x`, `y`: row.`to_y`})\n" +
				"MERGE (from)-[r:`KNOWS`]->(to)\n" +
				"SET r += row.rel_props\n" +
				"RETURN count(*) AS matched_rows",
		},
		"names that hold Cypher": {
			"a`b", "R`]->(to) DETACH DELETE from //", "B\\C",
			[]string{"a.b", "c`d"},
			[]string{"x}) DETACH DELETE from //"},
			false,
			"UNWIND $rows AS row\n" +
				"MATCH (from:`a``b` {`a.b`: row.`from_a.b`, `c``d`: row.`from_c``d`})\n" +
				"MATCH (to:`B\\u005CC` {`x}) DETACH DELETE from //`: row.`to_x}) DETACH DELETE from //`})\n" +
				"MERGE (from)-[r:`R``]->(to) DETACH DELETE from //`]->(to)\n" +
				"RETURN count(*) AS matched_rows",
		},
	} {
		assert.Equal(t, tc.want, neo4j.BuildBatchRelationshipMergeQuery(tc.from, tc.fromKeys, tc.rel, tc.to, tc.toKeys, tc.hasProps), name)
	}
}

// A caller builds its rows, and reads the count, under these names.
func TestRowNames(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "from_", neo4j.RelFromRowPrefix)
	assert.Equal(t, "to_", neo4j.RelToRowPrefix)
	assert.Equal(t, "matched_rows", neo4j.MatchedRowsColumn)
}

// An empty key pattern would match every node of the label.
func TestBuildBatchRelationshipMergeQuery_PanicsOnAnEmptyKeyList(t *testing.T) {
	t.Parallel()
	for _, keys := range [][2][]string{{nil, {"id"}}, {{"id"}, {}}} {
		assert.PanicsWithValue(t, "neo4j.BuildBatchRelationshipMergeQuery: empty key list", func() {
			neo4j.BuildBatchRelationshipMergeQuery("A", keys[0], "R", "B", keys[1], false)
		})
	}
}
