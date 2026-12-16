package completion

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/typekind"
)

// detect classifies text at its one cursor mark, which it removes.
func detect(t *testing.T, marked string) (Context, Site) {
	t.Helper()
	offset := strings.Index(marked, "‸")
	if offset < 0 || strings.Count(marked, "‸") != 1 {
		t.Fatalf("%q holds no single cursor mark", marked)
	}
	return DetectContext(strings.Replace(marked, "‸", "", 1), offset)
}

func TestDetectContext(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		text string
		want Context
	}{
		{"an empty file", "‸", TopLevel},
		{"after the schema declaration", "schema \"test\"\n\n‸", TopLevel},
		{"after an import", "schema \"test\"\nimport \"./foo\" as foo\n\n‸", TopLevel},
		{"after a type's closing brace", "type A {\n}\n‸", TopLevel},
		{"after a closing brace on its line", "type Person { }‸", TopLevel},
		{"after a modifier", "abstract ‸", TopLevel},
		{"after a datatype", "type T = String\n‸", TopLevel},
		{"after a block comment", "/* {\n} */\n‸", TopLevel},

		{"in the schema's name", "schema \"te‸", None},
		{"after the schema keyword", "schema ‸", None},
		{"at a type's name", "type Per‸", None},
		{"between a type's name and its brace", "type Person ‸{ }", None},
		{"in a line comment", "// comment ‸", None},
		{"in an unclosed block comment", "/* open ‸", None},
		{"in a comment in a body", "type A {\n\t// } ‸\n}", None},
		{"in an invariant's message", "type A {\n\t! \"msg‸", None},
		{"in an invariant's expression", "type A {\n\t! \"m\" x > ‸", None},
		{"in an import's path", "import \"some/pa‸", None},
		{"in a single-quoted import path", "import 'some/pa‸", None},
		{"after an escaped quote in a path", "import \"path\\\"with‸", None},
		{"in a regex", "type T {\n\t! \"m\" e =~ /^[a-z]+‸/", None},
		{"in a brace no declaration owns", "type A {\n\tx String {\n‸", None},

		{"inside a type's braces", "type Person {\n    ‸\n}", TypeBody},
		{"after an opening brace", "type Person {\n‸", TypeBody},
		{"after a property", "type Person {\n    name String\n    ‸\n}", TypeBody},
		{"before a closing brace on its line", "type Person { ‸}", TypeBody},
		{"at a member's name", "type Person {\n    na‸", TypeBody},
		{"after a string holding a closing brace", "type Foo {\n    val \"}\"\n    ‸\n}", TypeBody},
		{"after a string holding comment openers", "type Foo {\n    url \"http://x/*\"\n    ‸\n}", TypeBody},
		{"after a block comment holding braces", "type A {\n/* {\n} */\n    ‸\n}", TypeBody},
		{"after a property's type", "type Person {\n    name String ‸", TypeBody},
		{"after a closed edge block", "type A {\n\t--> OWNS (many) A {\n\t\tsince Date\n\t}\n\t‸\n}", TypeBody},
		{"after an unclosed string's brace", "type A {\n\tx \"open {\n\t}\n\t‸\n}", TypeBody},
		{"after an invalid escape's brace", "type A {\n\tx \"\\q{\"\n\t}\n\t‸\n}", TypeBody},

		{"inside an edge block", "type A {\n\t--> OWNS (many) A {\n\t\t‸\n\t}\n}", EdgeBody},
		{"inside an edge block opened on the next line", "type A {\n\t--> OWNS (many) A\n\t{\n\t\t‸\n\t}\n}", EdgeBody},
		{"at a member after an association", "type A {\n\t--> OWNS (many) A\n\t‸\n}", TypeBody},
		{"at an edge property's type", "type A {\n\t--> OWNS (many) A {\n\t\tsince ‸", PropertyType},
		{"a relation in an edge block", "type A {\n\t--> OWNS (many) A {\n\t\t--> X ‸", None},

		{"after extends", "type Car extends ‸", Extends},
		{"at a supertype", "type Car extends Ve‸", Extends},
		{"after a comma", "type Car extends A, ‸", Extends},
		{"after an alias", "type Car extends lib.‸", Extends},
		{"after a supertype", "type Car extends A ‸", None},

		{"after a property's name", "type Person {\n    name ‸", PropertyType},
		{"after a property's alias", "type Person {\n    name lib.‸", PropertyType},

		{"after an association's multiplicity", "type Person {\n    --> ADDRESSES (many) ‸", RelationTarget},
		{"after a composition's multiplicity", "type Car {\n    *-> WHEELS (many) ‸", RelationTarget},
		{"after a relation's alias", "type Car {\n    --> A (one:many) lib.‸", RelationTarget},
		{"in a relation's multiplicity", "type Car {\n    --> A (many‸", None},

		{"after import", "import ‸", ImportPath},
		{"after an import's path", "import \"x\" ‸", TopLevel},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, _ := detect(t, tt.text)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDetectContext_TheSiteNamesTheDeclaringType(t *testing.T) {
	t.Parallel()
	_, site := detect(t, "abstract type Car extends ‸")
	assert.Equal(t, Site{declaring: "Car", declaringKind: typekind.Abstract}, site)
	_, site = detect(t, "part type Hub {\n\t*-> RIM ‸")
	assert.Equal(t, Site{relation: typekind.Composition, declaring: "Hub", declaringKind: typekind.Part}, site)
}

// Every byte offset of a multi-byte name, including those inside a rune, classifies without a panic.
func TestDetectContext_AnyByteOffset(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"type 日本語 {\n    name String\n}", "type 😀Test {\n}"} {
		for offset := range len(text) + 1 {
			got, _ := DetectContext(text, offset)
			assert.GreaterOrEqual(t, int(got), int(None))
			assert.LessOrEqual(t, int(got), int(AnnotationArgs))
		}
	}
}

func TestTextOffset_CountsUTF16Units(t *testing.T) {
	t.Parallel()
	text := "type Person {\n    name String\n}"
	assert.Equal(t, 14, textOffset(text, 1, 0))
	assert.Equal(t, 18, textOffset(text, 1, 4))
	assert.Equal(t, len(text), textOffset(text, 9, 0))
	// The emoji is 4 bytes and 2 UTF-16 units, so 'T' is byte 9 and unit 7.
	assert.Equal(t, 9, textOffset("type 😀Test {", 0, 7))
}
