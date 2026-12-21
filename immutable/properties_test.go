package immutable_test

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/immutable"
)

func TestWrapProperties_HoldsItsValues(t *testing.T) {
	t.Parallel()
	in := map[string]any{"name": "Alice", "age": int64(30), "email": "alice@example.com"}
	p := immutable.WrapProperties(in)

	assert.Equal(t, 3, p.Len())
	name, ok := p.Get("name")
	require.True(t, ok)
	assert.Equal(t, "Alice", name.Any())
	age, ok := p.Get("age")
	require.True(t, ok)
	assert.Equal(t, int64(30), age.Any())
	_, ok = p.Get("Name")
	assert.False(t, ok, "Get matches the name exactly")
	assert.Equal(t, in, p.Clone())
}

func TestProperties_NilAndEmpty(t *testing.T) {
	t.Parallel()
	for name, row := range map[string]struct {
		p       immutable.Properties
		wantNil bool
	}{
		"a nil map":          {immutable.WrapProperties(nil), true},
		"the zero value":     {immutable.Properties{}, true},
		"an empty map":       {immutable.WrapProperties(map[string]any{}), false},
		"a nil map, Wrap":    {immutable.Wrap(map[string]any(nil)).Any().(immutable.Properties), true},
		"an empty map, Wrap": {immutable.Wrap(map[string]any{}).Any().(immutable.Properties), false},
	} {
		assert.Zero(t, row.p.Len(), name)
		_, ok := row.p.Get("anything")
		assert.False(t, ok, name)
		assert.Equal(t, row.wantNil, immutable.IsNilContainer(row.p), name)
		assert.Equal(t, row.wantNil, row.p.Clone() == nil, name)
		assert.Empty(t, slices.Collect(row.p.Keys()), name)
		for range row.p.All() {
			assert.Fail(t, "All yielded a pair", name)
		}
	}
}

func TestProperties_Iterators(t *testing.T) {
	p := immutable.WrapProperties(map[string]any{"z": int64(26), "a": int64(1), "m": int64(13), "b": int64(2)})

	for pass := range 2 {
		assert.Equal(t, []string{"a", "b", "m", "z"}, slices.Collect(p.Keys()), "pass %d", pass)
		var keys []string
		var values []any
		for k, v := range p.All() {
			keys = append(keys, k)
			values = append(values, v.Any())
		}
		assert.Equal(t, []string{"a", "b", "m", "z"}, keys, "pass %d", pass)
		assert.Equal(t, []any{int64(1), int64(2), int64(13), int64(26)}, values, "pass %d", pass)
	}

	count := 0
	for range p.Keys() {
		count++
		if count == 2 {
			break
		}
	}
	assert.Equal(t, 2, count, "names after a break at 2")
	count = 0
	for range p.All() {
		count++
		if count == 2 {
			break
		}
	}
	assert.Equal(t, 2, count, "pairs after a break at 2")

	assert.Zero(t, testing.AllocsPerRun(100, func() {
		for name := range p.Keys() {
			_ = name
		}
	}), "a range over Keys")
	assert.Zero(t, testing.AllocsPerRun(100, func() {
		for name, v := range p.All() {
			_, _ = name, v
		}
	}), "a range over All")
}

func TestProperties_Clone(t *testing.T) {
	t.Parallel()
	in := func() map[string]any {
		return map[string]any{
			"nested": map[string]any{"value": "original"},
			"items":  []any{"a", "b"},
			"byID":   map[int]any{1: "one"},
		}
	}
	p := immutable.WrapProperties(in())
	cloned := p.Clone()
	require.Equal(t, in(), cloned)

	cloned["nested"].(map[string]any)["value"] = "modified"
	cloned["items"].([]any)[0] = "modified"
	cloned["byID"].(map[int]any)[1] = "modified"
	cloned["added"] = true

	assert.Equal(t, in(), p.Clone())
	_, ok := p.Get("added")
	assert.False(t, ok)
}
