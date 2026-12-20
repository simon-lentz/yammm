package neo4j

import (
	"strings"

	"github.com/simon-lentz/yammm/internal/mapping"
)

// batchKeyParamPrefix keeps a row's key entries apart from `props` and `update_props`, which are themselves
// legal DSL property names.
const batchKeyParamPrefix = "key_"

// RelFromRowPrefix and RelToRowPrefix are the row-key prefixes of [BuildBatchRelationshipMergeQuery]'s
// `$rows` parameter, for the source endpoint's key properties and the target's. A row whose keys are spelled
// otherwise draws no error: the MATCH binds null and merges nothing.
const (
	RelFromRowPrefix = "from_"
	RelToRowPrefix   = "to_"
)

// MatchedRowsColumn is the column every statement but a node merge returns: the count of rows whose MATCH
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

// BuildBatchRelationshipMergeQuery returns the Cypher template for an UNWIND-batched relationship MERGE
// between nodes matched by label and key properties. Every name is quoted, so none can change the statement,
// and an empty key list, which matches every node of the label, panics. The template's parameter, whose
// rel_props it sets on the relationship when hasProps is true:
//
//	{rows: [{from_<name>: v, to_<name>: v, [rel_props: map]}, ...]}
//
// The template returns [MatchedRowsColumn] for one execution, so a caller that splits a batch sums it over
// the chunks to detect a merge that matched nothing.
func BuildBatchRelationshipMergeQuery(
	fromLabel string, fromKeyNames []string,
	relType string,
	toLabel string, toKeyNames []string,
	hasProps bool,
) string {
	if len(fromKeyNames) == 0 || len(toKeyNames) == 0 {
		panic("neo4j.BuildBatchRelationshipMergeQuery: empty key list")
	}
	var b strings.Builder

	b.WriteString("UNWIND $rows AS row\n")
	b.WriteString("MATCH (from:")
	writeKeyPattern(&b, fromLabel, fromKeyNames, RelFromRowPrefix)
	b.WriteString(")\nMATCH (to:")
	writeKeyPattern(&b, toLabel, toKeyNames, RelToRowPrefix)
	b.WriteString(")\nMERGE (from)-[r:")
	b.WriteString(mapping.QuoteIdentifier(relType))
	b.WriteString("]->(to)")

	if hasProps {
		b.WriteString("\nSET r += row.rel_props")
	}
	b.WriteString("\n" + returnMatchedRows)
	return b.String()
}

// writeKeyPattern writes `<label> {<key>: row.<prefix><key>, ...}` with every name quoted. The row field is
// quoted too, since a dot or a brace in a caller's key name would otherwise read as Cypher.
func writeKeyPattern(b *strings.Builder, label string, keyNames []string, prefix string) {
	b.WriteString(mapping.QuoteIdentifier(label))
	b.WriteString(" {")
	for i, name := range keyNames {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(mapping.QuoteIdentifier(name))
		b.WriteString(": row.")
		b.WriteString(mapping.QuoteIdentifier(prefix + name))
	}
	b.WriteString("}")
}
