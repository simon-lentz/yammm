package schema_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/schema"
)

func TestAnnotationPlacement_String(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "@", schema.PlacementProperty.String())
	assert.Equal(t, "@@", schema.PlacementType.String())
	assert.Equal(t, "AnnotationPlacement(0)", schema.AnnotationPlacement(0).String())
}

type builtinRow struct {
	placement schema.AnnotationPlacement
	name      string
	doc       string
	argKind   schema.AnnotationArgKind
	keywords  []string
}

func rowOf(b schema.BuiltinAnnotation) builtinRow {
	return builtinRow{b.Placement(), b.Name(), b.Documentation(), b.ArgKind(), b.Keywords()}
}

// Hover and completion show every description and argument, in this order.
func TestBuiltinAnnotations_HoldsEachAnnotationInFull(t *testing.T) {
	t.Parallel()
	want := []builtinRow{
		{schema.PlacementProperty, "fulltext", "Single-property fulltext index on a text property (String, Pattern, or Enum).", 0, nil},
		{schema.PlacementProperty, "index", "Single-property range index on a scalar property.", 0, nil},
		{schema.PlacementProperty, "vector", "Approximate-nearest-neighbour vector index on a Vector property.", schema.ArgKeyword, []string{"cosine", "euclidean"}},
		{schema.PlacementProperty, "writeOnce", "Marks a property immutable after node creation (set on create only).", 0, nil},
		{schema.PlacementType, "fulltext", "Fulltext index over one or more text properties, scored across fields.", schema.ArgPropertyRef, nil},
		{schema.PlacementType, "index", "Composite range index over ordered scalar properties.", schema.ArgPropertyRef, nil},
	}
	var got []builtinRow
	for b := range schema.BuiltinAnnotations() {
		got = append(got, rowOf(b))
	}
	assert.Equal(t, want, got)
	for _, w := range want {
		b, ok := schema.LookupBuiltinAnnotation(w.placement, w.name)
		assert.True(t, ok, "%s%s", w.placement, w.name)
		assert.Equal(t, w, rowOf(b))
	}
}

func TestLookupBuiltinAnnotation_FindsAnAnnotationOnlyAtItsPlacement(t *testing.T) {
	t.Parallel()
	none, ok := schema.LookupBuiltinAnnotation(schema.PlacementType, "vector")
	assert.False(t, ok, "@@vector is no annotation")
	assert.True(t, none.IsZero())
	_, ok = schema.LookupBuiltinAnnotation(0, "index")
	assert.False(t, ok, "the zero placement names none")
}

func TestBuiltinAnnotation_KeywordsAreACopy(t *testing.T) {
	t.Parallel()
	vector, ok := schema.LookupBuiltinAnnotation(schema.PlacementProperty, "vector")
	require.True(t, ok)
	require.False(t, vector.IsZero())
	vector.Keywords()[0] = "changed"
	assert.Equal(t, []string{"cosine", "euclidean"}, vector.Keywords())
	again, _ := schema.LookupBuiltinAnnotation(schema.PlacementProperty, "vector")
	if vector != again {
		t.Error("two lookups name two records")
	}
}
