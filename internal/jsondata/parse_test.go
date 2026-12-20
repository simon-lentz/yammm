package jsondata_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/jsondata"
	"github.com/simon-lentz/yammm/internal/temporal"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

type props = map[string]any

func TestParse_ReadsEachTypesElements(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		doc  string
		want map[string][]props
	}{
		"one type and two elements": {
			`{"Person": [{"name": "Alice", "age": 30}, {"name": "Bob", "age": 25}]}`,
			map[string][]props{"Person": {{"name": "Alice", "age": int64(30)}, {"name": "Bob", "age": int64(25)}}},
		},
		"two types": {
			`{"Person": [{"name": "Alice"}], "Company": [{"title": "Acme Inc"}]}`,
			map[string][]props{"Person": {{"name": "Alice"}}, "Company": {{"title": "Acme Inc"}}},
		},
		"no type":               {`{}`, map[string][]props{}},
		"a qualified type name": {`{"common.Person": [{"name": "Alice"}]}`, map[string][]props{"common.Person": {{"name": "Alice"}}}},
		"comments and trailing commas": {
			"{\n\t// a comment\n\t\"Person\": [\n\t\t{\"name\": \"Alice\"}, // a trailing comment\n\t]\n}",
			map[string][]props{"Person": {{"name": "Alice"}}},
		},
		"each kind of value": {
			`{"T": [{"name": "日本語", "emoji": "🎉", "active": true, "deleted": false, "empty": "", "data": {}, "items": []}]}`,
			map[string][]props{"T": {{
				"name": "日本語", "emoji": "🎉", "active": true, "deleted": false, "empty": "",
				"data": props{}, "items": []any{},
			}}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parsed, result := parseDoc(t, c.doc)
			require.NoError(t, diagtest.Err(result))
			got := map[string][]props{}
			for typeName, batch := range parsed {
				assert.Equal(t, testSource, batch.Source)
				for _, e := range batch.Elements {
					got[typeName] = append(got[typeName], e.Properties)
				}
			}
			assert.Equal(t, c.want, got)
		})
	}
}

// The validator answers E_MISSING_REQUIRED for a null and for an absent key, so only the parser keeps the two
// apart.
func TestParse_AnExplicitNullKeepsItsKey(t *testing.T) {
	t.Parallel()
	parsed, result := parseDoc(t, `{"Person":[{"id":"p1","name":null,"tags":[null]}]}`)
	require.NoError(t, diagtest.Err(result))
	assert.Equal(t, props{"id": "p1", "name": nil, "tags": []any{nil}}, parsed["Person"].Elements[0].Properties)
}

func TestParse_RepeatsANameCutToItsHead(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("Z", 4096)
	for name, doc := range map[string]string{
		"a repeated member":   `{"T": [{"id": "a", "` + long + `": 1, "` + long + `": 2}]}`,
		"a repeated type key": `{"T": [], "` + long + `": [], "` + long + `": []}`,
		"a refused type name": `{"` + long + `!": []}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, result := parseDoc(t, doc)
			require.Error(t, diagtest.Err(result))
			for issue := range result.Issues() {
				msg := issue.Message()
				assert.True(t, utf8.ValidString(msg), "the message is not valid UTF-8: %.200q", msg)
				assert.NotContains(t, msg, strings.Repeat("Z", 33), "the message repeats more than 32 bytes of a name")
				for _, d := range issue.Details() {
					assert.True(t, utf8.ValidString(d.Value), "detail %s is not valid UTF-8: %.200q", d.Key, d.Value)
				}
			}
		})
	}
}

// A caller that tests HasFatal to learn whether the run finished must read true.
func TestParse_CancelledContextIsFatal(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, result := jsondata.Parse(ctx, testSource, []byte(`{"Alpha":[{"id":"k1"}],"Beta":[{"id":"k2"}]}`))
	require.True(t, result.HasFatal(), result.String())
	assert.True(t, result.HasCode(diag.E_CONTEXT_CANCELLED), result.String())
	for issue := range result.Issues() {
		if issue.Code() == diag.E_CONTEXT_CANCELLED {
			assert.Equal(t, diag.Fatal, issue.Severity())
		}
	}
}

// cancelAfterPolls reports itself cancelled from its n-th Err poll on, so a parse can be stopped at a chosen
// key.
type cancelAfterPolls struct {
	mu    sync.Mutex
	polls int
	after int
}

func (c *cancelAfterPolls) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c *cancelAfterPolls) Done() <-chan struct{}       { return nil }
func (c *cancelAfterPolls) Value(any) any               { return nil }

func (c *cancelAfterPolls) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.polls++
	if c.polls >= c.after {
		return context.Canceled
	}
	return nil
}

// A parse cancelled before it starts keeps nothing, which is what an empty document returns.
func TestParse_CancelledParseKeepsWhatItRead(t *testing.T) {
	t.Parallel()
	const keys = 50
	var sb strings.Builder
	sb.WriteString(`{`)
	for i := range keys {
		if i > 0 {
			sb.WriteString(",")
		}
		fmt.Fprintf(&sb, `"T%d":[{"id":"k"}]`, i)
	}
	sb.WriteString(`}`)
	// Live for the first three polls.
	got, result := jsondata.Parse(&cancelAfterPolls{after: 4}, testSource, []byte(sb.String()))
	require.True(t, result.HasFatal(), result.String())
	assert.NotEmpty(t, got)
	assert.Less(t, len(got), keys)
}

// A key that yields no entry is read as much as one that does.
func TestParse_CancelledParseCountsTheKeysItRead(t *testing.T) {
	t.Parallel()
	doc := []byte(`{"a b": [], "Person": 5, "Person": [], "Company": []}`)
	// Live for three polls: the refused name, the value that is not an array and the repeated key are read.
	_, result := jsondata.Parse(&cancelAfterPolls{after: 4}, testSource, doc)
	var msg string
	for issue := range result.Issues() {
		if issue.Code() == diag.E_CONTEXT_CANCELLED {
			msg = issue.Message()
			// The parse stopped between keys, not at a byte.
			assert.False(t, issue.HasSpan(), "the cancellation carries a span, %v", issue.Span())
		}
	}
	assert.Equal(t, "json parse cancelled after 3 top-level keys", msg)
}

func TestParse_ACancellationReadsAsTheContextsError(t *testing.T) {
	t.Parallel()
	yammmtest.AssertCancelledCallsUnwrap(t, func(ctx context.Context) error {
		_, result := jsondata.Parse(ctx, testSource, []byte(`{"Alpha":[{"id":"k1"}],"Beta":[{"id":"k2"}]}`))
		return diagtest.Err(result)
	})
}

// The refused element is still produced: a member whose name holds the string is removed, and one whose value
// holds it is nil.
func TestParse_AStringThatIsNotItsTextIsRefused(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, elem    string
		columns       []int
		message       string
		kept, refused []string
	}{
		{"a value with a byte that is not UTF-8", "{\"id\": \"a\xffb\"}", []int{9}, "string is not valid UTF-8", []string{"id"}, []string{"id"}},
		{"a value inside a list", "{\"id\": \"a\", \"tags\": [\"b\xfe\"]}", []int{23}, "string is not valid UTF-8", []string{"id", "tags"}, []string{"tags"}},
		{"a member name", "{\"id\": \"a\", \"p\xff\": 1}", []int{14}, "string is not valid UTF-8", []string{"id"}, nil},
		{"two names that read as one", "{\"p\xff\": 1, \"p\xfe\": 2}", []int{3, 12}, "string is not valid UTF-8", nil, nil},
		{"a surrogate encoded as UTF-8", "{\"id\": \"\xed\xa0\x80\"}", []int{9}, "string is not valid UTF-8", []string{"id"}, []string{"id"}},
		{"a lone high surrogate escape", `{"id": "a\ud800b"}`, []int{9}, "string holds a lone surrogate escape", []string{"id"}, []string{"id"}},
		{"a lone low surrogate escape", `{"id": "\udc00"}`, []int{9}, "string holds a lone surrogate escape", []string{"id"}, []string{"id"}},
		{"a high surrogate before another high", `{"id": "\ud800\ud800\udc00"}`, []int{9}, "string holds a lone surrogate escape", []string{"id"}, []string{"id"}},
		{"a high surrogate at the end", `{"id": "a\ud800"}`, []int{9}, "string holds a lone surrogate escape", []string{"id"}, []string{"id"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			// The element starts at column 2 of line 2.
			parsed, result := parseDoc(t, "{\"T\": [{\"id\": \"before\"},\n "+c.elem+", {\"id\": \"after\"}]}")
			require.Equal(t, len(c.columns), result.Len(), describe(result))
			for _, col := range c.columns {
				assert.True(t, issueAt(result, c.message, 2, col), "no %q at 2:%d:%s", c.message, col, describe(result))
			}
			var paths []string
			var refusedAt []bool
			for _, e := range parsed["T"].Elements {
				paths = append(paths, e.Provenance.Path().String())
				refusedAt = append(refusedAt, e.Refused)
			}
			require.Equal(t, []string{"$.T[0]", "$.T[1]", "$.T[2]"}, paths)
			assert.Equal(t, []bool{false, true, false}, refusedAt)
			members := parsed["T"].Elements[1].Properties
			kept := slices.Sorted(maps.Keys(members))
			var refused []string
			for _, name := range kept {
				if members[name] == nil {
					refused = append(refused, name)
				}
			}
			assert.Equal(t, c.kept, kept)
			assert.Equal(t, c.refused, refused)
		})
	}
}

func TestParse_ARefusedElementHoldsEachFaultedValueAtItsMember(t *testing.T) {
	t.Parallel()
	parsed, result := parseDoc(t, "{\"T\": [{\"id\": \"a\", \"m\": {\"_target_id\": \"x\xff\", \"w\": 1}, \"ok\": [1, {\"k\": \"v\"}], "+
		"\"lines\": [{\"sku\": \"s\"}, {\"sku\": \"t\", \"tags\": [\"u\", \"v\xfe\"]}], \"n\xff\": 2}]}")
	require.Equal(t, 3, result.Len(), describe(result))
	require.Len(t, parsed["T"].Elements, 1)
	require.True(t, parsed["T"].Elements[0].Refused)
	want := props{
		"id":    "a",
		"m":     nil,
		"ok":    []any{int64(1), props{"k": "v"}},
		"lines": nil,
	}
	assert.Equal(t, want, parsed["T"].Elements[0].Properties)
}

// The decoder keeps a repeated member's last occurrence. A faulted name is compared with none.
func TestParse_ATextFaultEditsTheOccurrenceTheDecoderKeeps(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		elem    string
		repeats int
		want    props
	}{
		"the kept occurrence's value":         {"{\"id\": \"a\", \"id\": \"\xff\"}", 1, props{"id": nil}},
		"a dropped occurrence's value":        {"{\"id\": \"\xff\", \"id\": \"a\"}", 1, props{"id": "a"}},
		"one faulted name twice":              {"{\"id\": \"a\", \"p\xff\": \"x\", \"p\xff\": \"y\"}", 0, props{"id": "a"}},
		"a faulted name with a faulted value": {"{\"id\": \"a\", \"p\xff\": [\"\xfe\"]}", 0, props{"id": "a"}},
		"a faulted name, then its text":       {"{\"id\": \"a\", \"p\xff\": 1, \"p\\ufffd\": 2}", 0, props{"id": "a", "p\uFFFD": int64(2)}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parsed, result := parseDoc(t, "{\"T\": ["+c.elem+"]}")
			require.Error(t, diagtest.Err(result))
			repeats := 0
			for issue := range result.Issues() {
				if strings.HasPrefix(issue.Message(), "repeated member") {
					repeats++
				}
			}
			assert.Equal(t, c.repeats, repeats, describe(result))
			require.Len(t, parsed["T"].Elements, 1)
			require.True(t, parsed["T"].Elements[0].Refused)
			assert.Equal(t, c.want, parsed["T"].Elements[0].Properties)
		})
	}
}

func TestParse_ATextFaultsDetailNamesWhatTheDecoderWouldRead(t *testing.T) {
	t.Parallel()
	for doc, want := range map[string]string{
		"{\"T\": [{\"id\": \"a\xffb\"}]}": "byte 0xff is not valid UTF-8",
		`{"T": [{"id": "a\udc00"}]}`:      `the escape \udc00 is half of no surrogate pair`,
		// A string with both faults is named by its byte.
		"{\"T\": [{\"id\": \"\xff\\ud800\"}]}": "byte 0xff is not valid UTF-8",
	} {
		_, result := parseDoc(t, doc)
		got := detailAt(result, "string")
		assert.True(t, strings.HasPrefix(got, want), "detail %q, want it to start %q", got, want)
		assert.True(t, strings.HasSuffix(got, "encoding/json would read it as U+FFFD"), "detail %q", got)
	}
}

// The refusal is one E_DATA_PARSE with no E_INVALID_TYPE_TAG beside it, and the next type is read.
func TestParse_ATypeNameThatIsNotItsTextIsRefused(t *testing.T) {
	t.Parallel()
	for name, key := range map[string]string{
		"a byte that is not UTF-8": "\"T\xff\"",
		"a lone surrogate escape":  `"T\ud800"`,
		"a lone escape alone":      `"\udc00"`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parsed, result := parseDoc(t, "{"+key+": [{\"id\": \"a\"}],\n \"U\": [{\"id\": \"b\"}]}")
			require.Equal(t, 1, result.Len(), describe(result))
			require.True(t, issueAt(result, "string", 1, 2), describe(result))
			assert.Len(t, parsed, 1)
			assert.Len(t, parsed["U"].Elements, 1)
		})
	}
}

func TestParse_AFaultedTypeNameBeforeAnUnreadableValueStops(t *testing.T) {
	t.Parallel()
	_, result := parseDoc(t, "{\"T\xff\": [}")
	assert.Equal(t, 2, result.Len(), describe(result))
	assert.True(t, issueAt(result, "string is not valid UTF-8", 1, 2), describe(result))
	assert.NotEmpty(t, detailAt(result, "error skipping value"), describe(result))
}

// U+FFFD written as itself is text the document states.
func TestParse_AValidSurrogatePairIsRead(t *testing.T) {
	t.Parallel()
	parsed, result := parseDoc(t, "{\"T\": [{\"id\": \"\\ud83d\\ude00\", \"r\": \"\uFFFD\", \"e\": \"\\uFFFD\"}]}")
	require.NoError(t, diagtest.Err(result))
	require.Len(t, parsed["T"].Elements, 1)
	assert.Equal(t, props{"id": "\U0001F600", "r": "\uFFFD", "e": "\uFFFD"}, parsed["T"].Elements[0].Properties)
}

// A refused element is read once more, not once per level. The test runs alone, since it reads the process's
// allocation total.
func TestParse_ARefusedElementCostsWhatItsCleanTwinCosts(t *testing.T) {
	nested := func(leaf string) []byte {
		const depth = 4000
		return []byte("{\"T\": [{\"id\": \"a\", \"v\": " + strings.Repeat("[", depth) + leaf +
			strings.Repeat("]", depth) + "}]}")
	}
	allocated := func(doc []byte) uint64 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		jsondata.Parse(t.Context(), testSource, doc)
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}
	clean, faulted := allocated(nested("\"x\"")), allocated(nested("\"\xff\""))
	assert.LessOrEqual(t, faulted, 2*clean, "a faulted element allocated %d bytes, its clean twin %d", faulted, clean)
}

// soleProperties parses doc, which must hold one element of T and draw no issue, and returns its properties.
func soleProperties(t *testing.T, doc string) props {
	t.Helper()
	parsed, result := parseDoc(t, doc)
	require.NoError(t, diagtest.Err(result), doc)
	require.Len(t, parsed["T"].Elements, 1, doc)
	return parsed["T"].Elements[0].Properties
}

// A literal with a float indicator is a float64, however long its digit run. An integer literal no int64
// holds, a float literal no float64 holds, and -0 keep their text, since [value.Classify] reads a string as
// StringKind.
func TestParse_ReadsANumberByTheModuleRule(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, literal string
		want          any
	}{
		{name: "an int-shaped literal is int64", literal: "7", want: int64(7)},
		{name: "a negative int-shaped literal is int64", literal: "-7", want: int64(-7)},
		{name: "the largest int64", literal: "9223372036854775807", want: int64(math.MaxInt64)},
		{name: "a decimal point means float64", literal: "7.5", want: 7.5},
		{name: "a whole value with a point is float64", literal: "7.0", want: 7.0},
		{name: "an exponent means float64 even when the value is whole", literal: "1e2", want: 100.0},
		{name: "a capital exponent means float64", literal: "1E2", want: 100.0},
		{name: "past int64 keeps its exact text", literal: "99999999999999999999", want: json.Number("99999999999999999999")},
		{name: "below int64 keeps its exact text", literal: "-9223372036854775809", want: json.Number("-9223372036854775809")},
		{name: "past float64 keeps its exact text", literal: "1e400", want: json.Number("1e400")},
		{name: "zero is int64", literal: "0", want: int64(0)},
		{name: "negative zero keeps its text", literal: "-0", want: json.Number("-0")},
		{name: "a long digit run with an exponent is float64", literal: "20000000000000000000e-18", want: 20.0},
		{name: "a long digit run with a point is float64", literal: "100000000000000000000.5", want: 1e20},
		{name: "numbers inside an object and a list", literal: `{"count": 5, "xs": [1, 2.5, 3]}`, want: props{"count": int64(5), "xs": []any{int64(1), 2.5, int64(3)}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, c.want, soleProperties(t, fmt.Sprintf(`{"T":[{"v":%s}]}`, c.literal))["v"])
		})
	}
}

// encoding/json refuses a document past 10,000 levels, so the walk needs no cap of its own.
func TestParse_NormalizesANumberBelowTheDecodersNestingLimit(t *testing.T) {
	t.Parallel()
	const depth = 5000
	cur := soleProperties(t, `{"T":[{"v":`+strings.Repeat("[", depth)+"7"+strings.Repeat("]", depth)+`}]}`)["v"]
	for range depth {
		next, ok := cur.([]any)
		require.True(t, ok, "the nesting did not survive the parse at %#v", cur)
		require.Len(t, next, 1)
		cur = next[0]
	}
	assert.Equal(t, int64(7), cur)
}

// This bound makes the uncapped walk safe.
func TestParse_RefusesWhatTheDecoderWillNotNest(t *testing.T) {
	t.Parallel()
	const depth = 10000
	_, result := parseDoc(t, `{"T":[{"v":`+strings.Repeat("[", depth)+"1"+strings.Repeat("]", depth)+`}]}`)
	require.Error(t, diagtest.Err(result))
}

func loadNumbers(t *testing.T) schema.Schema {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("testdata", "numbers.yammm"))
	require.NoError(t, err)
	s, err := schema.Load(t.Context(), path)
	require.NoError(t, err)
	return s
}

// An integer literal no int64 holds is refused at an Integer by the range, and a float literal by its kind. The
// nearest float64 of a literal just below MinInt64 is exactly -2^63, so reading it through float64 would store
// a different integer.
func TestParse_ANumberAtAnIntegerIsRefusedForItsCause(t *testing.T) {
	t.Parallel()
	s := loadNumbers(t)
	const outside, float = "outside the int64 range", "got float"
	for literal, want := range map[string]string{
		"9223372036854775808":       outside,
		"-9223372036854775809":      outside,
		"-9223372036854776832":      outside,
		"99999999999999999999":      outside,
		"5.0":                       float,
		"1e2":                       float,
		"5E0":                       float,
		"100000000000000000000e-19": float,
		"-9223372036854775809.0":    float,
		"-9.223372036854775809e18":  float,
	} {
		t.Run(literal, func(t *testing.T) {
			t.Parallel()
			parsed, result := parseDoc(t, fmt.Sprintf(`{"T":[{"id":"a","n":%s,"f":1.5}]}`, literal))
			require.NoError(t, diagtest.Err(result))
			_, vres := diagtest.Issues(t, func() ([]instance.ValidInstance, error) {
				return instance.NewValidator(s).Validate(t.Context(), "T", rawsOf(parsed["T"].Elements))
			})
			require.True(t, vres.HasCode(instance.E_TYPE_MISMATCH), vres.String())
			assert.Contains(t, vres.String(), want)
			other := map[string]string{outside: float, float: outside}[want]
			assert.NotContains(t, vres.String(), other)
		})
	}
}

func rawsOf(elements []jsondata.Element) []instance.RawInstance {
	raws := make([]instance.RawInstance, len(elements))
	for i, e := range elements {
		raws[i] = e.RawInstance
	}
	return raws
}

// agreementLiterals are whole values spelled as floats, digit runs past uint64 before an indicator, the int64
// and float64 edges on both sides, and a negative zero.
var agreementLiterals = []string{
	"0", "-0", "5", "-5", "5.0", "5.5", "-5.5", "1e2", "1E2", "5e0", "5e-1", "1.5e3",
	"100000000000000000000e-19", "18446744073709551616e-18", "123456789012345678901234.5e-20",
	"-9223372036854775809.0", "-9.223372036854775809e18",
	"9007199254740993", "9007199254740993.0",
	"9223372036854775807", "-9223372036854775808", "9223372036854775808", "-9223372036854775809",
	"18446744073709551615", "99999999999999999999",
	"1e400", "-1e400", "1e-400", "4.9e-324", "1.7976931348623157e308",
	"2" + strings.Repeat("0", 308), "1" + strings.Repeat("0", 400),
}

// Parse and the validator must accept and store what encoding/json decodes into the Go type each kind stores,
// bit for bit. The .ys reader under revalidation must accept the same.
func TestNumberRule_EveryReaderAgreesWithEncodingJSON(t *testing.T) {
	t.Parallel()
	s := loadNumbers(t)
	v := instance.NewValidator(s)
	ys := ysTemplate(t, s, v)
	for _, prop := range []string{"n", "f"} {
		for _, lit := range agreementLiterals {
			name := lit
			if len(name) > 24 {
				name = fmt.Sprintf("%s…(%d)", name[:12], len(lit))
			}
			t.Run(prop+"="+name, func(t *testing.T) {
				t.Parallel()
				want, wantOK := decodeAs(prop, lit)
				got, ok := jsonReader(t, v, prop, lit)
				if assert.Equal(t, wantOK, ok, "JSON stored %#v, encoding/json decoded %#v", got, want) && ok {
					assert.Equal(t, bits(want), bits(got))
				}
				assert.Equal(t, wantOK, ysReader(t, s, ys, prop, lit), ".ys revalidation")
			})
		}
	}
}

// decodeAs decodes lit with encoding/json into the Go type prop stores.
func decodeAs(prop, lit string) (any, bool) {
	if prop == "n" {
		var n int64
		if err := json.Unmarshal([]byte(lit), &n); err != nil {
			return nil, false
		}
		return n, true
	}
	var f float64
	if err := json.Unmarshal([]byte(lit), &f); err != nil {
		return nil, false
	}
	return f, true
}

// bits returns a float64 as its bits, so a negative zero differs from zero, and any other value as it is.
func bits(v any) any {
	if f, ok := v.(float64); ok {
		return math.Float64bits(f)
	}
	return v
}

func jsonReader(t *testing.T, v *instance.Validator, prop, lit string) (any, bool) {
	t.Helper()
	other := `"f":0.5`
	if prop == "f" {
		other = `"n":0`
	}
	raw := soleProperties(t, fmt.Sprintf(`{"T":[{"id":"a",%s,"%s":%s}]}`, other, prop, lit))
	vi, err := v.ValidateOne(t.Context(), "T", instance.RawInstance{Properties: raw})
	if err != nil {
		return nil, false
	}
	got, _ := vi.Property(prop)
	return got.Any(), true
}

// ysTemplate writes a .ys document holding n 0 and f 0.5, whose numbers ysReader replaces.
func ysTemplate(t *testing.T, s schema.Schema, v *instance.Validator) []byte {
	t.Helper()
	vi, err := v.ValidateOne(t.Context(), "T", instance.RawInstance{Properties: props{"id": "a", "n": int64(0), "f": 0.5}})
	require.NoError(t, err)
	g := graph.New(s)
	require.NoError(t, g.Add(t.Context(), vi))
	data, err := snapshot.Marshal(t.Context(), g.Snapshot())
	require.NoError(t, err)
	for _, anchor := range []string{`"n":0`, `"f":0.5`} {
		require.Equal(t, 1, bytes.Count(data, []byte(anchor)), "the document holds %s other than once:\n%s", anchor, data)
	}
	return data
}

// ysReader loads the template with lit at prop under revalidation and reports whether the validator accepted
// it.
func ysReader(t *testing.T, s schema.Schema, ys []byte, prop, lit string) bool {
	t.Helper()
	anchor := map[string]string{"n": `"n":0`, "f": `"f":0.5`}[prop]
	data := bytes.Replace(ys, []byte(anchor), []byte(`"`+prop+`":`+lit), 1)
	_, result := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(t.Context(), data, s, snapshot.WithIntegrityCheck(false),
			snapshot.WithRevalidation(diag.Error), snapshot.WithWarnings(warn))
	})
	for issue := range result.Issues() {
		require.Equal(t, instance.E_TYPE_MISMATCH, issue.Code(), ".ys load drew %s", result)
	}
	return diagtest.Err(result) == nil
}

func TestParse_RecordsWhereEachElementStarts(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		doc  string
		want []string
	}{
		"elements on their own lines": {
			"{\n  \"Person\": [\n    {\"name\": \"ada\"},\n    {\"name\": \"grace\"}\n  ],\n  \"Company\": [\n    {\"name\": \"acme\"}\n  ]\n}\n",
			[]string{"$.Company[0] 7:5", "$.Person[0] 3:5", "$.Person[1] 4:5"},
		},
		// The decoder reports the offset of the comma, not of the element.
		"an element after a comma": {`{"Person": [{"a": 1}, {"b": 2}]}`, []string{"$.Person[0] 1:13", "$.Person[1] 1:23"}},
		// jsonc writes a space for each byte of the comment, which holds one byte more than runes, so a measure
		// over jsonc's buffer gives column 26.
		"an element after a comment holding a multibyte rune": {`{"Person": [/* naïve */ {"a": 1}]}`, []string{"$.Person[0] 1:25"}},
		// The mark is one rune.
		"an element after a byte order mark": {"\uFEFF" + `{"Person": [{"a": 1}]}`, []string{"$.Person[0] 1:14"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parsed, result := parseDoc(t, c.doc)
			require.NoError(t, diagtest.Err(result))
			var got []string
			for _, batch := range parsed {
				for _, e := range batch.Elements {
					prov := e.Provenance
					assert.Equal(t, testSource.String(), prov.SourceName())
					span := prov.Span()
					assert.Equal(t, testSource, span.Source)
					assert.Equal(t, span.Start, span.End, "the span is not a point")
					got = append(got, fmt.Sprintf("%s %d:%d", prov.Path(), span.Start.Line, span.Start.Column))
				}
			}
			slices.Sort(got)
			assert.Equal(t, c.want, got)
		})
	}
}

// Each document puts the right answer and a plausible wrong one in different places.
func TestParse_DiagnosticSpansPinTheColumn(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		doc          string
		line, column int
	}{
		// The value, not the colon on the line above.
		{"a value that is not an array", "{\n  \"Person\":\n    42\n}\n", 3, 5},
		{"a value that is not an array on its name's line", "{\n  \"Person\": 42\n}\n", 2, 13},
		// The element's start, not the end of the token the decoder rejected.
		{"an element of the wrong type", "{\n  \"Person\": [\n    42\n  ]\n}\n", 3, 5},
		// The first byte no continuation repairs, not the element's start.
		{"a syntax error inside an element", `{"A": [{oops}]}`, 1, 9},
		// The line break, not the string's start.
		{"a syntax error at a line end", "{\"A\": \"abc\nx\"}", 1, 11},
		// The trailing token's start, not its end.
		{"trailing content", "{}\n12345\n", 2, 1},
		// The root value, past white space.
		{"a root that is not an object", "  [\n]\n", 1, 3},
		// The element, not its array.
		{"an element that is null", "{\n  \"Person\": [\n    null\n  ]\n}\n", 3, 5},
		{"a refused type name", "{\n  \"9bad\": []\n}\n", 2, 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			_, result := parseDoc(t, c.doc)
			issues := slices.Collect(result.Issues())
			require.NotEmpty(t, issues)
			first := issues[0]
			require.True(t, first.HasSpan(), first.Message())
			assert.Equal(t, testSource, first.Span().Source)
			got := first.Span().Start
			assert.Equal(t, [2]int{c.line, c.column}, [2]int{got.Line, got.Column}, first.Message())
		})
	}
}

// The decoder refuses a number or a null without a syntax error, so the parse reads on.
func TestParse_PathIndexesTheDocumentNotTheResult(t *testing.T) {
	t.Parallel()
	for _, middle := range []string{"42", "null"} {
		t.Run(middle, func(t *testing.T) {
			t.Parallel()
			parsed, result := parseDoc(t, `{"Person": [{"a": 1}, `+middle+`, {"b": 2}]}`)
			assert.Equal(t, 1, result.Len(), describe(result))
			var paths []string
			for _, e := range parsed["Person"].Elements {
				paths = append(paths, e.Provenance.Path().String())
			}
			assert.Equal(t, []string{"$.Person[0]", "$.Person[2]"}, paths)
		})
	}
}

func TestParse_ReadStartSkipsEveryBlank(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		doc, msg   string
		byteOffset int
	}{
		"a tab after a colon":             {"{\"A\":\t5}", "expected array", 6},
		"a carriage return after a comma": {"{\"A\": [],\r\n\"a b\": []}", "invalid type name", 11},
	} {
		_, result := parseDoc(t, c.doc)
		found := false
		for issue := range result.Issues() {
			if strings.HasPrefix(issue.Message(), c.msg) && issue.Span().Start.Offset == c.byteOffset {
				found = true
			}
		}
		assert.True(t, found, "%s: no %q at byte %d:%s", name, c.msg, c.byteOffset, describe(result))
	}
	parsed, result := parseDoc(t, "{\"A\": [{},\r\n{}]}")
	require.NoError(t, diagtest.Err(result))
	require.Len(t, parsed["A"].Elements, 2)
	assert.Equal(t, 12, parsed["A"].Elements[1].Provenance.Span().Start.Offset)
}

// Decoding into a map keeps the last array and drops the first one's whole batch.
func TestParse_ARepeatedTypeKeyIsReportedAndRead(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		doc  string
		want []string
	}{
		"two arrays":                          {"{\"Person\": [{\"id\": \"p1\"}],\n \"Person\": [{\"id\": \"p2\"}]}", []string{"p1", "p2"}},
		"after a value that was not an array": {"{\"Person\": 5,\n \"Person\": [{\"id\": \"p2\"}]}", []string{"p2"}},
		"spelled with an escape":              {"{\"Person\": [{\"id\": \"p1\"}],\n \"P\\u0065rson\": [{\"id\": \"p2\"}]}", []string{"p1", "p2"}},
		"after an empty array":                {"{\"Person\": [],\n \"Person\": [{\"id\": \"p2\"}]}", []string{"p2"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parsed, result := parseDoc(t, c.doc)
			require.True(t, issueAt(result, `repeated type key "Person"`, 2, 2), describe(result))
			rows, ok := parsed["Person"]
			require.True(t, ok, "no entry for Person")
			var ids []string
			for _, r := range rows.Elements {
				ids = append(ids, r.Properties["id"].(string))
			}
			assert.Equal(t, c.want, ids)
		})
	}

	t.Run("the repeated array is read, and its own faults are reported", func(t *testing.T) {
		t.Parallel()
		parsed, result := parseDoc(t, `{"Person": [{"id": "p1"}], "Person": [null, {"id": "p3"}]}`)
		// The repetition, and the null element inside the repeated array.
		require.Equal(t, 2, result.Len(), describe(result))
		require.Len(t, parsed["Person"].Elements, 2)
		// The second array indexes its own elements.
		assert.Equal(t, "$.Person[1]", parsed["Person"].Elements[1].Provenance.Path().String())
	})

	t.Run("distinct keys are not repetitions", func(t *testing.T) {
		t.Parallel()
		parsed, result := parseDoc(t, `{"Person": [{"id": "p1"}], "person2": [], "Company": [{"id": "c1"}]}`)
		for issue := range result.Issues() {
			assert.NotContains(t, issue.Message(), "repeated")
		}
		assert.Len(t, parsed["Person"].Elements, 1)
		assert.Len(t, parsed["Company"].Elements, 1)
	})
}

// The root object's instances are still parsed.
func TestParse_TrailingContentIsRefused(t *testing.T) {
	t.Parallel()
	const root = `{"A": [{"id": "1"}]}`
	// The root is 20 bytes, so a tail's first byte is column 21 of line 1.
	for _, c := range []struct {
		name         string
		tail         string
		line, column int
	}{
		{"a bare word", " xyz", 1, 22},
		{"a closing brace", "}", 1, 21},
		{"a closing bracket", "]", 1, 21},
		{"markup", "\n<html>", 2, 1},
		{"a comma", ",", 1, 21},
		{"an unterminated block comment", " /*", 1, 22},
		{"a second object", ` {"B": []}`, 1, 22},
		{"an array", "[]", 1, 21},
		{"a string", ` "extra"`, 1, 22},
		{"a number", " 123", 1, 22},
		// jsonc blanks a comma before a closing bracket, after the root too.
		{"a comma before a closing bracket", ",]", 1, 21},
		{"a comma before a closing bracket on the next line", ",\n]", 1, 21},
		{"a comma after a comment", " /* c */,}", 1, 29},
		{"a byte that is not UTF-8", " \xff", 1, 22},
		// A carriage return ends a line comment.
		{"a word after a line comment a carriage return ends", " // done\rxyz", 2, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			parsed, result := parseDoc(t, root+c.tail)
			require.True(t, issueAt(result, "unexpected content after root object", c.line, c.column), describe(result))
			assert.Equal(t, 1, result.Len(), describe(result))
			assert.Len(t, parsed["A"].Elements, 1)
		})
	}

	for _, c := range []struct{ name, tail string }{
		{"nothing", ""},
		{"white space", " \t\r\n"},
		{"a line comment", " // done"},
		{"a line comment holding a tab", " // a\tb"},
		{"a block comment", " /* done */\n"},
		{"comments of both kinds", " /* a, b */ // c, ]\r\n/**/"},
		{"line comments a carriage return ends", " // a\r// b\r"},
	} {
		t.Run("accepts "+c.name, func(t *testing.T) {
			t.Parallel()
			_, result := parseDoc(t, root+c.tail)
			require.NoError(t, diagtest.Err(result), describe(result))
		})
	}

	for tail, want := range map[string]string{
		" xyz":  "found 'x'",
		" é":    "found 'é'",
		",]":    "found ','",
		" /*":   "found '/'",
		" \xff": "found byte 0xff",
	} {
		t.Run("names what it found in "+strconv.Quote(tail), func(t *testing.T) {
			t.Parallel()
			_, result := parseDoc(t, root+tail)
			assert.Equal(t, want, detailAt(result, "unexpected content"))
		})
	}
}

// The instance is still produced, holding the value the decoder kept.
func TestParse_ARepeatedMemberIsReported(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		elem   string
		member string
		column int
	}{
		{"at the top of the instance", `{"id": "a", "id": "b"}`, "id", 14},
		{"inside a composed child", `{"id": "a", "kids": [{"n": 1, "n": 2}]}`, "n", 32},
		{"inside an edge object", `{"id": "a", "boss": {"_target_id": "x", "_target_id": "y"}}`, "_target_id", 42},
		{"spelled with an escape", `{"id": "a", "i\u0064": "b"}`, "id", 14},
		{"with equal values", `{"id": "a", "id": "a"}`, "id", 14},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			// The element starts at column 2 of line 2.
			parsed, result := parseDoc(t, "{\"Person\": [{\"id\": \"before\"},\n "+c.elem+", {\"id\": \"after\"}]}")
			require.True(t, issueAt(result, "repeated member \""+c.member+"\"", 2, c.column), describe(result))
			var paths []string
			for _, r := range parsed["Person"].Elements {
				paths = append(paths, r.Provenance.Path().String())
			}
			assert.Equal(t, []string{"$.Person[0]", "$.Person[1]", "$.Person[2]"}, paths)
		})
	}

	t.Run("the detail names the first occurrence", func(t *testing.T) {
		t.Parallel()
		_, result := parseDoc(t, "{\"Person\": [\n  {\"a\": 1,\n   \"b\": 2,\n   \"a\": 3}]}")
		require.True(t, issueAt(result, `repeated member "a"`, 4, 4), describe(result))
		got := detailAt(result, "repeated member")
		assert.True(t, strings.HasPrefix(got, "first at 2:4;"), "detail %q, want it to name 2:4", got)
	})

	t.Run("the instance holds the value the decoder kept", func(t *testing.T) {
		t.Parallel()
		parsed, result := parseDoc(t, `{"Person": [{"id": "a", "id": "b"}]}`)
		require.Equal(t, 1, result.Len(), describe(result))
		require.Len(t, parsed["Person"].Elements, 1)
		// encoding/json keeps the last value of a repeated name.
		assert.Equal(t, "b", parsed["Person"].Elements[0].Properties["id"])
	})

	t.Run("every repetition is reported", func(t *testing.T) {
		t.Parallel()
		_, result := parseDoc(t, `{"Person": [{"a": 1, "a": 2, "b": 3, "b": 4, "a": 5}]}`)
		assert.Equal(t, 3, result.Len(), describe(result))
	})

	// Past sixteen names an object's names are looked up through an index.
	wide := func(n int, extra ...string) string {
		var b strings.Builder
		b.WriteString("{")
		for i := range n {
			if i > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, `"m%d": %d`, i, i)
		}
		for _, e := range extra {
			fmt.Fprintf(&b, `, "%s": 0`, e)
		}
		b.WriteString("}")
		return b.String()
	}
	for _, c := range []struct {
		name string
		elem string
		want int
	}{
		{"a repeat of an early name in a wide object", wide(40, "m3"), 1},
		{"a repeat of a late name in a wide object", wide(40, "m39"), 1},
		{"a repeat that crosses the threshold", wide(16, "m0"), 1},
		{"a repeat of the name that crosses the threshold", wide(17, "m16"), 1},
		{"repeats before and after the threshold", wide(14, "m1", "x", "y", "z", "m2", "x"), 3},
		{"a wide object with no repeat", wide(40), 0},
		{"a wide object after a wide object", `{"a": ` + wide(40) + `, "b": ` + wide(40) + `}`, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			_, result := parseDoc(t, `{"Person": [`+c.elem+`]}`)
			assert.Equal(t, c.want, result.Len(), describe(result))
		})
	}

	t.Run("the detail names the first occurrence past the index threshold", func(t *testing.T) {
		t.Parallel()
		// In an indexed object the third repeat still names the first occurrence.
		doc := "{\"Person\": [\n " + wide(20, "m0", "m0") + "]}"
		_, result := parseDoc(t, doc)
		first := strings.Index(doc, `"m0"`)
		want := "first at 2:" + strconv.Itoa(first-strings.IndexByte(doc, '\n'))
		require.Equal(t, 2, result.Len(), describe(result))
		for issue := range result.Issues() {
			for _, d := range issue.Details() {
				if d.Key == diag.DetailKeyDetail {
					assert.True(t, strings.HasPrefix(d.Value, want+";"), "detail %q, want it to name %q", d.Value, want)
				}
			}
		}
	})

	// A repeat the scan reaches only by reading a string, an array or a value whole.
	for _, c := range []struct{ name, elem string }{
		{"after a value holding an escaped quote", `{"a": "x\"", "b": 1, "a": 2}`},
		{"after a value holding a comma", `{"a": "x, y", "b": 1, "a": 2}`},
		{"after an array value", `{"a": [1, 2], "a": 3}`},
		{"after an array of objects", `{"a": [{"b": 1}], "a": 3}`},
		{"after a value holding a closing brace", `{"a": "}, {", "b": 1, "a": 2}`},
		{"after a value holding a closing bracket", `{"a": "[,]", "b": 1, "a": 2}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			doc := `{"Person": [` + c.elem + `]}`
			_, result := parseDoc(t, doc)
			assert.Equal(t, 1, result.Len(), describe(result))
			assert.True(t, issueAt(result, `repeated member "a"`, 1, 1+strings.LastIndex(doc, `"a"`)), describe(result))
		})
	}

	for _, c := range []struct{ name, elem string }{
		{"one name in two objects", `{"a": {"x": 1}, "b": {"x": 2}}`},
		{"one name in two array elements", `{"xs": [{"n": 1}, {"n": 2}]}`},
		{"a value that spells a member name", `{"xs": ["id", "id"], "id": "id"}`},
		{"a name holding an escaped quote", `{"a\"b": 1, "a": 2, "b": 3}`},
		{"a value holding an escaped quote and a colon", `{"id": "\"id\": ", "note": "x"}`},
		{"a name repeated after a nested object closes", `{"a": {"b": 1}, "b": 2}`},
		{"an array of strings repeating one", `{"xs": ["a", "b", "c", "b"]}`},
		// What a string value spells is not a member.
		{"a value spelling a repeated member", `{"a": "x, \"z\": 1, \"z\": 2", "b": 3}`},
	} {
		t.Run("accepts "+c.name, func(t *testing.T) {
			t.Parallel()
			parsed, result := parseDoc(t, `{"Person": [`+c.elem+`]}`)
			require.NoError(t, diagtest.Err(result), describe(result))
			assert.Len(t, parsed["Person"].Elements, 1)
		})
	}
}

// A caller that ranges over the result must see each type the document gives an array, empty or not.
func TestParse_AnEmptyArrayKeepsItsKey(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name      string
		doc       string
		key       string
		ok, entry bool
	}{
		{"an empty array", `{"Person": []}`, "Person", true, true},
		{"an array of refused elements", `{"Person": [null, 42]}`, "Person", false, true},
		{"a value that is not an array", `{"Person": 5}`, "Person", false, false},
		{"an invalid type name", `{"person": []}`, "person", false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			parsed, result := parseDoc(t, c.doc)
			require.Equal(t, c.ok, diagtest.Err(result) == nil, describe(result))
			rows, entry := parsed[c.key]
			require.Equal(t, c.entry, entry, "%v", parsed)
			assert.Empty(t, rows.Elements)
		})
	}
}

func TestParse_AnEmptyArrayOfAnUnknownTypeReachesTheValidator(t *testing.T) {
	t.Parallel()
	s, loadResult := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), "schema \"s\"\ntype Person {\n\tid String primary\n}\n", "s.yammm", schema.WithWarnings(warn))
	})
	require.NoError(t, diagtest.Err(loadResult), describe(loadResult))
	parsed, result := parseDoc(t, `{"Person": [], "Nobody": []}`)
	require.NoError(t, diagtest.Err(result), describe(result))
	v := instance.NewValidator(s)
	var codes []diag.Code
	for _, name := range []string{"Person", "Nobody"} {
		raws, ok := parsed[name]
		require.True(t, ok, "no entry for %q", name)
		_, vr := diagtest.Issues(t, func() ([]instance.ValidInstance, error) {
			return v.Validate(t.Context(), name, rawsOf(raws.Elements))
		})
		for issue := range vr.Issues() {
			codes = append(codes, issue.Code())
		}
	}
	assert.Equal(t, []diag.Code{instance.E_INSTANCE_TYPE_NOT_FOUND}, codes)
}

func TestParse_AnUnreadableDocumentReportsOneFault(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		doc      string
		messages []string
		kept     map[string]int
	}{
		{"truncated inside an element", `{"Person": [{"name":`, []string{"error reading array element"}, map[string]int{"Person": 0}},
		{"a syntax error inside an element", `{"A": [{"x": 1}, {bad}], "B": [{"id": "1"}]}`, []string{"error reading array element"}, map[string]int{"A": 1}},
		{"a missing comma between elements", `{"A": [{"x": 1} {"y": 2}], "B": [{"id": "1"}]}`, []string{"error reading array element"}, map[string]int{"A": 1}},
		{"a syntax error inside a value that is not an array", `{"A": {"x": [}, "B": [{"id": "1"}]}`, []string{"expected array", "error skipping value"}, map[string]int{}},
		{"a syntax error inside the value of an invalid type name", `{"a b": [{"x": 1}, {bad}], "B": [{"id": "1"}]}`, []string{"invalid type name", "error skipping value"}, map[string]int{}},
		{"a syntax error inside a repeated key's value", `{"A": [], "A": [{bad}], "B": [{"id": "1"}]}`, []string{"repeated type key", "error reading array element"}, map[string]int{"A": 0}},
		{"a missing comma after an array", `{"A": [{"x": 1}] "B": [{"id": "1"}]}`, []string{"error reading key"}, map[string]int{"A": 1}},
		{"a value that cannot open", `{"A": x, "B": [{"id": "1"}]}`, []string{"error reading array"}, map[string]int{}},
		{"an array closed by a brace", `{"A": [{"x": 1}}, "B": [{"id": "1"}]}`, []string{"error reading closing bracket"}, map[string]int{"A": 1}},
		{"a root closed by a bracket", `{"A": [{"x": 1}]]`, []string{"error reading closing brace"}, map[string]int{"A": 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			parsed, result := parseDoc(t, c.doc)
			issues := slices.Collect(result.Issues())
			require.Len(t, issues, len(c.messages), describe(result))
			for _, want := range c.messages {
				assert.True(t, slices.ContainsFunc(issues, func(i diag.Issue) bool { return strings.Contains(i.Message(), want) }),
					"no issue says %q:%s", want, describe(result))
			}
			assert.NotContains(t, parsed, "B", "B was read after the decoder was lost")
			got := map[string]int{}
			for name, rows := range parsed {
				got[name] = len(rows.Elements)
			}
			assert.Equal(t, c.kept, got)
		})
	}
}

// The decoder must skip the entire value to stay in step for the type names after it.
func TestParse_AValueThatIsNotAnArrayIsSkippedWhole(t *testing.T) {
	t.Parallel()
	for _, value := range []string{
		`{"x": [1, [2, {"y": []}]]}`,
		`{"x": {"y": {}}}`,
		`{"a": {"b": {"c": "deep"}}}`,
		`"not an array"`,
		`123`,
		`null`,
		`true`,
	} {
		t.Run(value, func(t *testing.T) {
			t.Parallel()
			parsed, result := parseDoc(t, `{"A": `+value+`, "B": [{"id": "1"}]}`)
			assert.Equal(t, 1, result.Len(), describe(result))
			assert.True(t, issueAt(result, "expected array", 1, 7), describe(result))
			assert.Len(t, parsed["B"].Elements, 1)
		})
	}
}

// temporalDocument holds an empty list and an empty optional composition, each of which the library keeps
// apart from an absent one, and a sensor whose required association is not set.
const temporalDocument = `{"Sensor": [
	{
		"id": "s1", "installed": "2026-08-21", "decommissioned": "2026-08-22",
		"created_at": "2026-08-21T09:30:00.5Z",
		"seen_at": "2026-08-21T11:30:00.25+02:00", "day": "2026-08-21",
		"stamp": "2026-08-21T09:30:00Z",
		"days": ["2026-08-21", "2026-08-22"], "stamps": ["2026-08-21T09:30:00Z"], "labels": [],
		"has_reading": [{"at": "2026-08-21T10:00:00Z", "on": "2026-08-21"}],
		"in_casing": [{"serial": "c1"}],
		"feeds": {"_target_id": "s1", "since": "2026-08-21T11:00:00Z"},
		"neighbours": [{"_target_id": "s2"}]
	},
	{
		"id": "s2", "installed": "2026-08-23", "created_at": "2026-08-23T09:30:00Z",
		"in_casing": [{"serial": "c2"}], "has_reading": []
	}
]}`

func loadTemporal(t *testing.T) schema.Schema {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "schema", "gogen", "testdata", "temporal.yammm"))
	require.NoError(t, err)
	s, err := schema.Load(t.Context(), path)
	require.NoError(t, err)
	return s
}

// readSnapshot reads doc as the CLI reads a data file and returns its graph's .ys document. Any diagnostic
// fails the test.
func readSnapshot(t *testing.T, s schema.Schema, doc []byte) []byte {
	t.Helper()
	parsed, result := jsondata.Parse(t.Context(), testSource, doc)
	require.NoError(t, diagtest.Err(result), "%s", doc)
	v := instance.NewValidator(s)
	g := graph.New(s)
	for _, typeName := range slices.Sorted(maps.Keys(parsed)) {
		for _, raw := range parsed[typeName].Elements {
			valid, err := v.ValidateOne(t.Context(), typeName, raw.RawInstance)
			require.NoError(t, err, "%s", doc)
			require.NoError(t, g.Add(t.Context(), valid), "%s", doc)
		}
	}
	ys, result := diagtest.Issues(t, func() ([]byte, error) {
		return snapshot.Marshal(t.Context(), g.Snapshot())
	})
	require.NoError(t, diagtest.Err(result))
	return ys
}

// The document decodes into the generated Graph with no key left over, and the CLI reads what the Graph
// encodes back to the same graph.
func TestRoundTrip_Temporal(t *testing.T) {
	t.Parallel()
	s := loadTemporal(t)
	doc := []byte(temporalDocument)
	want := readSnapshot(t, s, doc)

	var got temporal.Graph
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.DisallowUnknownFields()
	require.NoError(t, dec.Decode(&got), "decode into the generated Graph")
	require.Len(t, got.Sensor, 2, "the Graph key does not pair with the document")
	sn := got.Sensor[0]
	utc := func(y, mo, d, h, mi, sec, ns int) time.Time {
		return time.Date(y, time.Month(mo), d, h, mi, sec, ns, time.UTC)
	}
	for name, tc := range map[string]struct{ got, want time.Time }{
		"installed":      {sn.Installed.Time, utc(2026, 8, 21, 0, 0, 0, 0)},
		"decommissioned": {sn.Decommissioned.Time, utc(2026, 8, 22, 0, 0, 0, 0)},
		"created_at":     {sn.CreatedAt, utc(2026, 8, 21, 9, 30, 0, 500_000_000)},
		"seen_at":        {*sn.SeenAt, utc(2026, 8, 21, 9, 30, 0, 250_000_000)},
		"day":            {sn.Day.Time, utc(2026, 8, 21, 0, 0, 0, 0)},
		"stamp":          {sn.Stamp.Time, utc(2026, 8, 21, 9, 30, 0, 0)},
		"reading.at":     {sn.HasReading[0].At, utc(2026, 8, 21, 10, 0, 0, 0)},
		"reading.on":     {sn.HasReading[0].On.Time, utc(2026, 8, 21, 0, 0, 0, 0)},
		"feeds.since":    {*sn.Feeds.Since, utc(2026, 8, 21, 11, 0, 0, 0)},
	} {
		assert.True(t, tc.got.Equal(tc.want), "%s decoded as %s, want %s", name, tc.got, tc.want)
	}
	assert.Len(t, sn.Days, 2)
	assert.Len(t, sn.Stamps, 1)
	if assert.Len(t, sn.InCasing, 1) {
		assert.Equal(t, "c1", sn.InCasing[0].Serial)
	}
	if assert.NotNil(t, sn.Feeds) {
		assert.Equal(t, "s1", sn.Feeds.TargetID)
	}
	if assert.Len(t, sn.Neighbours, 1) {
		assert.Equal(t, "s2", sn.Neighbours[0].TargetID)
	}
	assert.NotNil(t, sn.Labels, "labels decoded as an absent list")
	assert.Empty(t, sn.Labels)

	again, err := json.Marshal(got)
	require.NoError(t, err)
	// Only a required unset field is written null, and the validator reads that null as the key left out.
	assert.Equal(t, 1, bytes.Count(again, []byte("null")), "%s", again)
	assert.Contains(t, string(again), `"feeds":null}`)
	assert.Equal(t, string(want), string(readSnapshot(t, s, again)), "the re-encoded document reads to another graph")
}

// compositionsOf returns, per instance of doc, the sorted names of the compositions it states, an empty one
// included.
func compositionsOf(t *testing.T, s schema.Schema, doc []byte) [][]string {
	t.Helper()
	parsed, result := jsondata.Parse(t.Context(), testSource, doc)
	require.NoError(t, diagtest.Err(result), "%s", doc)
	v := instance.NewValidator(s)
	sensor, ok := s.Type("Sensor")
	require.True(t, ok, "no type Sensor")
	var out [][]string
	for _, raw := range parsed["Sensor"].Elements {
		_, err := v.ValidateOne(t.Context(), "Sensor", raw.RawInstance)
		require.NoError(t, err, "%s", doc)
		var names []string
		for rel := range sensor.AllCompositions() {
			if held, ok := raw.Properties[rel.FieldName()]; ok && held != nil {
				names = append(names, rel.Name())
			}
		}
		slices.Sort(names)
		out = append(out, names)
	}
	return out
}

// The document keeps an empty composition apart from an absent one, which the graph's snapshot does not show.
func TestRoundTrip_TemporalKeepsAnEmptyComposition(t *testing.T) {
	t.Parallel()
	s := loadTemporal(t)
	doc := []byte(temporalDocument)
	var got temporal.Graph
	require.NoError(t, json.Unmarshal(doc, &got))
	again, err := json.Marshal(got)
	require.NoError(t, err)
	want := compositionsOf(t, s, doc)
	require.Equal(t, []string{"HAS_READING", "IN_CASING"}, want[1], "the document's second sensor")
	assert.Equal(t, want, compositionsOf(t, s, again), "%s", again)
}
