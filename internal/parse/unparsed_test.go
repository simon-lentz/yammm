package parse

import (
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest/sourcetest"

	"github.com/simon-lentz/yammm/diag"
)

// TestParse_UnparsedHoldsTheGrammarFailuresAlone pins File.Unparsed: an issue
// for a construct that did not parse or an escape the language does not have
// outside an invariant expression is in it, and an issue for text the source rules refuse inside a token, for
// an escape whose value is not UTF-8 or for a constraint is not. Every issue
// in it is an E_SYNTAX of the issue list, in the list's order.
func TestParse_UnparsedHoldsTheGrammarFailuresAlone(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name, src string
		want      []string
	}{
		{"clean", checkSource(`n Integer`), nil},
		{"a NUL in a comment", "schema \"s\"\n// a \x00 b\ntype T {\n\tid String primary\n}\n", nil},
		{"an invalid byte in a string", checkSource("e Enum[\"a\xff\", \"b\"]"), nil},
		{"a byte order mark in a regex", checkSource("! \"m\" id =~ /a\uFEFF/"), nil},
		{"an escape that is not UTF-8", checkSource(`e Enum["\xff", "b"]`), nil},
		{"an escape that is not UTF-8 in a schema name", "schema \"g\\xff\"\ntype T {\n\tid String primary\n}\n", nil},
		{"inverted bounds", checkSource(`n Integer[5, 1]`), nil},
		{"an escape with malformed digits in an enum", checkSource(`e Enum["\xZZ", "b"]`), []string{"invalid enum value: unquote string: invalid syntax"}},
		{"an escape with malformed digits in a pattern", checkSource(`p Pattern["\xZZ"]`), []string{"invalid pattern: unquote string: invalid syntax"}},
		{"an escape with malformed digits in a message", checkSource(`! "\xZZ" id != ""`), []string{"invalid invariant message: unquote string: invalid syntax"}},
		{"an escape with malformed digits in a schema name", "schema \"\\xZZ\"\ntype T {\n\tid String primary\n}\n", []string{"invalid schema name: unquote string: invalid syntax"}},
		{"an escape with malformed digits in an import path", "schema \"s\"\nimport \"\\xZZ\"\ntype T {\n\tid String primary\n}\n", []string{"invalid import path: unquote string: invalid syntax"}},
		{"a surrogate escape", checkSource(`e Enum["\uD800", "b", "c"]`), []string{"invalid enum value: unquote string: invalid syntax"}},
		{"an unexpected token", checkSource(`n Integer primary primary`), []string{`unexpected token "}" in a type body`}},
		{"a NUL outside every token", "schema \"s\"\ntype T {\n\tid String primary\n}\n\x00\n", []string{`unexpected token "\x00" in a declaration`}},
		{"an unterminated type body", "schema \"s\"\ntype T {\n\tid String primary\n", []string{"unexpected end of input in a type body"}},
		{"a malformed number", checkSource(`n Integer[0x10, 5]`), []string{InvalidNumberMessage("0x10")}},
		{"no schema header", "type T {\n\tid String primary\n}\n", []string{`unexpected token "type" in the schema header`}},
		{"three failures in three declarations", "schema \"s\"\ntype A {\n\tid String primary\n\te Enum[\"\\xZZ\", \"b\"]\n}\ntype B {\n\tid String primary primary\n}\ntype C {\n\tn Integer[0x10, 5]\n}\n", []string{
			"invalid enum value: unquote string: invalid syntax",
			`unexpected token "}" in a type body`,
			InvalidNumberMessage("0x10"),
		}},
		{"a refused comment beside an unexpected token", "schema \"s\"\n// a \x00 b\ntype T {\n\tid String primary primary\n}\n", []string{`unexpected token "}" in a type body`}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			f, issues := Parse([]byte(row.src), sourcetest.ID("s.yammm"))
			var got []string
			at := 0
			for _, u := range f.Unparsed {
				got = append(got, u.Message())
				if u.Code() != diag.E_SYNTAX {
					t.Errorf("Unparsed holds a %s", u.Code())
				}
				found := slices.IndexFunc(issues[at:], func(iss diag.Issue) bool {
					return iss.Message() == u.Message() && iss.Span() == u.Span()
				})
				if found < 0 {
					t.Fatalf("Unparsed issue %q is not in the issue list from index %d on: %s", u.Message(), at, messages(issues))
				}
				at += found + 1
			}
			if !slices.Equal(got, row.want) {
				t.Errorf("Unparsed = %q, want %q; issues: %s", got, row.want, messages(issues))
			}
		})
	}
}

// A constraint bracket that holds a comma before any value is one E_SYNTAX, in
// File.Unparsed, the same for every constraint that takes a bracket: at the
// constraint in a type body, and at the comma in a datatype.
func TestParse_ACommaBeforeAnyConstraintValueIsUnparsed(t *testing.T) {
	t.Parallel()
	for _, c := range []string{"Enum", "Pattern", "Vector"} {
		t.Run("datatype "+c, func(t *testing.T) {
			t.Parallel()
			src := "schema \"s\"\ntype E = " + c + "[,]\n"
			f, issues := Parse([]byte(src), sourcetest.ID("s.yammm"))
			at := strings.Index(src, ",")
			if len(issues) != 1 || issues[0].Code() != diag.E_SYNTAX || issues[0].Span().Start.Offset != at {
				t.Errorf("issues = %s, want one E_SYNTAX at the comma", messages(issues))
			}
			if want := `unexpected token "," in a declaration`; len(f.Unparsed) != 1 || f.Unparsed[0].Message() != want {
				t.Errorf("Unparsed = %s, want %q", messages(f.Unparsed), want)
			}
		})
		for _, body := range []string{"[,]", `[,"a"]`} {
			t.Run(c+body, func(t *testing.T) {
				t.Parallel()
				f, got := issuesAt(t, checkSource("e "+c+body))
				if want := []string{"E_SYNTAX@4:4"}; !slices.Equal(got, want) {
					t.Errorf("issues = %q, want %q", got, want)
				}
				if want := `unexpected token "` + c + `" in a type body`; len(f.Unparsed) != 1 || f.Unparsed[0].Message() != want {
					t.Errorf("Unparsed = %s, want %q", messages(f.Unparsed), want)
				}
			})
		}
	}
}

// TestParse_ExpressionsHoldsEveryInvariantExpression pins that an invariant
// left out of the tree for its message still gives File.Expressions its
// expression's extent, in source order.
func TestParse_ExpressionsHoldsEveryInvariantExpression(t *testing.T) {
	t.Parallel()
	src := "schema \"s\"\ntype T {\n\tid String primary\n" +
		"\t! \"a\" id != \"\"\n" +
		"\t! \"\\xff\" id  ==  \"b\"\n" +
		"\t! \"c\xff\" id  =~  /d/\n" +
		"\t! \"\\xZZ\" id  !=  \"e\"\n}\n"
	f, _ := Parse([]byte(src), sourcetest.ID("s.yammm"))
	var got []string
	for _, span := range f.Expressions {
		got = append(got, src[span.Start.Offset:span.End.Offset])
	}
	want := []string{`id != ""`, `id  ==  "b"`, `id  =~  /d/`, `id  !=  "e"`}
	if !slices.Equal(got, want) {
		t.Errorf("Expressions cover %q, want %q", got, want)
	}
	if n := len(f.Types[0].Invariants); n != 1 {
		t.Errorf("the tree holds %d invariants, want the one whose message has a value", n)
	}
}
