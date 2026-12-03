package parse

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/yammmtest/sourcetest"
)

// issuesAt parses src and returns each issue as its code and position.
func issuesAt(t *testing.T, src string) (*File, []string) {
	t.Helper()
	file, issues := Parse([]byte(src), sourcetest.ID("t.yammm"))
	out := make([]string, 0, len(issues))
	for _, iss := range issues {
		start := iss.Span().Start
		out = append(out, fmt.Sprintf("%s@%d:%d", iss.Code(), start.Line, start.Column))
	}
	return file, out
}

// A block comment that documents no declaration is one E_SYNTAX at the comment,
// wherever it stands, and the text around it parses as if it were not there.
func TestParse_AStrayBlockCommentIsOneSyntaxErrorAtTheComment(t *testing.T) {
	t.Parallel()
	const typeT = "type T {\n    id String primary\n}\n"
	for name, tc := range map[string]struct {
		src  string
		want []string
	}{
		"inside a bound": {
			"schema \"s\"\n\ntype T {\n    id String primary\n    n Integer[- /* c */ 5, 10]\n}\n",
			[]string{"E_SYNTAX@5:17"},
		},
		"before an import": {
			"schema \"s\"\n\n/* about */\nimport \"./q\" as q\n\n" + typeT,
			[]string{"E_SYNTAX@3:1"},
		},
		"the first of two before the schema header": {
			"/* one */\n/* two */\nschema \"s\"\n\n" + typeT,
			[]string{"E_SYNTAX@1:1"},
		},
		"after a property, before the closing brace": {
			"schema \"s\"\n\ntype T {\n    id String primary /* trailing */\n}\n",
			[]string{"E_SYNTAX@4:23"},
		},
		"inside an extends list": {
			"schema \"s\"\n\nabstract type A {\n    a String\n}\n\nabstract type B {\n    b String\n}\n\n" +
				"type C extends A, /* x */ B {\n    id String primary\n}\n",
			[]string{"E_SYNTAX@11:19"},
		},
		"inside a qualified name": {
			"schema \"s\"\n\nimport \"./q\" as lib\n\ntype C extends lib./*c*/B {\n    id String primary\n}\n",
			[]string{"E_SYNTAX@5:20"},
		},
		"inside an enum's values": {
			"schema \"s\"\n\ntype T {\n    id String primary\n    e Enum[\"a\", /* c */ \"b\"]\n}\n",
			[]string{"E_SYNTAX@5:17"},
		},
		"two alone in a body": {
			"schema \"s\"\n\ntype T {\n    id String primary\n    /* a */\n    /* b */\n}\n",
			[]string{"E_SYNTAX@5:5", "E_SYNTAX@6:5"},
		},
		"two after the last declaration": {
			"schema \"s\"\n\n" + typeT + "/* a */\n/* b */\n",
			[]string{"E_SYNTAX@6:1", "E_SYNTAX@7:1"},
		},
		"inside an invariant's expression": {
			"schema \"s\"\n\ntype T {\n    id String primary\n    n Integer\n    ! \"m\" n > - /* d */ 5\n}\n",
			[]string{"E_SYNTAX@6:17"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, got := issuesAt(t, tc.src); !slices.Equal(got, tc.want) {
				t.Errorf("issues = %q, want %q", got, tc.want)
			}
		})
	}
}

// Parsing carries on through a stray comment, so the construct around it is
// kept whole.
func TestParse_AStrayBlockCommentLeavesItsConstructWhole(t *testing.T) {
	t.Parallel()
	file, _ := issuesAt(t, "schema \"s\"\n\ntype T {\n    id String primary\n    n Integer[- /* c */ 5, 10]\n"+
		"    e Enum[\"a\", /* c */ \"b\"]\n}\n")
	props := map[string]*Property{}
	for _, p := range file.Types[0].Properties {
		props[p.Name] = p
	}
	if n := props["n"]; n == nil || n.Constraint.IntMin == nil || *n.Constraint.IntMin != -5 ||
		n.Constraint.IntMax == nil || *n.Constraint.IntMax != 10 {
		t.Errorf("n = %+v, want Integer[-5, 10]", n)
	}
	if e := props["e"]; e == nil || len(e.Constraint.EnumValues()) != 2 {
		t.Errorf("e = %+v, want an Enum of two values", e)
	}
}

// A doc comment is found past white space and line comments, and still
// documents its declaration.
func TestParse_ADocCommentAttachesPastLineComments(t *testing.T) {
	t.Parallel()
	file, issues := issuesAt(t, "schema \"s\"\n\n/* Doc. */\n// note\ntype T {\n    /* Key. */\n    // note\n"+
		"    id String primary\n}\n")
	if len(issues) != 0 {
		t.Fatalf("issues = %q, want none", issues)
	}
	if got := file.Types[0].Doc; got != "Doc." {
		t.Errorf("type doc = %q, want %q", got, "Doc.")
	}
	if got := file.Types[0].Properties[0].Doc; got != "Key." {
		t.Errorf("property doc = %q, want %q", got, "Key.")
	}
}

// A block comment is read as absent by the rule that an annotation which begins
// a line is detached, the line breaks it holds included.
func TestParse_ABlockCommentIsAbsentToTheLineRule(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		body string
		want int
	}{
		"on the property's line":            {"\tn String /* c */ @index\n", 0},
		"at the start of the next line":     {"\tn String\n\t/* c */ @index\n", 4},
		"holding a line break":              {"\tn String /* a\n\t*/ @index\n", 0},
		"after one holding a line break":    {"\tn String /* a */ /* b\n\t*/ @index\n", 0},
		"between two annotations on a line": {"\tn String @unique /* c */ @index\n", 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src := "schema \"s\"\ntype T {\n\tid String primary\n" + tc.body + "}\n"
			file, issues := Parse([]byte(src), sourcetest.ID("s.yammm"))
			if len(issues) != strings.Count(tc.body, "/*") ||
				slices.ContainsFunc(issues, func(i diag.Issue) bool { return i.Code() != diag.E_SYNTAX }) {
				t.Fatalf("issues = %v, want one E_SYNTAX at each comment alone", issues)
			}
			anns := file.Types[0].Properties[1].Annotations
			if got := anns[len(anns)-1].DetachedFromLine; got != tc.want {
				t.Errorf("DetachedFromLine = %d, want %d", got, tc.want)
			}
		})
	}
}

// A declaration that fails after the words that name it still declares the
// name, whether the parser fails at the name's own declaration or resumes at it
// after an earlier failure.
func TestParse_AFailedDeclarationRecordsItsName(t *testing.T) {
	t.Parallel()
	src := "schema \"s\"\n\ntype A = Integer[0 5]\n\nabstract part type B {\n    x String\n}\n\ntype C extends {\n}\n\ntype D {\n    id String primary\n}\n"
	file, issues := Parse([]byte(src), sourcetest.ID("s.yammm"))
	if len(issues) != 3 {
		t.Errorf("issues = %v, want one at each failed declaration", issues)
	}
	var got []string
	for _, ld := range file.Lost {
		start, end := ld.Span.Start, ld.Span.End
		got = append(got, fmt.Sprintf("%s %t %d:%d-%d:%d", ld.Name, ld.DataType, start.Line, start.Column, end.Line, end.Column))
	}
	if want := []string{"A true 3:1-3:7", "B false 5:1-5:21", "C false 9:1-9:7"}; !slices.Equal(got, want) {
		t.Errorf("Lost = %q, want %q", got, want)
	}
	if len(file.Types) != 1 || file.Types[0].Name != "D" {
		t.Errorf("types = %d, want D alone", len(file.Types))
	}
}

// A block comment that documents nothing is reported in position order with
// the grammar's failures; one in text a failed construct owns, a failed header
// or an invariant left out of the tree, draws nothing; and a doc comment needs
// no white space before its declaration.
func TestParse_BlockCommentsBesideFailures(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		src  string
		want []string
	}{
		"a stray comment before a later failure": {
			"schema \"s\"\n\n/* c1 */\n/* c2 */\ntype T {\n    id String primary\n    n Integer[,]\n}\n",
			[]string{"E_SYNTAX@3:1", "E_SYNTAX@7:15"},
		},
		"a comment inside a Timestamp's brackets that fail": {
			"schema \"s\"\n\ntype T {\n    id String primary\n    at Timestamp[/* d */] required\n}\n",
			[]string{"E_SYNTAX@5:17"},
		},
		"a comment inside an alias's brackets that fail": {
			"schema \"s\"\n\ntype At = Timestamp[/* d */]\n\ntype T {\n    id String primary\n}\n",
			[]string{"E_SYNTAX@3:20"},
		},
		"a comment in a failed header's skipped text": {
			"schema s\n/* c */\nfoo bar\n\ntype T {\n    id String primary\n}\n",
			[]string{"E_SYNTAX@1:8"},
		},
		"the doc comment of an invariant left out of the tree": {
			"schema \"s\"\n\ntype T {\n    id String primary\n    /* d */\n    ! \"\\x\" id != \"\"\n}\n",
			[]string{"E_SYNTAX@6:7"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			file, got := issuesAt(t, tc.src)
			if !slices.Equal(got, tc.want) {
				t.Errorf("issues = %q, want %q", got, tc.want)
			}
			var unparsed []string
			for _, iss := range file.Unparsed {
				start := iss.Span().Start
				unparsed = append(unparsed, fmt.Sprintf("%s@%d:%d", iss.Code(), start.Line, start.Column))
			}
			if !slices.Equal(unparsed, tc.want) {
				t.Errorf("Unparsed = %q, want %q", unparsed, tc.want)
			}
		})
	}
	t.Run("a doc comment with no space before its declaration", func(t *testing.T) {
		t.Parallel()
		file, got := issuesAt(t, "schema \"s\"\n\n/* d */type T {\n    /* k */id String primary\n}\n")
		if len(got) != 0 {
			t.Fatalf("issues = %q, want none", got)
		}
		if typ := file.Types[0]; typ.Doc != "d" || typ.Properties[0].Doc != "k" {
			t.Errorf("docs = %q, %q, want \"d\", \"k\"", typ.Doc, typ.Properties[0].Doc)
		}
	})
}
