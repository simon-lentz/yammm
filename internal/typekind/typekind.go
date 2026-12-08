// Package typekind holds the rules a type's kind sets on its supertypes and on
// its relations. The loader refuses what they refuse, and the language server
// offers only what they accept, so the editor and the load read one rule.
//
// A concrete type extends abstract and concrete types, a part type extends
// abstract and part types, and an abstract type extends abstract types alone.
// An association targets a concrete type and is carried by no part type. A
// composition targets a part type.
//
// # Dependencies
//
//	internal/typekind  ──imports──▶  (stdlib only)
//
// typekind imports nothing of this module, so schema can import it.
package typekind

// Kind is a type's kind. The zero Kind is no kind.
type Kind uint8

const (
	// Concrete is a type declared with "type".
	Concrete Kind = iota + 1
	// Abstract is a type declared with "abstract type".
	Abstract
	// Part is a type declared with "part type".
	Part
)

// Of returns the kind of a type that is abstract, a part, or neither.
func Of(abstract, part bool) Kind {
	switch {
	case abstract:
		return Abstract
	case part:
		return Part
	default:
		return Concrete
	}
}

// Relation is a relation's kind. The zero Relation is no kind.
type Relation uint8

const (
	// Association is a relation declared with "-->".
	Association Relation = iota + 1
	// Composition is a relation declared with "*->".
	Composition
)

// Extends reports whether a type of kind sub may extend a type of kind super:
// a supertype is abstract, or of the subtype's own kind.
func Extends(sub, super Kind) bool {
	return super == Abstract || super == sub
}

// Targets reports whether a relation of kind rel may target a type of kind
// target.
func Targets(rel Relation, target Kind) bool {
	switch rel {
	case Association:
		return target == Concrete
	case Composition:
		return target == Part
	default:
		return false
	}
}

// Holds reports whether a type of kind holder may carry a relation of kind rel.
func Holds(holder Kind, rel Relation) bool {
	return rel != Association || holder != Part
}
