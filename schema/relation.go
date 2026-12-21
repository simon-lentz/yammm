package schema

import (
	"fmt"
	"iter"
	"slices"

	"github.com/simon-lentz/yammm/location"
)

// RelationKind identifies the kind of relationship. The zero RelationKind names no kind.
type RelationKind uint8

const (
	// RelationAssociation is a reference between types, which may have edge properties.
	RelationAssociation RelationKind = iota + 1
	// RelationComposition is a composition (part-of) relationship, which has no edge properties.
	RelationComposition
)

func (k RelationKind) String() string {
	switch k {
	case RelationAssociation:
		return "association"
	case RelationComposition:
		return "composition"
	default:
		return fmt.Sprintf("RelationKind(%d)", uint8(k))
	}
}

// CanTarget reports whether a relation of kind k may target a type of kind target: an association targets a
// concrete type, and a composition a part type.
func (k RelationKind) CanTarget(target TypeKind) bool {
	switch k {
	case RelationAssociation:
		return target == TypeConcrete
	case RelationComposition:
		return target == TypePart
	default:
		return false
	}
}

// Relation is an association or a composition. It is immutable.
type Relation struct{ *relationState }

// IsZero reports whether the handle names no record.
func (r Relation) IsZero() bool { return r.relationState == nil }

type relationState struct {
	kind       RelationKind
	name       string
	fieldName  string // lower-case name
	target     TypeRef
	targetID   TypeID
	span       location.Span
	doc        string
	optional   bool
	many       bool
	owner      TypeID     // declaring type
	properties []Property // associations only
	sealed     bool
}

func newRelation(
	kind RelationKind,
	name string,
	fieldName string,
	target TypeRef,
	targetID TypeID,
	span location.Span,
	doc string,
	optional, many bool,
	owner TypeID,
	properties []Property,
) Relation {
	return Relation{&relationState{
		kind:       kind,
		name:       name,
		fieldName:  fieldName,
		target:     target,
		targetID:   targetID,
		span:       span,
		doc:        doc,
		optional:   optional,
		many:       many,
		owner:      owner,
		properties: properties,
	}}
}

func (r Relation) Kind() RelationKind {
	return r.kind
}

// Name returns the DSL name of the relation, such as "WORKS_AT".
func (r Relation) Name() string {
	return r.name
}

// FieldName returns the field name instance data uses: the relation name in lower case, such as "works_at".
func (r Relation) FieldName() string {
	return r.fieldName
}

// Target returns the target as the schema source writes it.
func (r Relation) Target() TypeRef {
	return r.target
}

// TargetID returns the target type's resolved identity. It is never zero in a loaded schema.
func (r Relation) TargetID() TypeID {
	return r.targetID
}

func (r Relation) setTargetID(id TypeID) {
	if r.sealed {
		panic("relation: cannot mutate sealed relation")
	}
	r.targetID = id
}

func (r Relation) seal() {
	if r.sealed {
		panic("relation: sealed twice")
	}
	r.sealed = true
}

func (r Relation) Span() location.Span {
	return r.span
}

func (r Relation) Documentation() string {
	return r.doc
}

func (r Relation) IsOptional() bool {
	return r.optional
}

func (r Relation) IsMany() bool {
	return r.many
}

// OwnerID returns the declaring type's identity, which for an inherited relation is the ancestor's.
func (r Relation) OwnerID() TypeID {
	return r.owner
}

// Properties returns an iterator over edge properties. It is empty for a composition.
func (r Relation) Properties() iter.Seq[Property] {
	return slices.Values(r.properties)
}

// Property returns the edge property with the given name, if it exists.
func (r Relation) Property(name string) (Property, bool) {
	for _, p := range r.properties {
		if p.name == name {
			return p, true
		}
	}
	return Property{}, false
}

func (r Relation) IsAssociation() bool {
	return r.kind == RelationAssociation
}

func (r Relation) IsComposition() bool {
	return r.kind == RelationComposition
}

func (r Relation) HasProperties() bool {
	return len(r.properties) > 0
}

// equal reports whether two relations of one kind are one definition, whatever their spans and docs. A
// relation whose target never resolved is equal to nothing, itself included.
func (r Relation) equal(other Relation) bool {
	if r.name != other.name {
		return false
	}
	if r.targetID.IsZero() || other.targetID.IsZero() || r.targetID != other.targetID {
		return false
	}
	if r.optional != other.optional || r.many != other.many {
		return false
	}
	if len(r.properties) != len(other.properties) {
		return false
	}
	ownProps := make(map[string]Property, len(r.properties))
	for _, p := range r.properties {
		ownProps[p.Name()] = p
	}
	for _, op := range other.properties {
		p, ok := ownProps[op.Name()]
		if !ok || !p.equal(op) {
			return false
		}
	}
	return true
}
