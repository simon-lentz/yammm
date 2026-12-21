package immutable_test

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/immutable"
)

func TestWrapSlice_HoldsItsElements(t *testing.T) {
	t.Parallel()
	in := []any{"string", int64(42), 3.14, true, nil, map[string]any{"key": "value"}, []any{int64(1), int64(2)}}
	s := immutable.WrapSlice(in)

	require.Equal(t, 7, s.Len())
	for i, want := range in[:5] {
		assert.Equal(t, want, s.At(i).Any(), "element %d", i)
	}
	assert.IsType(t, immutable.Properties{}, s.At(5).Any())
	nested, ok := s.At(6).AsSlice()
	require.True(t, ok)
	assert.Equal(t, 2, nested.Len())
	assert.Equal(t, int64(1), nested.At(0).Any())
	assert.Equal(t, in, s.Clone())
}

func TestSlice_NilAndEmpty(t *testing.T) {
	t.Parallel()
	for name, row := range map[string]struct {
		s       immutable.Slice
		wantNil bool
	}{
		"a nil slice":          {immutable.WrapSlice(nil), true},
		"the zero value":       {immutable.Slice{}, true},
		"an empty slice":       {immutable.WrapSlice([]any{}), false},
		"a nil slice, Wrap":    {immutable.Wrap([]string(nil)).Any().(immutable.Slice), true},
		"an empty slice, Wrap": {immutable.Wrap([]string{}).Any().(immutable.Slice), false},
	} {
		assert.Zero(t, row.s.Len(), name)
		assert.Equal(t, row.wantNil, immutable.IsNilContainer(row.s), name)
		assert.Equal(t, row.wantNil, row.s.Clone() == nil, name)
		assert.Empty(t, slices.Collect(row.s.Values()), name)
	}
}

func TestSlice_At_PanicsOutOfRange(t *testing.T) {
	t.Parallel()
	s := immutable.WrapSlice([]any{"a", "b"})
	for _, i := range []int{-1, 2, 5} {
		assert.Panics(t, func() { _ = s.At(i) }, "At(%d)", i)
	}
}

func TestSlice_Values(t *testing.T) {
	s := immutable.WrapSlice([]any{int64(1), int64(2), int64(3)})

	for pass := range 2 {
		var got []any
		for v := range s.Values() {
			got = append(got, v.Any())
		}
		assert.Equal(t, []any{int64(1), int64(2), int64(3)}, got, "pass %d", pass)
	}

	count := 0
	for range s.Values() {
		count++
		if count == 2 {
			break
		}
	}
	assert.Equal(t, 2, count, "elements after a break at 2")

	assert.Zero(t, testing.AllocsPerRun(100, func() {
		for v := range s.Values() {
			_ = v
		}
	}))
}
