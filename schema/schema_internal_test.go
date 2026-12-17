package schema

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad_SealsItsSchemaAndDataTypes(t *testing.T) {
	t.Parallel()
	s, err := LoadString(t.Context(), "schema \"s\"\ntype D = String\n", "s.yammm")
	require.NoError(t, err)
	d, ok := s.DataType("D")
	require.True(t, ok)
	for name, mutate := range map[string]func(){
		"a second seal":             s.seal,
		"setTypes":                  func() { s.setTypes(nil) },
		"setDataTypes":              func() { s.setDataTypes(nil) },
		"setImports":                func() { s.setImports(nil) },
		"setSources":                func() { s.setSources(Sources{}) },
		"setModuleRoot":             func() { s.setModuleRoot("") },
		"a data type's second seal": d.seal,
		"a data type's constraint":  func() { d.setConstraint(nil) },
	} {
		assert.Panics(t, mutate, name)
	}
}
