package schema_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/schema"
)

func TestTypeID_NamesATypeAcrossLoads(t *testing.T) {
	t.Parallel()
	first, second := loadModel(t), loadModel(t)
	order, again := schemaType(t, first, "Order"), schemaType(t, second, "Order")
	assert.True(t, order != again, "each load gives its own handle") //nolint:testifylint // != on a record handle compares identity; assert.NotEqual compares content
	assert.Equal(t, order.ID(), again.ID())
	assert.NotEqual(t, order.ID(), schemaType(t, first, "Person").ID())

	const other = "schema \"s\"\ntype Order {\n\tid String primary\n}\n"
	assert.NotEqual(t, order.ID(), schemaType(t, loadOK(t, other), "Order").ID(), "one name in two schemas")
}

func TestTypeID_String(t *testing.T) {
	t.Parallel()
	s := loadModel(t)
	id := schemaType(t, s, "Order").ID()
	assert.False(t, id.IsZero())
	assert.Equal(t, s.SourceID().String()+":Order", id.String())
	assert.True(t, schema.TypeID{}.IsZero())
	assert.Empty(t, schema.TypeID{}.String())
}
