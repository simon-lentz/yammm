package eval

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/expr"
)

func TestBuiltinRegistry_MatchesTheCatalogue(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("../expr/testdata/builtin_names.txt")
	require.NoError(t, err)
	for name := range strings.FieldsSeq(string(data)) {
		_, ok := lookupBuiltin(name)
		assert.True(t, ok, "catalogue entry %s has no implementation", name)
	}
	for name := range builtinRegistry {
		_, ok := expr.LookupBuiltin(name)
		assert.True(t, ok, "implementation %s is not in the catalogue", name)
	}
}
