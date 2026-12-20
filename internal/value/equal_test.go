package value_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/value"
)

type object = map[string]any

// Two values are equal when they share a group. TestOrder covers the values Order ranks.
func TestEqual(t *testing.T) {
	t.Parallel()
	groups := [][]any{
		{nil, object(nil), map[string]int(nil), []any(nil), immutable.WrapProperties(nil)},
		{object{}, map[string]int{}, map[namedString]any{}, immutable.WrapProperties(object{})},
		{object{"a": int64(1)}, object{"a": 1.0}, map[string]int{"a": 1}, map[namedString]any{"a": uint8(1)}, immutable.WrapProperties(object{"a": int64(1)})},
		{object{"a": int64(2)}, map[namedString]any{"a": 2}, immutable.WrapProperties(object{"a": int64(2)})},
		{object{"b": int64(1)}, map[string]int{"b": 1}, immutable.WrapProperties(object{"b": int64(1)})},
		{object{"a": int64(1), "b": "x"}, map[namedString]any{"a": 1, "b": "x"}, immutable.WrapProperties(object{"a": int64(1), "b": "x"})},
		{object{"a": int64(1), "b": "y"}, map[namedString]any{"a": 1, "b": "y"}, immutable.WrapProperties(object{"a": int64(1), "b": "y"})},
		{object{"a": int64(2), "b": "x"}, map[namedString]any{"a": 2, "b": "x"}, immutable.WrapProperties(object{"a": int64(2), "b": "x"})},
		{object{"a": "x"}, map[string]string{"a": "x"}},
		{object{"a": nil}, object{"a": []any(nil)}, map[string][]any{"a": nil}, immutable.WrapProperties(object{"a": nil})},
		{object{"b": nil}, immutable.WrapProperties(object{"b": nil})},
		{object{"a": object{"x": []any{int64(1)}}}, object{"a": immutable.WrapProperties(object{"x": []int{1}})}, immutable.WrapProperties(object{"a": object{"x": []any{int64(1)}}})},
		{[]any{}, []string{}, immutable.WrapSlice([]any{})},
		{[]any{object{}}, immutable.WrapSlice([]any{object{}})},
		{[]any{object{"a": int64(1)}}, immutable.WrapSlice([]any{object{"a": int64(1)}}), []map[string]int{{"a": 1}}},
		{[]any{int64(1)}, []float64{1}},
		{[]any{nil}, [][]any{nil}},
		{int64(1), 1.0, uint8(1)},
	}
	for i, as := range groups {
		for _, a := range as {
			for j, bs := range groups {
				for _, b := range bs {
					assert.Equal(t, i == j, value.Equal(a, b), "%#v and %#v", a, b)
				}
			}
		}
	}
}

// A value of no form equals nothing, itself included, and a map is read when its keys are strings.
func TestEqual_AValueNothingReadsEqualsNothing(t *testing.T) {
	t.Parallel()
	for name, r := range readings() {
		_, isObject := r.v.(object)
		_, isProperties := r.v.(immutable.Properties)
		assert.Equal(t, r.strata != value.InvalidStrata || isObject || isProperties, value.Equal(r.v, r.v), "%s and itself", name)
		for _, other := range []any{nil, "a", int64(1), []any{}, object{}} {
			if r.strata == value.InvalidStrata && !isObject && !isProperties {
				assert.False(t, value.Equal(r.v, other), "%s and %#v", name, other)
				assert.False(t, value.Equal(other, r.v), "%#v and %s", other, name)
			}
		}
	}
}
