package neo4j

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest"
)

const returnCountSuffix = "\nRETURN count(*) AS matched_rows"

func TestBuildBatchNodeMergeQuery_MutableKeys_Golden(t *testing.T) {
	t.Parallel()
	got := buildBatchNodeMergeQuery("ns__Type", []string{"a", "b"}, mutableKeys)
	want := "UNWIND $rows AS row\n" +
		"MERGE (n:`ns__Type` {`a`: row.`key_a`, `b`: row.`key_b`})\n" +
		"SET n += row.props"
	if got != want {
		t.Errorf("MutableKeys batch shape mismatch\n got: %q\nwant: %q", got, want)
	}
	if strings.Contains(got, "ON CREATE SET") || strings.Contains(got, "ON MATCH SET") {
		t.Errorf("MutableKeys batch must not emit ON CREATE / ON MATCH split: %q", got)
	}
}

func TestBuildBatchNodeMergeQuery_ImmutableKeys_Golden(t *testing.T) {
	t.Parallel()
	got := buildBatchNodeMergeQuery("ns__Type", []string{"a", "b"}, immutableKeys)
	want := "UNWIND $rows AS row\n" +
		"MERGE (n:`ns__Type` {`a`: row.`key_a`, `b`: row.`key_b`})\n" +
		"ON CREATE SET n += row.props\n" +
		"ON MATCH SET n += row.update_props"
	if got != want {
		t.Errorf("ImmutableKeys batch shape mismatch\n got: %q\nwant: %q", got, want)
	}
}

func TestBuildBatchRelationshipMergeQuery_ReturnSuffix(t *testing.T) {
	t.Parallel()
	for _, hasProps := range []bool{false, true} {
		got := BuildBatchRelationshipMergeQuery(
			"A", []string{"x"},
			"KNOWS",
			"B", []string{"y"},
			hasProps,
		)
		if !strings.HasSuffix(got, returnCountSuffix) {
			t.Errorf("hasProps=%t: expected suffix %q, got %q", hasProps, returnCountSuffix, got)
		}
	}
}

func TestBuildBatchRelationshipMergeQuery_NoProps_Golden(t *testing.T) {
	t.Parallel()
	got := BuildBatchRelationshipMergeQuery(
		"A", []string{"x"},
		"KNOWS",
		"B", []string{"y"},
		false,
	)
	want := "UNWIND $rows AS row\n" +
		"MATCH (from:`A` {`x`: row.`from_x`})\n" +
		"MATCH (to:`B` {`y`: row.`to_y`})\n" +
		"MERGE (from)-[r:`KNOWS`]->(to)\n" +
		"RETURN count(*) AS matched_rows"
	if got != want {
		t.Errorf("shape mismatch\n got: %q\nwant: %q", got, want)
	}
}

func TestBuildBatchRelationshipMergeQuery_WithProps_Golden(t *testing.T) {
	t.Parallel()
	got := BuildBatchRelationshipMergeQuery(
		"A", []string{"x"},
		"KNOWS",
		"B", []string{"y"},
		true,
	)
	want := "UNWIND $rows AS row\n" +
		"MATCH (from:`A` {`x`: row.`from_x`})\n" +
		"MATCH (to:`B` {`y`: row.`to_y`})\n" +
		"MERGE (from)-[r:`KNOWS`]->(to)\n" +
		"SET r += row.rel_props\n" +
		"RETURN count(*) AS matched_rows"
	if got != want {
		t.Errorf("shape mismatch\n got: %q\nwant: %q", got, want)
	}
}

// A backtick or a backslash in a caller's name cannot end the quoted name or spell another.
func TestBuildBatchRelationshipMergeQuery_QuotesACallersNames(t *testing.T) {
	t.Parallel()
	got := BuildBatchRelationshipMergeQuery(
		"a`b", []string{"x"},
		"R`]->(to) DETACH DELETE from //",
		"B\\C", []string{"y"},
		false,
	)
	want := "UNWIND $rows AS row\n" +
		"MATCH (from:`a``b` {`x`: row.`from_x`})\n" +
		"MATCH (to:`B\\u005CC` {`y`: row.`to_y`})\n" +
		"MERGE (from)-[r:`R``]->(to) DETACH DELETE from //`]->(to)\n" +
		"RETURN count(*) AS matched_rows"
	if got != want {
		t.Errorf("shape mismatch\n got: %q\nwant: %q", got, want)
	}
}

// A key that is no DSL property name reads as one map key and cannot end the pattern.
func TestBuildBatchRelationshipMergeQuery_QuotesACallersRowFields(t *testing.T) {
	t.Parallel()
	got := BuildBatchRelationshipMergeQuery(
		"L", []string{"a.b", "c`d"},
		"R",
		"M", []string{"x}) DETACH DELETE from //"},
		false,
	)
	want := "UNWIND $rows AS row\n" +
		"MATCH (from:`L` {`a.b`: row.`from_a.b`, `c``d`: row.`from_c``d`})\n" +
		"MATCH (to:`M` {`x}) DETACH DELETE from //`: row.`to_x}) DETACH DELETE from //`})\n" +
		"MERGE (from)-[r:`R`]->(to)\n" +
		"RETURN count(*) AS matched_rows"
	if got != want {
		t.Errorf("shape mismatch\n got: %q\nwant: %q", got, want)
	}
}

func TestBuildBatchNodeMergeQuery_NoReturn(t *testing.T) {
	t.Parallel()
	for _, km := range []keyMutability{mutableKeys, immutableKeys} {
		got := buildBatchNodeMergeQuery("Entity", []string{"id"}, km)
		if strings.Contains(got, "RETURN") {
			t.Errorf("km=%d: batch nodes must stay RETURN-free, got: %q", km, got)
		}
	}
}

func TestBuildBatchNodeMergeQuery_CompositeKeys(t *testing.T) {
	t.Parallel()
	got := buildBatchNodeMergeQuery("X", []string{"a", "b", "c"}, mutableKeys)
	want := "UNWIND $rows AS row\n" +
		"MERGE (n:`X` {`a`: row.`key_a`, `b`: row.`key_b`, `c`: row.`key_c`})\n" +
		"SET n += row.props"
	if got != want {
		t.Errorf("composite keys mismatch\n got: %q\nwant: %q", got, want)
	}
}

func TestBuildBatchRelationshipMergeQuery_CompositeKeys(t *testing.T) {
	t.Parallel()
	got := BuildBatchRelationshipMergeQuery(
		"Src", []string{"a", "b"},
		"REL",
		"Tgt", []string{"x", "y"},
		true,
	)
	want := "UNWIND $rows AS row\n" +
		"MATCH (from:`Src` {`a`: row.`from_a`, `b`: row.`from_b`})\n" +
		"MATCH (to:`Tgt` {`x`: row.`to_x`, `y`: row.`to_y`})\n" +
		"MERGE (from)-[r:`REL`]->(to)\n" +
		"SET r += row.rel_props\n" +
		"RETURN count(*) AS matched_rows"
	if got != want {
		t.Errorf("composite keys mismatch\n got: %q\nwant: %q", got, want)
	}
}

// An empty key pattern matches every node of the label, so the builder refuses it at entry.
func TestBuildBatchRelationshipMergeQuery_AnEmptyKeyListPanics(t *testing.T) {
	t.Parallel()
	const want = "neo4j.BuildBatchRelationshipMergeQuery: empty key list"
	for _, keys := range [][2][]string{{nil, {"id"}}, {{"id"}, {}}} {
		got := yammmtest.AssertPanics(t, func() {
			_ = BuildBatchRelationshipMergeQuery("s__A", keys[0], "R", "s__B", keys[1], false)
		})
		if got != want {
			t.Errorf("keys %q: panicked with %v, want %q", keys, got, want)
		}
	}
}
