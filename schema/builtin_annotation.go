package schema

import (
	"cmp"
	"fmt"
	"iter"
	"slices"
	"strings"
)

// AnnotationPlacement is where an annotation stands: after a property, written @name, or in a type body,
// written @@name. The zero value names no placement.
type AnnotationPlacement uint8

const (
	// PlacementProperty is a property-trailing @name annotation.
	PlacementProperty AnnotationPlacement = iota + 1
	// PlacementType is a type-body @@name member.
	PlacementType
)

// String returns the placement's sigil, "@" or "@@".
func (p AnnotationPlacement) String() string {
	//exhaustive:enforce
	switch p {
	case PlacementProperty:
		return "@"
	case PlacementType:
		return "@@"
	default:
		return fmt.Sprintf("AnnotationPlacement(%d)", uint8(p))
	}
}

// placementWord is the word a diagnostic uses for p.
func placementWord(p AnnotationPlacement) string {
	if p == PlacementType {
		return "type"
	}
	return "property"
}

// BuiltinAnnotation is one of the annotations a load accepts: a name at a placement. @index on a property and
// @@index on a type are two.
type BuiltinAnnotation struct{ *builtinAnnotation }

// IsZero reports whether the handle names no record.
func (b BuiltinAnnotation) IsZero() bool { return b.builtinAnnotation == nil }

type builtinAnnotation struct {
	placement AnnotationPlacement
	name      string
	doc       string
	argKind   AnnotationArgKind
	keywords  []string
	validate  func(c *completer, t Type, prop Property, a Annotation)
}

func (b BuiltinAnnotation) Placement() AnnotationPlacement { return b.placement }

func (b BuiltinAnnotation) Name() string { return b.name }

func (b BuiltinAnnotation) Documentation() string { return b.doc }

// ArgKind returns the kind of every argument the annotation takes, or zero when it takes none.
func (b BuiltinAnnotation) ArgKind() AnnotationArgKind { return b.argKind }

// Keywords returns the keywords an [ArgKeyword] argument may be, in canonical order.
func (b BuiltinAnnotation) Keywords() []string { return slices.Clone(b.keywords) }

var vectorSimilarity = []string{"cosine", "euclidean"}

// builtinAnnotations is ordered by placement and then by name, as [BuiltinAnnotations] yields it.
var builtinAnnotations = func() []BuiltinAnnotation {
	s := []BuiltinAnnotation{
		{&builtinAnnotation{PlacementProperty, "index", "Single-property range index on a scalar property.", 0, nil, validateIndexProperty}},
		{&builtinAnnotation{PlacementType, "index", "Composite range index over ordered scalar properties.", ArgPropertyRef, nil, validateIndexType}},
		{&builtinAnnotation{PlacementProperty, "vector", "Approximate-nearest-neighbour vector index on a Vector property.", ArgKeyword, vectorSimilarity, validateVectorProperty}},
		{&builtinAnnotation{PlacementProperty, "fulltext", "Single-property fulltext index on a text property (String, Pattern, or Enum).", 0, nil, validateFulltextProperty}},
		{&builtinAnnotation{PlacementType, "fulltext", "Fulltext index over one or more text properties, scored across fields.", ArgPropertyRef, nil, validateFulltextType}},
		{&builtinAnnotation{PlacementProperty, "writeOnce", "Marks a property immutable after node creation (set on create only).", 0, nil, validateWriteOnceProperty}},
	}
	slices.SortFunc(s, func(a, b BuiltinAnnotation) int {
		return cmp.Or(cmp.Compare(a.placement, b.placement), strings.Compare(a.name, b.name))
	})
	return s
}()

type builtinKey struct {
	placement AnnotationPlacement
	name      string
}

var builtinByKey = func() map[builtinKey]int {
	m := make(map[builtinKey]int, len(builtinAnnotations))
	for i, b := range builtinAnnotations {
		m[builtinKey{b.placement, b.name}] = i
	}
	return m
}()

// BuiltinAnnotations returns an iterator over every annotation a load accepts, ordered by placement and then
// by name.
func BuiltinAnnotations() iter.Seq[BuiltinAnnotation] {
	return slices.Values(builtinAnnotations)
}

// LookupBuiltinAnnotation returns the annotation named name at placement p. The match is exact.
func LookupBuiltinAnnotation(p AnnotationPlacement, name string) (BuiltinAnnotation, bool) {
	i, ok := builtinByKey[builtinKey{p, name}]
	if !ok {
		return BuiltinAnnotation{}, false
	}
	return builtinAnnotations[i], true
}
