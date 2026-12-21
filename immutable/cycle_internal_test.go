package immutable

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The value nests past the depth where the walk starts to track pointers.
func TestWrap_DeepValueIsNotACycle(t *testing.T) {
	t.Parallel()
	const depth = startDetectingCyclesAfter + 200
	current := map[string]any{"leaf": "value"}
	for range depth {
		current = map[string]any{"next": current}
	}

	m, ok := Wrap(current).Any().(Properties)
	require.True(t, ok)
	for range depth {
		next, ok := m.Get("next")
		require.True(t, ok, "the wrapped value is shallower than it was built")
		m, ok = next.Any().(Properties)
		require.True(t, ok)
	}
	_, ok = m.Get("leaf")
	assert.True(t, ok, "the leaf did not survive the wrap")
}

// One container reached twice from different places is copied, also where the walk is deep enough to track
// pointers.
func TestWrap_SharedValueIsNotACycle(t *testing.T) {
	t.Parallel()
	const depth = startDetectingCyclesAfter + 200
	stringKeyedDiamond := func() any {
		shared := map[string]any{"leaf": "value"}
		current := map[string]any{"left": shared, "right": shared}
		for range depth {
			current = map[string]any{"next": current}
		}
		return current
	}
	intKeyedDiamond := func() any {
		shared := map[int]any{0: "value"}
		current := map[int]any{0: shared, 1: shared}
		for range depth {
			current = map[int]any{0: current}
		}
		return current
	}
	sliceDiamond := func() any {
		shared := []any{"value"}
		current := []any{shared, shared}
		for range depth {
			current = []any{current}
		}
		return current
	}

	rows := []struct {
		name  string
		value any
		walk  func(v any) any
	}{
		{"a string-keyed map", stringKeyedDiamond(), func(v any) any { return Wrap(v).Clone() }},
		{"a slice", sliceDiamond(), func(v any) any { return Wrap(v).Clone() }},
		{"a map with an int key", intKeyedDiamond(), func(v any) any { return Wrap(v).Any() }},
		{"a slice under a map with an int key", map[int]any{0: sliceDiamond()}, func(v any) any {
			return Wrap(v).Clone()
		}},
	}
	for _, row := range rows {
		var got any
		require.NotPanics(t, func() { got = row.walk(row.value) }, row.name)
		assert.Equal(t, row.value, got, row.name)
	}
}
