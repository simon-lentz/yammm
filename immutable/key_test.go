package immutable_test

import (
	"encoding/json"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/immutable"
)

func TestWrapKey_HoldsItsComponents(t *testing.T) {
	t.Parallel()
	in := []any{"us", int64(12345), map[string]any{"nested": "value"}}
	k := immutable.WrapKey(in)

	require.Equal(t, 3, k.Len())
	assert.Equal(t, "us", k.At(0).Any())
	assert.Equal(t, int64(12345), k.At(1).Any())
	nested, ok := k.At(2).Any().(immutable.Properties)
	require.True(t, ok)
	value, ok := nested.Get("nested")
	require.True(t, ok)
	assert.Equal(t, "value", value.Any())
	assert.Equal(t, in, k.Clone())
}

func TestKey_NilAndEmpty(t *testing.T) {
	t.Parallel()
	assert.Equal(t, immutable.Key{}, immutable.WrapKey(nil))
	for name, row := range map[string]struct {
		k       immutable.Key
		wantNil bool
	}{
		"a nil slice":    {immutable.WrapKey(nil), true},
		"the zero value": {immutable.Key{}, true},
		"an empty slice": {immutable.WrapKey([]any{}), false},
	} {
		assert.Zero(t, row.k.Len(), name)
		assert.Equal(t, "[]", row.k.String(), name)
		assert.Equal(t, row.wantNil, immutable.IsNilContainer(row.k), name)
		assert.Equal(t, row.wantNil, row.k.Clone() == nil, name)
		assert.Empty(t, slices.Collect(row.k.Values()), name)
	}
}

func TestKey_At_PanicsOutOfRange(t *testing.T) {
	t.Parallel()
	k := immutable.WrapKey([]any{"a"})
	for _, i := range []int{-1, 1, 5} {
		assert.Panics(t, func() { _ = k.At(i) }, "At(%d)", i)
	}
}

func TestKey_Values(t *testing.T) {
	k := immutable.WrapKey([]any{"a", 1, true, int64(4), int64(5)})

	for pass := range 2 {
		var got []any
		for v := range k.Values() {
			got = append(got, v.Any())
		}
		assert.Equal(t, []any{"a", 1, true, int64(4), int64(5)}, got, "pass %d", pass)
	}

	count := 0
	for range k.Values() {
		count++
		if count == 2 {
			break
		}
	}
	assert.Equal(t, 2, count, "components after a break at 2")

	assert.Zero(t, testing.AllocsPerRun(100, func() {
		for v := range k.Values() {
			_ = v
		}
	}))
}

// graph.FormatKey is json.Marshal over the components, so json.Marshal of Clone's result is the oracle.
func TestKey_String(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name  string
		input []any
		want  string
	}{
		{"a composite key", []any{"us", 12345}, `["us",12345]`},
		{"a string", []any{"id123"}, `["id123"]`},
		{"an int", []any{42}, `[42]`},
		{"empty", []any{}, `[]`},
		{"mixed types", []any{"region", 100, "subkey"}, `["region",100,"subkey"]`},
		{"a float", []any{3.14}, `[3.14]`},
		{"a bool", []any{true}, `[true]`},
		{"one nil component", []any{nil}, `[null]`},
		{"escaped characters", []any{"hello\"world", "tab\there"}, `["hello\"world","tab\there"]`},
		{"a map", []any{map[string]any{"a": 1}}, `[{"a":1}]`},
		{"a slice", []any{[]any{1, 2}}, `[[1,2]]`},
		{"a slice in a map", []any{map[string]any{"list": []any{"x", "y"}}}, `[{"list":["x","y"]}]`},
		{"a nil map", []any{map[string]any(nil)}, `[null]`},
		{"a nil slice", []any{[]any(nil)}, `[null]`},
		{"a nil slice in a map", []any{map[string]any{"inner": []any(nil)}}, `[{"inner":null}]`},
		{"a kept element", []any{map[int]immutable.Value{1: immutable.Wrap(int64(5))}}, `[{"1":{}}]`},
		{
			"a container in a map with an int key",
			[]any{map[int]any{1: immutable.WrapProperties(map[string]any{"a": int64(1)})}},
			`[{"1":{"a":1}}]`,
		},
		{"a time", []any{time.Date(2020, 1, 2, 3, 4, 5, 500000000, time.UTC)}, `["2020-01-02T03:04:05.5Z"]`},
	}

	for _, row := range rows {
		k := immutable.WrapKey(row.input)
		assert.Equal(t, row.want, k.String(), row.name)
		data, err := json.Marshal(k.Clone())
		require.NoError(t, err, row.name)
		assert.Equal(t, string(data), k.String(), row.name)
	}
}

// A time.Time agrees with its string form only where the string has Go's canonical spelling: a zero offset
// renders "Z", and fractional seconds drop their trailing zeros.
func TestKey_String_TimeAgreesWithItsStringFormOnlyWhenCanonical(t *testing.T) {
	t.Parallel()
	for spelling, agrees := range map[string]bool{
		"2020-01-02T03:04:05Z":      true,
		"2020-01-02T03:04:05+02:00": true,
		"2020-01-02T03:04:05+00:00": false,
		"2020-01-02T03:04:05.500Z":  false,
		"2020-01-02T03:04:05.000Z":  false,
	} {
		parsed, err := time.Parse(time.RFC3339, spelling)
		require.NoError(t, err)
		fromString := immutable.WrapKey([]any{spelling}).String()
		fromTime := immutable.WrapKey([]any{parsed}).String()
		assert.Equal(t, agrees, fromString == fromTime, "%s: %s and %s", spelling, fromString, fromTime)
	}
}

func TestWrapKey_PanicsOnAComponentJSONRefuses(t *testing.T) {
	t.Parallel()
	type structKey struct{ x int }
	rows := map[string][]any{
		"a channel":               {make(chan int)},
		"a function":              {func() {}},
		"a channel in a slice":    {[]any{"ok", make(chan string)}},
		"a function in a map":     {map[string]any{"fn": func() {}}},
		"NaN":                     {math.NaN()},
		"positive infinity":       {math.Inf(1)},
		"negative infinity":       {math.Inf(-1)},
		"NaN in a slice":          {[]any{"ok", math.NaN()}},
		"infinity in a map":       {map[string]any{"value": math.Inf(1)}},
		"a map with a struct key": {map[structKey]string{{1}: "one", {2}: "two"}},
	}
	for name, input := range rows {
		_, err := json.Marshal(input)
		require.Error(t, err, name)
		assert.PanicsWithValue(t, "immutable: key component is not JSON-marshalable: "+err.Error(), func() {
			immutable.WrapKey(input)
		}, name)
	}
}
