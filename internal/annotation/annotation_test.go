package annotation_test

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/annotation"
)

func TestPlacement_NamesItsSigilAndWord(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "@", annotation.Property.String())
	assert.Equal(t, "@@", annotation.Type.String())
	assert.Equal(t, "@?", annotation.Placement(0).String())
	assert.Equal(t, "property", annotation.Property.Word())
	assert.Equal(t, "type", annotation.Type.Word())
}

// Hover and completion show every description and argument hint, in this order.
func TestAll_HoldsEachAnnotationInFull(t *testing.T) {
	t.Parallel()
	want := []annotation.Spec{
		{Placement: annotation.Property, Name: "fulltext", Doc: "Single-property fulltext index on a text property (String, Pattern, or Enum).", ArgHint: ""},
		{Placement: annotation.Property, Name: "index", Doc: "Single-property range index on a scalar property.", ArgHint: ""},
		{Placement: annotation.Property, Name: "vector", Doc: "Approximate-nearest-neighbour vector index on a Vector property.", ArgHint: "cosine | euclidean"},
		{Placement: annotation.Property, Name: "writeOnce", Doc: "Marks a property immutable after node creation (set on create only).", ArgHint: ""},
		{Placement: annotation.Type, Name: "fulltext", Doc: "Fulltext index over one or more text properties, scored across fields.", ArgHint: "property, …"},
		{Placement: annotation.Type, Name: "index", Doc: "Composite range index over ordered scalar properties.", ArgHint: "property, …"},
	}
	assert.Equal(t, want, slices.Collect(annotation.All()))
	for _, s := range want {
		got, ok := annotation.Lookup(s.Placement, s.Name)
		assert.True(t, ok, "%s%s", s.Placement, s.Name)
		assert.Equal(t, s, got)
	}
}

func TestLookup_FindsAnAnnotationOnlyAtItsPlacement(t *testing.T) {
	t.Parallel()
	_, ok := annotation.Lookup(annotation.Type, "vector")
	assert.False(t, ok, "@@vector is no annotation")
	_, ok = annotation.Lookup(0, "index")
	assert.False(t, ok, "the zero placement names none")
}

func TestVectorSimilarity_YieldsTheKeywordsInCanonicalOrder(t *testing.T) {
	t.Parallel()
	assert.Equal(t, []string{"cosine", "euclidean"}, slices.Collect(annotation.VectorSimilarity()))
	assert.True(t, annotation.IsVectorSimilarity("cosine"))
	assert.False(t, annotation.IsVectorSimilarity("dot"))
}

// Completion ranges over the catalogue on every request.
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
	assert.Zero(t, allocs)
	assert.Positive(t, n, "the ranges yielded nothing")
}
