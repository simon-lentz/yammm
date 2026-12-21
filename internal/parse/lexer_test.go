package parse_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

// lexed writes each token of src as its kind, a space and its value.
func lexed(src string) []string {
	var out []string
	for _, tok := range parse.Lex(src) {
		out = append(out, tok.Kind+" "+tok.Value)
	}
	return out
}

// The rule order resolves every overlapping token shape.
func TestLex(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		src  string
		want []string
	}{
		"a float before a malformed number":         {"2.5e10", []string{"FLOAT 2.5e10"}},
		"a float with trailing junk is malformed":   {"1.5e5x", []string{"INVALID_NUMBER 1.5e5x"}},
		"an integer with trailing junk too":         {"0x10", []string{"INVALID_NUMBER 0x10"}},
		"a bare integer":                            {"42", []string{"INTEGER 42"}},
		"a caret is no operator":                    {"^", []string{"ANY_OTHER ^"}},
		"a slash pair on one line is a regex":       {"/ab/", []string{"REGEXP /ab/"}},
		"a lone slash is division":                  {"a / b", []string{"LC_WORD a", "WS  ", "SLASH /", "WS  ", "LC_WORD b"}},
		"a line comment before a regex":             {"//x/", []string{"SL_COMMENT //x/"}},
		"a block comment before a regex":            {"/*x*/", []string{"DOC_COMMENT /*x*/"}},
		"white space and comments are tokens":       {"a // c\nb", []string{"LC_WORD a", "WS  ", "SL_COMMENT // c", "WS \n", "LC_WORD b"}},
		"a variable before a bare dollar":           {"$a $", []string{"VARIABLE $a", "WS  ", "DOLLAR $"}},
		"a variable in upper case":                  {"$WORKS_AT", []string{"VARIABLE $WORKS_AT"}},
		"a variable begins with a letter or digit":  {"$_x", []string{"DOLLAR $", "USCORE _", "LC_WORD x"}},
		"keywords are ordinary words":               {"schema String", []string{"LC_WORD schema", "WS  ", "UC_WORD String"}},
		"a word that begins with a keyword":         {"trueish", []string{"LC_WORD trueish"}},
		"an escape the rule admits":                 {`"\x"`, []string{`STRING "\x"`}},
		"an escape it does not breaks the literal":  {`"\q"`, []string{`ANY_OTHER "`, `ANY_OTHER \`, "LC_WORD q", `ANY_OTHER "`}},
		"an escape cannot carry a regex over lines": {"/a\\\nb/", []string{"SLASH /", "LC_WORD a", `ANY_OTHER \`, "WS \n", "LC_WORD b", "SLASH /"}},
		"an operator before its prefixes": {"-->*->->>=<===!=!~&&||@@", []string{
			"ASSOC -->", "COMP *->", "ARROW ->", "GTE >=", "LTE <=", "EQUAL ==", "NOTEQUAL !=", "NOTMATCH !~", "AND &&", "OR ||", "ATAT @@",
		}},
		"a match": {"=~", []string{"MATCH =~"}},
		"one leading byte order mark is no token": {"\uFEFFa", []string{"LC_WORD a"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, lexed(tc.src))
		})
	}
}

// The offsets are bytes, the skipped byte order mark's included, and no byte is in two tokens or in none.
func TestLex_TokensTileTheSource(t *testing.T) {
	t.Parallel()
	for _, src := range []string{"", "¤", "\x00", "€uro", "\\", "\"unterminated", "🙂", "\"héllo\" x", "\uFEFFa b", "a\xffb"} {
		at := len(src) - len(strings.TrimPrefix(src, "\uFEFF"))
		for _, tok := range parse.Lex(src) {
			assert.Equal(t, at, tok.Start, "%q", src)
			require.Equal(t, src[at:tok.End], tok.Value, "%q", src)
			at = tok.End
		}
		assert.Equal(t, len(src), at, "%q", src)
	}
}

func TestLex_ConcurrentCalls(t *testing.T) {
	t.Parallel()
	const src = "schema \"s\"\n/* d */ type T { id String primary @a(1.5, \"x\") }\n"
	want := parse.Lex(src)
	yammmtest.RunConcurrent(8, 25, func() { assert.Equal(t, want, parse.Lex(src)) })
}

func TestFirstToken(t *testing.T) {
	t.Parallel()
	for src, want := range map[string]string{
		"schema \"s\"":               "schema",
		"// a\n/* b */\n\ttype A {}": "type",
		"\uFEFF  part type P {}":     "part",
		"// only a comment":          "",
		"":                           "",
	} {
		assert.Equal(t, want, parse.FirstToken(src), "%q", src)
	}
}

const (
	nulRefused     = `NUL character (U+0000) in the source; a string writes it as \0`
	markRefused    = "byte order mark (U+FEFF) past the start of the source"
	invalidRefused = "invalid UTF-8 encoding"
)

// In a comment or a literal a run of refused text draws one E_SYNTAX at its own bytes. Each place holds the run
// at "@#".
func TestParse_SourceRulesHoldInEveryToken(t *testing.T) {
	t.Parallel()
	runs := map[string]struct{ bytes, why string }{
		"an invalid byte":             {"\xff", invalidRefused},
		"a truncated character":       {"\xe2\x82", invalidRefused},
		"adjacent invalid bytes":      {"\xff\xfe", invalidRefused},
		"a byte order mark":           {"\uFEFF", markRefused},
		"a NUL":                       {"\x00", nulRefused},
		"a run of a hundred thousand": {strings.Repeat("\x00", 100_000), nulRefused},
	}
	places := map[string]string{
		"a line comment": inType("// a @# b"),
		"a doc comment":  inType("/* a @# b */\n\tn Integer"),
		"a string":       inType("k Enum[\"a@#b\", \"c\"]"),
		"a regex":        inType("! \"m\" id =~ /a@#b/"),
		"a schema name":  "schema \"s@#\"\ntype T {\n\tid String primary\n}\n",
	}
	for runName, run := range runs {
		for placeName, place := range places {
			t.Run(runName+" in "+placeName, func(t *testing.T) {
				t.Parallel()
				src := strings.Replace(place, "@#", run.bytes, 1)
				at := strings.Index(place, "@#")
				_, issues := parseString(src)
				require.Len(t, issues, 1)
				assert.Equal(t, diagnostic.Error, issues[0].Severity())
				assert.Equal(t, parse.InvalidSyntax, issues[0].Code())
				assert.Equal(t, run.why, issues[0].Message())
				assert.Equal(t, at, issues[0].Span().Start.Offset)
				assert.Equal(t, at+len(run.bytes), issues[0].Span().End.Offset)
			})
		}
	}
}

// A change of kind starts another run. U+FFFD written as itself is accepted and ends a run of invalid bytes, and
// U+0000 and U+FEFF are accepted as escapes.
func TestParse_EachRunOfRefusedTextIsOneIssue(t *testing.T) {
	t.Parallel()
	for text, want := range map[string][]string{
		"\x00\x00\uFEFF\uFEFF\xff\xfe": {"\x00\x00", "\uFEFF\uFEFF", "\xff\xfe"},
		"\x00\x00a\x00":                {"\x00\x00", "\x00"},
		"\uFEFF\xef\uFEFF":             {"\uFEFF", "\xef", "\uFEFF"},
		"a \xff b \x00 c \xfe d":       {"\xff", "\x00", "\xfe"},
		"\xff\uFFFD":                   {"\xff"},
	} {
		src := inType("// " + text)
		_, issues := parseString(src)
		var got []string
		for _, iss := range issues {
			got = append(got, textAt(src, iss.Span()))
		}
		assert.Equal(t, want, got, "%q", text)
	}
	parseClean(t, inType("// \uFFFD\n\tk Enum[\"\\0\", \"\\uFEFF\", \"\uFFFD\"]"))
}

// One mark at the start is skipped and counted: three bytes of every offset, and one column of line 1.
func TestParse_OneLeadingByteOrderMarkIsSkipped(t *testing.T) {
	t.Parallel()
	const mark = "\uFEFF"
	src := inType("n Integer")
	plain, marked := parseClean(t, src), parseClean(t, mark+src)
	shift := func(p location.Position, columns int) location.Position {
		return location.Position{Line: p.Line, Column: p.Column + columns, Offset: p.Offset + len(mark)}
	}
	assert.Equal(t, shift(plain.NameSpan.Start, 1), marked.NameSpan.Start)
	assert.Equal(t, shift(plain.Types[0].Span.Start, 0), marked.Types[0].Span.Start)

	for src, site := range map[string]string{
		mark + mark + "schema \"s\"\n": "1:2",
		"schema " + mark + "\"s\"\n":   "1:8",
	} {
		_, issues := parseString(src)
		want := "fatal E_SYNTAX@" + site + " [" + mark + `] unexpected token "\ufeff" in the schema header`
		assert.Equal(t, []string{want}, lines(src, issues), "%q", src)
	}
}
