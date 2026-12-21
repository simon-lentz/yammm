package immutable_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/immutable"
)

type embedsKey struct {
	immutable.Key
	Name string
}

type nilContainerRow struct {
	name  string
	value any
	want  bool
}

func nilContainerRows() []nilContainerRow {
	nilSlice := immutable.WrapSlice(nil)
	var nilFunc func()
	return []nilContainerRow{
		{"a zero Properties", immutable.Properties{}, true},
		{"a zero Slice", immutable.Slice{}, true},
		{"a zero Key", immutable.Key{}, true},
		{"a nil Properties", immutable.WrapProperties(nil), true},
		{"a nil Key", immutable.WrapKey(nil), true},
		{"a nil Slice", immutable.WrapSlice(nil), true},
		{"a nil string-keyed map, wrapped", immutable.Wrap(map[string]any(nil)).Any(), true},
		{"a nil slice, wrapped", immutable.Wrap([]any(nil)).Any(), true},
		{"a nil typed slice, wrapped", immutable.Wrap([]string(nil)).Any(), true},
		{"a nil Properties, wrapped", immutable.Wrap(immutable.WrapProperties(nil)).Any(), true},
		{"a nil Slice, wrapped", immutable.Wrap(immutable.WrapSlice(nil)).Any(), true},
		{"a nil Key, wrapped", immutable.Wrap(immutable.WrapKey(nil)).Any(), true},
		{"an empty Properties, wrapped", immutable.Wrap(immutable.WrapProperties(map[string]any{})).Any(), false},
		{"an empty Slice, wrapped", immutable.Wrap(immutable.WrapSlice([]any{})).Any(), false},
		{"an empty Key, wrapped", immutable.Wrap(immutable.WrapKey([]any{})).Any(), false},
		{"a populated Properties, wrapped", immutable.Wrap(immutable.WrapProperties(map[string]any{"a": 1})).Any(), false},
		{"a populated Slice, wrapped", immutable.Wrap(immutable.WrapSlice([]any{"a"})).Any(), false},
		{"a populated Key, wrapped", immutable.Wrap(immutable.WrapKey([]any{"a"})).Any(), false},
		{"an empty Properties", immutable.WrapProperties(map[string]any{}), false},
		{"an empty Key", immutable.WrapKey([]any{}), false},
		{"an empty Slice", immutable.WrapSlice([]any{}), false},
		{"an empty string-keyed map, wrapped", immutable.Wrap(map[string]any{}).Any(), false},
		{"an empty slice, wrapped", immutable.Wrap([]any{}).Any(), false},
		{"a populated Properties", immutable.WrapProperties(map[string]any{"a": 1}), false},
		{"a populated Key", immutable.WrapKey([]any{"a"}), false},
		{"literal nil", nil, false},
		{"a nil Go map", map[string]any(nil), false},
		{"a nil Go slice", []any(nil), false},
		{"a nil map with an int key, wrapped", immutable.Wrap(map[int]any(nil)).Any(), false},
		{"a nil pointer, wrapped", immutable.Wrap((*int)(nil)).Any(), false},
		{"a nil channel, wrapped", immutable.Wrap((chan int)(nil)).Any(), false},
		{"a nil function, wrapped", immutable.Wrap(nilFunc).Any(), false},
		{"a pointer, wrapped", immutable.Wrap(new(int)).Any(), false},
		{"a pointer to a nil Slice", &nilSlice, false},
		{"a nil pointer to a Properties", (*immutable.Properties)(nil), false},
		{"a nil pointer to a Slice", (*immutable.Slice)(nil), false},
		{"a nil pointer to a Key", (*immutable.Key)(nil), false},
		{"a nil pointer to a Properties, wrapped", immutable.Wrap((*immutable.Properties)(nil)).Any(), false},
		{"a nil pointer to a Slice, wrapped", immutable.Wrap((*immutable.Slice)(nil)).Any(), false},
		{"a nil pointer to a Key, wrapped", immutable.Wrap((*immutable.Key)(nil)).Any(), false},
		{"a Value that holds nothing", immutable.Wrap(nil), false},
		{"a Value that holds a nil Slice", immutable.Wrap([]any(nil)), false},
		{"a struct embedding a nil Slice", struct{ immutable.Slice }{}, false},
		{"a struct embedding a nil Properties", struct{ immutable.Properties }{}, false},
		{"a struct embedding a nil Key", struct{ immutable.Key }{}, false},
		{"a named struct embedding a nil Key", embedsKey{}, false},
	}
}

func TestIsNilContainer(t *testing.T) {
	t.Parallel()
	for _, row := range nilContainerRows() {
		assert.Equal(t, row.want, immutable.IsNilContainer(row.value), row.name)
	}
}

func TestIsNilContainer_AllocatesNothing(t *testing.T) {
	for _, row := range nilContainerRows() {
		assert.Zero(t, testing.AllocsPerRun(10, func() { _ = immutable.IsNilContainer(row.value) }), row.name)
	}
}

func TestWrap_AdoptsAValuesContent(t *testing.T) {
	t.Parallel()
	for name, inner := range map[string]immutable.Value{
		"a string":           immutable.Wrap("x"),
		"an integer":         immutable.Wrap(int64(42)),
		"a bool":             immutable.Wrap(true),
		"literal nil":        immutable.Wrap(nil),
		"a string-keyed map": immutable.Wrap(map[string]any{"a": 1}),
	} {
		got := immutable.Wrap(inner).Any()
		assert.Equal(t, inner.Any(), got, name)
		_, isValue := got.(immutable.Value)
		assert.False(t, isValue, "%s: a Value holds a Value", name)
	}
}

func TestWrap_AdoptsAWrapper(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name  string
		value any
		want  string
	}{
		{"Properties", immutable.WrapProperties(map[string]any{"a": 1}), `[{"a":1}]`},
		{"a Slice", immutable.WrapSlice([]any{"a", 1}), `[["a",1]]`},
		{"a Key", immutable.WrapKey([]any{"us", 1}), `[["us",1]]`},
		{"a Value", immutable.Wrap(map[int]any{1: "a"}), `[{"1":"a"}]`},
	}
	for _, row := range rows {
		assert.Equal(t, row.want, immutable.WrapKey([]any{row.value}).String(), row.name)
	}
}

func TestWrap_NilMapWithANonStringKeyKeepsItsType(t *testing.T) {
	t.Parallel()
	got := immutable.Wrap(map[int]any(nil)).Any()
	assert.IsType(t, map[int]any(nil), got)
	assert.Nil(t, got)
}

// Such a struct has the container's methods by promotion.
func TestWrap_AStructEmbeddingAContainerIsStoredAsItself(t *testing.T) {
	t.Parallel()
	for name, given := range map[string]any{
		"a Slice":      struct{ immutable.Slice }{immutable.WrapSlice([]any{int64(1)})},
		"a nil Slice":  struct{ immutable.Slice }{},
		"a Properties": struct{ immutable.Properties }{immutable.WrapProperties(map[string]any{"a": int64(1)})},
		"a nil Key":    struct{ immutable.Key }{},
	} {
		v := immutable.Wrap(given)
		assert.Equal(t, given, v.Any(), name)
		assert.Equal(t, given, v.Clone(), name)
		assert.Equal(t, map[int]any{1: given}, immutable.Wrap(map[int]any{1: given}).Clone(), name)
	}
}

// A pointer's method set holds its type's value methods, and a call of one through a nil pointer panics.
func TestWrap_PointerToAContainerIsStoredAsAPointer(t *testing.T) {
	t.Parallel()
	for name, nilp := range map[string]any{
		"a nil *Slice":      (*immutable.Slice)(nil),
		"a nil *Properties": (*immutable.Properties)(nil),
		"a nil *Key":        (*immutable.Key)(nil),
	} {
		v := immutable.Wrap(nilp)
		assert.Equal(t, nilp, v.Clone(), name)
		assert.Equal(t, nilp, v.Any(), name)
	}

	p := immutable.WrapProperties(map[string]any{"a": 1})
	assert.Same(t, &p, immutable.Wrap(&p).Any())
	assert.Equal(t, "[null]", immutable.WrapKey([]any{(*immutable.Key)(nil)}).String())
}

func TestWrap_ReadsANestedContainersContent(t *testing.T) {
	t.Parallel()
	want := map[int]any{
		1: map[string]any{"a": int64(1)},
		2: []any{"x"},
		3: map[string]any{"b": "c"},
		4: nil,
	}
	v := immutable.Wrap(map[int]any{
		1: immutable.WrapProperties(map[string]any{"a": int64(1)}),
		2: immutable.WrapSlice([]any{"x"}),
		3: immutable.Wrap(map[string]any{"b": "c"}),
		4: immutable.Wrap(nil),
	})
	assert.Equal(t, want, v.Any())
	assert.Equal(t, want, v.Clone())
}

func TestClone_NilContainerClonesToATypedNil(t *testing.T) {
	t.Parallel()
	root := immutable.Wrap(immutable.WrapProperties(nil)).Clone()
	assert.IsType(t, map[string]any(nil), root)
	assert.Nil(t, root)

	outer := immutable.Wrap(map[int]any{1: immutable.WrapProperties(nil)}).Clone()
	assert.Equal(t, map[int]any{1: map[string]any(nil)}, outer)
}
