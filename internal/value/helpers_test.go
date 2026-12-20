package value_test

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/value"
	"github.com/simon-lentz/yammm/schema"
)

// A named type takes the kind and value of its base.
type (
	namedBool    bool
	namedInt     int
	namedInt8    int8
	namedInt16   int16
	namedInt32   int32
	namedInt64   int64
	namedUint    uint
	namedUint8   uint8
	namedUint16  uint16
	namedUint32  uint32
	namedUint64  uint64
	namedUintptr uintptr
	namedFloat32 float32
	namedFloat64 float64
	namedString  string
)

// MarshalJSON spells every namedString alike, which no reader of one may follow.
func (namedString) MarshalJSON() ([]byte, error) { return []byte(`"spelled"`), nil }

// constraintOf returns the constraint the DSL text c states. c can name the aliases Name, Count, Ratio and EventTime.
func constraintOf(t *testing.T, c string) schema.Constraint {
	t.Helper()
	return schematest.Constraint(
		t, c,
		"type Name = String", "type Count = Integer[1, _]", "type Ratio = Float", "type EventTime = Timestamp",
	)
}

var (
	wideLiteral = json.Number("1" + strings.Repeat("0", 400)) // an integer no float64 holds
	someTime    = time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	someUUID    = uuid.MustParse("0a35ef0f-9d40-4b6b-a0a1-0d1a5a0e1f2b")
)

// reading is what the package reads v as.
type reading struct {
	v        any
	strata   int
	scalar   any        // Scalar's answer, nil for none
	kind     value.Kind // Classify's kind and value
	norm     any
	integer  any // the answers of GetInt64, GetUint64 and GetFloat64, nil for none
	unsigned any
	float    any
}

// readings holds a value of every Go type the package tells apart, and a pointer to each.
func readings() map[string]reading {
	out := map[string]reading{
		"a bool":         {v: true, strata: value.BoolStrata, scalar: true, kind: value.BoolKind, norm: true},
		"a named bool":   {v: namedBool(true), strata: value.BoolStrata, scalar: true, kind: value.BoolKind, norm: true},
		"a string":       {v: "a", strata: value.StringStrata, scalar: "a", kind: value.StringKind, norm: "a"},
		"a named string": {v: namedString("a"), strata: value.StringStrata, scalar: "a", kind: value.StringKind, norm: "a"},
	}
	const maxInt64 uint64 = math.MaxInt64
	least, past := int64(math.MinInt64), maxInt64+1
	for _, r := range []struct{ v, named, scalar, integer, unsigned any }{
		{-7, namedInt(-7), int64(-7), int64(-7), nil},
		{int8(-128), namedInt8(-128), int64(-128), int64(-128), nil},
		{int16(-300), namedInt16(-300), int64(-300), int64(-300), nil},
		{int32(-70000), namedInt32(-70000), int64(-70000), int64(-70000), nil},
		{least, namedInt64(least), least, least, nil},
		{uint8(255), namedUint8(255), uint64(255), int64(255), uint64(255)},
		{uint16(65535), namedUint16(65535), uint64(65535), int64(65535), uint64(65535)},
		{uint32(1 << 31), namedUint32(1 << 31), uint64(1 << 31), int64(1 << 31), uint64(1 << 31)},
		{uint(maxInt64), namedUint(maxInt64), maxInt64, int64(maxInt64), maxInt64},
		{uint(past), namedUint(past), past, nil, past},
		{maxInt64, namedUint64(maxInt64), maxInt64, int64(maxInt64), maxInt64},
		{past, namedUint64(past), past, nil, past},
		{uintptr(maxInt64), namedUintptr(maxInt64), maxInt64, int64(maxInt64), maxInt64},
		{uintptr(past), namedUintptr(past), past, nil, past},
	} {
		for _, v := range []any{r.v, r.named} {
			norm := r.scalar
			if v == r.v {
				norm = v
			}
			out[fmt.Sprintf("the %T %v", v, v)] = reading{
				v: v, strata: value.NumericStrata, scalar: r.scalar, kind: value.IntKind, norm: norm, integer: r.integer, unsigned: r.unsigned,
			}
		}
	}
	for name, r := range map[string]struct {
		v, scalar any
		float     float64
	}{
		"a float32":       {float32(0.1), float32(0.1), float64(float32(0.1))},
		"a float64":       {1.5, 1.5, 1.5},
		"an infinity":     {math.Inf(-1), math.Inf(-1), math.Inf(-1)},
		"a named float32": {namedFloat32(0.1), float32(0.1), float64(float32(0.1))},
		"a named float64": {namedFloat64(3), 3.0, 3},
	} {
		out[name] = reading{v: r.v, strata: value.NumericStrata, scalar: r.scalar, kind: value.FloatKind, norm: r.scalar, float: r.float}
	}
	for _, r := range []reading{
		{v: lit("42"), kind: value.IntKind, norm: int64(42), integer: int64(42), unsigned: uint64(42), float: 42.0},
		{v: lit("-0"), kind: value.IntKind, norm: int64(0), integer: int64(0), float: math.Copysign(0, -1)},
		{v: lit("-1"), kind: value.IntKind, norm: int64(-1), integer: int64(-1), float: -1.0},
		{v: lit("9007199254740993"), kind: value.IntKind, norm: int64(9007199254740993), integer: int64(9007199254740993), unsigned: uint64(9007199254740993), float: 9007199254740992.0},
		{v: lit("9223372036854775808"), kind: value.IntKind, norm: lit("9223372036854775808"), unsigned: uint64(1 << 63), float: 9223372036854775808.0},
		{v: lit("18446744073709551616"), kind: value.IntKind, norm: lit("18446744073709551616"), float: 18446744073709551616.0},
		{v: lit("-9223372036854775809"), kind: value.IntKind, norm: lit("-9223372036854775809"), float: -9223372036854775808.0},
		{v: wideLiteral, kind: value.IntKind, norm: wideLiteral},
		{v: lit("2.5"), kind: value.FloatKind, norm: 2.5, float: 2.5},
		{v: lit("3.0"), kind: value.FloatKind, norm: 3.0, float: 3.0},
		{v: lit("1e2"), kind: value.FloatKind, norm: 100.0, float: 100.0},
		{v: lit("1E2"), kind: value.FloatKind, norm: 100.0, float: 100.0},
		{v: lit("1e400"), norm: lit("1e400")},
	} {
		r.strata, r.scalar = value.NumericStrata, r.v
		out["the literal "+string(r.v.(json.Number))] = r
	}
	for name, v := range map[string]any{
		"nil":                         nil,
		"a nil []any":                 []any(nil),
		"a nil []string":              []string(nil),
		"a nil map":                   map[string]any(nil),
		"a nil map keyed by integers": map[int]int(nil),
		"a nil immutable.Slice":       immutable.WrapSlice(nil),
		"a nil immutable.Properties":  immutable.WrapProperties(nil),
		"a nil immutable.Key":         immutable.WrapKey(nil),
	} {
		out[name] = reading{v: v, strata: value.NilStrata}
	}
	for name, v := range map[string]any{
		"an empty []any":             []any{},
		"a []any":                    []any{int64(1), "a"},
		"a []string":                 []string{"a"},
		"a []json.Number":            []json.Number{"1"},
		"an immutable.Slice":         immutable.WrapSlice([]any{int64(1)}),
		"an empty immutable.Slice":   immutable.WrapSlice([]any{}),
		"a []float64":                []float64{1, 2},
		"a []any holding a nil list": []any{[]any(nil)},
	} {
		out[name] = reading{v: v, strata: value.SliceStrata, norm: v}
	}
	type selfPointer *selfPointer
	var self selfPointer
	self = &self
	noForm := map[string]any{
		"a struct":                            struct{ S string }{"a"},
		"an array":                            [1]string{"a"},
		"a map":                               map[string]any{"a": int64(1)},
		"an empty map":                        map[string]any{},
		"a map keyed by integers":             map[int]string{1: "a"},
		"an immutable.Properties":             immutable.WrapProperties(map[string]any{"a": int64(1)}),
		"an immutable.Key":                    immutable.WrapKey([]any{"a"}),
		"a channel":                           make(chan int),
		"a nil channel":                       (chan int)(nil),
		"a function":                          func() {},
		"a nil function":                      (func())(nil),
		"a complex number":                    complex(1, 2),
		"a struct embedding a nil Slice":      struct{ immutable.Slice }{},
		"a struct embedding a nil Properties": struct{ immutable.Properties }{},
		"a struct embedding a nil Key":        struct{ immutable.Key }{},
		"a nil *string":                       (*string)(nil),
		"a nil *any":                          (*any)(nil),
		"a nil *time.Time":                    (*time.Time)(nil),
		"a pointer that points to itself":     self,
		"an unsafe.Pointer":                   unsafe.Pointer(&self),
		"a nil unsafe.Pointer":                unsafe.Pointer(nil),
	}
	for _, s := range notLiterals {
		noForm["the json.Number "+s] = json.Number(s)
	}
	for name, v := range noForm {
		out[name] = reading{v: v, norm: v}
	}
	for name, v := range map[string]any{"a time": someTime, "a uuid": someUUID} {
		out[name] = reading{v: v, norm: v, scalar: v}
	}
	pointers := map[string]any{}
	for name, r := range out {
		if r.v != nil {
			p := reflect.New(reflect.TypeOf(r.v))
			p.Elem().Set(reflect.ValueOf(r.v))
			pointers["a pointer to "+name] = p.Interface()
		}
		pointers["a pointer to an interface holding "+name] = &r.v
	}
	for name, p := range pointers {
		out[name] = reading{v: p, norm: p}
	}
	return out
}

// notLiterals holds text that strconv, or a reader that stops at the first bad byte, could take for a number.
var notLiterals = []string{
	"", "abc", "+5", "007", "1_000", "0x10", "0x1p4", ".5", "5.", "NaN", "Inf", "-Infinity", " 5", "5 ",
	"99999999999999999999x", "99999999999999999999 ", "-99999999999999999999e", "+99999999999999999999",
}

func lit(s string) json.Number { return json.Number(s) }

// sameValue checks that got is want, the sign of a zero included. assert.Equal compares no function.
func sameValue(t *testing.T, want, got any, msg ...any) {
	t.Helper()
	if reflect.ValueOf(want).Kind() != reflect.Func {
		assert.Equal(t, want, got, msg...)
	}
	assert.Equal(t, fmt.Sprintf("%#v", want), fmt.Sprintf("%#v", got), msg...)
}

// answer returns v when ok holds, and nil otherwise.
func answer[T any](v T, ok bool) any {
	if !ok {
		return nil
	}
	return v
}

// verdict is what v meets at a constraint. mismatch and broken are [value.Check]'s messages for another type and
// for a value outside the constraint, and stored and coerce are [value.Coerce]'s form or message.
type verdict struct {
	v, stored                any
	mismatch, broken, coerce string
}

// quotedLong is longText as a message shows it.
var (
	longText   = strings.Repeat("x", 100)
	quotedLong = `"` + longText[:32] + `"… (100 bytes)`
)

func inZone(seconds int) time.Time {
	return time.Date(2024, 1, 2, 3, 4, 5, 0, time.FixedZone("", seconds))
}

// rendered holds the verdicts of the kinds [value.Canonical] renders, which refuses with Coerce's message.
var rendered = map[string][]verdict{
	"UUID": uuidVerdicts(),
	"Date": {
		{v: "2024-01-15", stored: "2024-01-15"},
		{v: namedString("2024-01-15"), stored: "2024-01-15"},
		{v: someTime, stored: "2024-01-02"},
		{v: time.Date(2026, 8, 19, 0, 30, 0, 0, time.FixedZone("", 7200)), stored: "2026-08-19"},
		{v: time.Date(2026, 8, 18, 22, 30, 0, 0, time.UTC), stored: "2026-08-18"},
		{v: time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC), stored: "0000-01-01"},
		badDate("2024-1-15", `"2024-1-15"`),
		badDate("2024-01-5", `"2024-01-5"`),
		badDate("24-01-15", `"24-01-15"`),
		badDate("01/15/2024", `"01/15/2024"`),
		badDate("2024-01-15T12:00:00Z", `"2024-01-15T12:00:00Z"`),
		badDate(longText, quotedLong),
		{
			v:      time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC),
			broken: `invalid date format: "10000-01-01" (expected YYYY-MM-DD)`,
			coerce: `value: a time.Time renders as "10000-01-01", which is no YYYY-MM-DD date`,
		},
		{v: 20240115, mismatch: "expected date string or time.Time, got int", coerce: "value: cannot canonicalize int as a Date (want a string or time.Time)"},
		{v: someUUID, mismatch: "expected date string or time.Time, got uuid.UUID", coerce: "value: cannot canonicalize uuid.UUID as a Date (want a string or time.Time)"},
	},
	"Timestamp": {
		{v: "2024-01-15T10:30:00Z", stored: "2024-01-15T10:30:00Z"},
		{v: namedString("2024-01-15T10:30:00Z"), stored: "2024-01-15T10:30:00Z"},
		{v: "2024-01-15T10:30:00.123456789Z", stored: "2024-01-15T10:30:00.123456789Z"},
		{v: "2024-01-15T10:30:00.500Z", stored: "2024-01-15T10:30:00.5Z"},
		{v: "2024-01-15T10:30:00.000+23:00", stored: "2024-01-15T10:30:00+23:00"},
		{v: "2024-01-15T10:30:00+00:00", stored: "2024-01-15T10:30:00Z"},
		{v: "2024-01-15T10:30:00-00:00", stored: "2024-01-15T10:30:00Z"},
		{v: "2024-01-15T10:30:00+05:00", stored: "2024-01-15T10:30:00+05:00"},
		{v: "2024-01-15T10:30:00-23:59", stored: "2024-01-15T10:30:00-23:59"},
		{v: "2024-01-15T10:30:00+22:60", stored: "2024-01-15T10:30:00+23:00"},
		{v: someTime, stored: "2024-01-02T03:04:05Z"},
		{v: time.Time{}, stored: "0001-01-01T00:00:00Z"},
		{v: time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC), stored: "0000-01-01T00:00:00Z"},
		{v: time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC), stored: "9999-12-31T23:59:59Z"},
		{v: time.Date(2026, 8, 19, 12, 0, 0, 7, time.FixedZone("CEST", 7200)), stored: "2026-08-19T12:00:00.000000007+02:00"},
		{v: time.Date(2026, 8, 19, 12, 0, 0, 500000000, time.UTC), stored: "2026-08-19T12:00:00.5Z"},
		{v: inZone(2), stored: "2024-01-02T03:04:05Z"},
		{v: inZone(-59), stored: "2024-01-02T03:04:05Z"},
		{v: inZone(-62), stored: "2024-01-02T03:04:05-00:01"},
		{v: inZone(-(24*3600 - 1)), stored: "2024-01-02T03:04:05-23:59"},
		badTimestamp("2024-01-15", `"2024-01-15"`),
		badTimestamp(namedString("2024-01-15"), `"2024-01-15"`),
		badTimestamp("2024-01-15 10:30:00", `"2024-01-15 10:30:00"`),
		badTimestamp("2024-01-15T10:30:00", `"2024-01-15T10:30:00"`),
		badTimestamp("2024/01/15 10:30:00", `"2024/01/15 10:30:00"`),
		badTimestamp("2024-01-15T10:30:00+24:00", `"2024-01-15T10:30:00+24:00"`),
		badTimestamp("2024-01-15T10:30:00-24:59", `"2024-01-15T10:30:00-24:59"`),
		badTimestamp("2024-01-15T10:30:00+23:60", `"2024-01-15T10:30:00+23:60"`),
		badTimestamp("2024-01-15T10:30:00.123456789+24:00", `"2024-01-15T10:30:00.123456789+24"… (35 bytes)`),
		badTimestamp(longText, quotedLong),
		badTime(inZone(24*3600), `"2024-01-02T03:04:05+24:00"`),
		badTime(inZone(-25*3600), `"2024-01-02T03:04:05-25:00"`),
		badTime(time.Date(-1, 1, 1, 0, 0, 0, 0, time.UTC), `"-0001-01-01T00:00:00Z"`),
		badTime(time.Date(10000, 1, 1, 0, 0, 0, 123456789, time.FixedZone("", 19800)), `"10000-01-01T00:00:00.123456789+0"… (36 bytes)`),
		{v: 12345, mismatch: "expected timestamp string or time.Time, got int", coerce: "value: cannot canonicalize int as a Timestamp (want a string or time.Time)"},
	},
}

func badDate(v any, quoted string) verdict {
	return verdict{v: v, broken: "invalid date format: " + quoted + " (expected YYYY-MM-DD)", coerce: "value: " + quoted + " is not a YYYY-MM-DD date"}
}

func badTimestamp(v any, quoted string) verdict {
	return verdict{v: v, broken: "invalid timestamp format: " + quoted, coerce: "value: " + quoted + " is not an RFC 3339 timestamp"}
}

func badTime(v time.Time, quoted string) verdict {
	return verdict{v: v, broken: "invalid timestamp format: " + quoted, coerce: "value: a time.Time renders as " + quoted + ", which is no RFC 3339 timestamp"}
}

// [uuid.Parse] reads any 38 bytes that hold a UUID after the first and before the last.
func uuidVerdicts() []verdict {
	id := someUUID.String()
	out := []verdict{
		{v: 5, mismatch: "expected UUID string or uuid.UUID, got int", coerce: "value: cannot canonicalize int as a UUID (want a string or uuid.UUID)"},
		{v: someTime, mismatch: "expected UUID string or uuid.UUID, got time.Time", coerce: "value: cannot canonicalize time.Time as a UUID (want a string or uuid.UUID)"},
		{v: longText, broken: "invalid UUID: " + quotedLong, coerce: "value: " + quotedLong + " is not a UUID"},
		{v: "xyz", broken: `invalid UUID: "xyz"`, coerce: `value: "xyz" is not a UUID`},
		{v: uuid.Nil, stored: "00000000-0000-0000-0000-000000000000"},
	}
	for _, v := range []any{
		someUUID, id, namedString(id), strings.ToUpper(id), "{" + id + "}", "{" + strings.ToUpper(id) + "}",
		"urn:uuid:" + id, "URN:UUID:" + id, strings.ReplaceAll(id, "-", ""),
	} {
		out = append(out, verdict{v: v, stored: id})
	}
	for _, ends := range []string{"xy", "{x", "x}", "}{", "[]", "()", "  "} {
		bad := ends[:1] + id + ends[1:]
		quoted := `"` + bad[:32] + `"… (38 bytes)`
		out = append(out, verdict{v: bad, broken: "invalid UUID: " + quoted, coerce: "value: " + quoted + " is not a UUID"})
	}
	return out
}
