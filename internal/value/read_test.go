package value_test

import (
	"encoding/json"
	"fmt"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/value"
)

func TestRead(t *testing.T) {
	t.Parallel()
	for name, r := range readings() {
		want := r.v
		if _, ok := r.v.(json.Number); ok {
			want = r.norm
		}
		if r.strata != value.InvalidStrata || r.scalar != nil {
			sameValue(t, want, value.Read(r.v), name)
		}
	}
	for _, text := range notLiterals {
		assert.Equal(t, json.Number(text), value.Read(json.Number(text)))
	}
}

func TestRead_RewritesItsContainersInPlace(t *testing.T) {
	t.Parallel()
	inner := []any{lit("1.5"), map[string]any{"a": lit("2")}}
	in := map[string]any{"n": lit("7"), "s": inner}
	want := map[string]any{"n": int64(7), "s": []any{1.5, map[string]any{"a": int64(2)}}}
	out := value.Read(in).(map[string]any)
	assert.Equal(t, want, out)
	assert.Equal(t, want["s"], inner)
	out["added"] = true
	assert.Contains(t, in, "added")

	for _, constraint := range []string{"List<Float>", "Vector[1]"} {
		list := []any{lit("1")}
		value.ReadAt(list, constraintOf(t, constraint))
		assert.Equal(t, []any{1.0}, list, constraint)
	}
}

func TestRead_HasNoDepthBound(t *testing.T) {
	t.Parallel()
	var deep, want any = lit("99"), int64(99)
	for range 1000 {
		deep, want = []any{deep}, []any{want}
	}
	assert.Equal(t, want, value.Read(deep))
}

func TestReadAt(t *testing.T) {
	t.Parallel()
	negZero := math.Copysign(0, -1)
	for _, row := range []struct {
		constraint string
		v, want    any
	}{
		{"Float", lit("5"), 5.0},
		{"Float", lit("-0"), negZero},
		{"Float", lit("9007199254740993"), 9007199254740992.0},
		{"Float", lit("99999999999999999999"), 1e20},
		{"Float", lit("1e400"), lit("1e400")},
		{"Float", lit("+5"), lit("+5")},
		{"Float", lit("NaN"), lit("NaN")},
		{"Float", int64(9007199254740993), 9007199254740992.0},
		{"Float", []any{lit("1")}, []any{int64(1)}},
		{"Ratio", lit("7"), 7.0},
		{"Integer", lit("5"), int64(5)},
		{"Integer", lit("-0"), int64(0)},
		{"Integer", int64(3), int64(3)},
		{"Integer", lit("9223372036854775808"), lit("9223372036854775808")},
		{"String", []any{lit("1")}, []any{int64(1)}},
		{"Vector[3]", []any{lit("3"), lit("-0"), []any{lit("4")}}, []any{3.0, negZero, []any{int64(4)}}},
		{"Vector[1]", []any{int64(3)}, []any{3.0}},
		{"Vector[1]", "v", "v"},
		{"Vector[1]", map[string]any{"a": lit("1")}, map[string]any{"a": int64(1)}},
		{"List<Float>", []any{lit("1"), lit("2.5")}, []any{1.0, 2.5}},
		{"List<List<Float>>", []any{[]any{lit("1")}}, []any{[]any{1.0}}},
		{"List<Integer>", []any{lit("1"), lit("18446744073709551616")}, []any{int64(1), lit("18446744073709551616")}},
		{"List<Float>", map[string]any{"a": lit("1")}, map[string]any{"a": int64(1)}},
	} {
		msg := fmt.Sprintf("%#v at %s", row.v, row.constraint)
		sameValue(t, row.want, value.ReadAt(row.v, constraintOf(t, row.constraint)), msg)
	}
}
