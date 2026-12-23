package schema

import (
	"fmt"
	"iter"
	"slices"

	"github.com/simon-lentz/yammm/location"
)

// TypeKind is the kind a type's declaration states. The zero TypeKind names no kind.
type TypeKind uint8

const (
	// TypeConcrete is a type declared with "type".
	TypeConcrete TypeKind = iota + 1
	// TypeAbstract is a type declared with "abstract type".
	TypeAbstract
	// TypePart is a type declared with "part type".
	TypePart
)

func (k TypeKind) String() string {
	switch k {
	case TypeConcrete:
		return "concrete"
	case TypeAbstract:
		return "abstract"
	case TypePart:
		return "part"
	default:
		return fmt.Sprintf("TypeKind(%d)", uint8(k))
	}
}

// CanExtend reports whether a type of kind k may extend a type of kind super: an abstract type, or one of
// k's own kind. A value that names no kind extends nothing.
func (k TypeKind) CanExtend(super TypeKind) bool {
	return k.isValid() && (super == TypeAbstract || super == k)
}

// CanHold reports whether a type of kind k may carry a relation of kind rel. A part type carries no
// association, and a value that names no kind carries nothing.
func (k TypeKind) CanHold(rel RelationKind) bool {
	switch rel {
	case RelationAssociation:
		return k == TypeConcrete || k == TypeAbstract
	case RelationComposition:
		return k.isValid()
	default:
		return false
	}
}

func (k TypeKind) isValid() bool { return k >= TypeConcrete && k <= TypePart }

// Type is a type definition in a schema. It is immutable.
type Type struct{ *typeState }

// IsZero reports whether the handle names no record.
func (t Type) IsZero() bool { return t.typeState == nil }

type typeState struct {
	name       string
	schemaName string
	sourceID   location.SourceID
	span       location.Span
	nameSpan   location.Span
	doc        string
	kind       TypeKind
	lostMember bool // the source body may lack a member its author wrote

	properties   []Property
	associations []Relation
	compositions []Relation
	invariants   []Invariant
	annotations  []Annotation // type-level, in source order

	// Computed at completion, in linearized order.
	allProperties   []Property
	primaryKeys     []Property
	allAssociations []Relation
	allCompositions []Relation
	allInvariants   []Invariant
	allAnnotations  []Annotation

	extendsClause []TypeRef // every reference the clause spells, in source order
	inherits      []TypeRef // the clause's first spelling of each supertype
	superTypes    []TypeID  // linearized ancestors
	subTypes      []TypeID  // subtypes the declaring schema holds

	propByName map[string]Property
	relByName  map[string]Relation // DSL name, "WORKS_AT"
	relByField map[string]Relation // field name, "works_at"

	// suppressedAnns records, per property name, the annotation names this type's inheritance dropped.
	// Subtypes read it to tell a deliberate drop from a plain absence.
	suppressedAnns map[string]map[string]bool

	sealed bool
}

func newType(id TypeID, span location.Span, doc string, kind TypeKind) Type {
	return Type{&typeState{
		name:       id.name,
		schemaName: id.schemaName,
		sourceID:   id.sourceID,
		span:       span,
		doc:        doc,
		kind:       kind,
		propByName: make(map[string]Property),
		relByName:  make(map[string]Relation),
		relByField: make(map[string]Relation),
	}}
}

func (t Type) Name() string {
	return t.name
}

func (t Type) ID() TypeID {
	return TypeID{sourceID: t.sourceID, schemaName: t.schemaName, name: t.name}
}

func (t Type) SourceID() location.SourceID {
	return t.sourceID
}

func (t Type) SchemaName() string {
	return t.schemaName
}

func (t Type) Span() location.Span {
	return t.span
}

// NameSpan returns the source location of the type name alone.
func (t Type) NameSpan() location.Span {
	return t.nameSpan
}

func (t Type) setNameSpan(span location.Span) {
	if t.sealed {
		panic("cannot modify sealed type")
	}
	t.nameSpan = span
}

func (t Type) Documentation() string {
	return t.doc
}

func (t Type) Kind() TypeKind {
	return t.kind
}

// Property returns the own or inherited property with the given name. The match is exact.
func (t Type) Property(name string) (Property, bool) {
	p, ok := t.propByName[name]
	return p, ok
}

// Properties returns an iterator over the properties declared in this type body.
func (t Type) Properties() iter.Seq[Property] {
	return slices.Values(t.properties)
}

// AllProperties returns an iterator over the own properties, then the inherited ones in linearized order.
func (t Type) AllProperties() iter.Seq[Property] {
	return slices.Values(t.allProperties)
}

// PrimaryKeys returns an iterator over primary key properties in key order: the type's own in declaration
// order, then inherited ones in linearization order.
func (t Type) PrimaryKeys() iter.Seq[Property] {
	return slices.Values(t.primaryKeys)
}

// primaryKeyCount returns the number of primary keys that key extraction accepted.
func (t Type) primaryKeyCount() int {
	return len(t.primaryKeys)
}

// hasRejectedPrimary reports whether the type has a primary property whose datatype no key can have. The
// key's shape is then not settled, so a rule that turns on a sole key defers.
func (t Type) hasRejectedPrimary() bool {
	declared := 0
	for _, p := range t.allProperties {
		if p.IsPrimaryKey() {
			declared++
		}
	}
	return declared > len(t.primaryKeys)
}

func (t Type) HasPrimaryKey() bool {
	return len(t.primaryKeys) > 0
}

// Relation returns the own or inherited relation with the given DSL name. The match is exact.
func (t Type) Relation(name string) (Relation, bool) {
	r, ok := t.relByName[name]
	return r, ok
}

// RelationByField returns the own or inherited relation whose [Relation.FieldName] is fieldName. The match is
// exact.
func (t Type) RelationByField(fieldName string) (Relation, bool) {
	r, ok := t.relByField[fieldName]
	return r, ok
}

// Associations returns an iterator over the associations declared in this type body.
func (t Type) Associations() iter.Seq[Relation] {
	return slices.Values(t.associations)
}

// AllAssociations returns an iterator over the own associations, then the inherited ones.
func (t Type) AllAssociations() iter.Seq[Relation] {
	return slices.Values(t.allAssociations)
}

// Compositions returns an iterator over the compositions declared in this type body.
func (t Type) Compositions() iter.Seq[Relation] {
	return slices.Values(t.compositions)
}

// AllCompositions returns an iterator over the own compositions, then the inherited ones.
func (t Type) AllCompositions() iter.Seq[Relation] {
	return slices.Values(t.allCompositions)
}

// Invariants returns an iterator over the invariants declared in this type body.
func (t Type) Invariants() iter.Seq[Invariant] {
	return slices.Values(t.invariants)
}

// AllInvariants returns an iterator over the own invariants, then the inherited ones.
func (t Type) AllInvariants() iter.Seq[Invariant] {
	return slices.Values(t.allInvariants)
}

// Annotations returns an iterator over the type-level (@@name) annotations declared in this type body.
func (t Type) Annotations() iter.Seq[Annotation] {
	return slices.Values(t.annotations)
}

// AllAnnotations returns an iterator over the own type-level annotations, then the inherited ones, less exact
// duplicates.
func (t Type) AllAnnotations() iter.Seq[Annotation] {
	return slices.Values(t.allAnnotations)
}

// ExtendsClause returns an iterator over the references the extends clause spells, in source order, so a
// supertype named twice appears twice.
func (t Type) ExtendsClause() iter.Seq[TypeRef] {
	return slices.Values(t.extendsClause)
}

// Inherits returns an iterator over the supertypes the extends clause names, each once, at its first
// spelling.
func (t Type) Inherits() iter.Seq[TypeRef] {
	return slices.Values(t.inherits)
}

// SuperTypes returns an iterator over the identities of the linearized ancestors, each once. They go from
// left to right, and each comes after its own ancestors.
func (t Type) SuperTypes() iter.Seq[TypeID] {
	return slices.Values(t.superTypes)
}

// SubTypes returns an iterator over the identities of the subtypes the declaring schema holds. A subtype
// declared in an importing schema does not appear, so a reader that needs every descendant walks
// [Schema.Closure].
func (t Type) SubTypes() iter.Seq[TypeID] {
	return slices.Values(t.subTypes)
}

func (t Type) seal() {
	if t.sealed {
		panic("type: sealed twice")
	}
	t.sealed = true
}

func (t Type) setProperties(properties []Property) {
	if t.sealed {
		panic("schema: cannot mutate sealed type")
	}
	t.properties = properties
	for _, p := range properties {
		t.propByName[p.name] = p
	}
}

func (t Type) setAssociations(associations []Relation) {
	if t.sealed {
		panic("schema: cannot mutate sealed type")
	}
	t.associations = associations
	for _, r := range associations {
		t.relByName[r.name] = r
		t.relByField[r.fieldName] = r
	}
}

func (t Type) setCompositions(compositions []Relation) {
	if t.sealed {
		panic("schema: cannot mutate sealed type")
	}
	t.compositions = compositions
	for _, r := range compositions {
		t.relByName[r.name] = r
		t.relByField[r.fieldName] = r
	}
}

func (t Type) setInvariants(invariants []Invariant) {
	if t.sealed {
		panic("schema: cannot mutate sealed type")
	}
	t.invariants = invariants
}

func (t Type) setAllInvariants(all []Invariant) {
	if t.sealed {
		panic("schema: cannot mutate sealed type")
	}
	t.allInvariants = all
}

func (t Type) setAnnotations(annotations []Annotation) {
	if t.sealed {
		panic("schema: cannot mutate sealed type")
	}
	t.annotations = annotations
}

func (t Type) setAllAnnotations(all []Annotation) {
	if t.sealed {
		panic("schema: cannot mutate sealed type")
	}
	t.allAnnotations = all
}

// firstSpellings returns the clause's first reference to each supertype, since one named twice is one edge.
func firstSpellings(clause []TypeRef) []TypeRef {
	first := make([]TypeRef, 0, len(clause))
	seen := make(map[[2]string]struct{}, len(clause))
	for _, ref := range clause {
		name := [2]string{ref.qualifier, ref.name}
		if _, held := seen[name]; !held {
			seen[name] = struct{}{}
			first = append(first, ref)
		}
	}
	return first
}

func (t Type) setInherits(clause []TypeRef) {
	if t.sealed {
		panic("schema: cannot mutate sealed type")
	}
	t.extendsClause = clause
	t.inherits = firstSpellings(clause)
}

func (t Type) setSuppressedAnnotations(m map[string]map[string]bool) {
	if t.sealed {
		panic("schema: cannot mutate sealed type")
	}
	t.suppressedAnns = m
}

func (t Type) suppressedAnnotations(prop string) map[string]bool {
	return t.suppressedAnns[prop]
}

func (t Type) setAllProperties(all []Property) {
	if t.sealed {
		panic("schema: cannot mutate sealed type")
	}
	t.allProperties = all
	for _, p := range all {
		t.propByName[p.name] = p
	}
}

func (t Type) setPrimaryKeys(pks []Property) {
	if t.sealed {
		panic("schema: cannot mutate sealed type")
	}
	t.primaryKeys = pks
}

func (t Type) setAllAssociations(all []Relation) {
	if t.sealed {
		panic("schema: cannot mutate sealed type")
	}
	t.allAssociations = all
	for _, r := range all {
		t.relByName[r.name] = r
		t.relByField[r.fieldName] = r
	}
}

func (t Type) setAllCompositions(all []Relation) {
	if t.sealed {
		panic("schema: cannot mutate sealed type")
	}
	t.allCompositions = all
	for _, r := range all {
		t.relByName[r.name] = r
		t.relByField[r.fieldName] = r
	}
}

func (t Type) setSuperTypes(supers []TypeID) {
	if t.sealed {
		panic("schema: cannot mutate sealed type")
	}
	t.superTypes = supers
}

func (t Type) setSubTypes(subs []TypeID) {
	if t.sealed {
		panic("schema: cannot mutate sealed type")
	}
	t.subTypes = subs
}
