package neo4j

import (
	"cmp"
	"context"
	"fmt"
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
			if target, ok := s.TypeByID(id); ok {
				walk(target)
			}
		}
	}
	walk(rootType)

	slices.Sort(relNames)
	slices.SortFunc(partIDs, order.Compare)
	return relNames, partIDs
}

// buildCompositionReplaceQuery renders the delete of one root label's whole composed subtree. No association
// starts at or targets a part, so the path, held to part labels at every hop, cannot leave the subtree.
func buildCompositionReplaceQuery(rootLabel string, rootKeys, relNames, partLabels []string) string {
	var b strings.Builder
	b.WriteString("UNWIND $rows AS row\n")
	b.WriteString("MATCH (p:")
	writeKeyPattern(&b, rootLabel, rootKeys, batchKeyParamPrefix)
	b.WriteString(")\n")
	fmt.Fprintf(&b, "MATCH (p) (()-[:%s]->(:%s)){1,} (c)\n",
		quotedUnion(relNames), quotedUnion(partLabels))
	b.WriteString("DETACH DELETE c\n")
	// A root the MATCH misses is a silent no-op; the count is its only signal.
	b.WriteString("RETURN count(*) AS matched_rows")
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
// matched on its primary keys, and a part parent on its own composed key.
func buildCompositionCreateQuery(parentLabel string, parentKeys []string, relName, partLabel string, parentByCK bool) string {
	var b strings.Builder
	b.WriteString("UNWIND $rows AS row\n")
	b.WriteString("MATCH (p:")
	if parentByCK {
		b.WriteString(mapping.QuoteIdentifier(parentLabel))
		fmt.Fprintf(&b, " {%s: row.parent_ck}", mapping.QuoteIdentifier(mapping.ComposedKeyProp))
	} else {
		writeKeyPattern(&b, parentLabel, parentKeys, batchKeyParamPrefix)
	}
	b.WriteString(")\n")
	fmt.Fprintf(&b, "CREATE (p)-[:%s]->(c:%s)\n", mapping.QuoteIdentifier(relName), mapping.QuoteIdentifier(partLabel))
	b.WriteString("SET c = row.props\n")
	// A parent the MATCH misses creates nothing with no error; the count is its only signal.
	b.WriteString("RETURN count(*) AS matched_rows")
	return b.String()
}

type composedGroupKey struct {
	depth       int
	parentLabel string
	relName     string
	partLabel   string
	parentByCK  bool
}

type createGroup struct {
	key  composedGroupKey
	rows []map[string]any
}

// composedQueries builds the CompositionReplace and CompositionCreate phases. Every instance of a root type
// that declares compositions gets a replace row, so a write with no children still deletes stale ones.
func composedQueries(ctx context.Context, result graph.Snapshot, shapes *graphShape, cfg *config) ([]NodeQuery, error) {
	s := result.Schema()
	order := typeorder.New(s)
	var replace []NodeQuery

	groups := make(map[composedGroupKey]*createGroup)

	for _, typeID := range result.Types() {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("composed queries: %w", err)
		}
		rootType, ok := s.TypeByID(typeID)
		if !ok {
			continue
		}
		relNames, partIDs := compositionClosure(s, order, rootType)
		if len(relNames) == 0 {
			continue
		}

		rootShape := shapes.types[typeID]
		partLabels := make([]string, len(partIDs))
		for i, id := range partIDs {
			partLabels[i] = shapes.types[id].label
		}

		instances := slices.Collect(result.InstancesOf(typeID))
		var replaceRows []map[string]any
		where := fmt.Sprintf("type %q", schema.TagForm(s, typeID))
		for _, inst := range instances {
			keyProps, err := extractKeyProps(inst.Properties(), &rootShape, where)
			if err != nil {
				return nil, err
			}
			row := make(map[string]any, len(keyProps))
			for k, v := range keyProps {
				row[batchKeyParamPrefix+k] = v
			}
			replaceRows = append(replaceRows, row)

			if err := collectCreateRows(s, shapes, &rootShape, rootType, inst, keyProps, groups); err != nil {
				return nil, err
			}
		}

		stmt := buildCompositionReplaceQuery(rootShape.label, rootShape.primaryKeys, relNames, partLabels)
		for _, chunk := range chunkSlice(replaceRows, cfg.nodeChunkSize) {
			replace = append(replace, NodeQuery{
				Statement: stmt,
				Params:    map[string]any{"rows": chunk},
				Kind:      CompositionReplace,
			})
		}
	}

	// Depth first, since a parent must exist before its children.
	keys := make([]composedGroupKey, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b composedGroupKey) int {
		if v := cmp.Compare(a.depth, b.depth); v != 0 {
			return v
		}
		if v := cmp.Compare(a.parentLabel, b.parentLabel); v != 0 {
			return v
		}
		if v := cmp.Compare(a.relName, b.relName); v != 0 {
			return v
		}
		return cmp.Compare(a.partLabel, b.partLabel)
	})

	var creates []NodeQuery
	for _, k := range keys {
		g := groups[k]
		var parentKeys []string
		if !k.parentByCK {
			// A depth-1 group's rows carry the root's key names in a bookkeeping entry.
			pk, ok := g.rows[0]["_parent_keys"].([]string)
			if !ok {
				return nil, fmt.Errorf("depth-1 create group %s/%s lost its parent key names", k.parentLabel, k.relName)
			}
			parentKeys = pk
		}
		stmt := buildCompositionCreateQuery(k.parentLabel, parentKeys, k.relName, k.partLabel, k.parentByCK)
		for _, chunk := range chunkSlice(g.rows, cfg.nodeChunkSize) {
			// The bookkeeping entry must not reach the driver.
			for _, row := range chunk {
				delete(row, "_parent_keys")
			}
			creates = append(creates, NodeQuery{
				Statement: stmt,
				Params:    map[string]any{"rows": chunk},
				Kind:      CompositionCreate,
			})
		}
	}

	return append(replace, creates...), nil
}

// collectCreateRows walks one root's composition tree, appending a create row per child into its group.
func collectCreateRows(
	s schema.Schema,
	shapes *graphShape,
	rootShape *nodeShape,
	rootType schema.Type,
	root graph.Instance,
	rootKeyProps map[string]any,
	groups map[composedGroupKey]*createGroup,
) error {
	rootKeyValues := root.PrimaryKey().Clone()

	var walk func(parent graph.Instance, parentType schema.Type, path []composedStep, depth int) error
	walk = func(parent graph.Instance, parentType schema.Type, path []composedStep, depth int) error {
		// Below the root, a row matches its parent by the parent's own composed key.
		var parentCK string
		if depth > 1 {
			var err error
			if parentCK, err = composedKey(rootShape.label, rootKeyValues, path); err != nil {
				return fmt.Errorf("composed parent %s: %w", parentType.Name(), err)
			}
		}
		for _, relName := range parent.ComposedRelations() {
			rel, ok := parentType.Relation(relName)
			if !ok || rel.Kind() != schema.RelationComposition {
				return fmt.Errorf("instance of %s carries composed children under %q, which the schema does not declare as a composition", parentType.Name(), relName)
			}
			partType, ok := s.TypeByID(rel.TargetID())
			if !ok {
				return fmt.Errorf("composition %q: target %s not in schema", relName, rel.TargetID())
			}
			partShape := shapes.types[rel.TargetID()]

			i := -1
			for child := range parent.Composed(relName) {
				i++
				// A (one) slot's child needs no key or index. A keyless (many) child's position is no stable
				// identity across writes, which the replace phase makes safe.
				var keyOrIndex any
				switch {
				case !rel.IsMany():
					keyOrIndex = nil
				case partType.HasPrimaryKey() && child.PrimaryKey().Len() > 0:
					keyOrIndex = child.PrimaryKey().Clone()
				default:
					keyOrIndex = i
				}
				childPath := append(slices.Clip(path), composedStep{relation: relName, keyOrIndex: keyOrIndex})
				ck, err := composedKey(rootShape.label, rootKeyValues, childPath)
				if err != nil {
					return fmt.Errorf("composition %q child %d: %w", relName, i, err)
				}

				props, err := propsToParamMap(child.Properties(), partType)
				if err != nil {
					return fmt.Errorf("part %s: %w", partShape.label, err)
				}
				if props == nil {
					props = make(map[string]any, 1)
				}
				props[mapping.ComposedKeyProp] = ck

				row := map[string]any{"props": props}
				key := composedGroupKey{
					depth:     depth,
					relName:   relName,
					partLabel: partShape.label,
				}
				if depth == 1 {
					key.parentLabel = rootShape.label
					for k, v := range rootKeyProps {
						row[batchKeyParamPrefix+k] = v
					}
					row["_parent_keys"] = rootShape.primaryKeys
				} else {
					key.parentLabel = shapes.types[parent.TypeID()].label
					key.parentByCK = true
					row["parent_ck"] = parentCK
				}

				g := groups[key]
				if g == nil {
					g = &createGroup{key: key}
					groups[key] = g
				}
				g.rows = append(g.rows, row)

				if err := walk(child, partType, childPath, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(root, rootType, nil, 1)
}
