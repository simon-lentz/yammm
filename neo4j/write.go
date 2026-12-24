package neo4j

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"
	"time"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j/dbtype"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// NodeQueryKind names a [NodeQuery]'s phase, in execution order. The zero NodeQueryKind names no phase.
type NodeQueryKind int

const (
	// NodeMerge upserts root nodes.
	NodeMerge NodeQueryKind = iota + 1
	// CompositionReplace deletes a root's whole composed subtree.
	CompositionReplace
	// CompositionCreate creates one (parent, relation, part) group's children.
	CompositionCreate
)

func (k NodeQueryKind) String() string {
	switch k {
	case NodeMerge:
		return "node-merge"
	case CompositionReplace:
		return "composition-replace"
	case CompositionCreate:
		return "composition-create"
	default:
		return fmt.Sprintf("NodeQueryKind(%d)", int(k))
	}
}

// NodeQuery is an UNWIND-based batch node write that [NodeQueries] returns.
type NodeQuery struct {
	Statement string
	Params    map[string]any // "rows" holds a []map[string]any
	Kind      NodeQueryKind
}

// EdgeQuery is an UNWIND-based batch relationship merge that [EdgeQueries] returns.
type EdgeQuery struct {
	Statement    string
	Params       map[string]any // "rows" holds a []map[string]any
	RelationType string
}

// Option configures a call of this package. A call refuses an option its doc does not name, with an error
// that names the option and the call.
type Option func(*config)

// optionKind names the constructor that built an [Option].
type optionKind uint8

const (
	optNodeChunkSize optionKind = iota
	optEdgeChunkSize
	optWarnings
)

var optionNames = [...]string{
	optNodeChunkSize: "WithNodeChunkSize",
	optEdgeChunkSize: "WithEdgeChunkSize",
	optWarnings:      "WithWarnings",
}

type config struct {
	given []optionKind

	nodeChunkSize int
	edgeChunkSize int

	warnings func(diagnostic.Issue)
}

const (
	defaultNodeChunkSize = 5000
	defaultEdgeChunkSize = 5000
)

func newConfig(opts []Option) config {
	cfg := config{
		nodeChunkSize: defaultNodeChunkSize,
		edgeChunkSize: defaultEdgeChunkSize,
	}
	for _, o := range opts {
		o(&cfg)
	}
	return cfg
}

// refuse returns an error naming the first option call does not take, else the first whose value is outside
// its domain, or nil.
func (c *config) refuse(call string, takes ...optionKind) error {
	for _, g := range c.given {
		if !slices.Contains(takes, g) {
			return fmt.Errorf("neo4j.%s does not take the %s option", call, optionNames[g])
		}
	}
	return c.refuseValue(call)
}

func (c *config) refuseValue(call string) error {
	for _, g := range c.given {
		switch {
		case g == optNodeChunkSize && c.nodeChunkSize < 1:
			return fmt.Errorf("neo4j.%s: WithNodeChunkSize(%d): want 1 or more", call, c.nodeChunkSize)
		case g == optEdgeChunkSize && c.edgeChunkSize < 1:
			return fmt.Errorf("neo4j.%s: WithEdgeChunkSize(%d): want 1 or more", call, c.edgeChunkSize)
		}
	}
	return nil
}

// checkConfig refuses, under call's name, what [cypher.Config.Constraints] refuses of c.
func checkConfig(call string, c cypher.Config) error {
	if err := c.Check(); err != nil {
		return fmt.Errorf("neo4j.%s: %w", call, err)
	}
	return nil
}

// WithNodeChunkSize sets how many nodes one UNWIND batch holds, 1 or more; the default is 5000. Only
// [NodeQueries] takes it.
func WithNodeChunkSize(size int) Option {
	return func(c *config) {
		c.given = append(c.given, optNodeChunkSize)
		c.nodeChunkSize = size
	}
}

// WithEdgeChunkSize sets how many edges one UNWIND batch holds, 1 or more; the default is 5000. Only
// [EdgeQueries] takes it.
func WithEdgeChunkSize(size int) Option {
	return func(c *config) {
		c.given = append(c.given, optEdgeChunkSize)
		c.edgeChunkSize = size
	}
}

// WithWarnings sets fn to receive every issue below failure severity that [Diff] draws: the warnings of
// [cypher.Config.GraphType]. fn is called as each is found, on the goroutine that made the call and before it
// returns, and no such issue is ever in the call's error. Without the option, and with a nil fn, such issues
// are discarded. Only [Diff] takes it.
func WithWarnings(fn func(diagnostic.Issue)) Option {
	return func(c *config) {
		c.given = append(c.given, optWarnings)
		c.warnings = fn
	}
}

// NodeQueries returns the batched queries for snap's instances: every [NodeMerge], then every
// [CompositionReplace], then every [CompositionCreate] parent first. Execute them in order. It takes
// [WithNodeChunkSize], and refuses a zero snapshot with [ErrZeroSnapshot] and a value Neo4j cannot store with
// [ErrUnrepresentable].
func NodeQueries(
	ctx context.Context,
	c cypher.Config,
	snap graph.Snapshot,
	opts ...Option,
) ([]NodeQuery, error) {
	if ctx == nil {
		panic("neo4j.NodeQueries: nil context")
	}
	cfg := newConfig(opts)
	if err := cfg.refuse("NodeQueries", optNodeChunkSize); err != nil {
		return nil, err
	}
	if err := checkConfig("NodeQueries", c); err != nil {
		return nil, err
	}

	shapes, err := writeShape(c, snap)
	if err != nil {
		return nil, err
	}
	var queries []NodeQuery
	// keyRows holds each root's key entries in the order of its type's instances.
	keyRows := make(map[schema.TypeID][]map[string]any)

	for _, typeID := range snap.Types() {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("batch node queries: %w", err)
		}
		typeName := schema.TagForm(snap.Schema(), typeID)
		nodeShape := shapes.types[typeID]
		schemaType, _ := snap.Schema().TypeByID(typeID)

		writeOnce := len(nodeShape.writeOnce) > 0
		var rows []map[string]any
		where := fmt.Sprintf("type %q", typeName)

		for inst := range snap.InstancesOf(typeID) {
			keys, err := keyRow(inst.Properties(), &nodeShape, batchKeyParamPrefix, where)
			if err != nil {
				return nil, err
			}
			keyRows[typeID] = append(keyRows[typeID], keys)

			props, err := driverProps(inst.Properties(), schemaType.Property)
			if err != nil {
				return nil, fmt.Errorf("type %q: %w", typeName, err)
			}
			row := make(map[string]any, len(keys)+2)
			maps.Copy(row, keys)
			row["props"] = props
			if writeOnce {
				row["update_props"] = removeKeys(props, nodeShape.writeOnce)
			}
			rows = append(rows, row)
		}

		stmt := buildBatchNodeMergeQuery(nodeShape.label, nodeShape.primaryKeys, writeOnce)
		for _, chunk := range chunkSlice(rows, cfg.nodeChunkSize) {
			queries = append(queries, NodeQuery{
				Statement: stmt,
				Params:    map[string]any{"rows": chunk},
				Kind:      NodeMerge,
			})
		}
	}

	composed, err := composedQueries(ctx, snap, shapes, keyRows, cfg.nodeChunkSize)
	if err != nil {
		return nil, err
	}
	queries = append(queries, composed...)

	return queries, nil
}

// EdgeQueries returns the batched MERGE queries for snap's edges, one for each chunk of each source type
// and relation. It takes [WithEdgeChunkSize], and refuses a zero snapshot with [ErrZeroSnapshot]
// and a value Neo4j cannot store with [ErrUnrepresentable].
func EdgeQueries(
	ctx context.Context,
	c cypher.Config,
	snap graph.Snapshot,
	opts ...Option,
) ([]EdgeQuery, error) {
	if ctx == nil {
		panic("neo4j.EdgeQueries: nil context")
	}
	cfg := newConfig(opts)
	if err := cfg.refuse("EdgeQueries", optEdgeChunkSize); err != nil {
		return nil, err
	}
	if err := checkConfig("EdgeQueries", c); err != nil {
		return nil, err
	}

	shapes, err := writeShape(c, snap)
	if err != nil {
		return nil, err
	}

	groups := groupEdgesBySignature(snap.Edges())
	sigs := slices.SortedFunc(maps.Keys(groups), func(a, b edgeSignature) int {
		return cmp.Or(a.sourceType.Compare(b.sourceType), cmp.Compare(a.relType, b.relType))
	})

	var queries []EdgeQuery

	for _, sig := range sigs {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("batch edge queries: %w", err)
		}
		sigEdges := groups[sig]

		// By identity, since an imported type's name is in no table of the entry schema.
		srcType, _ := snap.Schema().TypeByID(sig.sourceType)
		rel, _ := srcType.Relation(sig.relType)

		srcShape := shapes.types[sig.sourceType]
		tgtShape := shapes.types[rel.TargetID()]

		hasProps := slices.ContainsFunc(sigEdges, graph.Edge.HasProperties)

		// One coercion per distinct endpoint, since a hub node ends many edges.
		sources, targets := make(map[string]map[string]any), make(map[string]map[string]any)
		endpointKeys := func(cache map[string]map[string]any, inst graph.Instance, shape *nodeShape, prefix, where string) (map[string]any, error) {
			id := inst.PrimaryKey().String()
			if cached, ok := cache[id]; ok {
				return cached, nil
			}
			keys, err := keyRow(inst.Properties(), shape, prefix, where)
			if err != nil {
				return nil, err
			}
			cache[id] = keys
			return keys, nil
		}
		srcWhere := fmt.Sprintf("source type %q", schema.TagForm(snap.Schema(), sig.sourceType))
		tgtWhere := fmt.Sprintf("target type %q", schema.TagForm(snap.Schema(), rel.TargetID()))

		var rows []map[string]any
		for _, edge := range sigEdges {
			srcKeys, err := endpointKeys(sources, edge.Source(), &srcShape, RelFromRowPrefix, srcWhere)
			if err != nil {
				return nil, err
			}
			tgtKeys, err := endpointKeys(targets, edge.Target(), &tgtShape, RelToRowPrefix, tgtWhere)
			if err != nil {
				return nil, err
			}

			row := make(map[string]any, len(srcKeys)+len(tgtKeys)+1)
			maps.Copy(row, srcKeys)
			maps.Copy(row, tgtKeys)
			if hasProps {
				if row["rel_props"], err = driverProps(edge.Properties(), rel.Property); err != nil {
					return nil, fmt.Errorf("relation %q: %w", sig.relType, err)
				}
			}
			rows = append(rows, row)
		}

		stmt := BuildBatchRelationshipMergeQuery(
			srcShape.label, srcShape.primaryKeys,
			sig.relType,
			tgtShape.label, tgtShape.primaryKeys,
			hasProps,
		)
		for _, chunk := range chunkSlice(rows, cfg.edgeChunkSize) {
			queries = append(queries, EdgeQuery{
				Statement:    stmt,
				Params:       map[string]any{"rows": chunk},
				RelationType: sig.relType,
			})
		}
	}

	return queries, nil
}

// driverProps returns props with each value as the driver's value at the constraint property gives its name.
// Values are read in sorted name order, so the error names the same property on every run.
func driverProps(props immutable.Properties, property func(name string) (schema.Property, bool)) (map[string]any, error) {
	out := make(map[string]any, props.Len())
	for name, v := range props.All() {
		// Every writer of a snapshot refuses a property its type does not declare.
		p, _ := property(name)
		dv, err := driverValue(v.Clone(), p.Constraint())
		if err != nil {
			return nil, fmt.Errorf("property %q: %w", name, err)
		}
		out[name] = dv
	}
	return out, nil
}

// driverValue returns v, a value a snapshot holds at c, as the driver's value. No snapshot holds a null.
func driverValue(v any, c schema.Constraint) (any, error) {
	// A property type Neo4j cannot store is refused first, so no element's own fault takes its place.
	if err := unstorable(c); err != nil {
		return nil, markUnrepresentable(err)
	}
	return coerceValue(c, v)
}

// unstorable returns the refusal of a property type Neo4j cannot store, and nil for any other. A nested
// collection's wraps [ErrUnsupportedListElem].
func unstorable(c schema.Constraint) error {
	_, err := cypher.PropertyType(c)
	if err != nil && schema.ResolveAlias(c).Kind() == schema.ConstraintList {
		return fmt.Errorf("%w: %w", ErrUnsupportedListElem, err)
	}
	return err //nolint:wrapcheck // the message is the refusal, and the caller names the property or the param
}

// coerceSlice converts raw, a list in the form the validator stores, to the driver's value at c, which
// [unstorable] accepts. A list under a scalar constraint is an error.
func coerceSlice(raw []any, c schema.Constraint) (any, error) {
	var elem schema.Constraint
	switch c := schema.ResolveAlias(c).(type) {
	case schema.VectorConstraint:
		elems, err := elements[float64](raw, schema.FloatConstraint{})
		if err != nil {
			return nil, err
		}
		return vectorForm(elems, c)
	case schema.ListConstraint:
		elem = schema.ResolveAlias(c.Element())
	default:
		return nil, fmt.Errorf("cannot coerce a list value against a scalar %s constraint", c.Kind())
	}
	//exhaustive:enforce
	switch elem.Kind() {
	case schema.ConstraintString, schema.ConstraintUUID, schema.ConstraintEnum, schema.ConstraintPattern:
		return elements[string](raw, elem)
	case schema.ConstraintInteger:
		return elements[int64](raw, elem)
	case schema.ConstraintFloat:
		return elements[float64](raw, elem)
	case schema.ConstraintBoolean:
		return elements[bool](raw, elem)
	case schema.ConstraintDate:
		return elements[dbtype.Date](raw, elem)
	case schema.ConstraintTimestamp:
		return elements[time.Time](raw, elem)
	case schema.ConstraintVector, schema.ConstraintList, schema.ConstraintAlias:
	}
	return nil, fmt.Errorf("coerceSlice: unhandled element kind %v", elem.Kind())
}

// vectorForm returns elems as the driver's value at c. The dimension is part of the type that Neo4j stores, so
// elems of another count are no value of it.
func vectorForm(elems []float64, c schema.VectorConstraint) (any, error) {
	if len(elems) != c.Dimension() {
		return nil, fmt.Errorf("vector has %d elements, expected %d", len(elems), c.Dimension())
	}
	return dbtype.Vector[float64]{Elems: elems}, nil
}

// elements returns raw as the []T the driver sends. T is the Go type [scalarForm] returns at elem's kind.
func elements[T any](raw []any, elem schema.Constraint) ([]T, error) {
	out := make([]T, len(raw))
	for i, v := range raw {
		cv, err := scalarForm(elem, v)
		if err != nil {
			return nil, fmt.Errorf("list element %d: %w", i, err)
		}
		out[i] = cv.(T) //nolint:errcheck // scalarForm returns a T at elem's kind
	}
	return out, nil
}

// keyRow returns the row entries a node of shape is matched on, its coerced key values under prefix, or one
// joined error for every key it cannot coerce, each prefixed by where. A key left raw matches no stored node,
// and each write then inserts a duplicate.
func keyRow(props immutable.Properties, shape *nodeShape, prefix, where string) (map[string]any, error) {
	row := make(map[string]any, len(shape.primaryKeys))
	var errs []error
	for _, name := range shape.primaryKeys {
		val, _ := props.Get(name)
		dv, err := driverValue(val.Any(), shape.keyConstraints[name])
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: primary key %q: %w", where, name, err))
			continue
		}
		row[prefix+name] = dv
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return row, nil
}

func removeKeys(props map[string]any, keys []string) map[string]any {
	result := maps.Clone(props)
	for _, k := range keys {
		delete(result, k)
	}
	return result
}

func chunkSlice[T any](items []T, size int) [][]T {
	var chunks [][]T
	for chunk := range slices.Chunk(items, size) {
		// Clipped, so a caller that appends to one chunk's $rows does not overwrite the next chunk's first
		// row.
		chunks = append(chunks, slices.Clip(chunk))
	}
	return chunks
}

// edgeSignature identifies the edges one statement merges. The source is an identity, since two schemas can
// share a type name, and the relation fixes the target.
type edgeSignature struct {
	sourceType schema.TypeID
	relType    string
}

func groupEdgesBySignature(edges iter.Seq[graph.Edge]) map[edgeSignature][]graph.Edge {
	groups := make(map[edgeSignature][]graph.Edge)
	for edge := range edges {
		sig := edgeSignature{sourceType: edge.Source().TypeID(), relType: edge.Relation()}
		groups[sig] = append(groups[sig], edge)
	}
	return groups
}
