package annotation_test

import (
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/internal/annotation"
)

// TestPlacement_TheZeroValueNamesNoPlacement holds the zero placement apart
// from both real ones: a spec or a completion context built without a
// placement renders as unknown and matches no catalogued annotation.
func TestPlacement_TheZeroValueNamesNoPlacement(t *testing.T) {
	t.Parallel()

	var zero annotation.Placement
	if got := zero.String(); got != "@?" {
		t.Errorf("Placement(0).String() = %q, want @?", got)
	}
	for spec := range annotation.All() {
		if spec.Placement == zero {
			t.Errorf("the catalogued annotation %s holds the zero placement", spec.Name)
		}
	}
}

func TestAll_OrdersByPlacementThenName(t *testing.T) {
	t.Parallel()

	var got []string
	for s := range annotation.All() {
		got = append(got, s.Placement.String()+s.Name)
	}
	want := []string{"@fulltext", "@index", "@vector", "@writeOnce", "@@fulltext", "@@index"}
	if !slices.Equal(got, want) {
		t.Errorf("All() = %v, want %v", got, want)
	}
}

func TestLookup_FindsAnAnnotationOnlyAtItsPlacement(t *testing.T) {
	t.Parallel()

	if s, ok := annotation.Lookup(annotation.Property, "vector"); !ok || s.ArgHint != "cosine | euclidean" {
		t.Errorf("Lookup(Property, vector) = %+v, %v; want its keyword hint", s, ok)
	}
	if _, ok := annotation.Lookup(annotation.Type, "vector"); ok {
		t.Error("Lookup(Type, vector) found an annotation; @@vector is not one")
	}
	if _, ok := annotation.Lookup(0, "index"); ok {
		t.Error("Lookup(0, index) found an annotation; the zero placement names none")
	}
}

func TestVectorSimilarity_YieldsTheKeywordsInCanonicalOrder(t *testing.T) {
	t.Parallel()

	if got, want := slices.Collect(annotation.VectorSimilarity()), []string{"cosine", "euclidean"}; !slices.Equal(got, want) {
		t.Errorf("VectorSimilarity() = %v, want %v", got, want)
	}
	if annotation.IsVectorSimilarity("dot") || !annotation.IsVectorSimilarity("cosine") {
		t.Error("IsVectorSimilarity disagrees with the keywords VectorSimilarity yields")
	}
}

// Completion ranges over the catalogue on every request, so a walk of it
// allocates nothing.
func TestAll_ARangeAllocatesNothing(t *testing.T) {
	var n int
	allocs := testing.AllocsPerRun(100, func() {
		for s := range annotation.All() {
			n += len(s.Name)
		}
		for kw := range annotation.VectorSimilarity() {
			n += len(kw)
		}
	})
	if allocs != 0 {
		t.Errorf("ranging over All and VectorSimilarity allocated %v times, want 0", allocs)
	}
	if n == 0 {
		t.Error("the ranges yielded nothing")
	}
}

// TestAll_HoldsEachAnnotationInFull pins every entry's description and
// argument hint, which hover and completion show, and that no entry is held
// twice.
func TestAll_HoldsEachAnnotationInFull(t *testing.T) {
	t.Parallel()

	want := []annotation.Spec{
		{Key: annotation.Key{Placement: annotation.Property, Name: "fulltext"}, Doc: "Single-property fulltext index on a text property (String, Pattern, or Enum).", ArgHint: ""},
		{Key: annotation.Key{Placement: annotation.Property, Name: "index"}, Doc: "Single-property range index on a scalar property.", ArgHint: ""},
		{Key: annotation.Key{Placement: annotation.Property, Name: "vector"}, Doc: "Approximate-nearest-neighbour vector index on a Vector property.", ArgHint: "cosine | euclidean"},
		{Key: annotation.Key{Placement: annotation.Property, Name: "writeOnce"}, Doc: "Marks a property immutable after node creation (set on create only).", ArgHint: ""},
		{Key: annotation.Key{Placement: annotation.Type, Name: "fulltext"}, Doc: "Fulltext index over one or more text properties, scored across fields.", ArgHint: "property, …"},
		{Key: annotation.Key{Placement: annotation.Type, Name: "index"}, Doc: "Composite range index over ordered scalar properties.", ArgHint: "property, …"},
	}
	if got := slices.Collect(annotation.All()); !slices.Equal(got, want) {
		t.Errorf("All() = %+v\nwant %+v", got, want)
	}
	for _, s := range want {
		if got, ok := annotation.Lookup(s.Placement, s.Name); !ok || got != s {
			t.Errorf("Lookup(%s%s) = %+v, %v; want %+v", s.Placement, s.Name, got, ok, s)
		}
	}
}

func TestPlacement_WordNamesThePlacement(t *testing.T) {
	t.Parallel()

	if got := annotation.Property.Word(); got != "property" {
		t.Errorf("Property.Word() = %q, want property", got)
	}
	if got := annotation.Type.Word(); got != "type" {
		t.Errorf("Type.Word() = %q, want type", got)
	}
}
