package markdown

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yuin/goldmark/ast"

	"github.com/simon-lentz/yammm/internal/gfm"
	"github.com/simon-lentz/yammm/internal/raceskip"
)

// docCorpus holds doc comments a Markdown reader could take as structure: HTML, open blocks, deep nesting,
// GitHub's extensions and Go's syntax.
var docCorpus = []struct{ name, doc string }{
	// A table under a bullet after a list item with no content.
	{"an empty bullet item", "-"},
	{"an empty star item", "*"},
	{"an empty plus item", "+"},
	{"an empty ordered item", "1."},
	{"an empty parenthesis item", "1)"},
	{"an empty two-digit item", "10."},
	{"a list that ends in an empty item", "Notes:\n- a\n-"},
	{"an empty item after a blank line", "Notes:\n\n*"},
	{"open questions", "Open questions:\n\n-"},
	{"steps that end in an empty item", "Steps:\n\n1. one\n2."},
	{"a nested empty item", "- a\n  -"},
	{"a full list", "Notes:\n- a\n- b"},

	// An empty heading inside HTML the comment leaves open.
	{"an empty heading after an open p tag", "text\n\n<p\n\n#"},
	{"an empty heading after an open div tag", "<div\n\n#\n\nmore"},
	{"an empty heading inside noscript", "<noscript>\n\n#\n\n</noscript>\n\ntail"},
	{"an empty heading inside an open attribute", "<h2 x=\"\n\n#"},
	{"an empty heading alone", "text\n\n#"},
	{"an empty heading inside a comment", "<!-- draft\n\n#\n\n-->"},
	{"a heading after an open div tag", "<div\n\n# x\n\nmore"},
	{"a heading after an open p tag", "text\n\n<p\n\n# x"},

	// Nesting past an HTML parser's limit.
	{"600 block quotes", strings.Repeat("> ", 600) + "x"},
	{"520 block quotes", strings.Repeat("> ", 520) + "x"},
	{"600 div elements", strings.Repeat("<div>", 600)},
	{"600 b elements", strings.Repeat("<b>", 600)},

	// A cell whose text opens a block when it is read alone.
	{"a tilde fence holding noscript", "~~~\n<noscript>\n~~~"},
	{"a tag named p<noscript", "<h2><p<noscript>"},
	{"a backtick fence left open on noscript", "```\n<noscript>"},
	{"a CDATA section left open on noscript", "<![CDATA[\n<noscript>"},
	{"a reference definition before noscript", "[x]: /u\n<noscript>"},
	{"a processing instruction opener before noscript", "<?<noscript>"},
	{"noscript alone", "<noscript>"},
	{"noscript in indented code", "Example:\n\n    <noscript>"},
	{"a closed fenced example", "```html\n<noscript>enable JS</noscript>\n```"},

	// A frameset.
	{"an open frameset tag", "<frameset"},
	{"a frameset element", "<frameset>"},
	{"a frameset and noscript", "<frameset>\n<noscript>"},
	{"a frameset and an open comment", "<frameset>\n<!--"},
	{"a frameset and an open single-quoted attribute", "<frameset><a href='"},
	{"a frameset and an open double-quoted attribute", "<frameset>\n<a href=\""},
	{"a frameset and an open CDATA section", "<frameset>\n<![CDATA["},
	{"a frameset and an open processing instruction", "<frameset>\n<?x"},
	{"a frameset and an open div tag", "<frameset>\n<div"},

	// Open HTML before an unfinished reference definition.
	{"noscript before a reference definition", "<noscript>\n\n[a]:"},
	{"an open attribute before a reference definition", "<div title=\"x\n\n[a]:"},
	{"inline noscript before a reference definition", "See <noscript> for more.\n\n[a]:"},
	{"a reference definition alone", "Text.\n\n[a]:"},
	{"a comment before a reference definition", "<!-- todo\n\n[a]:"},

	// A template element.
	{"a template holding a col", "<template><col>"},
	{"a template", "<template>"},
	{"an svg foreignObject", "<svg><foreignObject>"},
	{"nested column groups", "<template><col><template><col>"},
	{"column groups on two lines", "<template><col>\n<template><col>"},
	{"a column group and an open comment", "<div><template><col>\n<!-- open"},
	{"a column group and an open attribute", "<div><template><col title=\"x"},
	{"a frameset and a column group", "<frameset><template><col>"},
	{"a template under svg", "<svg><foreignObject><template></template>"},
	{"a column group under MathML", "<math><mi><template><col>"},
	{"a template under an HTML annotation", "<math><annotation-xml encoding=\"text/html\"><template></template>"},
	{"512 column groups", strings.Repeat("<template><col>", 512)},
	{"512 div elements", strings.Repeat("<div>", 512)},

	// An open tag named p.
	{"an open p tag", "<p"},
	{"an open upper-case P tag", "<P"},
	{"an open p tag with an attribute name", "<p x"},
	{"an open p tag with an attribute", "<p class=x"},
	{"text before an open p tag", "text\n<p"},
	{"an open p tag inside a div", "<div><p"},
	{"an open a tag", "<a"},
	{"an open b tag", "<b"},
	{"an open span tag", "<span"},
	{"an open div tag", "<div"},
	{"an open table tag", "<table"},
	{"an open h2 tag", "<h2"},
	{"an open li tag", "<li"},

	// A heading tag cut short by the comment's end.
	{"a doc that ends in <h", "see <h"},
	{"a doc that ends in <H", "see <H"},

	// Elements an HTML parser reads its own way.
	{"a select", "<select>"},
	{"a select and an option", "<select><option>a"},
	{"a select in text", "text <select> more"},
	{"noscript and an open comment", "<noscript>\n<!--"},
	{"Markdown inside a div", "<div>\n*a* \\* [x](y)\n</div>"},
	{"Markdown inside a pre", "<pre>\n*a*\n</pre>"},
	{"a heading and a line", "# Head\nmore"},
	{"a pipe table", "a\n\n| x | y |\n|---|---|\n| 1 | 2 |"},
	{"a list", "- one\n- two"},
	{"a block quote", "> quoted\nmore"},
	{"a style tag with a slash", "<div>\n<style/x>\ntext"},
	{"a plaintext element", "<plaintext>"},
	{"an open textarea", "<textarea>\nx"},
	{"an open attribute", "<div title=\"x"},
	{"an open comment", "<!-- x"},
	{"an unclosed fence of tildes", "~~~\nx"},
	{"a table element left open", "<table><tr><td>"},
	// Go's doc comment syntax.
	{"a heading", "Intro.\n\n# Usage\n\nMore."},
	{"a heading named as a type", "# A\n\nAbout A."},
	{"a Go list", "Steps:\n  - one\n  - two\nEnd."},
	{"a Go list that ends the comment", "Steps:\n  - one\n  - two"},
	{"a bang before a link", "See ![B] and !http://x.y/z."},
	{"a code block that ends the comment", "Example:\n\n\tx := 1"},
	{"a numbered list", "Steps:\n 1. one\n 2. two\nEnd."},
	{"a list of GitHub syntax", "Steps:\n  - $5 > 4 & www.x.com\n  - # not a heading\nEnd."},
	{"a code block", "Example:\n\n\tx := 1\n\t| a | b |\n\nEnd."},
	{"a URL", "See https://go.dev/doc/comment for the rules."},
	{"a link definition", "See [Go].\n\n[Go]: https://go.dev"},
	{"doc links", "Links [B], [far.F], [Nope], [os.File] and [far]."},
	{"GitHub syntax", "Costs $5 or $6, ~~no~~, &amp; AT&T, ![x], a | b and a \\| b."},
	{"a quote", "> quoted\n> more"},
	{"a private-use mark", "a \uE0001 b \uE0000 c"},
	{"GitHub syntax in a heading", "Intro.\n\n# B $1 ~2~ &amp; > \uE0001\n\nMore."},
	{"a heading named as a type with a closing hash", "Intro.\n\n# B #\n\nMore."},
	{"a heading of hashes", "Intro.\n\n# B ## #\n\nMore."},
	{"autolinks", "See www.x.com, WWW.Y.ORG, ops@x.com, ftp://x.y and mailto:a@b.c."},
	{"an autolink in a heading", "Intro.\n\n# See www.x.com\n\nMore."},
	{"a link definition with a space, a tab and a control character", "See [x].\n\n[x]: https://e.com/a b\tc\x01d"},
	{"a link with parentheses", "See [x], [y] and [z].\n\n[x]: https://e.com/a)b\n[y]: https://e.com/(a\\b\n[z]: https://e.com/?q&amp;r"},
	{"a code block of GitHub syntax", "Ex:\n\n\t$a$ ~~b~~ &amp; www.x.com a@b.c\n\t> q\n\nEnd."},
	{"a line of carriage returns", "one\rtwo\r\n\r\n# Three\r\n\r\nfour"},
}

// Every doc comment, at each position and at all of them, reads back as the generator wrote it.
func TestMarshal_EveryDocCommentReadsBack(t *testing.T) {
	t.Parallel()
	// Each document is written on one goroutine, and the detector multiplies each load.
	raceskip.Skip(t)

	generate := func(t *testing.T, docs map[string]string) {
		t.Helper()
		s := loadSources(t, schemaWithDocs(docs))
		for _, opts := range [][]Option{nil, {WithClassDiagram(false)}} {
			out := marshal(t, s, opts...)
			for _, want := range []string{"\n### A\n", "\n### B\n", "\n## Data Types\n", "\n### far.F\n"} {
				require.Contains(t, out, want)
			}
		}
	}
	for _, tt := range docCorpus {
		for _, position := range docPositions {
			t.Run(tt.name+"/"+position, func(t *testing.T) {
				t.Parallel()
				generate(t, map[string]string{position: tt.doc})
			})
		}
		t.Run(tt.name+"/everywhere", func(t *testing.T) {
			t.Parallel()
			docs := map[string]string{}
			for _, position := range docPositions {
				docs[position] = tt.doc
			}
			generate(t, docs)
		})
	}
}

// linkSources is a schema whose doc comments link types of their own schema, of an import and of neither, and
// whose type inherits a property and a relation from an imported one.
var linkSources = map[string]string{
	"entry.yammm": "schema \"e\"\nimport \"mid.yammm\" as m\ntype Car extends m.Vehicle {\n\tvin String primary\n\t/* Its [Car], [m.Vehicle], [Person] and [os.File]. */\n\t--> OWNER (one) m.Person\n}\n",
	"mid.yammm":   "schema \"mid\"\nabstract type Vehicle {\n\t/* Made by a [Person]. */\n\tmake String\n\t/* Owned by a [Person]. */\n\t--> MAKER (one) Person\n}\ntype Person {\n\tid String primary\n}\n",
}

// Go reads an upper-case alias as a receiver, and the link still names the imported type.
func TestMarshal_ADocLinkThroughAnUpperCaseAlias(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSources(t, map[string]string{
		"entry.yammm": "schema \"e\"\nimport \"far.yammm\" as Far\n/* Links [Far.F], [Far.G] and [A]. */\ntype A {\n\tid String primary\n\t--> TO (one) Far.F\n}\n",
		"far.yammm":   "schema \"far\"\ntype F {\n\tid String primary\n}\n",
	}))
	require.Contains(t, doc, "\nLinks [Far.F](#farf), \\[Far.G] and [A](#a).\n")
}

// A doc link names a type of the schema that declares the doc comment, so an inherited member's link resolves
// in its ancestor's schema. Any other bracketed name is text.
func TestMarshal_ADocLinkNamesItsTypeInTheDeclaringSchema(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSources(t, linkSources))
	for _, want := range []string{
		"    Its [Car](#car), [m.Vehicle](#mvehicle), \\[Person] and \\[os.File].\n",
		"| `make` | `String` | from m.Vehicle | Made by a [Person](#mperson). |\n",
		"-   `--> MAKER (one)` [m.Person](#mperson) — from m.Vehicle\n\n    Owned by a [Person](#mperson).\n",
		"| `make` | `String` |  | Made by a [Person](#mperson). |\n",
	} {
		require.Contains(t, doc, want)
	}
}

// A bracketed name that names no type of the declaring schema or its imports reads literally, brackets included,
// though Go reads it as a package or an import path.
func TestMarshal_ABracketedNameThatNamesNoTypeIsText(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSources(t, map[string]string{
		"entry.yammm": "schema \"e\"\nimport \"far.yammm\" as far\n/* See [time], [encoding/json], [io.Reader], [a/b.C], [docs/guide], [read/write], [Foo], [far], [far.Nope], [far.F], [A] and [x/y.Z]. */\ntype A {\n\tid String primary\n\t--> TO (one) far.F\n}\n",
		"far.yammm":   "schema \"far\"\ntype F {\n\tid String primary\n}\n",
	}))
	require.Contains(t, doc, "\nSee \\[time], \\[encoding/json], \\[io.Reader], \\[a/b.C], \\[docs/guide], \\[read/write], \\[Foo], \\[far], \\[far.Nope], [far.F](#farf), [A](#a) and \\[x/y.Z].\n")
}

// A link definition's URL keeps its space, in a section and in a cell.
func TestMarshal_ALinkWhoseURLHoldsASpaceIsOneLink(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSchema(t, "schema \"s\"\n/* See [Spec].\n\n[Spec]: https://x.y/a b */\ntype T {\n\t/* See [Spec].\n\n\t[Spec]: https://x.y/a b */\n\tid String primary\n}\n"))
	require.Contains(t, doc, "\nSee [Spec](<https://x.y/a b>).\n")
	require.Contains(t, doc, "| `id` | `String` | primary | See [Spec](<https://x.y/a b>). |\n")
}

// GitHub reads math, strikethrough, a character reference, a block quote and an autolink that Go's printer
// leaves, so each is escaped. The printer's escape of "[" keeps an image from being read.
func TestMarshal_GitHubSyntaxInADocCommentIsText(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSchema(t, "schema \"s\"\n/* Costs $5 or $6, ~~no~~, &amp; AT&T, ![x](y) a > b, <b>c</b>, *d* and `e`.\n\n> quoted\n\n~~~\n\nAt www.x.com, a@b.c or https://x.y/(z). */\ntype T {\n\t/* $a$ | ~b~\n\n\tMore:\n\n\t\t$c$ */\n\tid String primary\n}\n"))
	for _, want := range []string{
		"\nCosts <span>$</span>5 or <span>$</span>6, \\~\\~no\\~\\~, \\&amp; AT\\&T, !\\[x](y) a \\> b, \\<b\\>c\\</b\\>, \\*d\\* and \\`e\\`.\n\n\\> quoted\n\n\\~\\~\\~\n",
		"\nAt www<span></span>.x.com, a<span></span>@b.c or [https://x.y/(z)](<https://x.y/(z)>).\n",
		"| `id` | `String` | primary | <span>$</span>a<span>$</span> \\| \\~b\\~<br><br>More:<br><br><code>&#36;c&#36;</code> |\n",
	} {
		require.Contains(t, doc, want)
	}
}

// The mark that carries an escape through the printer is itself text when a doc comment holds it.
func TestMarshal_APrivateUseMarkInADocCommentIsText(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSchema(t, "schema \"s\"\n/* A \uE0001 and \uE0000 mark. */\ntype T {\n\tid String primary\n}\n"))
	require.Contains(t, doc, "\nA \uE0001 and \uE0000 mark.\n")
}

// A cell holds the comment on one line: paragraphs and a code block apart by two <br> elements, list items and
// the paragraphs of one item by one, and a heading as its text.
func TestMarshal_ADescriptionCellHoldsTheCommentOnOneLine(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSchema(t, "schema \"s\"\ntype T {\n\t/* One\n\tline.\n\n\t# Head\n\n\tSteps:\n\t  - a | b\n\t  - c\n\n\tAfter:\n\n\t\tx | y\n\t\tz */\n\tid String primary\n}\n"))
	require.Contains(t, doc, "| `id` | `String` | primary | One line.<br><br>Head<br><br>Steps:<br>- a \\| b<br>- c<br><br>After:<br><br><code>x \\| y<br>z</code> |\n")

	items := marshal(t, loadSchema(t, "schema \"s\"\ntype T {\n/* Steps:\n     - one\n\n       more\n     - two */\n\tid String primary\n}\n"))
	require.Contains(t, items, "| `id` | `String` | primary | Steps:<br><br>- one<br>more<br>- two |\n")
}

// A paragraph after a blank line in an indented comment must read as a paragraph and not as an indented code
// block.
func TestMarshal_DocLayoutMakesNoCodeBlock(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSchema(t, `/* Schema summary.

   Schema detail. */
schema "s"

    /* Type summary.

       Type detail. */
    type T {
        id String primary
        /* Relation summary.

           Relation detail. */
        --> TO (one) U
    }

    type U {
        id String primary
    }
`))
	src := []byte(doc)
	root := gfm.Parse(src).Root
	var paragraphs []string
	err := ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n.Kind() {
		case ast.KindCodeBlock:
			var body strings.Builder
			for i := range n.Lines().Len() {
				seg := n.Lines().At(i)
				body.Write(seg.Value(src))
			}
			t.Errorf("an indented code block holds %q", body.String())
		case ast.KindParagraph:
			var body strings.Builder
			for i := range n.Lines().Len() {
				seg := n.Lines().At(i)
				body.Write(seg.Value(src))
			}
			paragraphs = append(paragraphs, strings.TrimSpace(body.String()))
		}
		return ast.WalkContinue, nil
	})
	require.NoError(t, err)
	for _, want := range []string{"Schema detail.", "Type detail.", "Relation detail."} {
		assert.Contains(t, paragraphs, want)
	}
}

// A doc comment of a link definition alone has no text to write, as a block or in a cell.
func TestMarshal_ALinkDefinitionAloneWritesNothing(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSchema(t, "schema \"s\"\n/* [x]: https://x.y */\ntype T {\n\t/* [y]: https://x.y */\n\tid String primary\n}\n"))
	assert.Equal(t, "### T\n\n| Property | Type | Modifiers | Description |\n| --- | --- | --- | --- |\n| `id` | `String` | primary |  |\n", section(t, doc, "T"))
}
