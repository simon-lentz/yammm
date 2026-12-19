package graph_test

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/graph"
)

func TestFormatKey(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		values []any
		want   string
	}{
		"single string":            {[]any{"ABC123"}, `["ABC123"]`},
		"single int":               {[]any{42}, `[42]`},
		"composite string and int": {[]any{"us", 12345}, `["us",12345]`},
		"empty slice spread":       {[]any{}, `[]`},
		// A variadic given nothing is a nil slice, which marshals to null.
		"no arguments":          {nil, `null`},
		"string with quotes":    {[]any{`He said "hello"`}, `["He said \"hello\""]`},
		"string with backslash": {[]any{`path\to\file`}, `["path\\to\\file"]`},
		"string with brackets":  {[]any{"[abc]"}, `["[abc]"]`},
		"float value":           {[]any{3.14159}, `[3.14159]`},
		"whole float":           {[]any{float64(5)}, `[5]`},
		"boolean value":         {[]any{true}, `[true]`},
		"nil value":             {[]any{nil}, `[null]`},
		"unicode string":        {[]any{"日本語"}, `["日本語"]`},
	} {
		assert.Equal(t, tt.want, graph.FormatKey(tt.values...), name)
	}
}

func TestFormatKey_PanicsOnAValueJSONCannotHold(t *testing.T) {
	t.Parallel()
	assert.Panics(t, func() { graph.FormatKey(make(chan int)) })
}

func TestParseKey_RoundTrip(t *testing.T) {
	t.Parallel()
	for name, values := range map[string][]any{
		"single string":         {"ABC123"},
		"string and int":        {"us", int64(12345)},
		"empty key, not nil":    {},
		"quotes and brackets":   {`he said "hi"`, "[bracketed]"},
		"unicode":               {"café — 日本語 🙂"},
		"beyond 2^53":           {int64(9007199254740993)},
		"int64 bounds":          {int64(math.MaxInt64), int64(math.MinInt64)},
		"negative int":          {int64(-42)},
		"fractional float":      {3.25, -0.5},
		"bools":                 {true, false},
		"nil component":         {nil},
		"mixed multi-component": {"region", int64(100), true, nil, 1.5},
	} {
		key := graph.FormatKey(values...)
		got, err := graph.ParseKey(key)
		require.NoError(t, err, name)
		assert.Equal(t, values, got, name)
		assert.Equal(t, key, graph.FormatKey(got...), name)
	}
}

// A component's Go type comes from the literal's form, as the .ys reader reads one.
func TestParseKey_ReadsEachLiteralByItsForm(t *testing.T) {
	t.Parallel()
	for key, want := range map[string]any{
		`[5]`:                    int64(5),
		`[-5]`:                   int64(-5),
		`[-0]`:                   int64(0),
		`[5.0]`:                  float64(5),
		`[5.5]`:                  5.5,
		`[5e2]`:                  float64(500),
		`[5E2]`:                  float64(500),
		`[9223372036854775807]`:  int64(math.MaxInt64),
		`[-9223372036854775808]`: int64(math.MinInt64),
		"  [\"a\"] \n\t":         "a",
	} {
		got, err := graph.ParseKey(key)
		require.NoError(t, err, key)
		assert.Equal(t, []any{want}, got, key)
	}
}

// The literal is refused whether FormatKey wrote it or a caller did, never read as its nearest float64.
func TestParseKey_RefusesAnIntegerPastInt64(t *testing.T) {
	t.Parallel()
	for _, key := range []string{
		graph.FormatKey(1e20), graph.FormatKey(float64(1 << 63)), graph.FormatKey(-1e20),
		graph.FormatKey(uint64(math.MaxUint64)), graph.FormatKey(uint64(math.MaxInt64) + 1),
		`[9223372036854775808]`, `[-9223372036854775809]`, `["a",99999999999999999999]`,
	} {
		_, err := graph.ParseKey(key)
		assert.ErrorContains(t, err, "is an integer literal no int64 holds", key)
	}
}

func TestParseKey_Errors(t *testing.T) {
	t.Parallel()
	for key, want := range map[string]string{
		``:                          "parsing key",
		`null`:                      "want a JSON array",
		`{"a":1}`:                   "parsing key",
		`"abc"`:                     "parsing key",
		`5`:                         "parsing key",
		`["a"`:                      "parsing key",
		`["a"] junk`:                "trailing content",
		`["a"]["b"]`:                "trailing content",
		`[["a"]]`:                   "component 0 is not a scalar",
		`[{"a":1}]`:                 "component 0 is not a scalar",
		`["a",[1]]`:                 "component 1 is not a scalar",
		`[1e999]`:                   "component 0 is a number literal no finite float64 holds",
		`["a",9223372036854775808]`: "component 1 is an integer literal no int64 holds",
	} {
		_, err := graph.ParseKey(key)
		assert.ErrorContains(t, err, want, "key %q", key)
	}
}

// A parse never panics, and whatever it accepts renders to a string it accepts identically.
func FuzzParseKey(f *testing.F) {
	for _, values := range [][]any{
		{"ABC123"},
		{"us", int64(12345)},
		{int64(9007199254740993)},
		{3.25},
		{true, false},
		{nil},
		{"quote\"brace{bracket["},
		{"café 🙂"},
		{},
	} {
		f.Add(graph.FormatKey(values...))
	}
	// Shapes the parser must reject.
	for _, s := range []string{
		"", "[", "]", "null", "{}", `"x"`, "5",
		`["a"] trailing`, `[["nested"]]`, `[{"o":1}]`,
		`[1e999]`, `[99999999999999999999]`, "[\x00]", "[\xff]",
	} {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, s string) {
		values, err := graph.ParseKey(s)
		if err != nil {
			return
		}
		rendered := graph.FormatKey(values...)
		reparsed, err := graph.ParseKey(rendered)
		require.NoError(t, err, "%q accepted, but its rendering %q did not", s, rendered)
		assert.Equal(t, rendered, graph.FormatKey(reparsed...), "the second parse of %q", s)
	})
}
