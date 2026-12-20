package value_test

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/value"
)

// assertVerdict checks what Check and Coerce make of one value.
func assertVerdict(t *testing.T, constraint string, row verdict) {
	t.Helper()
	c := constraintOf(t, constraint)
	msg := fmt.Sprintf("%.100q at %s", fmt.Sprintf("%#v", row.v), constraint)
	err := value.Check(row.v, c)
	if row.mismatch == "" && row.broken == "" {
		require.NoError(t, err, msg)
	} else {
		refusal, ok := errors.AsType[*value.CheckError](err)
		require.True(t, ok, "%s: %v", msg, err)
		want := value.CheckError{Kind: value.KindTypeMismatch, Msg: row.mismatch}
		if row.broken != "" {
			want = value.CheckError{Kind: value.KindConstraintFail, Msg: row.broken}
		}
		assert.Equal(t, want, *refusal, msg)
	}
	stored, err := value.Coerce(row.v, c)
	sameValue(t, row.stored, stored, msg)
	if row.coerce != "" {
		require.EqualError(t, err, row.coerce, msg)
		return
	}
	require.NoError(t, err, msg)
	again, err := value.Coerce(stored, c)
	require.NoError(t, err, msg)
	sameValue(t, stored, again, msg)
	if row.broken == "" {
		require.NoError(t, value.Check(stored, c), msg)
	}
}

func TestCheckAndCoerce_Scalars(t *testing.T) {
	t.Parallel()
	for constraint, verdicts := range map[string][]verdict{
		"String": {
			{v: "hello", stored: "hello"},
			{v: "", stored: ""},
			{v: "a\ufffdé", stored: "a\ufffdé"},
			{v: namedString("é"), stored: "é"},
			{v: 5, mismatch: "expected string, got int", coerce: "cannot coerce int to string"},
			{v: lit("5"), mismatch: "expected string, got json.Number", coerce: "cannot coerce json.Number to string"},
			{v: []any{"a"}, mismatch: "expected string, got []interface {}", coerce: "cannot coerce []interface {} to string"},
		},
		"String[2, 3]": {
			{v: "é", stored: "é", broken: "string length 1 is less than minimum 2"},
			{v: namedString("é"), stored: "é", broken: "string length 1 is less than minimum 2"},
			{v: "éé", stored: "éé"},
			{v: "ééé", stored: "ééé"},
			{v: "abcd", stored: "abcd", broken: "string length 4 exceeds maximum 3"},
		},
		"Name": {
			{v: "a", stored: "a"},
			{v: 5, mismatch: "expected string, got int", coerce: "cannot coerce int to string"},
		},
		"Boolean": {
			{v: true, stored: true},
			{v: namedBool(false), stored: false},
			{v: 1, mismatch: "expected boolean, got int", coerce: "cannot coerce int to bool"},
			{v: "true", mismatch: "expected boolean, got string", coerce: "cannot coerce string to bool"},
		},
		`Enum["red", "a\nb"]`: {
			{v: "red", stored: "red"},
			{v: namedString("a\nb"), stored: "a\nb"},
			{v: "RED", stored: "RED", broken: `value "RED" not in enum ["red" "a\nb"]`},
			{v: namedString("RED"), stored: "RED", broken: `value "RED" not in enum ["red" "a\nb"]`},
			{v: longText, stored: longText, broken: "value " + quotedLong + ` not in enum ["red" "a\nb"]`},
			{v: 1, mismatch: "expected string for enum, got int", coerce: "cannot coerce int to string"},
		},
		`Enum["` + longText + `", "b"]`: {
			{v: "c", stored: "c", broken: `value "c" not in enum ["` + longText + `" "b"]`},
		},
		`Pattern["b+"]`: {
			{v: "b", stored: "b"},
			{v: "abbc", stored: "abbc"},
			{v: namedString("b"), stored: "b"},
			{v: "ac", stored: "ac", broken: `value "ac" does not match pattern "b+"`},
			{v: namedString("ac"), stored: "ac", broken: `value "ac" does not match pattern "b+"`},
			{v: longText, stored: longText, broken: "value " + quotedLong + ` does not match pattern "b+"`},
			{v: 1, mismatch: "expected string for pattern, got int", coerce: "cannot coerce int to string"},
		},
		`Pattern["^a\n\x1b` + longText + `$"]`: {
			{v: "b", stored: "b", broken: `value "b" does not match pattern "^a\n\x1b` + longText + `$"`},
		},
		`Pattern["^[A-Z]{2}-\\d{4}$"]`: {
			{v: "AB-1234", stored: "AB-1234"},
			{v: "ABC-12345", stored: "ABC-12345", broken: `value "ABC-12345" does not match pattern "^[A-Z]{2}-\\d{4}$"`},
		},
	} {
		for _, row := range verdicts {
			assertVerdict(t, constraint, row)
		}
	}
	for constraint, verdicts := range rendered {
		for _, row := range verdicts {
			assertVerdict(t, constraint, row)
		}
	}
}

func TestCheckAndCoerce_Numbers(t *testing.T) {
	t.Parallel()
	const notFinite = "float value is not finite (NaN or Inf)"
	const coerceNotFinite = "cannot coerce non-finite float (NaN or Inf)"
	thirtyTwo := "1" + strings.Repeat("0", 31)
	noFloat := func(v any) verdict {
		return verdict{v: v, mismatch: fmt.Sprintf("expected float, got %T", v), coerce: fmt.Sprintf("cannot coerce %T to float64", v)}
	}
	noFloat64Holds := func(v any, shown string) verdict {
		return verdict{v: v, mismatch: "expected float, got a number no float64 holds: " + shown, coerce: "cannot coerce " + shown + " to float64: no finite float64 holds it"}
	}
	notFloatLiteral := func(v any, quoted string) verdict {
		return verdict{v: v, mismatch: "expected float, got a json.Number that is no JSON number literal: " + quoted, coerce: "cannot coerce json.Number " + quoted + " to float64: no JSON number literal"}
	}
	isFloat := func(v any, shown string) verdict {
		return verdict{v: v, mismatch: "expected integer, got float " + shown, coerce: "cannot coerce float " + shown + " to int64"}
	}
	isWide := func(v any, shown string) verdict {
		return verdict{v: v, mismatch: "expected integer, got an integer outside the int64 range: " + shown, coerce: "cannot coerce integer " + shown + " outside the int64 range to int64"}
	}
	noInteger := func(v any) verdict {
		return verdict{v: v, mismatch: fmt.Sprintf("expected integer, got %T", v), coerce: fmt.Sprintf("cannot coerce %T to int64", v)}
	}
	notIntegerLiteral := func(v any, quoted string) verdict {
		return verdict{v: v, mismatch: "expected integer, got a json.Number that is no JSON number literal: " + quoted, coerce: "cannot coerce json.Number " + quoted + " to int64: no JSON number literal"}
	}
	for constraint, verdicts := range map[string][]verdict{
		"Integer": {
			{v: int64(math.MinInt64), stored: int64(math.MinInt64)},
			{v: int16(-32768), stored: int64(-32768)},
			{v: uint8(255), stored: int64(255)},
			{v: uint64(math.MaxInt64), stored: int64(math.MaxInt64)},
			{v: namedInt64(42), stored: int64(42)},
			{v: namedUint64(5), stored: int64(5)},
			{v: lit("5"), stored: int64(5)},
			{v: lit("-0"), stored: int64(0)},
			isFloat(3.0, "3.0"),
			isFloat(float32(7), "7.0"),
			isFloat(float32(0.1), "0.1"),
			isFloat(namedFloat32(1.1), "1.1"),
			isFloat(-1e19, "-10000000000000000000.0"),
			isFloat(1e21, "1e+21"),
			isFloat(math.NaN(), "NaN"),
			isFloat(math.Inf(1), "+Inf"),
			isFloat(lit("42.0"), "42.0"),
			isFloat(lit("1e2"), "100.0"),
			isFloat(lit("2.5"), "2.5"),
			isFloat(lit("20000000000000000000E-10"), "2000000000.0"),
			isFloat(lit("100000000000000000000.5"), "100000000000000000000.0"),
			isFloat(lit("18446744073709551616e-18"), "18.446744073709553"),
			isWide(uint64(1<<63), "9223372036854775808"),
			isWide(namedUint64(1<<63), "9223372036854775808"),
			isWide(lit("9223372036854775808"), "9223372036854775808"),
			isWide(lit("-9223372036854775809"), "-9223372036854775809"),
			isWide(lit(thirtyTwo), thirtyTwo),
			isWide(lit(thirtyTwo+"0"), thirtyTwo+"… (33 bytes)"),
			isWide(lit("9"+strings.Repeat("0", 100000)), "9"+strings.Repeat("0", 31)+"… (100001 bytes)"),
			{
				v: lit("1e400"), mismatch: "expected integer, got a number no float64 holds: 1e400",
				coerce: "cannot coerce 1e400 to int64: no finite float64 holds it",
			},
			{
				v: lit(thirtyTwo + ".5e400"), mismatch: "expected integer, got a number no float64 holds: " + thirtyTwo + "… (38 bytes)",
				coerce: "cannot coerce " + thirtyTwo + "… (38 bytes) to int64: no finite float64 holds it",
			},
			notIntegerLiteral(lit(""), `""`),
			notIntegerLiteral(lit("abc"), `"abc"`),
			notIntegerLiteral(lit(longText), quotedLong),
			notIntegerLiteral(lit("99999999999999999999x"), `"99999999999999999999x"`),
			notIntegerLiteral(lit("99999999999999999999\x1b[2J"), `"99999999999999999999\x1b[2J"`),
			noInteger("5"),
			noInteger(true),
			noInteger(struct{}{}),
		},
		"Integer[10, 100]": {
			{v: int64(9), stored: int64(9), broken: "integer 9 is less than minimum 10"},
			{v: int64(10), stored: int64(10)},
			{v: int64(100), stored: int64(100)},
			{v: uint8(101), stored: int64(101), broken: "integer 101 exceeds maximum 100"},
			isFloat(50.0, "50.0"),
		},
		"Integer[_, 100]": {{v: int64(-1000), stored: int64(-1000)}},
		"Integer[0, _]":   {{v: int64(1000), stored: int64(1000)}},
		"Count": {
			{v: int32(1), stored: int64(1)},
			{v: int64(0), stored: int64(0), broken: "integer 0 is less than minimum 1"},
			noInteger("1"),
		},
		"Float": {
			{v: 1.5, stored: 1.5},
			{v: float32(0.1), stored: float64(float32(0.1))},
			{v: namedFloat32(1.5), stored: 1.5},
			{v: namedFloat64(2.5), stored: 2.5},
			{v: int64(3), stored: 3.0},
			{v: namedInt64(3), stored: 3.0},
			{v: namedUint64(5), stored: 5.0},
			{v: uint64(1<<63 + 5), stored: 9223372036854775808.0},
			{v: ^uintptr(0), stored: 18446744073709551616.0},
			{v: math.MaxFloat64, stored: math.MaxFloat64},
			{v: 1e-308, stored: 1e-308},
			{v: lit("2.5"), stored: 2.5},
			{v: lit("5"), stored: 5.0},
			{v: lit("-0"), stored: math.Copysign(0, -1)},
			{v: lit("99999999999999999999"), stored: 1e20},
			{v: math.NaN(), broken: notFinite, coerce: coerceNotFinite},
			{v: math.Inf(1), broken: notFinite, coerce: coerceNotFinite},
			{v: math.Inf(-1), broken: notFinite, coerce: coerceNotFinite},
			noFloat64Holds(lit("1e400"), "1e400"),
			noFloat64Holds(lit("-1.5E999"), "-1.5E999"),
			noFloat64Holds(wideLiteral, thirtyTwo+"… (401 bytes)"),
			notFloatLiteral(lit("0x1p5000"), `"0x1p5000"`),
			notFloatLiteral(lit("1_0e400"), `"1_0e400"`),
			notFloatLiteral(lit("NaN"), `"NaN"`),
			notFloatLiteral(lit("-Infinity"), `"-Infinity"`),
			notFloatLiteral(lit(longText), quotedLong),
			notFloatLiteral(lit("a"+strings.Repeat("é", 20)), `"a`+strings.Repeat("é", 15)+`"… (41 bytes)`),
			noFloat("3.14"),
			noFloat(true),
		},
		"Float[0, 1]": {
			{v: -0.5, stored: -0.5, broken: "float -0.5 is less than minimum 0"},
			{v: 0.0, stored: 0.0},
			{v: 1.0, stored: 1.0},
			{v: 1.5, stored: 1.5, broken: "float 1.5 exceeds maximum 1"},
			{v: int64(5), stored: 5.0, broken: "float 5 exceeds maximum 1"},
			{v: uint64(math.MaxUint64), stored: 18446744073709551616.0, broken: "float 1.8446744073709552e+19 exceeds maximum 1"},
			{v: math.NaN(), broken: notFinite, coerce: coerceNotFinite},
			noFloat("5"),
		},
		"Ratio": {{v: int64(42), stored: 42.0}},
	} {
		for _, row := range verdicts {
			assertVerdict(t, constraint, row)
		}
	}
}

func TestCheckAndCoerce_Collections(t *testing.T) {
	t.Parallel()
	text, f := "b", 2.5
	vector := func(v any) verdict {
		return verdict{v: v, mismatch: fmt.Sprintf("expected a slice for vector, got %T", v), coerce: fmt.Sprintf("cannot coerce %T to []float64", v)}
	}
	list := func(v any) verdict {
		refused := fmt.Sprintf("expected a slice for list, got %T", v)
		return verdict{v: v, mismatch: refused, coerce: refused}
	}
	for constraint, verdicts := range map[string][]verdict{
		"Vector[2]": {
			{v: []any{1.5, 2.5}, stored: []float64{1.5, 2.5}},
			{v: []any{namedInt(1), lit("2.5")}, stored: []float64{1, 2.5}},
			{v: []any{lit("99999999999999999999"), int64(1)}, stored: []float64{1e20, 1}},
			{v: []float32{1.5, 2.5}, stored: []float64{1.5, 2.5}},
			{v: immutable.WrapSlice([]any{1.5, 2.5}), stored: []float64{1.5, 2.5}},
			{v: []any{1.0}, stored: []float64{1}, broken: "vector has 1 elements, expected 2"},
			{v: []any{}, stored: []float64{}, broken: "vector has 0 elements, expected 2"},
			{v: []any{1.0, 2.0, 3.0}, stored: []float64{1, 2, 3}, broken: "vector has 3 elements, expected 2"},
			{
				v: []any{1.0, math.NaN()}, broken: "vector element [1]: float value is not finite (NaN or Inf)",
				coerce: "vector element [1]: cannot coerce non-finite float (NaN or Inf)",
			},
			{
				v: []any{"x", 1.0}, mismatch: "vector element [0]: expected float, got string",
				coerce: "vector element [0]: cannot coerce string to float64",
			},
			{
				v: []any{1.0, nil}, mismatch: "vector element [1]: expected float, got null",
				coerce: "vector element [1]: expected float, got null",
			},
			{
				v: []any{1.5, &f}, mismatch: "vector element [1]: expected float, got *float64",
				coerce: "vector element [1]: cannot coerce *float64 to float64",
			},
			{
				v: []any{wideLiteral, int64(1)}, mismatch: "vector element [0]: expected float, got a number no float64 holds: 1" + strings.Repeat("0", 31) + "… (401 bytes)",
				coerce: "vector element [0]: cannot coerce 1" + strings.Repeat("0", 31) + "… (401 bytes) to float64: no finite float64 holds it",
			},
			vector("not a vector"),
			vector([2]float64{1, 2}),
		},
		"List<String>": {
			{v: []any{}, stored: []any{}},
			{v: []any{"a", namedString("b")}, stored: []any{"a", "b"}},
			{v: []string{"a"}, stored: []any{"a"}},
			{v: immutable.WrapSlice([]any{"a", "b"}), stored: []any{"a", "b"}},
			{v: []any{"a", nil}, mismatch: "element [1]: expected string, got null", coerce: "element [1]: expected string, got null"},
			{v: []any{"a", 5}, mismatch: "element [1]: expected string, got int", coerce: "element [1]: cannot coerce int to string"},
			{v: []any{"a", &text}, mismatch: "element [1]: expected string, got *string", coerce: "element [1]: cannot coerce *string to string"},
			{v: []*string{nil}, mismatch: "element [0]: expected string, got *string", coerce: "element [0]: cannot coerce *string to string"},
			list("12"),
			list([2]string{"a", "b"}),
			list(someUUID),
		},
		"List<Name>": {
			{v: []any{"a", nil}, mismatch: "element [1]: expected string, got null", coerce: "element [1]: expected string, got null"},
		},
		"List<String>[1, 2]": {
			{v: []any{}, stored: []any{}, broken: "list length 0 is less than minimum 1"},
			{v: []any{"a"}, stored: []any{"a"}},
			{v: []any{"a", "b"}, stored: []any{"a", "b"}},
			{v: []any{"a", "b", "c"}, stored: []any{"a", "b", "c"}, broken: "list length 3 exceeds maximum 2"},
		},
		"List<String[_, 2]>": {
			{v: []any{"ab", "abc"}, stored: []any{"ab", "abc"}, broken: "element [1]: string length 3 exceeds maximum 2"},
		},
		"List<Integer>": {
			{v: []any{lit("1"), int32(2)}, stored: []any{int64(1), int64(2)}},
			{v: []any{int64(1), 2.0}, mismatch: "element [1]: expected integer, got float 2.0", coerce: "element [1]: cannot coerce float 2.0 to int64"},
		},
		"List<Float>": {{v: []any{float32(1.5), 2}, stored: []any{1.5, 2.0}}},
		"List<List<Integer>>": {
			{v: []any{[]int{1, 2}, []any{int64(3)}}, stored: []any{[]any{int64(1), int64(2)}, []any{int64(3)}}},
			{v: []any{"x"}, mismatch: "element [0]: expected a slice for list, got string", coerce: "element [0]: expected a slice for list, got string"},
			{v: []any{[]any{int64(1), "x"}}, mismatch: "element [0]: element [1]: expected integer, got string", coerce: "element [0]: element [1]: cannot coerce string to int64"},
		},
		"List<Date>": {{v: []any{someTime}, stored: []any{"2024-01-02"}}},
	} {
		for _, row := range verdicts {
			assertVerdict(t, constraint, row)
		}
	}
}

// everyKind holds a constraint of each kind, and an alias.
var everyKind = []string{
	"String", "Integer", "Float", "Boolean", "Timestamp", "Date", "UUID", `Enum["a", "b"]`, `Pattern["a"]`, "Vector[2]",
	"List<String>", "Name",
}

func TestCheckAndCoerce_NoKindReadsAPointerOrRefusesAnAbsentValue(t *testing.T) {
	t.Parallel()
	for _, constraint := range everyKind {
		c := constraintOf(t, constraint)
		for name, r := range readings() {
			err := value.Check(r.v, c)
			stored, coerceErr := value.Coerce(r.v, c)
			switch {
			case r.strata == value.NilStrata:
				require.NoError(t, err, "%s at %s", name, constraint)
				require.NoError(t, coerceErr, "%s at %s", name, constraint)
				assert.Nil(t, stored, "%s at %s", name, constraint)
			case reflect.TypeOf(r.v).Kind() == reflect.Pointer:
				refusal, ok := errors.AsType[*value.CheckError](err)
				require.True(t, ok, "%s at %s: %v", name, constraint, err)
				assert.Equal(t, value.KindTypeMismatch, refusal.Kind, "%s at %s", name, constraint)
				assert.True(t, strings.HasSuffix(refusal.Msg, fmt.Sprintf(", got %T", r.v)), refusal.Msg)
				require.Error(t, coerceErr, "%s at %s", name, constraint)
				assert.Nil(t, stored, "%s at %s", name, constraint)
			}
		}
	}
}

// A message shows at most 32 bytes of the value, in whole characters.
func TestCheckAndCoerce_TextThatIsNotUTF8IsRefused(t *testing.T) {
	t.Parallel()
	thirtyOne := strings.Repeat("a", 31)
	for _, row := range []struct {
		v      any
		quoted string
	}{
		{"a\xffb", `"a\xffb"`},
		{namedString("a\xffb"), `"a\xffb"`},
		{"é\xff", `"é\xff"`},
		{thirtyOne + "\xff", `"` + thirtyOne + `\xff"`},
		{thirtyOne + "\xffb", `"` + thirtyOne + `\xff"… (33 bytes)`},
		{strings.Repeat("a", 100000) + "\xff", `"` + thirtyOne + `a"… (100001 bytes)`},
		{thirtyOne + "é\xff", `"` + thirtyOne + `"… (34 bytes)`},
		{thirtyOne + "\ufffd\xff", `"` + thirtyOne + `"… (35 bytes)`},
		{strings.Repeat("\xff", 40), `"` + strings.Repeat(`\xff`, 32) + `"… (40 bytes)`},
	} {
		for constraint, want := range map[string]string{
			"String":           "string",
			"Name":             "string",
			`Pattern["^a.b$"]`: "string for pattern",
			`Enum["a", "b"]`:   "string for enum",
			"Date":             "date string or time.Time",
			"Timestamp":        "timestamp string or time.Time",
			"UUID":             "UUID string or uuid.UUID",
		} {
			assertVerdict(t, constraint, verdict{
				v: row.v, mismatch: "expected " + want + ", got a string that is not valid UTF-8: " + row.quoted,
				coerce: "cannot coerce a string that is not valid UTF-8: " + row.quoted,
			})
		}
	}
}

type (
	generatedDate struct{ time.Time }
	namedTime     struct{ At time.Time }
	timeNamedTime struct{ Time time.Time }
	timeAlias     = time.Time
	aliasEmbed    struct{ timeAlias }
	otherEmbed    struct{ fmt.Stringer }
	timeAndMore   struct {
		time.Time
		X int
	}
)

// A struct that holds a time.Time in any other way has no .Time to pass, so its refusal gives no such advice.
func TestCheck_AGeneratedTimeTypeIsToldToPassItsTime(t *testing.T) {
	t.Parallel()
	const advice = " (pass a generated type's .Time)"
	type Time struct{}
	type anotherTime struct{ Time }
	for _, row := range []struct {
		v      any
		advice string
	}{
		{generatedDate{someTime}, advice},
		{&generatedDate{someTime}, advice},
		{(*generatedDate)(nil), ""},
		{namedTime{someTime}, ""},
		{timeNamedTime{someTime}, ""},
		{aliasEmbed{someTime}, ""},
		{otherEmbed{}, ""},
		{anotherTime{}, ""},
		{timeAndMore{Time: someTime}, ""},
		{&timeAndMore{Time: someTime}, ""},
	} {
		for constraint, want := range map[string]string{"Date": "date", "Timestamp": "timestamp"} {
			assertVerdict(t, constraint, verdict{
				v: row.v, mismatch: fmt.Sprintf("expected %s string or time.Time%s, got %T", want, row.advice, row.v),
				coerce: fmt.Sprintf("value: cannot canonicalize %T as a %s (want a string or time.Time)", row.v, constraint),
			})
		}
	}
}

// A UUID refusal looks for no generated type, so it is the measure. Under -race fmt's pool drops part of what it
// holds, so a count varies.
func TestCheck_ATimeRefusalAllocatesNoMoreThanAUUIDRefusal(t *testing.T) {
	raceskip.Skip(t)
	fields := make([]reflect.StructField, 300)
	for i := range fields {
		fields[i] = reflect.StructField{Name: fmt.Sprintf("F%d", i), Type: reflect.TypeFor[int]()}
	}
	wide := reflect.New(reflect.StructOf(fields))
	id := constraintOf(t, "UUID")
	for _, constraint := range []string{"Date", "Timestamp"} {
		c := constraintOf(t, constraint)
		for _, v := range []any{
			5, true, []any{}, wide.Elem().Interface(), wide.Interface(), (*generatedDate)(nil), generatedDate{someTime}, &generatedDate{someTime},
		} {
			want := testing.AllocsPerRun(100, func() { _ = value.Check(v, id) })
			got := testing.AllocsPerRun(100, func() { _ = value.Check(v, c) })
			assert.LessOrEqual(t, got, want, "%T at %s", v, constraint)
		}
	}
}

// Under -race regexp's pool drops what it holds, so a match allocates.
func TestCheck_APatternAllocatesNothing(t *testing.T) {
	raceskip.Skip(t)
	c := constraintOf(t, `Pattern["^a"]`)
	var text any = "ab"
	assert.Zero(t, testing.AllocsPerRun(100, func() { _ = value.Check(text, c) }))
}

// A []float64 is the stored form of a Vector: the check reads it in place, and the coercion copies it once.
func TestCheckAndCoerce_AStoredVectorCostsOneCopy(t *testing.T) {
	raceskip.Skip(t)
	c := constraintOf(t, "Vector[1536]")
	stored := make([]float64, 1536)
	var v any = stored
	form := testing.AllocsPerRun(100, func() { _ = value.Absent(v) })
	assert.InDelta(t, form, testing.AllocsPerRun(100, func() { _ = value.Check(v, c) }), 0)
	// The copy, and the box of its slice header.
	assert.InDelta(t, form+2, testing.AllocsPerRun(100, func() { _, _ = value.Coerce(v, c) }), 0)
	got, err := value.Coerce(v, c)
	require.NoError(t, err)
	assert.NotSame(t, &stored[0], &got.([]float64)[0])
}

func TestCheckAndCoerce_AStoredVectorIsJudgedAsAList(t *testing.T) {
	t.Parallel()
	c := constraintOf(t, "Vector[3]")
	for _, stored := range [][]float64{
		{},
		{1, 2},
		{1, 2, 3, 4},
		{1, 2.5, -3},
		{1, math.NaN(), 3},
		{1, 2, math.Inf(-1)},
		{math.Inf(1), math.NaN(), 0},
		{math.Copysign(0, -1), math.MaxFloat64, math.SmallestNonzeroFloat64},
	} {
		list := make([]any, len(stored))
		for i, f := range stored {
			list[i] = f
		}
		assert.Equal(t, value.Check(list, c), value.Check(stored, c), "%v", stored)
		want, wantErr := value.Coerce(list, c)
		got, gotErr := value.Coerce(stored, c)
		sameValue(t, want, got)
		assert.Equal(t, fmt.Sprint(wantErr), fmt.Sprint(gotErr), "%v", stored)
	}
}
