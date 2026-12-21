package schema_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
	assert.Equal(t, "orders#Order", id.String())
	assert.True(t, schema.TypeID{}.IsZero())
	assert.Empty(t, schema.TypeID{}.String())
}

// The entry file's path sorts after the library's while its schema name sorts before it, so neither a path
// order nor a type-name order passes.
func TestTypeID_CompareOrdersBySchemaNameThenTypeName(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"z/main.yammm":   []byte("schema \"app\"\n\nimport \"lib/item\" as x\n\ntype Item {\n\tid String primary\n}\n\ntype Zed {\n\tid String primary\n}\n"),
		"lib/item.yammm": []byte("schema \"lib\"\n\ntype Item {\n\tid String primary\n}\n"),
	}, "z/main.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("/project"))
	require.NoError(t, err)
	id := func(name string) schema.TypeID {
		typ, ok := s.ResolveTypeName(name)
		require.True(t, ok, "the entry schema resolves no %s", name)
		return typ.ID()
	}
	appItem, appZed, libItem := id("Item"), id("Zed"), id("x.Item")
	require.Greater(t, appItem.SourceID().String(), libItem.SourceID().String(), "the entry's path sorts after the library's")

	for _, c := range []struct {
		name        string
		first, then schema.TypeID
	}{
		{"one type name, by schema name", appItem, libItem},
		{"schema name before type name", appZed, libItem},
		{"one schema, by type name", appItem, appZed},
	} {
		assert.Negative(t, c.first.Compare(c.then), c.name)
		assert.Positive(t, c.then.Compare(c.first), c.name)
	}
	assert.Zero(t, libItem.Compare(id("x.Item")))
}

// Two schemas of one name from different sources render alike, so Compare falls back to the source.
func TestTypeID_CompareIsZeroOnlyForEqualIdentities(t *testing.T) {
	t.Parallel()
	const text = "schema \"s\"\ntype Order {\n\tid String primary\n}\n"
	load := func(name string) schema.TypeID {
		s, err := schema.LoadString(t.Context(), text, name)
		require.NoError(t, err)
		return schemaType(t, s, "Order").ID()
	}
	a, again, b := load("a.yammm"), load("a.yammm"), load("b.yammm")
	assert.Equal(t, a, again)
	assert.Zero(t, a.Compare(again))
	assert.Equal(t, a.String(), b.String())
	assert.NotEqual(t, a, b)
	assert.Negative(t, a.Compare(b))
	assert.Positive(t, b.Compare(a))
}
