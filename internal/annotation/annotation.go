// Package annotation is the catalogue of yammm's built-in annotations: each
// annotation's placement and name, its description and argument hint, and the
// similarity keywords @vector accepts.
//
// The schema package holds one validator for each entry, keyed by its [Key],
// and its tests hold the two key sets equal. The language server's hover and
// completion read the catalogue, so the editor offers only a name the loader
// accepts at that placement, and a keyword the loader accepts in @vector.
package annotation

import (
	"cmp"
	"iter"
	"slices"
	"strings"
)

// Placement identifies where an annotation may appear. The zero value names no
// placement.
type Placement uint8

const (
	// Property is a property-trailing @name annotation.
	Property Placement = iota + 1
	// Type is a type-body @@name member.
	Type
)

// String returns the annotation sigil for the placement: "@", "@@", or "@?"
// for a value that names no placement.
func (p Placement) String() string {
	//exhaustive:enforce
	switch p {
	case Property:
		return "@"
	case Type:
		return "@@"
	default:
		return "@?"
	}
}

// Word returns the word a diagnostic uses for the placement: "type" or
// "property".
func (p Placement) Word() string {
	if p == Type {
		return "type"
	}
	return "property"
}

// Key names one annotation: @index on a property and @@index on a type are two.
type Key struct {
	Placement Placement
	Name      string
}

// Spec describes one built-in annotation.
type Spec struct {
	Key
	// Doc is a one-line description for hover and completion.
	Doc string
	// ArgHint describes the arguments, such as "property, …", or is "" for an
	// annotation that takes none.
	ArgHint string
}

var vectorSimilarity = []string{"cosine", "euclidean"}

// specs holds every annotation, ordered by placement and then by name, so [All]
// yields them in that order without sorting on each call.
var specs = func() []Spec {
	s := []Spec{
		{Key{Property, "index"}, "Single-property range index on a scalar property.", ""},
		{Key{Type, "index"}, "Composite range index over ordered scalar properties.", "property, …"},
		{Key{Property, "vector"}, "Approximate-nearest-neighbour vector index on a Vector property.", strings.Join(vectorSimilarity, " | ")},
		{Key{Property, "fulltext"}, "Single-property fulltext index on a text property (String, Pattern, or Enum).", ""},
		{Key{Type, "fulltext"}, "Fulltext index over one or more text properties, scored across fields.", "property, …"},
		{Key{Property, "writeOnce"}, "Marks a property immutable after node creation (set on create only).", ""},
	}
	slices.SortFunc(s, func(a, b Spec) int {
		return cmp.Or(cmp.Compare(a.Placement, b.Placement), strings.Compare(a.Name, b.Name))
	})
	return s
}()

// catalogue is keyed by each Spec's own Key, so an entry cannot disagree with
// the key a lookup finds it under. A key held twice would make [All] yield one
// annotation twice, so it panics at initialisation.
var catalogue = func() map[Key]Spec {
	m := make(map[Key]Spec, len(specs))
	for _, s := range specs {
		if _, dup := m[s.Key]; dup {
			panic("annotation: " + s.Placement.String() + s.Name + " is catalogued twice")
		}
		m[s.Key] = s
	}
	return m
}()

// Lookup returns the annotation named name at placement p, and false when the
// catalogue holds none.
func Lookup(p Placement, name string) (Spec, bool) {
	s, ok := catalogue[Key{p, name}]
	return s, ok
}

// All yields every annotation, ordered by placement and then by name.
func All() iter.Seq[Spec] {
	return slices.Values(specs)
}

// VectorSimilarity yields the similarity keywords @vector accepts, in
// canonical order.
func VectorSimilarity() iter.Seq[string] {
	return slices.Values(vectorSimilarity)
}

// IsVectorSimilarity reports whether s is a similarity keyword @vector accepts.
func IsVectorSimilarity(s string) bool {
	return slices.Contains(vectorSimilarity, s)
}
