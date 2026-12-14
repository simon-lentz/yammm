package graph

import (
	"github.com/simon-lentz/yammm/immutable"
)

// Edge is a resolved association between two instances. [Snapshot.Edges] and [Snapshot.EdgesFrom] yield them.
type Edge struct{ *edgeState }

// IsZero reports whether the handle names no record.
func (e Edge) IsZero() bool { return e.edgeState == nil }

// edgeState is the record an [Edge] names.
type edgeState struct {
	relation string

	source Instance

	target Instance

	properties immutable.Properties
}

// Relation returns the relation's name as the schema declares it, such as "OWNER".
func (e Edge) Relation() string {
	if e.IsZero() {
		return ""
	}
	return e.relation
}

// Source returns the instance that declares the association.
func (e Edge) Source() Instance {
	if e.IsZero() {
		return Instance{}
	}
	return e.source
}

// Target returns the instance the association names.
func (e Edge) Target() Instance {
	if e.IsZero() {
		return Instance{}
	}
	return e.target
}

// Property returns the value of the named edge property, and false when the edge holds none.
func (e Edge) Property(name string) (immutable.Value, bool) {
	if e.IsZero() {
		return immutable.Value{}, false
	}
	return e.properties.Get(name)
}

// Properties returns the edge's property values. [immutable.Properties.Clone] answers nil when there are
// none.
func (e Edge) Properties() immutable.Properties {
	if e.IsZero() {
		return immutable.Properties{}
	}
	return e.properties
}

// HasProperties reports whether the edge holds a property.
func (e Edge) HasProperties() bool {
	if e.IsZero() {
		return false
	}
	return e.properties.Len() > 0
}

func newEdge(relation string, source, target Instance, properties immutable.Properties) Edge {
	return Edge{&edgeState{
		relation:   relation,
		source:     source,
		target:     target,
		properties: properties,
	}}
}
