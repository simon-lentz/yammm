//go:build neo4j_integration

package integration

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/schema/cypher"
)

// quotedNames are names Cypher's lexer would read as another name between bare backticks: Neo4j decodes a
// backslash-u escape of four hex digits anywhere in a statement, one spelling a backtick included.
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
			assert.Equal(t, map[string]any{"l": name, "k": name}, rec)

			run(t, ctx, "CREATE CONSTRAINT "+q+" IF NOT EXISTS FOR (n:QuotedNames) REQUIRE n.id IS UNIQUE")
			held := query(t, ctx, "SHOW CONSTRAINTS YIELD name")
			require.True(t, holdsName(held, name), "constraint %q is not on the server: %v", name, held)
			run(t, ctx, cypher.DropConstraintStatement(name))
			left := query(t, ctx, "SHOW CONSTRAINTS YIELD name")
			assert.False(t, holdsName(left, name), "after the drop of %q the server holds %v, had %v", name, left, held)
			assert.Len(t, left, len(held)-1, "the drop of %q", name)
		})
	}
}

func TestQuoteIdentifier_TheServerStoresAnInvalidByteAsTheReplacementCharacter(t *testing.T) {
	ctx := context.Background()
	wipe := func() { run(t, ctx, "MATCH (n) DETACH DELETE n") }
	wipe()
	t.Cleanup(wipe)

	q := cypher.QuoteIdentifier("a\xffb")
	rec := single(t, ctx, "CREATE (n:"+q+" {"+q+": 1}) RETURN labels(n)[0] AS l, keys(n)[0] AS k")
	const stored = "a\xef\xbf\xbdb"
	assert.Equal(t, map[string]any{"l": stored, "k": stored}, rec)
}

func holdsName(records []map[string]any, name string) bool {
	for _, rec := range records {
		if got, _ := rec["name"].(string); got == name {
			return true
		}
	}
	return false
}
