package parse

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

// Each case marks the refused run with "@" and "#", which the test replaces with the run's bytes.
func TestParse_SourceRulesHoldInEveryToken(t *testing.T) {
	t.Parallel()
	runs := map[string]struct{ bytes, why string }{
		"invalid byte":           {"\xff", "invalid UTF-8 encoding"},
		"truncated rune":         {"\xe2\x82", "invalid UTF-8 encoding"},
		"byte order mark":        {"\uFEFF", "byte order mark (U+FEFF) past the start of the source"},
		"nul":                    {"\x00", `NUL character (U+0000) in the source; a string writes it as \0`},
		"adjacent invalid bytes": {"\xff\xfe", "invalid UTF-8 encoding"},
	}
	places := map[string]string{
		"line comment": "schema \"s\"\n// a @# b\ntype T {\n\tid String primary\n}\n",
		"doc comment":  "schema \"s\"\n/* a @# b */\ntype T {\n\tid String primary\n}\n",
		"type doc":     "schema \"s\"\ntype T {\n\t/* a @# b */\n\tid String primary\n}\n",
		"string":       "schema \"s\"\ntype T {\n\tid String primary\n\tk Enum[\"a@#b\", \"c\"]\n}\n",
		"regex":        "schema \"s\"\ntype T {\n\tid String primary\n\t! \"m\" id =~ /a@#b/\n}\n",
		"schema name":  "schema \"s@#\"\ntype T {\n\tid String primary\n}\n",
	}
	for runName, run := range runs {
		for placeName, place := range places {
			t.Run(runName+" in a "+placeName, func(t *testing.T) {
				t.Parallel()
				at := strings.Index(place, "@#")
				src := strings.Replace(place, "@#", run.bytes, 1)
				_, issues := Parse([]byte(src), yammmtest.Must(location.NewSourceID("s.yammm")))
				var found []diag.Issue
				for _, iss := range issues {
					if iss.Code() == diag.E_SYNTAX && iss.Message() == run.why {
						found = append(found, iss)
					}
				}
				if len(found) != 1 {
					t.Fatalf("want one E_SYNTAX %q, got %d in %v", run.why, len(found), issues)
				}
				span := found[0].Span()
				if span.Start.Offset != at || span.End.Offset != at+len(run.bytes) {
					t.Errorf("span = [%d, %d), want [%d, %d)", span.Start.Offset, span.End.Offset, at, at+len(run.bytes))
				}
				if found[0].Severity() != diag.Error {
					t.Errorf("severity = %v, want Error", found[0].Severity())
				}
			})
		}
	}
}

// U+0000 and U+FEFF are legal as escapes.
func TestParse_SourceRulesReportEachRun(t *testing.T) {
	t.Parallel()
	src := "schema \"s\"\n// a \xff b \x00 c \xfe d\ntype T {\n\tid String primary\n\tk Enum[\"\\0\", \"\\uFEFF\"]\n}\n"
	_, issues := Parse([]byte(src), yammmtest.Must(location.NewSourceID("s.yammm")))
	var got []string
	for _, iss := range issues {
		got = append(got, iss.Code().String()+" "+iss.Message())
	}
	want := []string{
		"E_SYNTAX invalid UTF-8 encoding",
		`E_SYNTAX NUL character (U+0000) in the source; a string writes it as \0`,
		"E_SYNTAX invalid UTF-8 encoding",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("issues:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A \xHH escape writes one byte, so "\xc3\xa9" writes é and "\xff" writes no character.
func TestParse_AStringValueIsValidUTF8(t *testing.T) {
	t.Parallel()
	const cause = "unquote string: the value its escapes write is not valid UTF-8"
	refused := []struct {
		name, src string
		code      diag.Code
		message   string
	}{
		{"schema name", "schema \"g\\xff\"\ntype T {\n\tid String primary\n}\n", diag.E_SYNTAX, "invalid schema name: " + cause},
		{"import path", "schema \"s\"\nimport \"a\\xff\"\ntype T {\n\tid String primary\n}\n", diag.E_SYNTAX, "invalid import path: " + cause},
		{"enum value", checkSource(`e Enum["a\xff", "b", "c"]`), diag.E_SYNTAX, "invalid enum value: " + cause},
		{"pattern", checkSource(`p Pattern["a\xff"]`), diag.E_SYNTAX, "invalid pattern: " + cause},
		{"invariant message", "schema \"s\"\ntype T {\n\tid String primary\n\t! \"m\\xff\" id == \"a\"\n}\n", diag.E_SYNTAX, "invalid invariant message: " + cause},
		{"expression literal", "schema \"s\"\ntype T {\n\tid String primary\n\t! \"m\" id == \"a\\xe2\\x82\"\n}\n", diag.E_INVALID_INVARIANT, "invalid string literal: the value its escapes write is not valid UTF-8"},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, issues := Parse([]byte(tc.src), yammmtest.Must(location.NewSourceID("s.yammm")))
			for _, iss := range issues {
				if iss.Code() == tc.code && iss.Message() == tc.message {
					return
				}
			}
			t.Errorf("no %s %q in %v", tc.code, tc.message, issues)
		})
	}

	f, issues := Parse([]byte(checkSource(`e Enum["caf\xc3\xa9", "b"]`)), yammmtest.Must(location.NewSourceID("s.yammm")))
	if got := f.Types[0].Properties[1].Constraint.EnumLits[0].Text; len(issues) != 0 || got != "café" {
		t.Errorf("escapes forming UTF-8: value %q, issues %v; want café and none", got, issues)
	}
	for _, literal := range []string{`"\xff"`, `"\x80"`, `"a\x80"`, `"\xc3"`, `"\xc3\x41"`} {
		if _, err := unquote(literal); err == nil || err.Error() != cause {
			t.Errorf("unquote(%s) = %v, want %q", literal, err, cause)
		}
	}
}

// A pattern is what regexp.Compile accepts, which takes a surrogate code point written with a \x{…} escape.
func TestParse_APatternNamingASurrogateIsKept(t *testing.T) {
	t.Parallel()
	for _, pattern := range []string{
		`a\\x{D800}b`, `(?i)\\x{DFFF}`, `[\\x{DBFF}]`, `(x|\\x{DC00})`, `[\\x{D000}-\\x{D900}]`, `\\x{00D800}`,
	} {
		t.Run(pattern, func(t *testing.T) {
			t.Parallel()
			f, issues := Parse([]byte(checkSource(`p Pattern["`+pattern+`"]`)), yammmtest.Must(location.NewSourceID("s.yammm")))
			if len(issues) != 0 {
				t.Errorf("issues: %s", messages(issues))
			}
			if lit := f.Types[0].Properties[1].Constraint.PatternLit; !lit.Kept || lit.Regex == nil {
				t.Errorf("the pattern was not kept: %+v", lit)
			}
		})
	}
}

// A run of invalid bytes stops before a U+FFFD written as itself.
func TestParse_SourceRulesAcceptTheReplacementCharacter(t *testing.T) {
	t.Parallel()
	if _, issues := Parse([]byte("schema \"s\"\n// \uFFFD\ntype T {\n\tid String primary\n\te Enum[\"s\uFFFD\", \"b\"]\n}\n"), yammmtest.Must(location.NewSourceID("s.yammm"))); len(issues) != 0 {
		t.Errorf("issues: %s", messages(issues))
	}
	_, issues := Parse([]byte("schema \"s\"\n// \xff\uFFFD\ntype T {\n\tid String primary\n}\n"), yammmtest.Must(location.NewSourceID("s.yammm")))
	if len(issues) != 1 || issues[0].Span().End.Offset-issues[0].Span().Start.Offset != 1 {
		t.Errorf("want one fault one byte wide before U+FFFD, got %v", issues)
	}
}

func TestNextTextFault_JudgesTheFirstByte(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"\xff", "\x00a", "\uFEFFa"} {
		if _, found := nextTextFault(s, 0); !found {
			t.Errorf("nextTextFault(%q) found nothing", s)
		}
	}
}

func TestParse_ARegexLiteralHoldingARefusedByteDrawsOneDiagnostic(t *testing.T) {
	t.Parallel()
	_, issues := Parse([]byte("schema \"s\"\ntype T {\n\tid String primary\n\t! \"m\" id =~ /a\xffb/\n}\n"), yammmtest.Must(location.NewSourceID("s.yammm")))
	if len(issues) != 1 || issues[0].Code() != diag.E_SYNTAX || issues[0].Message() != "invalid UTF-8 encoding" {
		t.Errorf("want one E_SYNTAX at the byte, got %s", messages(issues))
	}
}
