package value_test

import (
	"cmp"
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/value"
)

// assertLadder checks that order ranks two values by the rungs they stand on, over every pair.
func assertLadder(t *testing.T, order func(left, right any) (int, error), rungs [][]any) {
	t.Helper()
	for i, as := range rungs {
		for _, a := range as {
			for j, bs := range rungs {
				for _, b := range bs {
					got, err := order(a, b)
					require.NoError(t, err)
					assert.Equal(t, cmp.Compare(i, j), got, "%#v against %#v", a, b)
				}
			}
		}
	}
}

func TestOrder(t *testing.T) {
	t.Parallel()
	negZero := math.Copysign(0, -1)
	rungs := [][]any{
		{nil, []any(nil), map[string]any(nil), immutable.WrapSlice(nil), immutable.WrapProperties(nil)},
		{false, namedBool(false)},
		{true, namedBool(true)},
		{math.Inf(-1), float32(math.Inf(-1))},
		{lit("-1e1000000000")},
		{lit("-1e400"), "-" + wideLiteral},
		{-math.MaxFloat64, lit("-1.7976931348623157e308")},
		{-1.5e308, lit("-1.5e308")},
		{-math.Pow(2, 64), lit("-18446744073709551616")},
		{-1.5 * math.Pow(2, 63)},
		{lit("-9223372036854775809")},
		{int64(math.MinInt64), -math.Pow(2, 63), lit("-9223372036854775808")},
		{int64(-9007199254740993), lit("-9007199254740993")},
		{int64(-9007199254740992), -9007199254740992.0},
		{-43},
		{-42.5, lit("-42.5")},
		{-42, int8(-42), -42.0},
		{-0.5},
		{0, 0.0, negZero, uint(0), lit("0"), lit("-0"), lit("0e400"), lit("1e-400")},
		{0.1, namedFloat64(0.1), lit("0.1"), lit("0.1000000000000000055511151231257827")},
		{float32(0.1), namedFloat32(0.1)},
		{1, 1.0, uint8(1), uintptr(1), namedInt(1), namedUint(1), float32(1), lit("1"), lit("1.0"), lit("10e-1")},
		{1.5, lit("1.5")},
		{18.446744073709553, lit("18446744073709551616e-18")},
		{42, uint(42)},
		{42.5},
		{42.9},
		{43, uint16(43), 43.0},
		{1000000, uint64(1000000)},
		{1000000.5},
		{int64(9007199254740992), uint64(9007199254740992), 9007199254740992.0, lit("9007199254740992")},
		{int64(9007199254740993), uint64(9007199254740993), lit("9007199254740993")},
		{int64(math.MaxInt64), uint64(math.MaxInt64), lit("9223372036854775807")},
		{uint64(1 << 63), math.Pow(2, 63), lit("9223372036854775808")},
		{uint64(1<<63 + 1), lit("9223372036854775809")},
		{1e19},
		{uint64(math.MaxUint64 - 1), lit("18446744073709551614")},
		{uint64(math.MaxUint64), lit("18446744073709551615")},
		{math.Pow(2, 64), lit("18446744073709551616"), lit("18446744073709551615e0")},
		{lit("18446744073709551617")},
		{1.5e308},
		{math.MaxFloat64, lit("1.7976931348623158e308")},
		{lit("2e308")},
		{lit("1e400"), lit("10e399"), lit("0.1E+401"), wideLiteral},
		{lit("1.0000000000000000001e400")},
		{wideLiteral + "0", lit("1e401")},
		{lit("1e1000000000")},
		{lit("1e1000000000000000000000")},
		{math.Inf(1)},
		{math.NaN(), float32(math.NaN())},
		{"", namedString("")},
		{"1"},
		{"a", namedString("a")},
		{"b", namedString("b")},
		{"é"},
		{[]any{}, []string{}, immutable.WrapSlice([]any{})},
		{[]any{nil}, [][]any{nil}},
		{[]any{int64(1)}, []int{1}, []float64{1}, immutable.WrapSlice([]any{1.0})},
		{[]any{int64(1), "a"}},
		{[]any{int64(2)}},
		{[]any{math.NaN()}},
		{[]any{"a"}, []string{"a"}, []namedString{"a"}, immutable.WrapSlice([]any{"a"})},
		{[]any{"a", nil}},
		{[]any{"a", int64(1)}},
		{[]any{"a", "b"}, immutable.WrapSlice([]any{"a", "b"})},
		{[]any{"b"}},
		{[]any{[]any{"a"}}, [][]string{{"a"}}, immutable.WrapSlice([]any{[]any{"a"}})},
	}
	assertLadder(t, value.Order, rungs)
	for i, as := range rungs {
		for _, a := range as {
			for j, bs := range rungs {
				for _, b := range bs {
					assert.Equal(t, i == j, value.Equal(a, b), "%#v and %#v", a, b)
				}
			}
		}
	}
}

// The oracle is the exact rational of each number.
func TestOrder_RanksNumbersByTheirExactValue(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(5, 11)) //nolint:gosec // a fixed seed makes the numbers reproducible
	draw := func() (any, *big.Rat) {
		exact := new(big.Int).Lsh(big.NewInt(1), uint(r.IntN(66)))
		exact.Add(exact, big.NewInt(int64(r.IntN(5)-2)))
		if r.IntN(2) == 0 {
			exact.Neg(exact)
		}
		rat := new(big.Rat).SetInt(exact)
		switch r.IntN(4) {
		case 0:
			if exact.IsInt64() {
				return exact.Int64(), rat
			}
		case 1:
			if exact.IsUint64() {
				return exact.Uint64(), rat
			}
		case 2:
			f, _ := rat.Float64()
			f += float64(r.IntN(3)) / 4
			return f, new(big.Rat).SetFloat64(f)
		}
		return json.Number(exact.String()), rat
	}
	for range 100000 {
		a, ra := draw()
		b, rb := draw()
		got, err := value.Order(a, b)
		require.NoError(t, err)
		require.Equal(t, ra.Cmp(rb), got, "%T %v against %T %v", a, a, b, b)
	}
}

// A document can store a JSON object at any property, so this order ranks one, above every list.
func TestOrderStored(t *testing.T) {
	t.Parallel()
	m := immutable.WrapProperties
	negZero := math.Copysign(0, -1)
	assertLadder(t, value.OrderStored, [][]any{
		{nil, []any(nil), immutable.WrapSlice(nil), immutable.WrapProperties(nil)},
		{false},
		{true},
		{math.Inf(-1), float32(math.Inf(-1))},
		{lit("-1e1000000000")},
		{lit("-1e400")},
		{-math.MaxFloat64},
		{lit("-1.5e308")},
		{lit("-18446744073709551616")},
		{int64(-1), lit("-1")},
		{-1.0, lit("-1.0")},
		{lit("-1e-400")},
		{lit("-0")},
		{negZero, lit("-0.0")},
		{int64(0), uint64(0), lit("0")},
		{0.0, lit("0.0")},
		{lit("0e400")},
		{lit("1e-400")},
		{1e-7, lit("1e-7")},
		{0.1, float32(0.1), lit("0.1")},
		{lit("0.1000000000000000055511151231257827")},
		{
			lit("1"), 1, int8(1), int16(1), int32(1), int64(1), uint(1), uint8(1), uint16(1), uint32(1), uint64(1), uintptr(1),
			float32(1), namedInt64(1), namedUint64(1), namedFloat32(1), namedFloat64(1),
		},
		{1.0, lit("1.0")},
		{lit("10e-1")},
		{lit("1e0")},
		{1.5, lit("1.5"), namedFloat64(1.5)},
		{math.Pi, namedFloat64(math.Pi), lit("3.141592653589793")},
		{int8(7), uint64(7)},
		{uint64(math.MaxUint64), lit("18446744073709551615")},
		{lit("18446744073709551616")},
		{1e21, float32(1e21), lit("1e+21")},
		{lit("1e21")},
		{1.5e308, lit("1.5e+308")},
		{lit("1.5e308")},
		{math.MaxFloat64},
		{lit("1.7976931348623158e308")},
		{lit("2e308")},
		{wideLiteral},
		{lit("10e399")},
		{lit("1e400")},
		{lit("1.0000000000000000001e400")},
		{lit("1e1000000000")},
		{lit("1e1000000000000000000000")},
		{math.Inf(1)},
		{math.NaN(), namedFloat32(math.NaN())},
		{""},
		{"a"},
		{[]any{}, immutable.WrapSlice([]any{})},
		{[]any{int64(1)}},
		{[]any{1.0}},
		{[]any{"z"}},
		{[]any{m(object{"a": int64(1)})}, immutable.WrapSlice([]any{map[string]any{"a": int64(1)}})},
		{[]any{m(object{"a": int64(2)})}},
		{m(object{})},
		{m(object{"a": nil})},
		{m(object{"a": int64(1)})},
		{m(object{"a": int64(1), "b": []any{"x"}}), m(object{"b": []any{"x"}, "a": uint8(1)})},
		{m(object{"a": 1.0})},
		{m(object{"a": int64(2)})},
		{m(object{"a": 10.0})},
		{m(object{"a": map[string]any{"b": "x"}})},
		{m(object{"a": map[string]any{"b": "y"}})},
		{m(object{"b": int64(1)})},
	})
}

// The error names the pair of elements where the pair stands in a list or a map.
func TestOrder_AnUnrankedValueIsAnUnorderedError(t *testing.T) {
	t.Parallel()
	props := immutable.WrapProperties(map[string]any{"a": int64(1)})
	odd := struct{ S string }{"a"}
	for _, row := range []struct {
		name                    string
		order                   func(left, right any) (int, error)
		left, right             any
		unordLeft, unorderRight any
	}{
		{"TypeOrder", value.TypeOrder, odd, int64(1), odd, int64(1)},
		{"Order, left", value.Order, odd, int64(1), odd, int64(1)},
		{"Order, right", value.Order, nil, odd, nil, odd},
		{"Order, a map", value.Order, props, props, props, props},
		{"Order, inside lists", value.Order, []any{"a", props}, []any{"a", "x"}, props, "x"},
		{"OrderStored, left", value.OrderStored, odd, "a", odd, "a"},
		{"OrderStored, right of a map", value.OrderStored, props, odd, props, odd},
		{"OrderStored, left of a map", value.OrderStored, odd, props, odd, props},
		{
			"OrderStored, inside maps", value.OrderStored,
			immutable.WrapProperties(map[string]any{"a": odd}), props, odd, int64(1),
		},
	} {
		_, err := row.order(row.left, row.right)
		unordered, ok := errors.AsType[*value.UnorderedError](err)
		if assert.True(t, ok, "%s: %v", row.name, err) {
			assert.Equal(t, value.UnorderedError{Left: row.unordLeft, Right: row.unorderRight}, *unordered, row.name)
		}
	}
	_, err := value.Order(odd, nil)
	assert.EqualError(t, err, "value: unsupported type comparison between struct { S string } and <nil>")
}

func TestOrder_AValueOfNoFormIsRefused(t *testing.T) {
	t.Parallel()
	for name, r := range readings() {
		if r.strata != value.InvalidStrata {
			continue
		}
		for _, other := range []any{r.v, nil, "a", int64(1), []any{}} {
			_, err := value.Order(r.v, other)
			require.Error(t, err, "%s against %#v", name, other)
			_, err = value.Order(other, r.v)
			require.Error(t, err, "%#v against %s", other, name)
		}
	}
}

func TestTypeOrder(t *testing.T) {
	t.Parallel()
	assertLadder(t, value.TypeOrder, [][]any{
		{nil, []any(nil)},
		{false, true},
		{1, 3.14, uint64(1), lit("1e400")},
		{"a", "b"},
		{[]string{"a"}, []int{1}, immutable.WrapSlice([]any{})},
	})
}

func TestGetters(t *testing.T) {
	t.Parallel()
	for name, r := range readings() {
		i, ok := value.GetInt64(r.v)
		assert.Equal(t, r.integer, answer(i, ok), "GetInt64 of %s", name)
		u, ok := value.GetUint64(r.v)
		assert.Equal(t, r.unsigned, answer(u, ok), "GetUint64 of %s", name)
		f, ok := value.GetFloat64(r.v)
		sameValue(t, r.float, answer(f, ok), "GetFloat64 of "+name)

		b, ok := value.GetBool(r.v)
		_, isBool := r.scalar.(bool)
		assert.Equal(t, isBool, ok, "GetBool of %s", name)
		assert.Equal(t, isBool, b, "GetBool of %s", name)
		s, ok := value.GetString(r.v)
		text, isText := r.scalar.(string)
		assert.Equal(t, isText, ok, "GetString of %s", name)
		assert.Equal(t, text, s, "GetString of %s", name)
	}
}
