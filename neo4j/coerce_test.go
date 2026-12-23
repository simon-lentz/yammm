package neo4j_test

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/neo4j/neo4j-go-driver/v6/neo4j/dbtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

type (
	namedText  string
	namedInt   int32
	namedFloat float32
	namedFlag  bool
)

func valueTypes(t *testing.T, s schema.Schema) neo4j.ParamTypes {
	t.Helper()
	typ, ok := s.Type("Value")
	require.True(t, ok)
	return neo4j.ParamTypesForType(typ)
}

const (
	dawn   = "2024-01-02T03:04:05Z"
	someID = "12345678-1234-1234-1234-123456789abc"
)

// CoerceParams sends, for a value as a caller holds it, what NodeQueries sends for that value once validated.
func TestCoercion_SendsOneFormOnBothPaths(t *testing.T) {
	t.Parallel()
	s := loadFixture(t, "values")
	types := valueTypes(t, s)
	newYork, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	at := func(offset int) time.Time { return time.Date(2024, 1, 2, 3, 4, 5, 0, time.FixedZone("X", offset)) }
	for _, tc := range []struct {
		property string
		given    []any
		want     any
	}{
		{"s", []any{"abc", namedText("abc")}, "abc"},
		{"s", []any{"\x00"}, "\x00"},
		{"text", []any{"", namedText("")}, ""},
		{"text", []any{"\uFFFD é✓"}, "\uFFFD é✓"},
		{"ls", []any{[]any{"", "\uFFFD é✓"}}, []string{"", "\uFFFD é✓"}},
		{"i", []any{5, int8(5), int16(5), int32(5), int64(5), uint(5), uint8(5), uint16(5), uint32(5), uint64(5), uintptr(5), namedInt(5), json.Number("5")}, int64(5)},
		{"f", []any{5, int8(5), int16(5), int32(5), int64(5), uint(5), uint8(5), uint16(5), uint32(5), uint64(5), float32(5), 5.0, namedFloat(5), json.Number("5"), json.Number("5.0")}, 5.0},
		{"f", []any{json.Number("0.1")}, 0.1},
		{"f", []any{json.Number("99999999999999999999")}, 1e20},
		{"share", []any{0.5}, 0.5},
		{"b", []any{true, namedFlag(true)}, true},
		{"b", []any{false}, false},
		{"u", []any{someID, "12345678-1234-1234-1234-123456789ABC", "{12345678-1234-1234-1234-123456789ABC}", uuid.MustParse(someID)}, someID},
		{"e", []any{"a", namedText("a")}, "a"},
		{"p", []any{"axb"}, "axb"},

		// The driver sends a time.Time in a location named Offset as its offset alone.
		{"ts", []any{dawn, "2024-01-02T03:04:05+00:00", "2024-01-02T03:04:05-00:00", at(0), at(0).UTC()}, instant(dawn)},
		{"ts", []any{"2024-01-02T03:04:05.123456789+02:00"}, instant("2024-01-02T03:04:05.123456789+02:00")},
		{"ts", []any{"2024-07-02T23:04:05-04:00", time.Date(2024, 7, 2, 23, 4, 5, 0, newYork)}, instant("2024-07-02T23:04:05-04:00")},
		{"ts", []any{at(3600), time.Date(2024, 1, 2, 3, 4, 5, 0, time.FixedZone("Offset", 3600))}, instant("2024-01-02T03:04:05+01:00")},
		// The stored text holds the offset in whole minutes.
		{"ts", []any{at(3600 + 59)}, instant("2024-01-02T03:04:05+01:00")},
		{"ts", []any{"2024-01-02T03:04:05+18:00", at(18 * 3600), at(18*3600 + 59)}, instant("2024-01-02T03:04:05+18:00")},
		{"ts", []any{"2024-01-02T03:04:05-18:00", at(-18 * 3600), at(-18*3600 - 59)}, instant("2024-01-02T03:04:05-18:00")},

		// A date is the wall clock's, with no time of day.
		{"d", []any{"1969-07-20", time.Date(1969, 7, 20, 18, 0, 0, 0, time.UTC), time.Date(1969, 7, 20, 23, 0, 0, 0, newYork)}, date("1969-07-20")},

		{"v", []any{[]any{1.0, 2.5}, []any{int64(1), 2.5}, []float64{1, 2.5}, []float32{1, 2.5}, []any{json.Number("1"), 2.5}}, dbtype.Vector[float64]{Elems: []float64{1, 2.5}}},
		{"ls", []any{[]any{"a", "b"}, []string{"a", "b"}, []namedText{"a", "b"}}, []string{"a", "b"}},
		{"ls", []any{[]any{}}, []string{}},
		{"li", []any{[]any{int64(1), int32(2), json.Number("3")}, []int{1, 2, 3}}, []int64{1, 2, 3}},
		{"lf", []any{[]any{int64(1), 2.5, json.Number("3")}, []float64{1, 2.5, 3}}, []float64{1, 2.5, 3}},
		{"lb", []any{[]any{true, false}, []bool{true, false}}, []bool{true, false}},
		{"lt", []any{[]any{dawn, at(3600)}, []time.Time{at(0), at(3600)}}, []time.Time{instant(dawn), instant("2024-01-02T03:04:05+01:00")}},
		{"ld", []any{[]any{"2024-01-02", at(0)}, []time.Time{at(0), at(0)}}, []dbtype.Date{date("2024-01-02"), date("2024-01-02")}},
		{"lu", []any{[]any{"12345678-1234-1234-1234-123456789ABC"}, []uuid.UUID{uuid.MustParse(someID)}}, []string{someID}},
		{"le", []any{[]any{"b", "a"}}, []string{"b", "a"}},
		{"lp", []any{[]any{"axb"}}, []string{"axb"}},
	} {
		for _, given := range tc.given {
			params, err := neo4j.CoerceParams(object{tc.property: given}, types)
			require.NoError(t, err, "%s = %#v", tc.property, given)
			yammmtest.Diff(t, object{tc.property: tc.want}, params, sent)

			props := object{"at": dawn, "on": "2024-01-02", tc.property: given}
			queries := nodeQueries(t, cypher.Config{}, snapshotOf(t, s, node{"Value", props}))
			written := queries[0].Params["rows"].([]object)[0]["props"].(object)
			yammmtest.Diff(t, tc.want, written[tc.property], sent)
		}
	}
}

// Every refusal matches ErrUnrepresentable. The validator refuses each of these values too.
func TestCoerceParams_RefusesWhatTheValidatorRefuses(t *testing.T) {
	t.Parallel()
	s := loadFixture(t, "values")
	types := valueTypes(t, s)
	text, number := "abc", int64(5)
	day := date("2024-01-02")
	for _, tc := range []struct {
		property string
		given    any
		want     string
	}{
		{"s", "toolong", "string length 7 exceeds maximum 5"},
		{"s", 5, "expected string, got int"},
		{"s", json.Number("5"), "expected string, got json.Number"},
		{"s", &text, "expected string, got *string"},
		{"s", (*string)(nil), "expected string, got *string"},
		{"s", []any{"a"}, "expected string, got []interface {}"},
		{"s", object{}, "expected string, got map[string]interface {}"},
		{"s", map[string]string{"a": "b"}, "expected string, got map[string]string"},
		{"s", []object{{"a": "b"}}, "expected string, got []map[string]interface {}"},
		{"s", day, "expected string, got dbtype.Date"},
		{"i", 11, "integer 11 exceeds maximum 10"},
		{"i", 5.0, "expected integer, got float 5.0"},
		{"i", json.Number("5.0"), "expected integer, got float 5.0"},
		{"i", uint64(math.MaxInt64) + 1, "expected integer, got an integer outside the int64 range: 9223372036854775808"},
		{"i", json.Number("9223372036854775808"), "expected integer, got an integer outside the int64 range: 9223372036854775808"},
		{"i", "5", "expected integer, got string"},
		{"i", true, "expected integer, got bool"},
		{"i", &number, "expected integer, got *int64"},
		{"f", "1.5", "expected float, got string"},
		{"f", true, "expected float, got bool"},
		{"f", math.NaN(), "float value is not finite (NaN or Inf)"},
		{"f", math.Inf(1), "float value is not finite (NaN or Inf)"},
		{"f", json.Number("1e400"), "expected float, got a number no float64 holds: 1e400"},
		{"f", []any{1, 2}, "expected float, got []interface {}"},
		{"share", 1.5, "float 1.5 exceeds maximum 1"},
		{"b", "true", "expected boolean, got string"},
		{"b", 1, "expected boolean, got int"},
		{"ts", "nope", `invalid timestamp format: "nope"`},
		{"ts", "2024-01-02", `invalid timestamp format: "2024-01-02"`},
		{"ts", 5, "expected timestamp string or time.Time, got int"},
		{"ts", true, "expected timestamp string or time.Time, got bool"},
		{"ts", day, "expected timestamp string or time.Time, got dbtype.Date"},
		{"lt", []dbtype.Date{day}, "element [0]: expected timestamp string or time.Time, got dbtype.Date"},
		{"d", "01/02/2024", `invalid date format: "01/02/2024" (expected YYYY-MM-DD)`},
		{"d", dawn, `invalid date format: "2024-01-02T03:04:05Z" (expected YYYY-MM-DD)`},
		{"d", 5, "expected date string or time.Time, got int"},
		{"d", day, "expected date string or time.Time, got dbtype.Date"},
		{"ld", []dbtype.Date{day}, "element [0]: expected date string or time.Time, got dbtype.Date"},
		{"u", "zz", `invalid UUID: "zz"`},
		{"u", 5, "expected UUID string or uuid.UUID, got int"},
		{"e", "c", `value "c" not in enum ["a" "b"]`},
		{"p", "zzz", `value "zzz" does not match pattern "^a.b$"`},
		{"v", []any{1.0}, "vector has 1 elements, expected 2"},
		{"v", []any{1.0, nil}, "vector element [1]: expected float, got null"},
		{"v", []any{1.0, math.NaN()}, "vector element [1]: float value is not finite (NaN or Inf)"},
		{"v", 1.0, "expected a slice for vector, got float64"},
		{"v", dbtype.Vector[float64]{Elems: []float64{1, 2.5}}, "expected a slice for vector, got dbtype.Vector[float64]"},
		{"ls", "a", "expected a slice for list, got string"},
		{"ls", []any{"a", 5}, "element [1]: expected string, got int"},
		{"ls", []any{"a", nil}, "element [1]: expected string, got null"},
		{"ls", []any{"a", "b", "c"}, "list length 3 exceeds maximum 2"},
		{"ls", object{"a": "b"}, "expected a slice for list, got map[string]interface {}"},
		{"ls", []object{{"a": "b"}}, "element [0]: expected string, got map[string]interface {}"},
		{"li", []any{1.5}, "element [0]: expected integer, got float 1.5"},
	} {
		got, err := neo4j.CoerceParams(object{tc.property: tc.given}, types)
		assert.Nil(t, got)
		require.EqualError(t, err, fmt.Sprintf("param %q: %s", tc.property, tc.want))
		require.ErrorIs(t, err, neo4j.ErrUnrepresentable)
		require.NotErrorIs(t, err, neo4j.ErrUnsupportedListElem)

		_, err = instance.NewValidator(s).ValidateOne(t.Context(), "Value", instance.RawInstance{
			Properties: object{"at": dawn, "on": "2024-01-02", tc.property: tc.given},
		})
		require.Error(t, err, "%s = %#v", tc.property, tc.given)
	}
}

// Neo4j stores no nested collection, an empty one included, no vector past 4,096 numbers and no offset past 18
// hours.
func TestCoercion_RefusesWhatTheServerCannotStore(t *testing.T) {
	t.Parallel()
	s := loadFixture(t, "values")
	types := valueTypes(t, s)
	past := func(text, offset string) string {
		return fmt.Sprintf("coerce Timestamp: cannot store %q: its UTC offset %s is past the 18 hours the server holds", text, offset)
	}
	for _, tc := range []struct {
		property string
		given    any
		want     string
	}{
		{"ts", "2024-01-02T03:04:05+18:01", past("2024-01-02T03:04:05+18:01", "+18:01")},
		{"ts", "2024-01-02T03:04:05-23:59", past("2024-01-02T03:04:05-23:59", "-23:59")},
		{"ts", time.Date(2024, 1, 2, 3, 4, 5, 0, time.FixedZone("", -18*3600-60)), past("2024-01-02T03:04:05-18:01", "-18:01")},
		{"lt", []any{dawn, "2024-01-02T03:04:05+18:01"}, "list element 1: " + past("2024-01-02T03:04:05+18:01", "+18:01")},
		{"matrix", []any{[]any{1}}, "neo4j: unsupported list element type: list element kind List"},
		{"matrix", [][]int64{{1}}, "neo4j: unsupported list element type: list element kind List"},
		{"matrix", []any{}, "neo4j: unsupported list element type: list element kind List"},
		{"rows", [][]string{{"a"}}, "neo4j: unsupported list element type: list element kind List"},
		{"grid", []any{[]any{1.0, 2.0}}, "neo4j: unsupported list element type: list element kind Vector"},
		{"wide", make([]float64, 4097), "vector dimension 4097 exceeds the 4096 that Neo4j stores"},
	} {
		_, paramErr := neo4j.CoerceParams(object{tc.property: tc.given}, types)
		require.EqualError(t, paramErr, fmt.Sprintf("param %q: %s", tc.property, tc.want))

		snap := snapshotOf(t, s, node{"Value", object{"at": dawn, "on": "2024-01-02", tc.property: tc.given}})
		queries, nodeErr := neo4j.NodeQueries(t.Context(), cypher.Config{}, snap)
		assert.Nil(t, queries)
		require.EqualError(t, nodeErr, fmt.Sprintf("type \"Value\": property %q: %s", tc.property, tc.want))
		for _, err := range []error{paramErr, nodeErr} {
			require.ErrorIs(t, err, neo4j.ErrUnrepresentable)
			assert.Equal(t, strings.HasPrefix(tc.want, "neo4j: "), errors.Is(err, neo4j.ErrUnsupportedListElem))
		}
	}
}

// held is one Value as a .ys document states it: its key, its other properties, a LINK to itself, and one Note
// with one reply.
type held struct {
	at, on                   string
	props, link, note, reply object
}

func (h held) snapshot(t *testing.T, s schema.Schema) graph.Snapshot {
	t.Helper()
	value, _ := s.Type("Value")
	note, _ := s.Type("Note")
	props := object{"at": cmp.Or(h.at, dawn), "on": cmp.Or(h.on, "2024-01-02")}
	key := immutable.WrapKey([]any{props["at"], props["on"]})
	maps.Copy(props, h.props)
	reply := snapparts.Instance{TypeID: note.ID(), Properties: immutable.WrapProperties(h.reply)}
	return snappartstest.Loaded(t, s, snapparts.Parts{
		Types: []schema.TypeID{value.ID()},
		Instances: []snapparts.Instance{{
			TypeID: value.ID(), PrimaryKey: key, Properties: immutable.WrapProperties(props),
			Composed: map[string][]snapparts.Instance{"NOTES": {{
				TypeID: note.ID(), Properties: immutable.WrapProperties(h.note), Composed: map[string][]snapparts.Instance{"REPLIES": {reply}},
			}}},
		}},
		Edges: []snapparts.Edge{{
			Relation: "LINK", SourceType: value.ID(), SourceKey: key, TargetKey: key, Properties: immutable.WrapProperties(h.link),
		}},
	})
}

// A document's reader judges no value, and the write path judges its form alone, not its bound. The call that
// would send a value refuses it, and the other call does not.
func TestQueries_RefuseADocumentsValueOfTheWrongForm(t *testing.T) {
	t.Parallel()
	s := loadFixture(t, "values")
	property := func(name, want string) string { return fmt.Sprintf("type \"Value\": property %q: %s", name, want) }
	const one = int64(1)
	for _, tc := range []struct {
		held         held
		nodes, edges string
	}{
		{held: held{props: object{"s": "past its bound", "i": int64(99), "e": "c", "p": "no", "ls": []any{"", "", ""}}, link: object{"label": nil}}},
		{held: held{props: object{"s": int64(5)}}, nodes: property("s", "coerce String: cannot use int64 (want string)")},
		{held: held{props: object{"i": 1.5}}, nodes: property("i", "coerce Integer: cannot use float64 (want int64)")},
		{held: held{props: object{"i": json.Number("9223372036854775808")}}, nodes: property("i", `coerce Integer: cannot store "9223372036854775808": no driver number holds it`)},
		{held: held{props: object{"f": "1.5"}}, nodes: property("f", "coerce Float: cannot use string (want float64)")},
		{held: held{props: object{"f": json.Number("1e400")}}, nodes: property("f", `coerce Float: cannot store "1e400": no driver number holds it`)},
		{held: held{props: object{"b": "true"}}, nodes: property("b", "coerce Boolean: cannot use string (want bool)")},
		{held: held{props: object{"u": int64(5)}}, nodes: property("u", "coerce UUID: cannot use int64 (want string)")},
		{held: held{props: object{"u": "{" + someID + ")"}}, nodes: property("u", `coerce UUID: cannot parse "{12345678-1234-1234-1234-1234567"… (38 bytes) as a UUID`)},
		{held: held{props: object{"e": true}}, nodes: property("e", "coerce Enum: cannot use bool (want string)")},
		{held: held{props: object{"p": int64(5)}}, nodes: property("p", "coerce Pattern: cannot use int64 (want string)")},
		{held: held{props: object{"ts": int64(5)}}, nodes: property("ts", "coerce Timestamp: cannot use int64 (want string)")},
		{held: held{props: object{"ts": "2024-01-02"}}, nodes: property("ts", `coerce Timestamp: cannot parse "2024-01-02" as an RFC3339 timestamp`)},
		{held: held{props: object{"d": int64(5)}}, nodes: property("d", "coerce Date: cannot use int64 (want a YYYY-MM-DD string)")},
		{held: held{props: object{"d": dawn}}, nodes: property("d", `coerce Date: cannot parse "2024-01-02T03:04:05Z" as a YYYY-MM-DD date`)},
		{held: held{props: object{"v": "x"}}, nodes: property("v", "coerce Vector: cannot use string (want a list of floats)")},
		// A vector's dimension is part of the type that Neo4j stores.
		{held: held{props: object{"v": []any{1.0}}}, nodes: property("v", "vector has 1 elements, expected 2")},
		{held: held{props: object{"v": []any{}}}, nodes: property("v", "vector has 0 elements, expected 2")},
		{held: held{props: object{"v": []any{1.0, "x"}}}, nodes: property("v", "list element 1: coerce Float: cannot use string (want float64)")},
		{held: held{props: object{"ls": "a"}}, nodes: property("ls", "coerce List: cannot use string (want a list)")},
		{held: held{props: object{"ls": []any{"a", nil}}}, nodes: property("ls", "list element 1: coerce String: cannot use <nil> (want string)")},
		{held: held{props: object{"ls": []any{json.Number("1e400")}}}, nodes: property("ls", `list element 0: coerce String: cannot store "1e400": no driver number holds it`)},
		{held: held{props: object{"ls": []any{object{"a": "b"}}}}, nodes: property("ls", "list element 0: coerce String: cannot store map[string]interface {}, a map, as a property value")},
		{held: held{props: object{"ls": []any{[]any{"a"}}}}, nodes: property("ls", "list element 0: coerce String: cannot use []interface {} (want string)")},
		{held: held{props: object{"ls": object{"a": "b"}}}, nodes: property("ls", "coerce List: cannot store map[string]interface {}, a map, as a property value")},
		{held: held{props: object{"li": []any{1.5}}}, nodes: property("li", "list element 0: coerce Integer: cannot use float64 (want int64)")},
		{held: held{props: object{"lf": []any{"x"}}}, nodes: property("lf", "list element 0: coerce Float: cannot use string (want float64)")},
		{held: held{props: object{"lb": []any{int64(1)}}}, nodes: property("lb", "list element 0: coerce Boolean: cannot use int64 (want bool)")},
		{held: held{props: object{"lt": []any{"x"}}}, nodes: property("lt", `list element 0: coerce Timestamp: cannot parse "x" as an RFC3339 timestamp`)},
		// The reader rewrites no element of a list that holds a bad one, and the bad one is refused.
		{held: held{props: object{"lt": []any{"2024-01-02T03:04:05+00:00", "x"}}}, nodes: property("lt", `list element 1: coerce Timestamp: cannot parse "x" as an RFC3339 timestamp`)},
		{held: held{props: object{"ld": []any{int64(5)}}}, nodes: property("ld", "list element 0: coerce Date: cannot use int64 (want a YYYY-MM-DD string)")},
		{held: held{props: object{"lu": []any{"zz"}}}, nodes: property("lu", `list element 0: coerce UUID: cannot parse "zz" as a UUID`)},
		{held: held{props: object{"s": []any{"a"}}}, nodes: property("s", "cannot coerce a list value against a scalar String constraint")},
		{held: held{props: object{"s": object{}}}, nodes: property("s", "coerce String: cannot store map[string]interface {}, a map, as a property value")},
		// The type is refused before any fault of its value.
		{held: held{props: object{"matrix": []any{[]any{json.Number("1e400")}}}}, nodes: property("matrix", "neo4j: unsupported list element type: list element kind List")},
		{held: held{props: object{"matrix": object{"a": "b"}}}, nodes: property("matrix", "neo4j: unsupported list element type: list element kind List")},
		// The first property by name is refused, whatever order a map yields them in.
		{held: held{props: object{"ts": one, "s": one, "e": one, "p": one, "u": one, "b": one, "d": one}}, nodes: property("b", "coerce Boolean: cannot use int64 (want bool)")},
		{held: held{note: object{"body": object{"a": "b"}}}, nodes: `part values__Note: property "body": coerce String: cannot store map[string]interface {}, a map, as a property value`},
		{held: held{note: object{"seen": "2024-01-02T03:04:05+18:01"}}, nodes: `part values__Note: property "seen": coerce Timestamp: cannot store "2024-01-02T03:04:05+18:01": its UTC offset +18:01 is past the 18 hours the server holds`},
		{held: held{note: object{"matrix": []any{}}}, nodes: `part values__Note: property "matrix": neo4j: unsupported list element type: list element kind List`},
		{held: held{reply: object{"seen": "soon"}}, nodes: `part values__Note: property "seen": coerce Timestamp: cannot parse "soon" as an RFC3339 timestamp`},
		{held: held{link: object{"when": "soon", "rank": "x"}}, edges: `relation "LINK": property "rank": coerce Integer: cannot use string (want int64)`},
		{held: held{link: object{"when": "soon"}}, edges: `relation "LINK": property "when": coerce Timestamp: cannot parse "soon" as an RFC3339 timestamp`},
		// Every key component is reported, each under the node it names.
		{
			held: held{at: "soon", on: "someday"},
			nodes: `type "Value": primary key "at": coerce Timestamp: cannot parse "soon" as an RFC3339 timestamp` + "\n" +
				`type "Value": primary key "on": coerce Date: cannot parse "someday" as a YYYY-MM-DD date`,
			edges: `source type "Value": primary key "at": coerce Timestamp: cannot parse "soon" as an RFC3339 timestamp` + "\n" +
				`source type "Value": primary key "on": coerce Date: cannot parse "someday" as a YYYY-MM-DD date`,
		},
	} {
		snap := tc.held.snapshot(t, s)
		_, nodeErr := neo4j.NodeQueries(t.Context(), cypher.Config{}, snap)
		_, edgeErr := neo4j.EdgeQueries(t.Context(), cypher.Config{}, snap)
		for _, got := range []struct {
			err  error
			want string
		}{{nodeErr, tc.nodes}, {edgeErr, tc.edges}} {
			if got.want == "" {
				require.NoError(t, got.err)
				continue
			}
			require.EqualError(t, got.err, got.want)
			require.ErrorIs(t, got.err, neo4j.ErrUnrepresentable)
		}
	}
}

// An imported type is named by the alias the entry schema gives its schema.
func TestEdgeQueries_NameTheEndpointWhoseKeyIsRefused(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm": []byte("schema \"main\"\n\nimport \"lib\" as lib\n\ntype Holder {\n\tid String primary\n\t--> AT (_) lib.Slot\n}\n"),
		"lib.yammm":  []byte("schema \"lib\"\n\ntype Slot {\n\tday Date primary\n\t--> NEXT (_) Slot\n}\n"),
	}, "main.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	require.NoError(t, err)
	holder, _ := s.Type("Holder")
	slot, ok := s.ResolveTypeName("lib.Slot")
	require.True(t, ok)
	key := func(v string) immutable.Key { return immutable.WrapKey([]any{v}) }
	root := func(id schema.TypeID, name, v string) snapparts.Instance {
		return snapparts.Instance{TypeID: id, PrimaryKey: key(v), Properties: immutable.WrapProperties(object{name: v})}
	}
	for want, edge := range map[string]snapparts.Edge{
		`target type "lib.Slot": primary key "day": `: {Relation: "AT", SourceType: holder.ID(), SourceKey: key("h"), TargetKey: key("soon")},
		`source type "lib.Slot": primary key "day": `: {Relation: "NEXT", SourceType: slot.ID(), SourceKey: key("soon"), TargetKey: key("2024-01-02")},
	} {
		snap := snappartstest.Loaded(t, s, snapparts.Parts{
			Types:     []schema.TypeID{holder.ID(), slot.ID()},
			Instances: []snapparts.Instance{root(holder.ID(), "id", "h"), root(slot.ID(), "day", "2024-01-02"), root(slot.ID(), "day", "soon")},
			Edges:     []snapparts.Edge{edge},
		})
		const refusal = `coerce Date: cannot parse "soon" as a YYYY-MM-DD date`
		_, err := neo4j.EdgeQueries(t.Context(), cypher.Config{}, snap)
		require.EqualError(t, err, want+refusal)
		_, err = neo4j.NodeQueries(t.Context(), cypher.Config{}, snap)
		require.EqualError(t, err, `type "lib.Slot": primary key "day": `+refusal)
	}
}

// The driver would write a nil slice as an empty list. No snapshot holds a null, so a write leaves the stored
// property as it is.
func TestCoerceParams_SendsAValueThatHoldsNoneAsNil(t *testing.T) {
	t.Parallel()
	s := loadFixture(t, "values")
	types := valueTypes(t, s)
	for _, none := range []any{nil, []any(nil), []string(nil), []float64(nil), []object(nil), object(nil)} {
		params, want := object{"undeclared": none}, object{"undeclared": nil}
		for name := range types {
			params[name], want[name] = none, nil
		}
		got, err := neo4j.CoerceParams(params, types)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}

func TestQueries_LeaveOutANull(t *testing.T) {
	t.Parallel()
	s := loadFixture(t, "values")
	link := object{"_target_at": dawn, "_target_on": "2024-01-02", "label": "x", "when": nil}
	for _, snap := range []graph.Snapshot{
		snapshotOf(t, s, node{"Value", object{"at": dawn, "on": "2024-01-02", "s": nil, "matrix": []any(nil), "link": []any{link}}}),
		held{props: object{"s": nil, "matrix": nil}, link: object{"label": "x", "when": nil}}.snapshot(t, s),
	} {
		merge := nodeQueries(t, cypher.Config{}, snap)[0].Params["rows"].([]object)
		yammmtest.Diff(t, object{"at": instant(dawn), "on": date("2024-01-02")}, merge[0]["props"], sent)
		edges := edgeQueries(t, cypher.Config{}, snap)[0].Params["rows"].([]object)
		assert.Equal(t, object{"label": "x"}, edges[0]["rel_props"])
	}
}

// A value at no constraint passes as it is, a nested map and rows too, whatever their own keys spell. The
// result is a map of its own.
func TestCoerceParams_LeavesAnUntypedValueAsItIs(t *testing.T) {
	t.Parallel()
	given := func() object {
		return object{
			"f": 5, "nothing": "x", "count": 7,
			"updates": object{"f": 5, "none": []any(nil)},
			"rows":    []object{{"f": 5}, nil},
			"list":    []any{object{"f": 5}, nil, []string(nil)},
		}
	}
	types := neo4j.ParamTypes{"f": schematest.Constraint(t, "Float"), "nothing": nil, "absent": schematest.Constraint(t, "Float")}
	params, want := given(), given()
	want["f"] = 5.0
	got, err := neo4j.CoerceParams(params, types)
	require.NoError(t, err)
	assert.Equal(t, want, got)
	got["count"] = 8
	assert.Equal(t, given(), params)

	for _, none := range []neo4j.ParamTypes{nil, {}} {
		got, err := neo4j.CoerceParams(params, none)
		require.NoError(t, err)
		assert.Equal(t, given(), got)
		got["count"] = 8
		assert.Equal(t, given(), params)
	}
}

func TestCoerceParams_RefusesTheFirstKeyInOrder(t *testing.T) {
	t.Parallel()
	types, params := neo4j.ParamTypes{}, object{}
	for _, name := range []string{"e", "c", "a", "d", "b"} {
		types[name], params[name] = schematest.Constraint(t, "Date"), "soon"
	}
	for range 64 {
		_, err := neo4j.CoerceParams(params, types)
		require.EqualError(t, err, `param "a": invalid date format: "soon" (expected YYYY-MM-DD)`)
	}
}

func TestCoerceParams_ReturnsEmptyParamsAsGiven(t *testing.T) {
	t.Parallel()
	given := object{}
	got, err := neo4j.CoerceParams(given, valueTypes(t, loadFixture(t, "values")))
	require.NoError(t, err)
	given["added"] = true
	assert.Equal(t, object{"added": true}, got)
}

// Every constraint is judged before any value, and one that no param holds is judged too. The refusal is no
// value's, so it does not match ErrUnrepresentable.
func TestCoerceParams_RefusesAConstraintNoSchemaHolds(t *testing.T) {
	t.Parallel()
	list, ok := schematest.Constraint(t, "List<String>").(schema.ListConstraint)
	require.True(t, ok)
	for _, bad := range []schema.Constraint{
		schema.EnumConstraint{}, schema.ListConstraint{}, schema.PatternConstraint{}, schema.VectorConstraint{}, schema.AliasConstraint{}, &list,
	} {
		want := schema.CheckConstraint(bad)
		require.Error(t, want)
		types := neo4j.ParamTypes{"a": schematest.Constraint(t, "String"), "b": nil, "c": bad, "d": schema.ListConstraint{}, "e": bad}
		for _, params := range []object{nil, {}, {"a": 5}, {"c": nil}} {
			got, err := neo4j.CoerceParams(params, types)
			assert.Nil(t, got)
			require.EqualError(t, err, `param type "c": `+want.Error())
			require.EqualError(t, errors.Unwrap(err), want.Error())
			require.NotErrorIs(t, err, neo4j.ErrUnrepresentable)
		}
	}
}

// A date and a vector are left out: each goes as a driver type, which the validator refuses.
func TestCoerceParams_ReadsItsOwnOutput(t *testing.T) {
	t.Parallel()
	types := valueTypes(t, loadFixture(t, "values"))
	first, err := neo4j.CoerceParams(object{
		"s": "x", "i": 4, "f": 3, "b": true, "ts": "2024-01-02T03:04:05.5+02:00", "u": strings.ToUpper(someID),
		"ls": []any{"a"}, "lf": []any{1, 2.5}, "lt": []any{dawn, "2024-01-02T03:04:05-07:00"},
	}, types)
	require.NoError(t, err)
	second, err := neo4j.CoerceParams(first, types)
	require.NoError(t, err)
	yammmtest.Diff(t, first, second, sent)
}

// time.Parse reads text at the host's own offset into time.Local. The test sets time.Local, so it does not
// run in parallel.
func TestCoerceParams_SendsNoInstantInTheHostsLocation(t *testing.T) {
	restore := time.Local
	t.Cleanup(func() { time.Local = restore })
	types := neo4j.ParamTypes{"ts": schematest.Constraint(t, "Timestamp")}
	for _, name := range []string{"Local", "XYZ", "UTC"} {
		time.Local = time.FixedZone(name, -4*3600)
		const text = "2026-08-19T12:00:00-04:00"
		local := yammmtest.Must(time.Parse(time.RFC3339, text))
		require.Same(t, time.Local, local.Location())
		for _, given := range []any{text, local} {
			got, err := neo4j.CoerceParams(object{"ts": given}, types)
			require.NoError(t, err)
			yammmtest.Diff(t, object{"ts": local.In(time.FixedZone("Offset", -4*3600))}, got, sent)
		}
	}
}

func TestParamTypesForType(t *testing.T) {
	t.Parallel()
	entry, ok := loadFixture(t, "store").Type("Entry")
	require.True(t, ok)
	got := map[string]string{}
	for name, c := range neo4j.ParamTypesForType(entry) {
		got[name] = c.String()
	}
	assert.Equal(t, map[string]string{
		"region": "String", "update_props": "String", "origin": "String", "note": "String", "first_seen": "Timestamp",
	}, got)
	assert.Equal(t, neo4j.ParamTypes{}, neo4j.ParamTypesForType(schema.Type{}))
}

// A batch job makes one call for each row, so a call must cost no more than its values do.
func TestCoerceParams_Allocations(t *testing.T) {
	raceskip.Skip(t)
	types := valueTypes(t, loadFixture(t, "values"))
	cost := func(params object, types neo4j.ParamTypes) float64 {
		return testing.AllocsPerRun(100, func() {
			if _, err := neo4j.CoerceParams(params, types); err != nil {
				t.Fatal(err)
			}
		})
	}
	assert.Zero(t, cost(nil, types), "judging the constraints")

	vector := func(n int) float64 {
		return cost(object{"v": make([]float64, n)}, neo4j.ParamTypes{"v": schematest.Constraint(t, fmt.Sprintf("Vector[%d]", n))})
	}
	// The type's text costs one allocation more from three digits on.
	assert.Equal(t, vector(128), vector(1536), "a []float64 costs nothing per element")

	// Most instants are UTC, and a location costs an allocation.
	assert.Less(t, cost(object{"ts": dawn}, types), cost(object{"ts": "2024-01-02T03:04:05+02:00"}, types), "UTC instants share one location")

	assert.Equal(t, cost(object{"e": "a"}, types), cost(object{"u": someID}, types), "a stored UUID is not copied")

	_, err := neo4j.CoerceParams(object{"matrix": []any{}}, types)
	assert.Zero(t, testing.AllocsPerRun(100, func() {
		if !errors.Is(err, neo4j.ErrUnrepresentable) || !errors.Is(err, neo4j.ErrUnsupportedListElem) {
			t.Fatal("the refusal lost a class")
		}
	}), "matching a refusal")
}
