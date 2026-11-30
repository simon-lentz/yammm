package neo4j

import (
	"strings"
	"testing"
)

const returnCountSuffix = "\nRETURN count(*) AS matched_rows"

// -----------------------------------------------------------------------------
// KeyMutability branch-coverage tests — two tests per node builder, pinned via
// golden-string equality. A future implementation change that alters the
// emitted Cypher surface (e.g., accidental switch from SET to SET DISTINCT,
// dropping the ON MATCH clause, reordering the SET statements) fails the
// golden comparison explicitly rather than silently breaking write semantics.
// -----------------------------------------------------------------------------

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

// -----------------------------------------------------------------------------
// RETURN count(*) AS matched_rows suffix pins — the per-call / per-chunk-value
// contract documented on the relationship builders. A future implementation
// change that accidentally drops the RETURN, renames the column, or promotes
// it to an aggregation-expression would silently break a link-engine
// silent-failure safety net; these pins catch it at the builder-test level.
// Parallel pins on the node builders preserve the "nodes stay RETURN-free"
// design intent.
// -----------------------------------------------------------------------------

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

// A caller's label or relationship type holding a backtick or a backslash is
// written as one quoted name, so it cannot end the name or spell another.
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

// A caller's key name is quoted in its row field too, so a key that is no DSL
// property name reads as one map key and cannot end the pattern.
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

// -----------------------------------------------------------------------------
// Composite-key coverage — pins that the key loop interleaves separators
// across two or more key fields, each with its row field (row.`key_<name>`).
// Single-key variants are covered by the smoke/golden tests above; this is the
// N≥2 case.
// -----------------------------------------------------------------------------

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
