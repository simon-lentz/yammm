package analysis

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// stackedDiamonds loads levels diamonds, each top importing two schemas that both import the next top. 2^levels
// paths run through a closure of 3 schemas a level.
func stackedDiamonds(t *testing.T, levels int) schema.Schema {
	t.Helper()
	sources := map[string][]byte{}
	add := func(name string, imports ...string) {
		src := fmt.Appendf(nil, "schema %q\n", name)
		for _, imported := range imports {
			src = fmt.Appendf(src, "import \"./%s\"\n", imported)
		}
		sources[name+".yammm"] = src
	}
	for i := range levels {
		left, right, next := fmt.Sprint("left", i), fmt.Sprint("right", i), fmt.Sprint("top", i+1)
		add(fmt.Sprint("top", i), left, right)
		add(left, next)
		add(right, next)
	}
	add(fmt.Sprint("top", levels))
	s, err := schema.LoadSourcesWithEntry(t.Context(), sources, "top0.yammm", schema.WithSyntheticRoot("test://diamonds"))
	require.NoError(t, err)
	return s
}

// A walk of every path would not end.
func TestClosure_VisitsEachSchemaOfStackedDiamondsOnce(t *testing.T) {
	t.Parallel()
	const levels = 64
	byID := map[location.SourceID]schema.Schema{}
	closure(stackedDiamonds(t, levels), byID)
	assert.Len(t, byID, 3*levels+1)
}
