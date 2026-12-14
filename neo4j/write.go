package neo4j

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j/dbtype"
	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/mapping"
	"github.com/simon-lentz/yammm/internal/typeorder"
	"github.com/simon-lentz/yammm/internal/value"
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

	warnings func(diag.Issue)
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
	return mapping.CheckConfig("neo4j."+call, c) //nolint:wrapcheck // the check names the call itself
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

// WithWarnings sets fn to receive every issue below failure severity that [Diff] draws: the constraint
// generation's warnings. fn is called as each is found, on the goroutine that made the call and before it
// returns, and no such issue is ever in the call's error. Without the option, and with a nil fn, such issues
// are discarded. Only [Diff] takes it.
func WithWarnings(fn func(diag.Issue)) Option {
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

	for _, typeID := range snap.Types() {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("batch node queries: %w", err)
		}
		typeName := schema.TagForm(snap.Schema(), typeID)
		nodeShape := shapes.types[typeID]
		schemaType, _ := snap.Schema().TypeByID(typeID)

		writeOnceKeys := nodeShape.immutableKeys
		km := mutableKeys
		if len(writeOnceKeys) > 0 {
			km = immutableKeys
		}

		instances := slices.Collect(snap.InstancesOf(typeID))
		var rows []map[string]any
		where := fmt.Sprintf("type %q", typeName)

		for _, inst := range instances {
			keyProps, err := extractKeyProps(inst.Properties(), &nodeShape, where)
			if err != nil {
				return nil, err
			}

			props, err := propsToParamMap(inst.Properties(), schemaType)
			if err != nil {
				return nil, fmt.Errorf("type %q: %w", typeName, err)
			}
			row := make(map[string]any, len(keyProps)+2)
			for k, v := range keyProps {
				row[batchKeyParamPrefix+k] = v
			}
			row["props"] = props
			if len(writeOnceKeys) > 0 {
				row["update_props"] = removeKeys(props, writeOnceKeys)
			}
			rows = append(rows, row)
		}

		stmt := buildBatchNodeMergeQuery(nodeShape.label, nodeShape.primaryKeys, km)
		for _, chunk := range chunkSlice(rows, cfg.nodeChunkSize) {
			queries = append(queries, NodeQuery{
				Statement: stmt,
				Params:    map[string]any{"rows": chunk},
				Kind:      NodeMerge,
			})
		}
	}

	composed, err := composedQueries(ctx, snap, shapes, &cfg)
	if err != nil {
		return nil, err
	}
	queries = append(queries, composed...)

	return queries, nil
}

// EdgeQueries returns the batched MERGE queries for snap's edges, one for each chunk of each source type,
// relation and target type. It takes [WithEdgeChunkSize], and refuses a zero snapshot with [ErrZeroSnapshot]
// and a value Neo4j cannot store with [ErrUnrepresentable].
func EdgeQueries(
	ctx context.Context,
	c cypher.Config,
	snap graph.Snapshot,
	opts ...Option,
) ([]EdgeQuery, error) {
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

	edges := slices.Collect(snap.Edges())
	groups := groupEdgesBySignature(edges)

	sigs := make([]edgeSignature, 0, len(groups))
	for sig := range groups {
		sigs = append(sigs, sig)
	}
	order := typeorder.New(snap.Schema())
	slices.SortFunc(sigs, func(a, b edgeSignature) int {
		return cmp.Or(
			order.Compare(a.sourceType, b.sourceType),
			cmp.Compare(a.relType, b.relType),
			order.Compare(a.targetType, b.targetType),
		)
	})

	var queries []EdgeQuery

	for _, sig := range sigs {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("batch edge queries: %w", err)
		}
		sigEdges := groups[sig]

		srcShape := shapes.types[sig.sourceType]
		tgtShape := shapes.types[sig.targetType]

		// By identity, since an imported type's name is in no table of the entry schema.
		var rel schema.Relation
		if len(sigEdges) > 0 {
			if srcType, ok := snap.Schema().TypeByID(sigEdges[0].Source().TypeID()); ok {
				rel, _ = srcType.Relation(sig.relType)
			}
		}

		hasProps := false
		for _, edge := range sigEdges {
			if edge.HasProperties() {
				hasProps = true
				break
			}
		}

		// One coercion per distinct endpoint, since a hub node ends many edges.
		keyCache := make(map[string]map[string]any)
		endpointKeys := func(inst graph.Instance, shape *nodeShape, where string) (map[string]any, error) {
			id := inst.TypeID().String() + "\x00" + inst.PrimaryKey().String()
			if cached, ok := keyCache[id]; ok {
				return cached, nil
			}
			keys, err := extractKeyProps(inst.Properties(), shape, where)
			if err != nil {
				return nil, err
			}
			keyCache[id] = keys
			return keys, nil
		}
		srcWhere := fmt.Sprintf("source type %q", schema.TagForm(snap.Schema(), sig.sourceType))
		tgtWhere := fmt.Sprintf("target type %q", schema.TagForm(snap.Schema(), sig.targetType))

		var rows []map[string]any
		for _, edge := range sigEdges {
			srcKeys, err := endpointKeys(edge.Source(), &srcShape, srcWhere)
			if err != nil {
				return nil, err
			}
			tgtKeys, err := endpointKeys(edge.Target(), &tgtShape, tgtWhere)
			if err != nil {
				return nil, err
			}

			row := make(map[string]any)
			for k, v := range srcKeys {
				row[RelFromRowPrefix+k] = v
			}
			for k, v := range tgtKeys {
				row[RelToRowPrefix+k] = v
			}
			if hasProps {
				if edge.HasProperties() {
					held := edge.Properties().Clone()
					if k, err := firstRefusedProp(held, relConstraint(rel)); err != nil {
						return nil, fmt.Errorf("relation %q: property %q: %w", sig.relType, k, err)
					}
					relProps, err := coerceRelProps(held, rel)
					if err != nil {
						return nil, err
					}
					row["rel_props"] = relProps
				} else {
					row["rel_props"] = map[string]any{}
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

// propsToParamMap returns props with each value as the driver's value at its property's constraint. Keys are
// read in sorted order, so the error names the same property on every run.
func propsToParamMap(props immutable.Properties, schemaType schema.Type) (map[string]any, error) {
	raw := props.Clone()
	for _, key := range slices.Sorted(maps.Keys(raw)) {
		val := raw[key]
		if value.Absent(val) {
			raw[key] = nil
			continue
		}
		c := propertyConstraint(schemaType, key)
		// A property type Neo4j cannot store is refused first, so no element's own fault takes its place.
		if err := nestedCollection(c); err != nil {
			return nil, fmt.Errorf("property %q: %w", key, markUnrepresentable(err))
		}
		val, err := heldForm(val, c)
		if err != nil {
			return nil, fmt.Errorf("property %q: %w", key, err)
		}
		cv, err := coerceValue(c, val)
		if err != nil {
			return nil, fmt.Errorf("property %q: %w", key, err)
		}
		raw[key] = cv
	}
	return raw, nil
}

// errNoForm refuses a list or a map nested past [maxFormDepth].
var errNoForm = unrepresentable("holds a list or a map nested past the depth the write path writes")

// errUnheldNumber refuses a json.Number no driver number holds, which the .ys reader keeps as its text.
var errUnheldNumber = unrepresentable("holds a json.Number no driver number holds, so the server would store another number")

// firstRefusedProp returns the least name in props whose value [heldForm] refuses, with its fault.
func firstRefusedProp(props map[string]any, constraintOf func(string) schema.Constraint) (string, error) {
	var bad string
	var badErr error
	for k, v := range props {
		if _, err := heldForm(v, constraintOf(k)); err != nil && (badErr == nil || k < bad) {
			bad, badErr = k, err
		}
	}
	return bad, badErr
}

// heldForm returns v with each json.Number in it as the driver's number at c, the constraint v's position
// declares, or nil. It refuses a value nested past [maxFormDepth].
func heldForm(v any, c schema.Constraint) (any, error) {
	f, _, err := heldFormAt(v, c, 0)
	return f, err
}

const maxFormDepth = 256

// heldFormAt is [heldForm] at a depth, and reports whether the form differs from x. It copies a list or a map
// only when an element changed, since x can share storage with the snapshot.
func heldFormAt(x any, c schema.Constraint, depth int) (any, bool, error) {
	if depth > maxFormDepth {
		return nil, false, errNoForm
	}
	switch t := x.(type) {
	case []any:
		if t == nil {
			return nil, true, nil
		}
		elem := elementConstraint(c)
		out := t
		for i, e := range t {
			f, changed, err := heldFormAt(e, elem, depth+1)
			if err != nil {
				return nil, false, err
			}
			if changed {
				if len(out) > 0 && &out[0] == &t[0] {
					out = slices.Clone(t)
				}
				out[i] = f
			}
		}
		if len(out) == 0 || &out[0] == &t[0] {
			return x, false, nil
		}
		return out, true, nil
	case map[string]any:
		if t == nil {
			return nil, true, nil
		}
		var out map[string]any
		for k, e := range t {
			f, changed, err := heldFormAt(e, nil, depth+1)
			if err != nil {
				return nil, false, err
			}
			if changed {
				if out == nil {
					out = maps.Clone(t)
				}
				out[k] = f
			}
		}
		if out == nil {
			return x, false, nil
		}
		return out, true, nil
	case json.Number:
		n, err := driverNumber(t, c)
		if err != nil {
			return nil, false, err
		}
		return n, true, nil
	}
	return x, false, nil
}

// driverNumber reads a JSON number literal as the validator reads it at c: at a Float its nearest float64, so
// -0 keeps its sign, and elsewhere an integer literal as an int64.
func driverNumber(n json.Number, c schema.Constraint) (any, error) {
	if value.IsIntegerLiteral(n) && !renders(c, schema.KindFloat) {
		i, err := n.Int64()
		if err != nil {
			return nil, errUnheldNumber
		}
		return i, nil
	}
	f, err := n.Float64()
	if err != nil {
		return nil, errUnheldNumber
	}
	return f, nil
}

func renders(c schema.Constraint, kinds ...schema.ConstraintKind) bool {
	return c != nil && slices.Contains(kinds, schema.ResolveAlias(c).Kind())
}

// nestedCollection returns an error wrapping [ErrUnsupportedListElem] when c is a List whose element is
// itself a collection, and nil otherwise.
func nestedCollection(c schema.Constraint) error {
	// Only a List can nest, and elementConstraint would allocate for every Vector value.
	l, ok := schema.ResolveAlias(c).(schema.ListConstraint)
	if !ok {
		return nil
	}
	if _, err := mapping.ListElementType(l.Element()); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsupportedListElem, err)
	}
	return nil
}

// coerceSlice converts raw, a list in the form the validator stores, to the typed slice Neo4j requires at c.
// A list under a scalar constraint and a List of collections are errors.
func coerceSlice(raw []any, c schema.Constraint) (any, error) {
	c = schema.ResolveAlias(c)
	// A judged constraint's List holds an element, so no element means a scalar.
	elem := schema.ResolveAlias(elementConstraint(c))
	if elem == nil {
		return nil, fmt.Errorf("cannot coerce a list value against a scalar %s constraint", c.Kind())
	}
	//exhaustive:enforce
	switch elem.Kind() {
	case schema.KindString, schema.KindUUID, schema.KindEnum, schema.KindPattern:
		return elements[string](raw, elem)
	case schema.KindInteger:
		return elements[int64](raw, elem)
	case schema.KindFloat:
		return elements[float64](raw, elem)
	case schema.KindBoolean:
		return elements[bool](raw, elem)
	case schema.KindDate:
		return elements[dbtype.Date](raw, elem)
	case schema.KindTimestamp:
		return elements[time.Time](raw, elem)
	case schema.KindVector, schema.KindList, schema.KindAlias:
		// KindAlias is unreachable: elem is resolved.
		_, err := mapping.ListElementType(elem)
		return nil, fmt.Errorf("%w: %w", ErrUnsupportedListElem, err)
	default:
		return nil, fmt.Errorf("coerceSlice: unhandled element kind %v", elem.Kind())
	}
}

// elements returns raw as the []T the driver sends. T is the Go type [scalarForm] returns at elem's kind.
func elements[T any](raw []any, elem schema.Constraint) (any, error) {
	out := make([]T, len(raw))
	for i, v := range raw {
		cv, err := scalarForm(elem, v)
		if err != nil {
			return nil, fmt.Errorf("list element %d: %w", i, err)
		}
		e, ok := cv.(T)
		if !ok {
			return nil, fmt.Errorf("list element %d: coerce %s: the rule returned %T", i, elem.Kind(), cv)
		}
		out[i] = e
	}
	return out, nil
}

// coerceRelProps coerces props in place against rel's declared constraints, as [propsToParamMap] does a
// node's, and returns it. A property rel does not declare passes through as [heldForm] reads it.
func coerceRelProps(props map[string]any, rel schema.Relation) (map[string]any, error) {
	declares := !rel.IsZero() && rel.HasProperties()
	for _, k := range slices.Sorted(maps.Keys(props)) {
		v := props[k]
		if value.Absent(v) {
			props[k] = nil
			continue
		}
		var c schema.Constraint
		if declares {
			if p, ok := rel.Property(k); ok {
				c = p.Constraint()
			}
		}
		read, err := heldForm(v, c)
		if err != nil {
			return nil, fmt.Errorf("relation %q: property %q: %w", rel.Name(), k, err)
		}
		if c == nil {
			props[k] = read
			continue
		}
		cv, err := coerceValue(c, read)
		if err != nil {
			return nil, fmt.Errorf("relation %q: property %q: %w", rel.Name(), k, err)
		}
		props[k] = cv
	}
	return props, nil
}

// relConstraint returns the constraint rel declares for a name, or nil for an undeclared name or a zero rel.
func relConstraint(rel schema.Relation) func(string) schema.Constraint {
	return func(name string) schema.Constraint {
		if rel.IsZero() {
			return nil
		}
		p, ok := rel.Property(name)
		if !ok {
			return nil
		}
		return p.Constraint()
	}
}

// coerceKey coerces one primary-key value as its property is coerced. A key left raw matches no stored node,
// and each write then inserts a duplicate.
func coerceKey(shape *nodeShape, name string, raw any) (any, error) {
	c := shape.keyConstraints[name]
	held, err := heldForm(raw, c)
	if err != nil {
		return nil, fmt.Errorf("primary key %q: %w", name, err)
	}
	cv, err := coerceValue(c, held)
	if err != nil {
		return nil, fmt.Errorf("primary key %q: %w", name, err)
	}
	return cv, nil
}

// extractKeyProps returns a root's coerced primary key properties, or one joined error for every key it
// cannot coerce, each prefixed by where.
func extractKeyProps(props immutable.Properties, shape *nodeShape, where string) (map[string]any, error) {
	result := make(map[string]any, len(shape.primaryKeys))
	var errs []error
	for _, name := range shape.primaryKeys {
		val, _ := props.Get(name)
		cv, err := coerceKey(shape, name, val.Any())
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", where, err))
			continue
		}
		result[name] = cv
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return result, nil
}

func removeKeys(props map[string]any, keys []string) map[string]any {
	result := make(map[string]any, len(props))
	maps.Copy(result, props)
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

// edgeSignature identifies edges that can be batched together. The endpoints are identities, since two
// schemas can share a type name.
type edgeSignature struct {
	sourceType schema.TypeID
	relType    string
	targetType schema.TypeID
}

func groupEdgesBySignature(edges []graph.Edge) map[edgeSignature][]graph.Edge {
	groups := make(map[edgeSignature][]graph.Edge)
	for _, edge := range edges {
		sig := edgeSignature{
			sourceType: edge.Source().TypeID(),
			relType:    edge.Relation(),
			targetType: edge.Target().TypeID(),
		}
		groups[sig] = append(groups[sig], edge)
	}
	return groups
}
