package markdown

import (
	"strings"
	"testing"
)

// marshalString loads src as a single-source schema and returns Marshal's
// document, failing the test when Marshal refuses it.
func marshalString(t *testing.T, src string) string {
	t.Helper()
	out, err := Marshal(loadSchema(t, src))
	if err != nil {
		t.Fatalf("Marshal = %v, want nil", err)
	}
	return string(out)
}

// TestMarshal_DescriptionCellLinkIsTheAuthors pins that a link in a property,
// edge-property or DataType doc comment is the author's Markdown, as a link in
// a type's doc comment is: the document generates, and the cell holds the link
// as written, whether it names a heading the document has or not.
func TestMarshal_DescriptionCellLinkIsTheAuthors(t *testing.T) {
	t.Parallel()

	doc := marshalString(t, `schema "s"

/* See [terms](#glossary). */
type Code = String[1, 5]

type Person {
	/* The [Person](#person) key. */
	id String primary
	/* Defined in [terms](#glossary). */
	code Code
	--> KNOWS (one) Person {
		/* Since [they met](#glossary). */
		since Date
	}
}
`)
	for _, cell := range []string{
		"| The [Person](#person) key. |",
		"| Defined in [terms](#glossary). |",
		"| Since [they met](#glossary). |",
		"| See [terms](#glossary). |",
	} {
		if !strings.Contains(doc, cell) {
			t.Errorf("document has no cell %q:\n%s", cell, doc)
		}
	}
}

// TestMarshal_DocCommentUnderABulletReadsAsAtColumnZero pins that a relation's
// or an invariant's doc comment reads under its bullet as it reads at column
// 0, where closeAuthorText judges it. A line that starts with a tab is
// indented code there, so it opens no fence, no HTML comment and no heading
// that would swallow the edge-property table or the invariant's fence, or take
// an anchor a type's heading needs. Each comment holds a continuation line at
// column 0, so its tabs are the doc's text and not layout the parser removes.
func TestMarshal_DocCommentUnderABulletReadsAsAtColumnZero(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name, src string
		want      []string
	}{
		{
			"a tab before a fence opener",
			"schema \"s\"\n\ntype State {\n\tcode String primary\n}\n\ntype T {\n\tname String primary\n\t/* The fence syntax:\nsee below.\n\n\t``` opens a block */\n\t--> IN_STATE (one) State { since Date }\n}\n",
			[]string{"\n    \t``` opens a block\n\n    | Property | Type | Modifiers | Description |\n"},
		},
		{
			"a tab before a fence opener in an invariant's doc",
			"schema \"s\"\n\ntype T {\n\tid String primary\n\tage Integer required\n\t/* The fence syntax:\nsee below.\n\n\t``` opens a block */\n\t! \"adults only\" age >= 18\n}\n",
			[]string{"\n    \t``` opens a block\n\n    ```yammm\n"},
		},
		{
			"a tab before an HTML comment holding a heading",
			"schema \"s\"\n\ntype Order {\n\tid String primary\n\t/* Buyer.\nsee below.\n\n\t<!--\n\t# Person\n\t--> */\n\t--> BUYER (one) Person\n}\n\ntype Person {\n\tname String primary\n}\n",
			[]string{"[Person](#person)\n"},
		},
		{
			"a tab before an HTML comment left open",
			"schema \"s\"\n\ntype State {\n\tcode String primary\n}\n\ntype T {\n\tname String primary\n\t/* Note.\nsee below.\n\n\t<!-- note */\n\t--> IN_STATE (one) State { since Date }\n}\n",
			[]string{"\n    \t<!-- note\n\n    | Property | Type | Modifiers | Description |\n"},
		},
		{
			"a tab before a setext underline",
			"schema \"s\"\n\ntype Order {\n\tid String primary\n\t/* Buyer.\nsee below.\n\n\tDetails\n\t--- */\n\t--> BUYER (one) Details\n}\n\ntype Details {\n\tname String primary\n}\n",
			[]string{"[Details](#details)\n"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			doc := marshalString(t, tt.src)
			for _, w := range tt.want {
				if !strings.Contains(doc, w) {
					t.Errorf("document does not hold %q:\n%s", w, doc)
				}
			}
		})
	}
}

// TestMarshal_ALoneCRInADocCommentEndsALine pins that a lone CR in a doc
// comment is written as the line end CommonMark reads it as, so the fence it
// opens is closed before the text after it, and a heading after it takes its
// anchor ahead of the type heading of the same name.
func TestMarshal_ALoneCRInADocCommentEndsALine(t *testing.T) {
	t.Parallel()

	doc := marshalString(t, "schema \"s\"\n/* Example:\r```\rcode */\ntype A {\n  id String primary\n  --> TO (one) Zeta\n}\n/* Aardvark doc.\r# Zeta */\ntype Aardvark {\n  id String primary\n}\ntype Zeta {\n  id String primary\n}\n")
	if strings.Contains(doc, "\r") {
		t.Errorf("document holds a CR:\n%q", doc)
	}
	for _, want := range []string{"Example:\n```\ncode\n```\n", "[Zeta](#zeta-1)"} {
		if !strings.Contains(doc, want) {
			t.Errorf("document does not hold %q:\n%s", want, doc)
		}
	}
}

// TestMarshal_DescriptionCellKeepsTheAuthorsEscapes pins that a doc comment in
// a table cell keeps its backslashes, so an author's escape renders as it does
// in a type's doc comment, and a pipe renders as the author wrote it.
func TestMarshal_DescriptionCellKeepsTheAuthorsEscapes(t *testing.T) {
	t.Parallel()

	doc := marshalString(t, "schema \"s\"\ntype A {\n  /* Not \\*emphasis\\* and a\\\\b and x|y. */\n  id String primary\n}\n")
	if want := "| Not \\*emphasis\\* and a\\\\b and x\\|y. |"; !strings.Contains(doc, want) {
		t.Errorf("document has no cell %q:\n%s", want, doc)
	}
}

// TestSelfCheck_NamesTheFirstLinkFailureInOrder pins that the self-check's
// error does not depend on map order: with several failing links it names the
// first by anchor, on every run.
func TestSelfCheck_NamesTheFirstLinkFailureInOrder(t *testing.T) {
	t.Parallel()

	s := loadSchema(t, "schema \"s\"\ntype A {\n  id String primary\n}\n")
	for range 40 {
		g := newTestGenerator(t, s)
		g.emitDocument()
		g.links = append(g.links, "zz", "mm", "aa")
		_, err := g.finish()
		if err == nil || !strings.Contains(err.Error(), "#aa ") {
			t.Fatalf("finish = %v, want the failure for #aa", err)
		}
		g = newTestGenerator(t, s)
		g.emitDocument()
		g.buf.WriteString("\n[a](#zz) [b](#mm) [c](#aa)\n")
		_, err = g.finish()
		if err == nil || !strings.Contains(err.Error(), "#aa ") {
			t.Fatalf("finish = %v, want the unwritten link #aa named", err)
		}
	}
}

// TestMarshal_ADescriptionCellTakesNoCloser pins that a doc comment in a table
// cell is written as its inline Markdown and nothing after it: what opens a
// block when the comment is read alone opens nothing in a cell, where a closer
// would end a comment the author never opened and hide the words before it.
// The "<" of a raw HTML construct is escaped, and an open one is text already.
func TestMarshal_ADescriptionCellTakesNoCloser(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ doc, cell string }{
		{"<noscript>", "\\<noscript>"},
		{"a <noscript> b", "a \\<noscript> b"},
		{"<!-- two words", "<!-- two words"},
		{"<!X y z", "\\<!X y z"},
		{"<? x <!-- y", "<? x <!-- y"},
		{"<div title=\"x", "<div title=\"x"},
		{"<![CDATA[ x", "<![CDATA[ x"},
	} {
		out := marshalString(t, "schema \"s\"\ntype A {\n  /* "+tt.doc+" */\n  id String primary\n  --> TO (one) B\n}\ntype B {\n  id String primary\n}\n")
		if !strings.Contains(out, "| "+tt.cell+" |\n") || !strings.Contains(out, "[B](#b)") {
			t.Errorf("doc %q is not its cell's whole text %q:\n%s", tt.doc, tt.cell, out)
		}
	}
}

// TestTableWriter_KeepsTheFirstFault pins that a table's first bad row names
// the fault the self-check reports.
func TestTableWriter_KeepsTheFirstFault(t *testing.T) {
	t.Parallel()

	var g generator
	tw := g.newTable(0, "A", "B")
	tw.row(tableCell{md: "1"})
	tw.row(tableCell{md: "1"}, tableCell{md: "2\n3"})
	if tw.bad != "table row has 1 cells, its header 2" {
		t.Errorf("bad = %q, want the first row's fault", tw.bad)
	}
}

// TestMarshal_AnAliasIsSchemaText pins that the entry's own tag for an
// imported type is escaped as schema text: an alias www would otherwise make
// GitHub read www.Person as a link.
func TestMarshal_AnAliasIsSchemaText(t *testing.T) {
	t.Parallel()

	doc := marshalSources(t, map[string]string{
		"entry.yammm": "schema \"e\"\nimport \"w.yammm\" as www\ntype T {\n  id String primary\n  --> AT (one) www.Person\n}\n",
		"w.yammm":     "schema \"w\"\ntype Person {\n  id String primary\n}\n",
	})
	assertLines(t, doc, "### www<!---->.Person", "-   `--> AT (one)` [www<!---->.Person](#wwwperson)")
}
