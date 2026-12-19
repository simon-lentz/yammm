package graph_test

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/graph"
)

func TestInstance_ComposedRelationsNamesEachCompositionWithAChild(t *testing.T) {
	s := loadSchema(t, "accounts")
	g := graph.New(s)
	addValid(
		t, g, s, "Account",
		object{"id": "a"},
		object{"id": "b", "lines": []any{object{"seq": "l"}}},
		object{"id": "c", "note": []any{object{"text": "n"}}, "lines": []any{object{"seq": "l"}}},
	)
	roots := slices.Collect(g.Snapshot().Instances())
	require.Len(t, roots, 3)
	assert.Nil(t, roots[0].ComposedRelations())
	assert.Equal(t, []string{"LINES"}, roots[1].ComposedRelations())
	assert.Equal(t, []string{"LINES", "NOTE"}, roots[2].ComposedRelations())

	// A writer calls it once per instance.
	assert.InDelta(t, 1, testing.AllocsPerRun(100, func() { _ = roots[2].ComposedRelations() }), 0)
}
