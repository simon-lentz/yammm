package neo4j

import (
	"cmp"
	"context"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// EdgeQuery is an UNWIND-based batch relationship merge that [EdgeQueries] or [UnresolvedEdgeQueries] returns,
// for edges of one source type and one relation. A row holds the key properties of its two ends, under
// [RelFromRowPrefix] and [RelToRowPrefix]. When any edge of that type and relation has a property, each row
// also holds a map under rel_props. Read what the query did with [EdgeQuery.ParseResult].
type EdgeQuery struct {
	Statement    string
	Params       map[string]any // "rows" holds a []map[string]any
	SourceType   schema.TypeID
	RelationType string
}

// EdgeQueries returns the batched MERGE queries for snap's edges, one for each chunk of each source type
// and relation, to run after snap's nodes are stored. It takes [WithEdgeChunkSize], and refuses a zero
// snapshot with [ErrZeroSnapshot] and a value Neo4j cannot store with [ErrUnrepresentable].
func EdgeQueries(
	ctx context.Context,
	c cypher.Config,
	snap graph.Snapshot,
	opts ...Option,
) ([]EdgeQuery, error) {
	return edgeQueries(ctx, "EdgeQueries", c, snap, opts, resolvedRecords)
}

// UnresolvedEdgeQueries returns the queries that [EdgeQueries] leaves out: those for the associations of
// [graph.Snapshot.Unresolved] that name a target. Run them after the nodes of the snapshots that hold the
// targets are stored. It takes and refuses what EdgeQueries does.
func UnresolvedEdgeQueries(
	ctx context.Context,
	c cypher.Config,
	snap graph.Snapshot,
	opts ...Option,
) ([]EdgeQuery, error) {
	return edgeQueries(ctx, "UnresolvedEdgeQueries", c, snap, opts, unresolvedRecords)
}

// edgeRecord is one edge to write. Its target is zero when the snapshot holds the target's key alone.
type edgeRecord struct {
	source, target graph.Instance
	targetKey      string // As [graph.FormatKey] writes it
	relation       string
	properties     immutable.Properties
}

func resolvedRecords(snap graph.Snapshot) iter.Seq[edgeRecord] {
	return func(yield func(edgeRecord) bool) {
		for e := range snap.Edges() {
			if !yield(edgeRecord{e.Source(), e.Target(), e.Target().PrimaryKey().String(), e.Relation(), e.Properties()}) {
				return
			}
		}
	}
}

func unresolvedRecords(snap graph.Snapshot) iter.Seq[edgeRecord] {
	return func(yield func(edgeRecord) bool) {
		for u := range snap.Unresolved() {
			if u.Reason() != graph.ReasonTargetMissing {
				continue
			}
			if !yield(edgeRecord{u.Source(), graph.Instance{}, u.TargetKey(), u.Relation(), u.Properties()}) {
				return
			}
		}
	}
}

// targetProperties returns properties that hold the target's key, whose names are primaryKeys in order.
func (r edgeRecord) targetProperties(primaryKeys []string) (immutable.Properties, error) {
	if !r.target.IsZero() {
		return r.target.Properties(), nil
	}
	values, err := graph.ParseKey(r.targetKey)
	if err != nil {
		return immutable.Properties{}, fmt.Errorf("read the key: %w", err)
	}
	props := make(map[string]any, len(primaryKeys))
	for i, name := range primaryKeys {
		props[name] = values[i]
	}
	return immutable.WrapProperties(props), nil
}

func edgeQueries(
	ctx context.Context,
	call string,
	c cypher.Config,
	snap graph.Snapshot,
	opts []Option,
	records func(graph.Snapshot) iter.Seq[edgeRecord],
) ([]EdgeQuery, error) {
	if ctx == nil {
		panic("neo4j." + call + ": nil context")
	}
	cfg := newConfig(opts)
	if err := cfg.refuse(call, optEdgeChunkSize); err != nil {
		return nil, err
	}
	if err := checkConfig(call, c); err != nil {
		return nil, err
	}

	shapes, err := writeShape(c, snap)
	if err != nil {
		return nil, err
	}

	groups := groupEdgesBySignature(records(snap))
	sigs := slices.SortedFunc(maps.Keys(groups), func(a, b edgeSignature) int {
		return cmp.Or(a.sourceType.Compare(b.sourceType), cmp.Compare(a.relType, b.relType))
	})

	var queries []EdgeQuery
	for _, sig := range sigs {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("batch edge queries: %w", err)
		}
		// By identity, since an imported type's name is in no table of the entry schema.
		srcType, _ := snap.Schema().TypeByID(sig.sourceType)
		rel, _ := srcType.Relation(sig.relType)

		from, to := shapes.types[sig.sourceType], shapes.types[rel.TargetID()]
		hasProps := slices.ContainsFunc(groups[sig], func(r edgeRecord) bool { return r.properties.Len() > 0 })
		rows, err := edgeRows(snap.Schema(), rel, groups[sig], &from, &to, hasProps)
		if err != nil {
			return nil, err
		}

		build := buildManyEdgeMergeQuery
		if !rel.IsMany() {
			build = buildOneEdgeMergeQuery
		}
		stmt := build(&from, &to, sig.relType, hasProps)
		for chunk := range slices.Chunk(rows, cfg.edgeChunkSize) {
			queries = append(queries, EdgeQuery{
				Statement:    stmt,
				Params:       map[string]any{"rows": chunk},
				SourceType:   sig.sourceType,
				RelationType: sig.relType,
			})
		}
	}
	return queries, nil
}

// edgeRows returns the row of each of records, which are edges of rel from one source type.
func edgeRows(s schema.Schema, rel schema.Relation, records []edgeRecord, from, to *nodeShape, hasProps bool) ([]map[string]any, error) {
	sources := endpointKeys{shape: from, prefix: RelFromRowPrefix, rows: make(map[string]map[string]any)}
	sources.where = fmt.Sprintf("source type %q", schema.TagForm(s, records[0].source.TypeID()))
	targets := endpointKeys{shape: to, prefix: RelToRowPrefix, rows: make(map[string]map[string]any)}
	targets.where = fmt.Sprintf("target type %q", schema.TagForm(s, rel.TargetID()))

	rows := make([]map[string]any, 0, len(records))
	for _, r := range records {
		srcKeys, err := sources.row(r.source.PrimaryKey().String(), func([]string) (immutable.Properties, error) {
			return r.source.Properties(), nil
		})
		if err != nil {
			return nil, err
		}
		tgtKeys, err := targets.row(r.targetKey, r.targetProperties)
		if err != nil {
			return nil, err
		}

		row := make(map[string]any, len(srcKeys)+len(tgtKeys)+1)
		maps.Copy(row, srcKeys)
		maps.Copy(row, tgtKeys)
		if hasProps {
			if row["rel_props"], err = driverProps(r.properties, rel.Property); err != nil {
				return nil, fmt.Errorf("relation %q: %w", rel.Name(), err)
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// endpointKeys makes the entries that match one end of an edge, once for each node, since a hub node ends
// many edges.
type endpointKeys struct {
	shape         *nodeShape
	prefix, where string
	rows          map[string]map[string]any
}

// row returns the entries of the node at key, whose properties hold its primary key.
func (e *endpointKeys) row(key string, properties func(primaryKeys []string) (immutable.Properties, error)) (map[string]any, error) {
	if row, ok := e.rows[key]; ok {
		return row, nil
	}
	props, err := properties(e.shape.primaryKeys)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", e.where, err)
	}
	row, err := keyRow(props, e.shape, e.prefix, e.where)
	if err != nil {
		return nil, err
	}
	e.rows[key] = row
	return row, nil
}

// edgeSignature identifies the edges one statement merges. The source is an identity, since two schemas can
// share a type name, and the relation fixes the target.
type edgeSignature struct {
	sourceType schema.TypeID
	relType    string
}

func groupEdgesBySignature(records iter.Seq[edgeRecord]) map[edgeSignature][]edgeRecord {
	groups := make(map[edgeSignature][]edgeRecord)
	for r := range records {
		sig := edgeSignature{sourceType: r.source.TypeID(), relType: r.relation}
		groups[sig] = append(groups[sig], r)
	}
	return groups
}

// buildManyEdgeMergeQuery renders the UNWIND-batched MERGE of a (many) association:
//
//	{rows: [{from_<key>: v, to_<key>: v, [rel_props: map]}, ...]}
func buildManyEdgeMergeQuery(from, to *nodeShape, relType string, hasProps bool) string {
	var b strings.Builder
	writeEndpointMatches(&b, from, to)
	// A MERGE outside a FOREACH returns a row for each parallel edge that is stored.
	b.WriteString("FOREACH (_ IN [1] |\n")
	fmt.Fprintf(&b, "  MERGE (from)-[r:%s]->(to)", cypher.QuoteIdentifier(relType))
	if hasProps {
		b.WriteString("\n  SET r += row.rel_props")
	}
	b.WriteString(")\n")
	writeEdgeReturn(&b, "null")
	return b.String()
}

const (
	// foundColumn counts the rows whose two ends are stored. [MatchedRowsColumn] is higher when two nodes hold one
	// key, since each pair of nodes is a match.
	foundColumn = "found_rows"

	// refusedColumn lists the rows that [buildOneEdgeMergeQuery]'s statement refused.
	refusedColumn = "refused"
)

// writeEdgeReturn writes the RETURN of an edge statement. refused is a row's entry in [refusedColumn], or null.
func writeEdgeReturn(b *strings.Builder, refused string) {
	fmt.Fprintf(b, "%s, count(DISTINCT at) AS %s,\n  collect(%s) AS %s", returnMatchedRows, foundColumn, refused, refusedColumn)
}

// buildOneEdgeMergeQuery renders the MERGE of a (one) association, whose rows are those of
// [buildManyEdgeMergeQuery]. A row whose source has a target, and not the row's own, is refused.
func buildOneEdgeMergeQuery(from, to *nodeShape, relType string, hasProps bool) string {
	rel := cypher.QuoteIdentifier(relType)
	var b strings.Builder
	writeEndpointMatches(&b, from, to)
	// A subquery ends for one row before the next starts, so a row reads the edge of the row before it.
	b.WriteString("CALL (row, from, to) {\n")
	// This locks the source and writes nothing, so it puts back no label or key that another transaction changed
	// during the wait. Both labels are then read again, since that transaction can have removed one or its node.
	b.WriteString("  SET from += {}\n")
	fmt.Fprintf(&b, "  WITH row, from, to WHERE from:%s AND to:%s\n", cypher.QuoteIdentifier(from.label), cypher.QuoteIdentifier(to.label))
	fmt.Fprintf(&b, "  OPTIONAL MATCH (from)-[:%s]->(other)\n", rel)
	b.WriteString("  WITH row, from, to, collect(other) AS others\n")
	b.WriteString("  WITH row, from, to, CASE WHEN to IN others THEN null ELSE head(others) END AS held\n")
	b.WriteString("  FOREACH (_ IN CASE WHEN held IS NULL THEN [1] ELSE [] END |\n")
	fmt.Fprintf(&b, "    MERGE (from)-[r:%s]->(to)", rel)
	if hasProps {
		b.WriteString("\n    SET r += row.rel_props")
	}
	b.WriteString(")\n")
	b.WriteString("  RETURN held\n")
	b.WriteString("}\n")
	writeEdgeReturn(&b, fmt.Sprintf("CASE WHEN held IS NOT NULL THEN {source: %s, target: %s, held: %s} END",
		keyList("from", from.primaryKeys), keyList("to", to.primaryKeys), keyList("held", to.primaryKeys)))
	return b.String()
}

func writeEndpointMatches(b *strings.Builder, from, to *nodeShape) {
	b.WriteString("UNWIND range(0, size($rows) - 1) AS at\n")
	b.WriteString("WITH at, $rows[at] AS row\n")
	b.WriteString("MATCH (from:")
	writeKeyPattern(b, from.label, from.primaryKeys, RelFromRowPrefix)
	b.WriteString(")\nMATCH (to:")
	writeKeyPattern(b, to.label, to.primaryKeys, RelToRowPrefix)
	b.WriteString(")\n")
}

// keyList writes the list expression of the values that variable's node holds under keyNames.
func keyList(variable string, keyNames []string) string {
	values := make([]string, len(keyNames))
	for i, name := range keyNames {
		values[i] = variable + "." + cypher.QuoteIdentifier(name)
	}
	return "[" + strings.Join(values, ", ") + "]"
}
