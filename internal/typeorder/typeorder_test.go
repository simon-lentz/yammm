package typeorder_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/typeorder"
	"github.com/simon-lentz/yammm/schema"
)

// The entry file's path sorts after the library's while its schema name sorts before it, so neither a path
// order nor a type-name order passes.
func TestCompare_SchemaNameThenTypeName(t *testing.T) {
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
	require.Greater(t, appItem.String(), libItem.String(), "the entry's path sorts before the library's")

	o := typeorder.New(s)
	for _, c := range []struct {
		name        string
		first, then schema.TypeID
	}{
		{"one type name, by schema name", appItem, libItem},
		{"schema name before type name", appZed, libItem},
		{"one schema, by type name", appItem, appZed},
	} {
		assert.Negative(t, o.Compare(c.first, c.then), c.name)
		assert.Positive(t, o.Compare(c.then, c.first), c.name)
	}
	assert.Zero(t, o.Compare(libItem, libItem))
}
