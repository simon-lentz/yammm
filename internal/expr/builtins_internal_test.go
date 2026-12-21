package expr

import (
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuiltinNames_ListTheCatalogue(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("testdata/builtin_names.txt")
	require.NoError(t, err)
	assert.Equal(t, slices.Sorted(maps.Keys(builtinSpecs)), strings.Fields(string(data)))
}
