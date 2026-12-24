package neo4j

import (
	"strings"

	"github.com/simon-lentz/yammm/schema/cypher"
)

// batchKeyParamPrefix keeps a row's key entries apart from `props` and `update_props`, which are themselves
// legal DSL property names.
const batchKeyParamPrefix = "key_"

// RelFromRowPrefix and RelToRowPrefix are the prefixes of an [EdgeQuery] row's keys, for the key properties of
// the source and of the target.
const (
	RelFromRowPrefix = "from_"
	RelToRowPrefix   = "to_"
)

// MatchedRowsColumn is the column every write but a node merge returns: the count of rows whose MATCH
// found its anchor node. A row whose anchor is missing writes nothing and draws no error, so this count is
// its only signal.
const MatchedRowsColumn = "matched_rows"

const returnMatchedRows = "RETURN count(*) AS " + MatchedRowsColumn

// buildBatchNodeMergeQuery renders the UNWIND-batched node MERGE. A row of a label with write-once properties
// holds update_props, the props a later MERGE may rewrite, which only ON MATCH reads:
//
//	{rows: [{key_<key_1>: v, props: map, [update_props: map]}, ...]}
func buildBatchNodeMergeQuery(label string, keyNames []string, writeOnce bool) string {
	var b strings.Builder
	b.WriteString("UNWIND $rows AS row\n")
	b.WriteString("MERGE (n:")
	writeKeyPattern(&b, label, keyNames, batchKeyParamPrefix)
	b.WriteString(")")

	if writeOnce {
		b.WriteString("\nON CREATE SET n += row.props")
		b.WriteString("\nON MATCH SET n += row.update_props")
	} else {
		b.WriteString("\nSET n += row.props")
	}
	return b.String()
}

// writeKeyPattern writes `<label> {<key>: row.<prefix><key>, ...}` with every name quoted.
func writeKeyPattern(b *strings.Builder, label string, keyNames []string, prefix string) {
	b.WriteString(cypher.QuoteIdentifier(label))
	b.WriteString(" {")
	for i, name := range keyNames {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(cypher.QuoteIdentifier(name))
		b.WriteString(": row.")
		b.WriteString(cypher.QuoteIdentifier(prefix + name))
	}
	b.WriteString("}")
}
