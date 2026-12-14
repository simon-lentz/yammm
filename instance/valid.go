package instance

import (
	"iter"
	"maps"
	"slices"
	"sync"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/schema"
)

// ValidInstance is an instance a [Validator] accepted. It is immutable and safe to share, and every method is
// safe on the zero one.
type ValidInstance struct{ *validInstanceState }

// IsZero reports whether the handle names no record.
func (v ValidInstance) IsZero() bool { return v.validInstanceState == nil }

type validInstanceState struct {
	typeName   string
	typ        schema.Type
	primaryKey immutable.Key
	properties immutable.Properties
	edges      map[string]ValidEdgeData
	composed   map[string][]ValidInstance
	provenance Provenance

	// scope is the instance's invariant scope, which its parents' scopes share.
	scope scopeMemo
}

// scopeMemo holds an instance's invariant scope, built on first use. It is on the instance so that no parent
// rebuilds the child's subtree.
type scopeMemo struct {
	once sync.Once
	m    immutable.Properties
}

// newValidInstance adopts edges and composed, which the validator owns.
func newValidInstance(
	typeName string,
	typ schema.Type,
	pk immutable.Key,
	props immutable.Properties,
	edges map[string]ValidEdgeData,
	composed map[string][]ValidInstance,
	provenance Provenance,
) ValidInstance {
	return ValidInstance{&validInstanceState{
		typeName:   typeName,
		typ:        typ,
		primaryKey: pk,
		properties: props,
		edges:      edges,
		composed:   composed,
		provenance: provenance,
	}}
}

// TypeName returns the name the instance was validated under.
func (v ValidInstance) TypeName() string {
	if v.IsZero() {
		return ""
	}
	return v.typeName
}

// Type returns the type that validated this instance: one handle of the schema load its validator was built
// over. Two loads of one source hold two handles, so == tells them apart where a [schema.TypeID] cannot.
func (v ValidInstance) Type() schema.Type {
	if v.IsZero() {
		return schema.Type{}
	}
	return v.typ
}

// PrimaryKey returns the instance's primary key.
func (v ValidInstance) PrimaryKey() immutable.Key {
	if v.IsZero() {
		return immutable.Key{}
	}
	return v.primaryKey
}

// Property returns the named property's value, and false when it is not set.
func (v ValidInstance) Property(name string) (immutable.Value, bool) {
	if v.IsZero() {
		return immutable.Value{}, false
	}
	return v.properties.Get(name)
}

// Properties returns every property the instance holds a value for.
func (v ValidInstance) Properties() immutable.Properties {
	if v.IsZero() {
		return immutable.Properties{}
	}
	return v.properties
}

// Edge returns the data of the association named relationName, its DSL name or its field name. It returns
// false for an absent association, one whose input held no value, and for a composition. A (many) association
// given an empty array returns non-zero data with no targets, and true. Each target key is listed once.
func (v ValidInstance) Edge(relationName string) (ValidEdgeData, bool) {
	if v.IsZero() {
		return ValidEdgeData{}, false
	}
	rel, ok := relationByEitherName(v.typ, relationName)
	if !ok {
		return ValidEdgeData{}, false
	}
	edge, ok := v.edges[rel.Name()]
	return edge, ok
}

// Provenance returns where the instance came from, zero when the input gave none.
func (v ValidInstance) Provenance() Provenance {
	if v.IsZero() {
		return Provenance{}
	}
	return v.provenance
}

// Edges yields each association's data by the association's declared name, in no set order.
func (v ValidInstance) Edges() iter.Seq2[string, ValidEdgeData] {
	// One return lets the compiler resolve the closure at the call, so a range over it keeps its variables
	// off the heap.
	var edges map[string]ValidEdgeData
	if !v.IsZero() {
		edges = v.edges
	}
	return maps.All(edges)
}

// Composed yields, in input order, the children composed under the relation named relationName, its DSL name
// or its field name.
func (v ValidInstance) Composed(relationName string) iter.Seq[ValidInstance] {
	// One closure and no other statement keeps Composed inlinable, so a range over it keeps its variables off
	// the heap.
	return func(yield func(ValidInstance) bool) {
		for _, child := range v.composedUnder(relationName) {
			if !yield(child) {
				return
			}
		}
	}
}

// composedUnder looks the name up in the schema, so a field name allocates nothing.
func (v ValidInstance) composedUnder(relationName string) []ValidInstance {
	if v.IsZero() {
		return nil
	}
	rel, ok := relationByEitherName(v.typ, relationName)
	if !ok {
		return nil
	}
	return v.composed[rel.Name()]
}

// ValidEdgeData holds one association's targets. Every method is safe on the zero one.
type ValidEdgeData struct{ *validEdgeDataState }

// IsZero reports whether the handle names no record.
func (e ValidEdgeData) IsZero() bool { return e.validEdgeDataState == nil }

type validEdgeDataState struct {
	targets []ValidEdgeTarget
}

// Targets yields the targets in input order.
func (e ValidEdgeData) Targets() iter.Seq[ValidEdgeTarget] {
	var targets []ValidEdgeTarget
	if !e.IsZero() {
		targets = e.targets
	}
	return slices.Values(targets)
}

// IsEmpty reports whether there are no targets.
func (e ValidEdgeData) IsEmpty() bool {
	return e.IsZero() || len(e.targets) == 0
}

// ValidEdgeTarget is one target of an association: its key and the edge's properties.
type ValidEdgeTarget struct {
	targetKey  immutable.Key
	properties immutable.Properties
}

// TargetKey returns the primary key of the instance the edge names.
func (t *ValidEdgeTarget) TargetKey() immutable.Key {
	return t.targetKey
}

// Properties returns the edge's properties.
func (t *ValidEdgeTarget) Properties() immutable.Properties {
	return t.properties
}

// Property returns the named edge property's value, and false when it is not set.
func (t *ValidEdgeTarget) Property(name string) (immutable.Value, bool) {
	return t.properties.Get(name)
}

// HasProperties reports whether the edge has any properties.
func (t *ValidEdgeTarget) HasProperties() bool {
	return t.properties.Len() > 0
}
