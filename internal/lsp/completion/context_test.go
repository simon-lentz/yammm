package completion_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/lsp/completion"
)

// cut returns marked without its one ‸, and the byte offset that mark was at.
func cut(t *testing.T, marked string) (string, int) {
	t.Helper()
	before, after, _ := strings.Cut(marked, "‸")
	require.Len(t, marked, len(before)+len("‸")+len(after), marked)
	require.NotContains(t, after, "‸", marked)
	return before + after, len(before)
}

func TestDetectContext(t *testing.T) {
	t.Parallel()
	for want, cases := range map[completion.Context]map[string]string{
		completion.TopLevel: {
			"an empty file":                 "‸",
			"after the schema declaration":  "schema \"test\"\n\n‸",
			"after an import":               "schema \"test\"\nimport \"./foo\" as foo\n\n‸",
			"after an import's path":        "import \"x\" ‸",
			"after a type's closing brace":  "type A {\n}\n‸",
			"on a closing brace's line":     "type Person { }‸",
			"after a modifier":              "abstract ‸",
			"after a datatype":              "type T = String\n‸",
			"after a block comment":         "/* {\n} */\n‸",
			"after a brace nothing opened":  "}\n‸",
			"after a word no keyword holds": "typo ‸",
		},
		completion.None: {
			"in the schema's name":                  "schema \"te‸",
			"after the schema keyword":              "schema ‸",
			"at a type's name":                      "type Per‸",
			"between a type's name and its brace":   "type Person ‸{ }",
			"after a supertype":                     "type Car extends A ‸",
			"in a line comment":                     "// comment ‸",
			"in an unclosed block comment":          "/* open ‸",
			"in an unclosed block comment's @":      "type T {\n\t/* notes\n\t   @ind‸",
			"in a comment in a body":                "type A {\n\t// } ‸\n}",
			"in an invariant's message":             "type A {\n\t! \"msg‸",
			"in an invariant's expression":          "type A {\n\t! \"m\" x > ‸",
			"in an import's path":                   "import \"some/pa‸",
			"in a single-quoted import path":        "import 'some/pa‸",
			"after an escaped quote in a path":      "import \"path\\\"with‸",
			"in a regex":                            "type T {\n\t! \"m\" e =~ /^[a-z]+‸/",
			"at an @ in a regex":                    "type T {\n\t! \"bad\" email =~ /^[a-z]+@‸example[.]com$/",
			"at an @ in an unclosed string":         "type T {\n\temail Pattern[\" @tag‸",
			"in a brace no declaration owns":        "type A {\n\tx String {\n‸",
			"in a brace no header opens":            "schema {\n‸",
			"after an annotation's period":          "type A {\n\t@@.‸",
			"at a relation in an edge block":        "type A {\n\t--> OWNS (many) A {\n\t\t--> X ‸",
			"after a period with no alias":          "type Car extends A, .‸",
			"after a relation's arrow":              "type A {\n\t-->‸",
			"in a relation's name":                  "type A {\n\t--> WORKS_A‸",
			"in a relation's name of any letters":   "type A {\n\t--> WORKS_ATà‸",
			"after a multiplicity with no name":     "type A {\n\t--> (one) ‸",
			"in a relation's multiplicity":          "type A {\n\t--> WORKS_AT (one:‸",
			"in a multiplicity that touches a name": "type A {\n\t--> WORKS_AT(one‸",
			"after a relation's target":             "type A {\n\t--> WORKS_AT B ‸",
			"after a target with a multiplicity":    "type A {\n\t--> WORKS_AT (one) B ‸",
			"at a word after a target":              "type A {\n\t--> WORKS_AT (one) B Other‸",
			"at a target no name spells":            "type A {\n\t--> WORKS_AT Coà‸",
		},
		completion.TypeBody: {
			"inside a type's braces":                 "type Person {\n    ‸\n}",
			"after an opening brace":                 "type Person {\n‸",
			"after a property":                       "type Person {\n    name String\n    ‸\n}",
			"after a property's type":                "type Person {\n    name String ‸",
			"at a word apart from its @":             "type T {\n\tstate String @ ind‸",
			"after a space after @":                  "type T {\n\tstate String @ ‸",
			"in arguments apart from their @":        "type T {\n\te Vector[8] @ vector(‸",
			"before a later string":                  "type Person {\n    ‸\n    name Enum[\"a\", \"b\"]\n}",
			"before a later comment":                 "type Person {\n    ‸\n    /* d */\n    name String\n}",
			"before a closing brace on its line":     "type Person { ‸}",
			"at a member's name":                     "type Person {\n    na‸",
			"after a string holding a closing brace": "type Foo {\n    val \"}\"\n    ‸\n}",
			"after a string holding comment openers": "type Foo {\n    url \"http://x/*\"\n    ‸\n}",
			"after a block comment holding braces":   "type A {\n/* {\n} */\n    ‸\n}",
			"after an unclosed string's brace":       "type A {\n\tx \"open {\n\t}\n\t‸\n}",
			"after an invalid escape's brace":        "type A {\n\tx \"\\q{\"\n\t}\n\t‸\n}",
			"after a closed edge block":              "type A {\n\t--> OWNS (many) A {\n\t\tsince Date\n\t}\n\t‸\n}",
			"at a member after an association":       "type A {\n\t--> OWNS (many) A\n\t‸\n}",
			"after an annotation's arguments":        "type T {\n\te Vector[8] @vector(cosine)‸",
			"after a type in brackets":               "type T {\n\te List<String[\n1]>\n‸",
		},
		completion.EdgeBody: {
			"inside an edge block":                         "type A {\n\t--> OWNS (many) A {\n\t\t‸\n\t}\n}",
			"inside an edge block opened on the next line": "type A {\n\t--> OWNS (many) A\n\t{\n\t\t‸\n\t}\n}",
		},
		completion.Extends: {
			"after extends":  "type Car extends ‸",
			"at a supertype": "type Car extends Ve‸",
			"after a comma":  "type Car extends A, ‸",
			"after an alias": "type Car extends lib.‸",
		},
		completion.PropertyType: {
			"after a property's name":    "type Person {\n    name ‸",
			"after a property's alias":   "type Person {\n    name lib.‸",
			"at an edge property's type": "type A {\n\t--> OWNS (many) A {\n\t\tsince ‸",
		},
		completion.RelationTarget: {
			"after an association's name":            "type A {\n\t--> WORKS_AT ‸",
			"at an association's target":             "type A {\n\t--> WORKS_AT Co‸",
			"after an association's multiplicity":    "type A {\n\t--> ADDRESSES (many) ‸",
			"after a multiplicity on two lines":      "type A {\n\t--> OWNS (one:\n\tmany) ‸",
			"after a composition's multiplicity":     "type A {\n\t*-> WHEELS (many) ‸",
			"at a composition's target":              "type A {\n\t*-> WHEELS (many) Wh‸",
			"after the alias of a relation's target": "type A {\n\t--> OF (one:many) lib.‸",
		},
		completion.ImportPath: {"after import": "import ‸"},
		completion.AnnotationName: {
			"after @":                         "type T {\n\tstate String @‸",
			"in a property annotation's name": "type T {\n\tstate String @ind‸",
			"after @@":                        "type T {\n\t@@‸",
			"in a type annotation's name":     "type T {\n\t@@ind‸",
			// An annotation needs no space before it.
			"at an annotation that touches the type":       "type T {\n\tstate String@ind‸",
			"at a type annotation that touches a property": "type T {\n\tstate String@@ind‸",
		},
		completion.AnnotationArgs: {
			"after an annotation's parenthesis": "type T {\n\te Vector[8] @vector(‸",
			"at an annotation's argument":       "type T {\n\te Vector[8] @vector(cos‸",
			"at a space in the arguments":       "type T {\n\te Vector[8] @vector( ‸",
			"in arguments that touch the type":  "type T {\n\te Vector[8]@vector(cos‸",
			"in the second of two annotations":  "type T {\n\tstate String @index@vector(cos‸",
		},
	} {
		for name, marked := range cases {
			got, _ := completion.DetectContext(cut(t, marked))
			assert.Equal(t, want, got, "%s: %q", name, marked)
		}
	}
}
