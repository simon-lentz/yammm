package schema

import (
	"fmt"
	"iter"
	"slices"

	"github.com/simon-lentz/yammm/location"
)

// DeclaringScopeKind identifies where a property was declared. The zero
// DeclaringScopeKind names no scope.
type DeclaringScopeKind uint8

const (
	// ScopeType indicates the property was declared in a type body.
	ScopeType DeclaringScopeKind = iota + 1
	// ScopeRelation indicates the property was declared on a relation edge.
	ScopeRelation
)

func (k DeclaringScopeKind) String() string {
	switch k {
	case ScopeType:
		return "type"
	case ScopeRelation:
		return "relation"
	default:
		return fmt.Sprintf("DeclaringScopeKind(%d)", uint8(k))
	}
}

// DeclaringScope identifies where a property was declared. For an inherited property it identifies the
// original declaring ancestor.
type DeclaringScope struct {
	kind    DeclaringScopeKind
	typeID  TypeID // for ScopeType
	relName string // for ScopeRelation
}

func typeScope(id TypeID) DeclaringScope {
	return DeclaringScope{kind: ScopeType, typeID: id}
}

func relationScope(relationName string) DeclaringScope {
	return DeclaringScope{kind: ScopeRelation, relName: relationName}
}

func (s DeclaringScope) Kind() DeclaringScopeKind {
	return s.kind
}

// TypeID returns the declaring type's identity for ScopeType, and the zero TypeID for ScopeRelation.
func (s DeclaringScope) TypeID() TypeID {
	return s.typeID
}

// RelationName returns the relation name for ScopeRelation, and "" for ScopeType.
func (s DeclaringScope) RelationName() string {
	return s.relName
}

// String returns the declaring type's identity as [TypeID.String] writes it, the relation name for
// ScopeRelation, and "unknown" for the zero DeclaringScope.
func (s DeclaringScope) String() string {
	switch s.kind {
	case ScopeType:
		return s.typeID.String()
	case ScopeRelation:
		return s.relName
	default:
		return "unknown"
	}
}

// Property is a property of a type or of a relation. It is immutable.
type Property struct{ *propertyState }

// IsZero reports whether the handle names no record.
func (p Property) IsZero() bool { return p.propertyState == nil }

type propertyState struct {
	name         string
	span         location.Span
	doc          string
	constraint   Constraint
	dataTypeRef  DataTypeRef
	optional     bool
	isPrimaryKey bool
	scope        DeclaringScope
	annotations  []Annotation // in source order

	// origin is the declared Property this one was synthesized from, and is zero on a declared property.
	origin Property
}

func newProperty(
	name string,
	span location.Span,
	doc string,
	constraint Constraint,
	dataTypeRef DataTypeRef,
	optional bool,
	isPrimaryKey bool,
	scope DeclaringScope,
	annotations []Annotation,
) Property {
	return Property{&propertyState{
		name:         name,
		span:         span,
		doc:          doc,
		constraint:   constraint,
		dataTypeRef:  dataTypeRef,
		optional:     optional,
		isPrimaryKey: isPrimaryKey,
		scope:        scope,
		annotations:  annotations,
	}}
}

func (p Property) Name() string {
	return p.name
}

func (p Property) Span() location.Span {
	return p.span
}

func (p Property) Documentation() string {
	return p.doc
}

func (p Property) Constraint() Constraint {
	return p.constraint
}

// DataTypeRef returns the reference to the DataType that the property's type names, alone or inside a List at
// any depth, and the zero DataTypeRef when it names none.
func (p Property) DataTypeRef() DataTypeRef {
	return p.dataTypeRef
}

func (p Property) setConstraint(c Constraint) {
	p.constraint = c
}

func (p Property) IsOptional() bool {
	return p.optional
}

func (p Property) IsRequired() bool {
	return !p.optional
}

func (p Property) IsPrimaryKey() bool {
	return p.isPrimaryKey
}

func (p Property) DeclaringScope() DeclaringScope {
	return p.scope
}

// Annotations returns an iterator over this property's annotations, each name at most once. The order is
// source order on a declared property, and the reading type's own extends-clause order on a merged view
// ([Type.AllProperties]).
func (p Property) Annotations() iter.Seq[Annotation] {
	return slices.Values(p.annotations)
}

func (p Property) Annotation(name string) (Annotation, bool) {
	for _, a := range p.annotations {
		if a.name == name {
			return a, true
		}
	}
	return Annotation{}, false
}

// Origin returns the property as declared: p itself, or the declaring ancestor's property for a copy that a
// merged view ([Type.AllProperties]) holds. Use it as the key of any map built from declared properties and
// read back while iterating a merged view. The copy differs from its origin in its annotations alone.
func (p Property) Origin() Property {
	if !p.origin.IsZero() {
		return p.origin
	}
	return p
}

// cloneWithAnnotations returns a copy of p that carries anns, since the ancestor's Property is shared. A copy
// of a copy still points at the declared property.
func (p Property) cloneWithAnnotations(anns []Annotation) Property {
	clone := *p.propertyState
	clone.annotations = anns
	clone.origin = p.Origin()
	return Property{&clone}
}

// canNarrowFrom reports whether p, a child's declaration, is a valid narrowing of parent, by SPEC's property
// narrowing rules. Two zero properties narrow each other.
func (p Property) canNarrowFrom(parent Property) bool {
	if p.IsZero() || parent.IsZero() {
		return p == parent
	}
	if p.name != parent.name {
		return false
	}
	if p.isPrimaryKey != parent.isPrimaryKey {
		return false
	}
	if !parent.optional && p.optional {
		return false
	}
	if p.constraint == nil && parent.constraint == nil {
		return true
	}
	if p.constraint == nil || parent.constraint == nil {
		return false
	}
	return parent.constraint.narrowsTo(p.constraint)
}

// equal compares name, optionality, primary-key status and constraint. Scope and annotations are excluded, so
// two ancestors' identical declarations merge and a re-declaration that drops an annotation is no conflict.
func (p Property) equal(other Property) bool {
	if p.IsZero() || other.IsZero() {
		return p == other
	}
	if p.name != other.name {
		return false
	}
	if p.optional != other.optional {
		return false
	}
	if p.isPrimaryKey != other.isPrimaryKey {
		return false
	}
	if p.constraint == nil {
		return other.constraint == nil
	}
	return p.constraint.equal(other.constraint)
}
