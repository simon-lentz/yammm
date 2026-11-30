//go:build neo4j_integration

package integration

import (
	"context"
	"testing"

	neo4jdriver "github.com/neo4j/neo4j-go-driver/v6/neo4j"

	n4j "github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// quotedNames are names a database can hold that Cypher's lexer would read as
// another name if written raw between backticks: Neo4j decodes a backslash-u
// escape of four hex digits anywhere in a statement, one spelling a backtick
// included.
var quotedNames = []string{
	"ORDER",
	"a`b",
	"x`) DETACH DELETE n //",
	"a\\b",
	"Q\\u0041",
	"x\\u0060) DETACH DELETE n //",
	"a\\\\u0041",
	"\\",
}

// A name quoted by [cypher.QuoteIdentifier] is the name the server stores, as a
// label, a property key and a constraint name, and the DROP builder removes
// that constraint and no other.
func TestQuoteIdentifier_TheServerStoresTheNameItself(t *testing.T) {
	ctx := context.Background()
	wipe := func() {
		run(t, ctx, "MATCH (n) DETACH DELETE n")
		dropAll(t, ctx)
	}
	wipe()
	t.Cleanup(wipe)

	for _, name := range quotedNames {
		t.Run(name, func(t *testing.T) {
			q := cypher.QuoteIdentifier(name)
			rec := single(t, ctx, "CREATE (n:"+q+" {"+q+": 1}) RETURN labels(n)[0] AS l, keys(n)[0] AS k")
			if got, _ := rec["l"].(string); got != name {
				t.Errorf("label = %q, want %q", got, name)
			}
			if got, _ := rec["k"].(string); got != name {
				t.Errorf("property key = %q, want %q", got, name)
			}

			run(t, ctx, "CREATE CONSTRAINT "+q+" IF NOT EXISTS FOR (n:QuotedNames) REQUIRE n.id IS UNIQUE")
			held := query(t, ctx, "SHOW CONSTRAINTS YIELD name")
			if !holdsName(held, name) {
				t.Fatalf("constraint %q is not on the server: %v", name, held)
			}
			run(t, ctx, cypher.DropConstraintStatement(name))
			if left := query(t, ctx, "SHOW CONSTRAINTS YIELD name"); holdsName(left, name) || len(left) != len(held)-1 {
				t.Errorf("after the drop of %q the server holds %v, had %v", name, left, held)
			}
		})
	}
}

// Neo4j stores a byte that is not UTF-8 as U+FFFD, so a name holding one names
// another; QuoteIdentifier's doc states it.
func TestQuoteIdentifier_TheServerStoresAnInvalidByteAsTheReplacementCharacter(t *testing.T) {
	ctx := context.Background()
	wipe := func() { run(t, ctx, "MATCH (n) DETACH DELETE n") }
	wipe()
	t.Cleanup(wipe)

	q := cypher.QuoteIdentifier("a\xffb")
	rec := single(t, ctx, "CREATE (n:"+q+" {"+q+": 1}) RETURN labels(n)[0] AS l, keys(n)[0] AS k")
	const stored = "a\xef\xbf\xbdb"
	if got, _ := rec["l"].(string); got != stored {
		t.Errorf("label = %q, want %q", got, stored)
	}
	if got, _ := rec["k"].(string); got != stored {
		t.Errorf("property key = %q, want %q", got, stored)
	}
}

func holdsName(records []map[string]any, name string) bool {
	for _, rec := range records {
		if got, _ := rec["name"].(string); got == name {
			return true
		}
	}
	return false
}

// rowFieldKeys are key names a caller can pass the exported relationship
// builder that a bare row field would read as an expression or a clause.
var rowFieldKeys = []string{
	"a.b",
	"id OR true",
	"k[0]",
	"x}) DETACH DELETE from //",
	"x}) RETURN 1 AS matched_rows UNION MATCH (n:QuotedRowL) DETACH DELETE n WITH count(*) AS c MATCH (from:QuotedRowM) WITH from, {to_id: 9} AS row //",
}

// BuildBatchRelationshipMergeQuery's template, run on the server, matches the
// node that holds a caller's key under its name and deletes nothing, whatever
// the key name holds.
func TestBuildBatchRelationshipMergeQuery_ACallersKeyMatchesItsNode(t *testing.T) {
	ctx := context.Background()
	wipe := func() { run(t, ctx, "MATCH (n) DETACH DELETE n") }
	wipe()
	t.Cleanup(wipe)

	for _, key := range rowFieldKeys {
		t.Run(key, func(t *testing.T) {
			wipe()
			execWithParams(t, ctx, "CREATE (:QuotedRowL {"+cypher.QuoteIdentifier(key)+": 1}), (:QuotedRowL {other: 2}), (:QuotedRowM {id: 9})", nil)
			stmt := n4j.BuildBatchRelationshipMergeQuery("QuotedRowL", []string{key}, "R", "QuotedRowM", []string{"id"}, false)
			rows := []any{map[string]any{n4j.RelFromRowPrefix + key: int64(1), n4j.RelToRowPrefix + "id": int64(9)}}
			result, err := neo4jdriver.ExecuteQuery(ctx, driver(t), stmt, map[string]any{"rows": rows},
				neo4jdriver.EagerResultTransformer)
			if err != nil {
				t.Fatalf("executing %q: %v", stmt, err)
			}
			if len(result.Records) != 1 {
				t.Fatalf("%q returned %d records, want 1", stmt, len(result.Records))
			}
			if m, _ := result.Records[0].AsMap()["matched_rows"].(int64); m != 1 {
				t.Errorf("matched_rows = %d, want 1:\n%s", m, stmt)
			}
			if rec := single(t, ctx, "MATCH (n:QuotedRowL) RETURN count(n) AS c"); rec["c"] != int64(2) {
				t.Errorf(":QuotedRowL nodes = %v, want 2:\n%s", rec["c"], stmt)
			}
		})
	}
}
