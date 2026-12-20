package neo4j

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/internal/mapping"
	"github.com/simon-lentz/yammm/internal/typeorder"
	"github.com/simon-lentz/yammm/schema"
)

// compositionClosure returns the sorted composition relation names and part types reachable from rootType.
func compositionClosure(s schema.Schema, order typeorder.Order, rootType schema.Type) (relNames []string, partIDs []schema.TypeID) {
	visited := make(map[schema.TypeID]bool)
	relSeen := make(map[string]bool)

	var walk func(t schema.Type)
	walk = func(t schema.Type) {
		for rel := range t.AllCompositions() {
			if !relSeen[rel.Name()] {
				relSeen[rel.Name()] = true
				relNames = append(relNames, rel.Name())
			}
			id := rel.TargetID()
			if visited[id] {
				continue
			}
			visited[id] = true
			partIDs = append(partIDs, id)
			target, _ := s.TypeByID(id)
			walk(target)
		}
	}
	walk(rootType)

	slices.Sort(relNames)
	slices.SortFunc(partIDs, order.Compare)
	return relNames, partIDs
}

// buildCompositionReplaceQuery renders the delete of one root label's whole composed subtree, in a subquery so
// the count is of matched roots. No association starts at or targets a part, so the path, held to part labels
// at every hop, cannot leave the subtree.
func buildCompositionReplaceQuery(rootLabel string, rootKeys, relNames, partLabels []string) string {
	var b strings.Builder
	b.WriteString("UNWIND $rows AS row\n")
	b.WriteString("MATCH (p:")
	writeKeyPattern(&b, rootLabel, rootKeys, batchKeyParamPrefix)
	b.WriteString(")\n")
	b.WriteString("CALL (p) {\n")
	fmt.Fprintf(&b, "  MATCH (p) (()-[:%s]->(:%s)){1,} (c)\n",
		quotedUnion(relNames), quotedUnion(partLabels))
	b.WriteString("  DETACH DELETE c\n")
	b.WriteString("}\n")
	b.WriteString(returnMatchedRows)
	return b.String()
}

// quotedUnion writes names as a label or relationship-type union, `A|B`, each name quoted.
func quotedUnion(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = mapping.QuoteIdentifier(name)
	}
	return strings.Join(quoted, "|")
}

// buildCompositionCreateQuery renders the create for one (parent, relation, part) group. A root parent is
// matched on its primary keys, parentKeys, and a part parent, which gives none, on its own composed key.
func buildCompositionCreateQuery(parentLabel string, parentKeys []string, relName, partLabel string) string {
	var b strings.Builder
	b.WriteString("UNWIND $rows AS row\n")
	b.WriteString("MATCH (p:")
	if len(parentKeys) == 0 {
		b.WriteString(mapping.QuoteIdentifier(parentLabel))
		fmt.Fprintf(&b, " {%s: row.parent_ck}", mapping.QuoteIdentifier(mapping.ComposedKeyProp))
	} else {
		writeKeyPattern(&b, parentLabel, parentKeys, batchKeyParamPrefix)
	}
	b.WriteString(")\n")
	fmt.Fprintf(&b, "CREATE (p)-[:%s]->(c:%s)\n", mapping.QuoteIdentifier(relName), mapping.QuoteIdentifier(partLabel))
	b.WriteString("SET c = row.props\n")
	b.WriteString(returnMatchedRows)
	return b.String()
}

type createGroupKey struct {
	depth       int
	parentLabel string
	relName     string
	partLabel   string
}

// createGroup holds one create statement's rows. parentKeys is empty below depth 1.
type createGroup struct {
	parentKeys []string
	rows       []map[string]any
}

// composedQueries builds the CompositionReplace and CompositionCreate phases. Every instance of a root type
// that declares compositions gets a replace row, so a write with no children still deletes stale ones.
func composedQueries(
	ctx context.Context,
	snap graph.Snapshot,
	shapes *graphShape,
	keyRows map[schema.TypeID][]map[string]any,
	chunkSize int,
) ([]NodeQuery, error) {
	s := snap.Schema()
	order := typeorder.New(s)
	var queries []NodeQuery
	add := func(kind NodeQueryKind, stmt string, rows []map[string]any) {
		for _, chunk := range chunkSlice(rows, chunkSize) {
			queries = append(queries, NodeQuery{Statement: stmt, Params: map[string]any{"rows": chunk}, Kind: kind})
		}
	}
	creates := make(map[createGroupKey]*createGroup)

	for _, typeID := range snap.Types() {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("composed queries: %w", err)
		}
		rootType, _ := s.TypeByID(typeID)
		relNames, partIDs := compositionClosure(s, order, rootType)
		if len(relNames) == 0 {
			continue
		}

		partLabels := make([]string, len(partIDs))
		for i, id := range partIDs {
			partLabels[i] = shapes.types[id].label
		}
		rootShape := shapes.types[typeID]
		add(CompositionReplace, buildCompositionReplaceQuery(rootShape.label, rootShape.primaryKeys, relNames, partLabels), keyRows[typeID])

		i := 0
		for root := range snap.InstancesOf(typeID) {
			if err := collectCreateRows(s, shapes, rootType, root, keyRows[typeID][i], creates); err != nil {
				return nil, err
			}
			i++
		}
	}

	// Depth first, since a parent must exist before its children.
	keys := slices.SortedFunc(maps.Keys(creates), func(a, b createGroupKey) int {
		return cmp.Or(
			cmp.Compare(a.depth, b.depth),
			cmp.Compare(a.parentLabel, b.parentLabel),
			cmp.Compare(a.relName, b.relName),
			cmp.Compare(a.partLabel, b.partLabel),
		)
	})
	for _, k := range keys {
		g := creates[k]
		add(CompositionCreate, buildCompositionCreateQuery(k.parentLabel, g.parentKeys, k.relName, k.partLabel), g.rows)
	}
	return queries, nil
}

// collectCreateRows walks one root's composition tree, appending a create row per child into its group.
// rootKeyRow holds the entries a row matches the root by.
func collectCreateRows(
	s schema.Schema,
	shapes *graphShape,
	rootType schema.Type,
	root graph.Instance,
	rootKeyRow map[string]any,
	groups map[createGroupKey]*createGroup,
) error {
	rootShape := shapes.types[rootType.ID()]
	rootKeyValues := root.PrimaryKey().Clone()

	// Below the root, a row matches its parent by the parent's own composed key.
	var walk func(parent graph.Instance, parentType schema.Type, parentCK string, path []any) error
	walk = func(parent graph.Instance, parentType schema.Type, parentCK string, path []any) error {
		for _, relName := range parent.ComposedRelations() {
			rel, _ := parentType.Relation(relName)
			partType, _ := s.TypeByID(rel.TargetID())
			partLabel := shapes.types[rel.TargetID()].label

			key := createGroupKey{
				depth:       len(path) + 1,
				parentLabel: shapes.types[parentType.ID()].label,
				relName:     relName,
				partLabel:   partLabel,
			}
			group := groups[key]
			if group == nil {
				group = &createGroup{}
				if len(path) == 0 {
					group.parentKeys = rootShape.primaryKeys
				}
				groups[key] = group
			}

			i := 0
			for child := range parent.Composed(relName) {
				// A (one) slot's child needs no key or index. A keyless (many) child's position is no stable
				// identity across writes, which the replace phase makes safe.
				segment := []any{relName}
				switch {
				case !rel.IsMany():
				case child.PrimaryKey().Len() > 0:
					segment = append(segment, child.PrimaryKey().Clone())
				default:
					segment = append(segment, i)
				}
				i++
				childPath := append(slices.Clip(path), segment)
				ck := composedKey(rootShape.label, rootKeyValues, childPath)

				props, err := driverProps(child.Properties(), partType.Property)
				if err != nil {
					return fmt.Errorf("part %s: %w", partLabel, err)
				}
				props[mapping.ComposedKeyProp] = ck

				row := map[string]any{"props": props}
				if len(path) == 0 {
					maps.Copy(row, rootKeyRow)
				} else {
					row["parent_ck"] = parentCK
				}
				group.rows = append(group.rows, row)

				if err := walk(child, partType, ck, childPath); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(root, rootType, "", nil)
}
