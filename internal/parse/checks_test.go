package parse_test

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
)

func TestParse_RefusesAConstraintsArguments(t *testing.T) {
	t.Parallel()
	for member, want := range map[string][]string{
		"n Integer[9, 2]":      {"E_INVALID_CONSTRAINT@4:4 [Integer[9, 2]] integer bounds inverted: min 9 > max 2"},
		"n Float[2.5, 1.5]":    {"E_INVALID_CONSTRAINT@4:4 [Float[2.5, 1.5]] float bounds inverted: min 2.5 > max 1.5"},
		"s String[9, 2]":       {"E_INVALID_CONSTRAINT@4:4 [String[9, 2]] string length bounds inverted: min 9 > max 2"},
		"l List<String>[9, 2]": {"E_INVALID_CONSTRAINT@4:4 [List<String>[9, 2]] list length bounds inverted: min 9 > max 2"},

		"n Integer[-_, 5]": {"warning E_INVALID_CONSTRAINT@4:12 [-] minus sign before '_' (unbounded) has no effect"},
		"n Float[-_, 5.0]": {"warning E_INVALID_CONSTRAINT@4:10 [-] minus sign before '_' (unbounded) has no effect"},

		"n Integer[-99999999999999999999, 5]":     {`E_INVALID_CONSTRAINT@4:12 [-99999999999999999999] invalid integer bound: strconv.ParseInt: parsing "-99999999999999999999": value out of range`},
		"n Float[1.0e999999, 5.0]":                {`E_INVALID_CONSTRAINT@4:10 [1.0e999999] invalid float bound: strconv.ParseFloat: parsing "1.0e999999": value out of range`},
		"s String[99999999999999999999, 2]":       {`E_INVALID_CONSTRAINT@4:11 [99999999999999999999] invalid string length bound: strconv.ParseInt: parsing "99999999999999999999": value out of range`},
		"l List<String>[99999999999999999999, 2]": {`E_INVALID_CONSTRAINT@4:17 [99999999999999999999] invalid list length bound: strconv.ParseInt: parsing "99999999999999999999": value out of range`},

		"v Vector[0]":                    {"E_INVALID_CONSTRAINT@4:11 [0] vector dimensions must be at least 1 (got 0)"},
		"v Vector[65537]":                {"E_INVALID_CONSTRAINT@4:11 [65537] vector dimensions exceed maximum of 65536 (got 65537)"},
		"v Vector[99999999999999999999]": {`E_INVALID_CONSTRAINT@4:4 [Vector[99999999999999999999]] invalid vector dimensions: strconv.Atoi: parsing "99999999999999999999": value out of range`},

		// The two-value minimum counts the values written, and a dropped one is reported alone.
		`e Enum[]`:         {"E_INVALID_CONSTRAINT@4:4 [Enum[]] enum must have at least two values (got 0)"},
		`e Enum["a"]`:      {`E_INVALID_CONSTRAINT@4:4 [Enum["a"]] enum must have at least two values (got 1)`},
		`e Enum["", "b"]`:  {`E_INVALID_CONSTRAINT@4:9 [""] enum value cannot be empty`},
		`e Enum["a", "a"]`: {`E_INVALID_CONSTRAINT@4:14 ["a"] duplicate enum value "a"`},
		`e Enum["a", "a", "a"]`: {
			`E_INVALID_CONSTRAINT@4:14 ["a"] duplicate enum value "a"`,
			`E_INVALID_CONSTRAINT@4:19 ["a"] duplicate enum value "a"`,
		},

		`p Pattern["["]`: {`E_INVALID_CONSTRAINT@4:12 ["["] invalid regex pattern "[": error parsing regexp: missing closing ]: ` + "`[`"},
	} {
		src := inType(member)
		_, issues := parseString(src)
		assert.Equal(t, want, lines(src, issues), member)
	}
}

// A literal that will not unquote is a fault in the text, not in the constraint. An invariant expression's has
// its own code and gives the cause without its prefix.
func TestParse_RefusesALiteralThatWillNotUnquote(t *testing.T) {
	t.Parallel()
	const typeT = "type T {\n\tid String primary\n}\n"
	for escape, cause := range map[string]string{
		`\x`:       "invalid syntax",
		`\xZZ`:     "invalid syntax",
		`\uD800`:   "invalid syntax",
		`a\xff`:    "the value its escapes write is not valid UTF-8",
		`\xc3\x41`: "the value its escapes write is not valid UTF-8",
	} {
		lit := `"` + escape + `"`
		for src, want := range map[string]string{
			"schema " + lit + "\n" + typeT:               "E_SYNTAX@1:8 [" + lit + "] invalid schema name: unquote string: " + cause,
			"schema \"s\"\nimport " + lit + "\n" + typeT: "E_SYNTAX@2:8 [" + lit + "] invalid import path: unquote string: " + cause,
			inType("e Enum[" + lit + `, "b"]`):           "E_SYNTAX@4:9 [" + lit + "] invalid enum value: unquote string: " + cause,
			inType("p Pattern[" + lit + "]"):             "E_SYNTAX@4:12 [" + lit + "] invalid pattern: unquote string: " + cause,
			inType("! " + lit + ` id != ""`):             "E_SYNTAX@4:4 [" + lit + "] invalid invariant message: unquote string: " + cause,
			inType(`! "m" id == ` + lit):                 "E_INVALID_INVARIANT@4:14 [" + lit + "] invalid string literal: " + cause,
		} {
			file, issues := parseString(src)
			assert.Equal(t, []string{want}, lines(src, issues), src)
			// The grammar matches a literal's text, unless its escapes are malformed.
			if cause == "invalid syntax" && issues[0].Code() == parse.InvalidSyntax {
				assert.Equal(t, issues, file.Unparsed, src)
			} else {
				assert.Empty(t, file.Unparsed, src)
			}
			assert.Equal(t, strings.HasPrefix(src, "schema "+lit), file.SchemaNameFailed, src)
			assert.Equal(t, file.SchemaNameFailed, file.Name == "", src)
			assert.Equal(t, "T", file.Types[0].Name, src)
		}
	}
}

// Single quotes and every escape hold at each place that unquotes.
func TestParse_UnquotesEachLiteral(t *testing.T) {
	t.Parallel()
	file := parseClean(t, "schema 'sch\\x65ma'\nimport '\\x2e/a' as a\n"+
		"type T {\n\tid String primary\n\tkind Enum['a\"b', 'caf\\xc3\\xa9']\n\tcode Pattern['^x\"?$']\n\t! 'it\\'s \"set\"' id != 'don\\'t'\n}\n")
	typ := file.Types[0]
	assert.Equal(t, "schema", file.Name)
	assert.Equal(t, "./a", file.Imports[0].Path)
	assert.Equal(t, []string{`a"b`, "café"}, typ.Properties[1].Constraint.EnumValues())
	assert.Equal(t, `^x"?$`, typ.Properties[2].Constraint.PatternRegexp().String())
	assert.Equal(t, `it's "set"`, typ.Invariants[0].Message)
	assert.Equal(t, `(!= (p "id") "don't")`, renderExpr(typ.Invariants[0].Expr))
}

// The tree holds each written argument and the value computed from it, or no value where one is refused.
func TestParse_ConstraintValues(t *testing.T) {
	t.Parallel()
	bounds := func(minText, maxText string) *parse.Bounds {
		bound := func(text string) parse.Bound {
			digits, neg := strings.CutPrefix(text, "-")
			return parse.Bound{Text: digits, Neg: neg}
		}
		return &parse.Bounds{Min: bound(minText), Max: bound(maxText)}
	}
	for written, want := range map[string]parse.Constraint{
		"Boolean":   {Kind: parse.ConstraintBoolean},
		"Timestamp": {Kind: parse.ConstraintTimestamp},
		"Date":      {Kind: parse.ConstraintDate},
		"UUID":      {Kind: parse.ConstraintUUID},

		"Integer":        {Kind: parse.ConstraintInteger},
		"Integer[-3, 7]": {Kind: parse.ConstraintInteger, Bounds: bounds("-3", "7"), IntMin: new(int64(-3)), IntMax: new(int64(7))},
		"Integer[_, 7]":  {Kind: parse.ConstraintInteger, Bounds: bounds("_", "7"), IntMax: new(int64(7))},
		"Integer[9, 2]":  {Kind: parse.ConstraintInteger, Bounds: bounds("9", "2"), IntMin: new(int64(9)), IntMax: new(int64(2))},
		"Integer[99999999999999999999, 2]": {
			Kind: parse.ConstraintInteger, Bounds: bounds("99999999999999999999", "2"), IntMax: new(int64(2)), MinRefused: true,
		},

		"Float":             {Kind: parse.ConstraintFloat},
		"Float[-1.5, 3]":    {Kind: parse.ConstraintFloat, Bounds: bounds("-1.5", "3"), FloatMin: new(-1.5), FloatMax: new(3.0)},
		"Float[1, 1.0e999]": {Kind: parse.ConstraintFloat, Bounds: bounds("1", "1.0e999"), FloatMin: new(1.0), MaxRefused: true},

		"String":       {Kind: parse.ConstraintString},
		"String[2, _]": {Kind: parse.ConstraintString, Bounds: bounds("2", "_"), LenMin: new(int64(2))},
		"List<String[1, 8]>[0, 4]": {
			Kind: parse.ConstraintList, Bounds: bounds("0", "4"), LenMin: new(int64(0)), LenMax: new(int64(4)),
			Elem: &parse.Constraint{Kind: parse.ConstraintString, Bounds: bounds("1", "8"), LenMin: new(int64(1)), LenMax: new(int64(8))},
		},

		"Vector[1]":     {Kind: parse.ConstraintVector, DimsLit: &parse.IntLit{Text: "1"}, VectorDims: new(parse.MinVectorDimensions)},
		"Vector[65536]": {Kind: parse.ConstraintVector, DimsLit: &parse.IntLit{Text: "65536"}, VectorDims: new(parse.MaxVectorDimensions)},
		"Vector[0]":     {Kind: parse.ConstraintVector, DimsLit: &parse.IntLit{Text: "0"}},

		`Enum["a", 'b', "a", "", "\xff"]`: {Kind: parse.ConstraintEnum, EnumLits: []parse.Literal{
			{Raw: `"a"`, Text: "a", Kept: true}, {Raw: `'b'`, Text: "b", Kept: true}, {Raw: `"a"`}, {Raw: `""`}, {Raw: `"\xff"`},
		}},
		`Pattern["^a$"]`:  {Kind: parse.ConstraintPattern, PatternLit: &parse.Literal{Raw: `"^a$"`, Text: "^a$", Regex: regexp.MustCompile("^a$"), Kept: true}},
		`Pattern["("]`:    {Kind: parse.ConstraintPattern, PatternLit: &parse.Literal{Raw: `"("`, Text: "("}},
		`Pattern["\x4g"]`: {Kind: parse.ConstraintPattern, PatternLit: &parse.Literal{Raw: `"\x4g"`}},

		"Code":        {Kind: parse.ConstraintAlias, Alias: &parse.TypeRef{Name: "Code"}},
		"other.Badge": {Kind: parse.ConstraintAlias, Alias: &parse.TypeRef{Qualifier: "other", Name: "Badge"}},
		"Other.Badge": {Kind: parse.ConstraintAlias, Alias: &parse.TypeRef{Qualifier: "Other", Name: "Badge"}},
	} {
		t.Run(written, func(t *testing.T) {
			t.Parallel()
			file, _ := parseString(inType("p " + written + "\n\t--> R (one) T { e " + written + " }"))
			typ := file.Types[0]
			got := map[string]*parse.Constraint{
				"a property": typ.Properties[1].Constraint, "an edge property": typ.Relations[0].Properties[0].Constraint,
			}
			if want.Kind != parse.ConstraintAlias {
				datatype, _ := parseString("schema \"s\"\ntype D = " + written + "\n")
				got["a datatype"] = datatype.DataTypes[0].Constraint
			}
			for site, c := range got {
				assert.Empty(t, cmp.Diff(&want, c,
					cmpopts.IgnoreTypes(location.Span{}),
					cmp.Comparer(func(a, b *regexp.Regexp) bool { return a == b || a != nil && b != nil && a.String() == b.String() })), site)
			}
		})
	}
}

// constraintTexts returns the text each span of c covers: its own, its bounds' and its literals', then its alias's
// and its element's.
func constraintTexts(src string, c *parse.Constraint) []string {
	out := []string{textAt(src, c.Span)}
	if c.Bounds != nil {
		out = append(out, textAt(src, c.Bounds.Span), textAt(src, c.Bounds.Min.Span), textAt(src, c.Bounds.Max.Span))
	}
	for _, lit := range c.EnumLits {
		out = append(out, textAt(src, lit.Span))
	}
	if c.PatternLit != nil {
		out = append(out, textAt(src, c.PatternLit.Span))
	}
	if c.DimsLit != nil {
		out = append(out, textAt(src, c.DimsLit.Span))
	}
	if c.Alias != nil {
		out = append(out, textAt(src, c.Alias.Span), textAt(src, c.Alias.NameSpan))
	}
	if c.Elem != nil {
		out = append(out, constraintTexts(src, c.Elem)...)
	}
	return out
}

// A bound's span covers its sign.
func TestParse_ConstraintSpans(t *testing.T) {
	t.Parallel()
	for written, parts := range map[string][]string{
		"Timestamp":                   nil,
		"Float[-1.5, 2.5]":            {"[-1.5, 2.5]", "-1.5", "2.5"},
		"List<Integer[-9, -2]>[1, _]": {"[1, _]", "1", "_", "Integer[-9, -2]", "[-9, -2]", "-9", "-2"},
		`Enum["a", 'b']`:              {`"a"`, `'b'`},
		`Pattern["^a$"]`:              {`"^a$"`},
		"Vector[128]":                 {"128"},
		"lib.Thing":                   {"lib.Thing", "Thing"},
	} {
		src := inType("p " + written + " required")
		got := constraintTexts(src, parseClean(t, src).Types[0].Properties[1].Constraint)
		assert.Equal(t, append([]string{written}, parts...), got)
	}
}

// regexSites are the two places that hold a regex: source writes one there, refusal is the line a pattern that
// does not compile draws, and valueless reports that the tree holds no value for it.
var regexSites = map[string]struct {
	source    func(pattern string) string
	refusal   func(pattern string, err error) string
	valueless func(t *testing.T, file *parse.File)
}{
	"a regex literal": {
		source: func(p string) string { return inType(`! "m" id =~ /` + p + `/`) },
		refusal: func(_ string, err error) string {
			return fmt.Sprintf("E_INVALID_INVARIANT invalid regexp literal: %v", err)
		},
		valueless: func(t *testing.T, file *parse.File) {
			t.Helper()
			assert.Equal(t, []parse.LiteralKind{parse.RegexLiteral}, valuelessLiterals(t, file))
		},
	},
	"a Pattern": {
		source: func(p string) string { return inType(`p Pattern["` + strings.ReplaceAll(p, `\`, `\\`) + `"]`) },
		refusal: func(pattern string, err error) string {
			return fmt.Sprintf("E_INVALID_CONSTRAINT invalid regex pattern %q: %v", pattern, err)
		},
		valueless: func(t *testing.T, file *parse.File) {
			t.Helper()
			assert.Nil(t, file.Types[0].Properties[1].Constraint.PatternRegexp())
			lit := file.Types[0].Properties[1].Constraint.PatternLit
			assert.Equal(t, &parse.Literal{Raw: lit.Raw, Span: lit.Span}, lit)
		},
	},
}

// A NUL and a byte order mark are characters, so a regex that holds one is compiled as written. A byte that is no
// part of a character leaves no text to compile, so its diagnostic stands alone.
func TestParse_ARefusedRegexIsJudgedAsWrittenOrNotAtAll(t *testing.T) {
	t.Parallel()
	var patterns []string
	for _, p := range []string{`ab`, `a(b)`, `a[bc]`, `a\d+`, `a|b`, `a(`, `a)`, `a[b`, `a**`, `a\p{Nope}`, `a(?P<n`, `a\8`} {
		patterns = append(patterns, p[:1]+"@"+p[1:])
	}
	patterns = append(patterns, "[@-a]", "[b-@]", "[^@-a]", "@+b", "[@]", "(@)", "a|@*", "@{2}", "@(", "(?P<n>@", `\Q@\E(`)
	for text, refused := range map[string]string{
		"\x00": nulRefused, "\uFEFF": markRefused, "\xff": invalidRefused, "\xe2\x82": invalidRefused, "\xa9": invalidRefused,
	} {
		for siteName, site := range regexSites {
			for _, shape := range patterns {
				pattern := strings.ReplaceAll(shape, "@", text)
				t.Run(siteName+" "+strconv.Quote(pattern), func(t *testing.T) {
					t.Parallel()
					want := []string{"E_SYNTAX " + refused}
					if _, err := regexp.Compile(pattern); err != nil && utf8.ValidString(pattern) {
						want = append(want, site.refusal(pattern, err))
					}
					file, issues := parseString(site.source(pattern))
					var got []string
					for _, iss := range issues {
						got = append(got, iss.Code().String()+" "+iss.Message())
					}
					assert.ElementsMatch(t, want, got)
					site.valueless(t, file)
				})
			}
		}
	}
}

// An escape beside a refused byte changes nothing, even where the two bytes make one character.
func TestParse_APatternWithARefusedByteIsNotCompiled(t *testing.T) {
	t.Parallel()
	for pattern, want := range map[string]string{
		"\\\\x{D800}\x00": nulRefused,
		"\\\\x{D800}\xff": invalidRefused,
		"\\xc3\xa9(":      invalidRefused,
	} {
		file, issues := parseString(inType(`p Pattern["` + pattern + `"]`))
		assert.Equal(t, []string{want}, messages(issues), "%q", pattern)
		regexSites["a Pattern"].valueless(t, file)
	}
}

// A pattern is what regexp.Compile accepts, which takes a surrogate code point written with a \x{…} escape.
func TestParse_APatternNamingASurrogateIsKept(t *testing.T) {
	t.Parallel()
	for _, pattern := range []string{
		`a\\x{D800}b`, `(?i)\\x{DFFF}`, `[\\x{DBFF}]`, `(x|\\x{DC00})`, `[\\x{D000}-\\x{D900}]`, `\\x{00D800}`,
	} {
		file := parseClean(t, inType(`p Pattern["`+pattern+`"]`))
		assert.NotNil(t, file.Types[0].Properties[1].Constraint.PatternRegexp(), pattern)
	}
}
