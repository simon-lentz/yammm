package schema_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// reference is what a [schema.TypeRef] and a [schema.DataTypeRef] each answer.
type reference interface {
	fmt.Stringer
	Qualifier() string
	Name() string
	Span() location.Span
	IsZero() bool
}

func TestReference_KeepsWhatTheSourceWrites(t *testing.T) {
	t.Parallel()
	s := loadModel(t)
	order := schemaType(t, s, "Order")
	supers := make(map[string]schema.TypeRef)
	for ref := range order.Inherits() {
		supers[ref.Name()] = ref
	}
	placedBy, _ := order.Relation("PLACED_BY")
	parts, _ := order.Relation("HAS_2_PARTS")
	for written, ref := range map[string]reference{
		"Named":         supers["Named"],
		"parts.Tracked": supers["Tracked"],
		"Person":        placedBy.Target(),
		"parts.Part":    parts.Target(),
		"Code":          typeProperty(t, order, "number").DataTypeRef(),
		"parts.Money":   typeProperty(t, order, "price").DataTypeRef(),
	} {
		assert.False(t, ref.IsZero(), written)
		assert.Equal(t, written, ref.String())
		assert.Equal(t, written, modelText(t, s, ref.Span()))
		if ref.Qualifier() == "" {
			assert.Equal(t, written, ref.Name())
		} else {
			assert.Equal(t, written, "parts."+ref.Name())
			assert.Equal(t, "parts", ref.Qualifier())
		}
	}
	assert.Equal(t, "parts.Money", typeProperty(t, order, "prices").DataTypeRef().String(), "the reference inside a List")
	assert.True(t, typeProperty(t, order, "total").DataTypeRef().IsZero())
	assert.True(t, schema.TypeRef{}.IsZero())
}
