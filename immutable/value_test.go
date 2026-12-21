package immutable_test

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

type label string

func TestWrap_StoresAScalarAsGiven(t *testing.T) {
	t.Parallel()
	var carrier [16]byte
	carrier[0], carrier[15] = 0xfe, 0xed
	for name, in := range map[string]any{
		"literal nil":     nil,
		"true":            true,
		"false":           false,
		"a string":        "hello",
		"an empty string": "",
		"an int64":        int64(9999999999),
		"a float64":       3.14,
		"an int":          1,
		"a uint64":        uint64(1),
		"a float32":       float32(1),
		"a named string":  label("s"),
		"an array":        carrier,
		"a struct":        struct{ A int }{1},
		"a nil pointer":   (*int)(nil),
		"a nil channel":   (chan int)(nil),
	} {
		assert.Equal(t, in, immutable.Wrap(in).Any(), name)
	}

	p := new(int)
	assert.Same(t, p, immutable.Wrap(p).Any())
	var nilFunc func()
	got := immutable.Wrap(nilFunc).Any()
	assert.IsType(t, nilFunc, got)
	assert.Nil(t, got)
}

func TestValue_AsReadsItsOneFormExactly(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name  string
		input any
		want  []any // what the one As method that reads the value returns
	}{
		{"bool", true, []any{true}},
		{"false", false, []any{false}},
		{"int64", int64(1), []any{int64(1)}},
		{"int64 minimum", int64(math.MinInt64), []any{int64(math.MinInt64)}},
		{"float64", 3.14, []any{3.14}},
		{"a whole float64", float64(42), []any{float64(42)}},
		{"string", "s", []any{"s"}},
		{"an empty string", "", []any{""}},
		{"slice", []any{1}, []any{[]any{1}}},
		{"a typed slice", []string{"a"}, []any{[]any{"a"}}},
		{"a nil slice", []any(nil), []any{[]any(nil)}},
		{"int", 1, nil},
		{"int8", int8(1), nil},
		{"int16", int16(1), nil},
		{"int32", int32(1), nil},
		{"uint", uint(1), nil},
		{"uint8", uint8(1), nil},
		{"uint16", uint16(1), nil},
		{"uint32", uint32(1), nil},
		{"uint64", uint64(1), nil},
		{"float32", float32(1), nil},
		{"a named string", label("s"), nil},
		{"literal nil", nil, nil},
		{"a string-keyed map", map[string]any{"a": 1}, nil},
		{"an array", [1]int{1}, nil},
	}

	for _, row := range rows {
		v := immutable.Wrap(row.input)
		var got []any
		if b, ok := v.AsBool(); ok {
			got = append(got, b)
		} else {
			assert.False(t, b, row.name)
		}
		if n, ok := v.AsInt(); ok {
			got = append(got, n)
		} else {
			assert.Zero(t, n, row.name)
		}
		if f, ok := v.AsFloat(); ok {
			got = append(got, f)
		} else {
			assert.Zero(t, f, row.name)
		}
		if s, ok := v.AsString(); ok {
			got = append(got, s)
		} else {
			assert.Empty(t, s, row.name)
		}
		if s, ok := v.AsSlice(); ok {
			got = append(got, s.Clone())
		} else {
			assert.True(t, immutable.IsNilContainer(s), row.name)
		}
		assert.Equal(t, row.want, got, row.name)
	}
}

func TestValue_String(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name  string
		input any
		want  string
	}{
		{"a string", "x", "x"},
		{"an int64", int64(7), "7"},
		{"nil", nil, "<nil>"},
		{"a map", map[string]any{"b": int64(2), "a": "x"}, "map[a:x b:2]"},
		{"a slice", []any{"a", int64(1)}, "[a 1]"},
		{"a nil slice", []any(nil), "[]"},
	}

	for _, row := range rows {
		v := immutable.Wrap(row.input)
		assert.Equal(t, row.want, v.String(), row.name)
		assert.Equal(t, row.want, fmt.Sprint(v), row.name)
	}
}

func TestWrap_ConvertsMapsAndSlices(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name  string
		input any
		form  any
		clone any
	}{
		{
			"a string-keyed map",
			map[string]any{"name": "Alice", "age": int64(30), "a": nil, "c": nil},
			immutable.Properties{},
			map[string]any{"name": "Alice", "age": int64(30), "a": nil, "c": nil},
		},
		{"a named string key", map[label]int{"a": 1}, immutable.Properties{}, map[string]any{"a": 1}},
		{"a typed slice", []string{"a", "b", "c"}, immutable.Slice{}, []any{"a", "b", "c"}},
		{
			"a slice with nils",
			[]any{nil, "hello", nil, int64(42), nil},
			immutable.Slice{},
			[]any{nil, "hello", nil, int64(42), nil},
		},
		{
			"nested containers",
			map[string]any{"level1": []any{map[string]any{"level3": []any{"deep", "value"}}}},
			immutable.Properties{},
			map[string]any{"level1": []any{map[string]any{"level3": []any{"deep", "value"}}}},
		},
		{
			"a map with an int key, a nil element of each kind among its elements",
			map[int]any{1: map[string]any(nil), 2: []any(nil), 3: nil, 4: []any{nil, "hello", nil}, 5: map[string]any{"k": "v"}},
			map[int]any{},
			map[int]any{1: map[string]any(nil), 2: []any(nil), 3: nil, 4: []any{nil, "hello", nil}, 5: map[string]any{"k": "v"}},
		},
	}

	for _, row := range rows {
		v := immutable.Wrap(row.input)
		assert.IsType(t, row.form, v.Any(), row.name)
		assert.Equal(t, row.clone, v.Clone(), row.name)
	}
}

func TestWrap_HoldsEachNestedContainerImmutably(t *testing.T) {
	t.Parallel()
	v := immutable.Wrap(map[string]any{"level1": []any{map[string]any{"level3": []any{"deep"}}}})

	root, ok := v.Any().(immutable.Properties)
	require.True(t, ok)
	level1, ok := root.Get("level1")
	require.True(t, ok)
	list, ok := level1.AsSlice()
	require.True(t, ok)
	level2, ok := list.At(0).Any().(immutable.Properties)
	require.True(t, ok)
	level3, ok := level2.Get("level3")
	require.True(t, ok)
	leaves, ok := level3.AsSlice()
	require.True(t, ok)
	assert.Equal(t, "deep", leaves.At(0).Any())
}

// copyInput holds every container kind a constructor walks.
func copyInput() map[string]any {
	return map[string]any{
		"name":   "a",
		"tags":   []any{"x", "y"},
		"nested": map[string]any{"k": "v"},
		"byID":   map[int]any{1: "one", 2: []any{"deep"}},
		"typed":  []string{"s"},
		"deep":   []any{map[string]any{"k": []any{map[string]any{"leaf": "v"}}}},
		"list":   []any{"c", []any{"d"}},
	}
}

// mutateCopyInput changes every map and slice copyInput holds, in place.
func mutateCopyInput(m map[string]any) {
	m["name"] = "changed"
	m["added"] = true
	m["tags"].([]any)[0] = "changed"
	m["nested"].(map[string]any)["k"] = "changed"
	byID := m["byID"].(map[int]any)
	byID[1] = "changed"
	byID[2].([]any)[0] = "changed"
	byID[3] = "added"
	m["typed"].([]string)[0] = "changed"
	deep := m["deep"].([]any)[0].(map[string]any)
	deep["added"] = true
	inner := deep["k"].([]any)
	inner[0].(map[string]any)["leaf"] = "changed"
	inner[0] = "replaced"
	m["deep"].([]any)[0] = "replaced"
	list := m["list"].([]any)
	list[1].([]any)[0] = "changed"
	list[0] = "changed"
}

func TestWrap_CopiesItsInput(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name  string
		build func(in map[string]any) func() any
	}{
		{"Wrap", func(in map[string]any) func() any {
			return immutable.Wrap(in).Clone
		}},
		{"WrapProperties", func(in map[string]any) func() any {
			p := immutable.WrapProperties(in)
			return func() any { return p.Clone() }
		}},
		{"WrapSlice", func(in map[string]any) func() any {
			s := immutable.WrapSlice([]any{in, in["byID"]})
			return func() any { return s.Clone() }
		}},
		{"WrapSlice of the caller's slice", func(in map[string]any) func() any {
			s := immutable.WrapSlice(in["list"].([]any))
			return func() any { return s.Clone() }
		}},
		{"WrapKey", func(in map[string]any) func() any {
			k := immutable.WrapKey([]any{in["byID"], in["tags"]})
			return func() any { return []any{k.Clone(), k.String()} }
		}},
		{"WrapKey of the caller's slice", func(in map[string]any) func() any {
			k := immutable.WrapKey(in["list"].([]any))
			return func() any { return []any{k.At(0).Any(), k.Clone(), k.String()} }
		}},
	}

	for _, row := range rows {
		in := copyInput()
		read := row.build(in)
		mutateCopyInput(in)
		assert.Equal(t, row.build(copyInput())(), read(), "%s: the wrapped value after the caller changed its input", row.name)
	}
}

func TestValue_Any_CopiesAMapWithANonStringKey(t *testing.T) {
	t.Parallel()
	v := immutable.Wrap(map[int]any{1: "a", 2: []any{"b"}})
	got, ok := v.Any().(map[int]any)
	require.True(t, ok)
	assert.Equal(t, map[int]any{1: "a", 2: []any{"b"}}, got)
	got[1] = "changed"
	got[2].([]any)[0] = "changed"
	assert.Equal(t, map[int]any{1: "a", 2: []any{"b"}}, v.Clone())

	k := immutable.WrapKey([]any{map[int]any{1: "a"}})
	k.At(0).Any().(map[int]any)[1] = "changed"
	data, err := json.Marshal(k.Clone())
	require.NoError(t, err)
	assert.Equal(t, string(data), k.String())
}

func TestWrap_StoresAPointerAsGiven(t *testing.T) {
	t.Parallel()
	type holder struct{ M map[string]any }
	h := &holder{M: map[string]any{"k": "v"}}
	v := immutable.Wrap(map[string]any{"h": h})

	h.M["k"] = "changed"

	got, ok := v.Any().(immutable.Properties).Get("h")
	require.True(t, ok)
	assert.Same(t, h, got.Any())
}

// Each row clones one wrapped value three times, so a change to one clone may reach neither the next clone nor
// the value.
func TestValue_Clone_Independence(t *testing.T) {
	t.Parallel()
	value := immutable.Wrap(map[string]any{"n": map[string]any{"k": "v"}})
	props := immutable.WrapProperties(map[string]any{"n": map[string]any{"k": "v"}})
	slice := immutable.WrapSlice([]any{map[string]any{"k": "v"}, "x"})
	key := immutable.WrapKey([]any{"us", []any{"x"}})
	byID := immutable.Wrap(map[int]any{1: []any{"x"}})
	rows := []struct {
		name   string
		clone  func() any
		mutate func(any)
	}{
		{"Value", value.Clone, func(c any) {
			c.(map[string]any)["n"].(map[string]any)["k"] = "modified"
		}},
		{"Properties", func() any { return props.Clone() }, func(c any) {
			c.(map[string]any)["n"].(map[string]any)["k"] = "modified"
			c.(map[string]any)["added"] = true
		}},
		{"Slice", func() any { return slice.Clone() }, func(c any) {
			c.([]any)[0].(map[string]any)["k"] = "modified"
			c.([]any)[1] = "modified"
		}},
		{"Key", func() any { return key.Clone() }, func(c any) {
			c.([]any)[1].([]any)[0] = "modified"
			c.([]any)[0] = "eu"
		}},
		{"a map with an int key", byID.Clone, func(c any) {
			c.(map[int]any)[1].([]any)[0] = "modified"
		}},
	}

	for _, row := range rows {
		want := row.clone()
		cloned := row.clone()
		row.mutate(cloned)
		require.NotEqual(t, want, cloned, "%s: the mutation changed nothing", row.name)
		assert.Equal(t, want, row.clone(), "%s: a change to a clone reached the value", row.name)
	}
	assert.Equal(t, "us", key.At(0).Any())
}

func TestWrap_KeepsAnImmutableElementOfATypedMap(t *testing.T) {
	t.Parallel()
	rows := map[string]any{
		"map[int]Value":               map[int]immutable.Value{1: immutable.Wrap("x")},
		"map[int]Value of a map":      map[int]immutable.Value{1: immutable.Wrap(map[string]any{"a": "x"})},
		"map[int]Value of nil":        map[int]immutable.Value{1: immutable.Wrap(nil)},
		"map[int]Properties":          map[int]immutable.Properties{1: immutable.WrapProperties(map[string]any{"a": "x"})},
		"map[int][]Value":             map[int][]immutable.Value{1: {immutable.Wrap(int64(2))}},
		"map[int]fmt.Stringer of Key": map[int]fmt.Stringer{1: immutable.WrapKey([]any{"k"})},
	}
	for name, in := range rows {
		assert.Equal(t, in, immutable.Wrap(in).Clone(), name)
		assert.Equal(t, in, immutable.WrapProperties(map[string]any{"m": in}).Clone()["m"], name)
		assert.Equal(t, in, immutable.WrapKey([]any{in}).Clone()[0], name)
	}
}

// The cost of a kept element does not grow with what the element holds.
func TestWrap_AKeptElementCostsNoClone(t *testing.T) {
	allocsAt := func(n int) float64 {
		src := make(map[string]any, n)
		for i := range n {
			src[strconv.Itoa(i)] = []any{int64(i)}
		}
		in := map[int]immutable.Properties{1: immutable.WrapProperties(src)}
		return testing.AllocsPerRun(10, func() { _ = immutable.Wrap(in).Any() })
	}
	assert.Equal(t, allocsAt(10), allocsAt(400), "allocations at 10 entries and at 400")
}

// A Properties sorts its names at its first sorted read, once for each fresh value. Each round reads fresh values
// from many goroutines, so the race detector sees that first read more than once.
func TestReadsAreSafeConcurrently(t *testing.T) {
	t.Parallel()
	for range 3 {
		v := immutable.Wrap(map[string]any{"name": "Alice", "age": int64(30), "items": []any{1, 2, 3}})
		s := immutable.WrapSlice([]any{1, 2, 3, map[string]any{"key": "value"}, []any{"a", "b"}})
		k := immutable.WrapKey([]any{"us", int64(12345), "suffix"})
		p := immutable.WrapProperties(map[string]any{
			"c":       int64(3),
			"Alpha":   int64(1),
			"beta":    int64(2),
			"Address": map[string]any{"city": "NYC"},
		})
		nested, ok := v.Any().(immutable.Properties)
		require.True(t, ok)

		yammmtest.RunConcurrent(100, 100, func() {
			_ = v.Any()
			_ = v.String()
			_, _ = v.AsBool()
			_, _ = v.AsInt()
			_, _ = v.AsFloat()
			_, _ = v.AsString()
			_, _ = v.AsSlice()
			_ = v.Clone()
			for range nested.All() {
			}
			_ = s.Len()
			_ = s.At(0)
			for range s.Values() {
			}
			_ = s.Clone()
			_ = k.Len()
			_ = k.At(0)
			_ = k.String()
			for range k.Values() {
			}
			_ = k.Clone()
			_ = p.Len()
			_, _ = p.Get("c")
			_, _ = p.Get("nonexistent")
			assert.Equal(t, []string{"Address", "Alpha", "beta", "c"}, slices.Collect(p.Keys()))
			for range p.All() {
			}
			_ = p.Clone()
		})
	}
}
