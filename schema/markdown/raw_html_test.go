package markdown

import (
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
)

func TestEscapeRawHTML(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ name, in, want string }{
		{"a heading element", "<h2>Zeta</h2>", `\<h2>Zeta\</h2>`},
		{"an inline element", "Text <h3>Zeta</h3> after.", `Text \<h3>Zeta\</h3> after.`},
		{"a tag in a code span is code", "`<h2>Zeta</h2>`", "`<h2>Zeta</h2>`"},
		{"a URI autolink", "<https://x.example>", "<https://x.example>"},
		{"an email autolink", "<a@b.co>", "<a@b.co>"},
		{"a name no tag holds is text", "<issue_id>", "<issue_id>"},
		{"a tag name with a hyphen", "<issue-id>", `\<issue-id>`},
		{"a comment block", "<!-- x -->", `\<!-- x -->`},
		{"an inline comment", "a <!-- x --> b", `a \<!-- x --> b`},
		{"an open comment", "<!-- todo\n\n# Heading", "\\<!-- todo\n\n# Heading"},
		{"a processing instruction", "<?x ?>", `\<?x ?>`},
		{"a declaration", "<!DOCTYPE html>", `\<!DOCTYPE html>`},
		{"a CDATA section", "<![CDATA[ x ]]>", `\<![CDATA[ x ]]>`},
		{"a lower-case CDATA section", "a <![cdata[ x ]]> b", `a \<![cdata[ x ]]> b`},
		{"a raw-text element", "<textarea>\nx", "\\<textarea>\nx"},
		{"the lines of an HTML block", "<div>\n<b>x</b>\n</div>", "\\<div>\n\\<b>x\\</b>\n\\</div>"},
		{"a tag in an attribute value", "<a title=\"<b>\">x", `\<a title="\<b>">x`},
		{"an escape that opens a code span", "<a href=\"`x`\">", "\\<a href=\"`x`\">"},
		{"an escape that opens a code span over a later tag", "<a x=\"`\"> <b> `", "\\<a x=\"`\"> <b> `"},
		{"an escaped tag", `\<b>`, `\<b>`},
		{"a tag after an escaped backslash", `\\<b>x`, `\\\<b>x`},
		{"a tag in a fence is code", "```\n<b>\n```", "```\n<b>\n```"},
		{"a block in a quote", "> <div>", `> \<div>`},
		{"a tag in a list item", "- <b>x</b>", `- \<b>x\</b>`},
		{"a tag in each paragraph", "<b>a</b>\n\n<i>b</i>", "\\<b>a\\</b>\n\n\\<i>b\\</i>"},
		{"a block indented by blanks", "  <!-- c\n\nd -->", "  \\<!-- c\n\nd -->"},
		{"no HTML", "a < b > c", "a < b > c"},
		{"an escaped HTML block opens a code span over a later block", "<!-- ` -->\n<b>\n`", "\\<!-- ` -->\n<b>\n`"},
		{"an escape in emphasis opens a code span over a later tag", "*<a x=\"`\">* <b> `", "*\\<a x=\"`\">* <b> `"},
		{"an escape in a link opens a code span over a later tag", "[<a x=\"`\">](u) <b> `", "[\\<a x=\"`\">](u) <b> `"},
		{"an autolink line of an HTML block stays a link", "<div>\n<https://x.example>\n</div>", "\\<div>\n<https://x.example>\n\\</div>"},
		{"an HTML block that hides a fence", "<b>\n```\n</b>", "\\<b>\n```\n</b>"},
		{"a tag right after a www link", "see www.example.com<b>bold</b>", "see www.example.com<&#98;>bold\\</b>"},
		{"a tag right after a URL", "http://example.com<i>it</i>", "http://example.com<&#105;>it\\</i>"},
		{"a comment right after a www link", "www.x.co<!-- c -->", "www.x.co<\\!-- c -->"},
		{"a tag after a www link and a space", "www.x.co <b>", "www.x.co \\<b>"},
		{"an escape a code span holds is undone", "<a x=\"`\"> <b> ` <i>", "\\<a x=\"`\"> <b> ` \\<i>"},
		{"an escaped block a code span holds keeps its escape", "a `\n<div>\n`", "a `\n\\<div>\n`"},
		{"an escaped block a code span holds in a quote keeps its escape", "> a `\n> <div>\n> `", "> a `\n> \\<div>\n> `"},
		{"a fence an escaped block opens holds a block's line as code", "<div>\n```\n<div>", "\\<div>\n```\n<div>"},
		{"an escape a code span holds on a line indented four spaces is undone", "a <a x=\"`\">\n    <div>\n`", "a \\<a x=\"`\">\n    <div>\n`"},
		{"an escape a code span holds on a line indented by a tab is undone", "a <a x=\"`\">\n\t<div>\n`", "a \\<a x=\"`\">\n\t<div>\n`"},
		{"an escape a code span holds in a quote indented four spaces is undone", "> a <a x=\"`\">\n>     <div>\n> `", "> a \\<a x=\"`\">\n>     <div>\n> `"},
		{"an escape a code span holds in a list item's block stays", "- a <a x=\"`\">\n  <div>\n  `", "- a \\<a x=\"`\">\n  \\<div>\n  `"},
		{"an escaped block a code span holds keeps its escape and its later lines lose theirs", "a <a x=\"`\">\n<div>\n<i>\n`", "a \\<a x=\"`\">\n\\<div>\n<i>\n`"},
		{"a tag a code span holds before an escaped block is undone", "a `<b>\n<div>\n`", "a `<b>\n\\<div>\n`"},
		{"a tag a code span holds before an escaped block in a quote is undone", "> a `<b>\n> <div>\n> `", "> a `<b>\n> \\<div>\n> `"},
		{"tags a code span holds before two escaped blocks are undone", "a `<b> <i> <u>\n<div>\n<p>\n`", "a `<b> <i> <u>\n\\<div>\n\\<p>\n`"},
		{"an escape undone after a character reference", "www.a.co<b> <a x=\"`\"> <i> `", "www.a.co<&#98;> \\<a x=\"`\"> <i> `"},
		{"a tag after a www link's backslash", `see www.x.co\<b>bold\</b>`, `see www.x.co\<&#98;>bold\</b>`},
		{"a tag after a URL's backslash", `see http://x.co/\<i>`, `see http://x.co/\<&#105;>`},
		{"a tag after a www link's backtick is no code", "see www.x.co`<b>`", "see www.x.co`<&#98;>`"},
		{"a code span after a www link's backtick", "a `<b>` www.x.co`<i>`", "a `<b>` www.x.co`<&#105;>`"},
		{"a block after a line that ends in a www link", "x\\ www.a.co\n<div>", "x\\ www.a.co\n<&#100;iv>"},
		{"a block after a line that ends in three backslashes", "a\\\\\\\n<div>", "a\\\\\\\n<&#100;iv>"},
		{"a source tag with no end opens a block", "text\n<source x", "text\n\\<source x"},
		{"an escaped source block a code span holds keeps its escape", "a `\n<source x>\n`", "a `\n\\<source x>\n`"},
		{"an escape a code span holds in a list item two columns in stays", "- a `\n    <div>\n  `", "- a `\n    \\<div>\n  `"},
		{"a declaration in a link label is text", "see [<!X d]", "see [<!X d]"},
		{"a block after a tab in a quote's list item", "> -\t  <textarea>", "> -\t  \\<textarea>"},
		{"a tag alone on a lazy line of a list item opens a block", "1)  a `x\n   <b>\nb`", "1)  a `x\n   \\<b>\nb`"},
		{"a tag alone on a lazy line of a quote opens a block", "> a `x\n<b>\nb`", "> a `x\n\\<b>\nb`"},
		{"a CDATA line in a setext heading opens a block", "<SOURCE> x\n<![cdata[ y\n-", "\\<SOURCE> x\n\\<![cdata[ y\n-"},
		{"a block after a table with too few header cells", "text\n| - | - |\n<![cdata[ x", "text\n| - | - |\n\\<![cdata[ x"},
		{"a block at a table's header line", "+ <source x`\n| - | - |", "+ \\<source x`\n| - | - |"},
		{"a tag split over a table on lazy lines", "> a <b\nc>\n| - |", "> a \\<b\nc>\n| - |"},
		{"a block in a list after an empty item", "- -\n\n    - <b>", "- -\n\n    - \\<b>"},
		{"a tag in a list after an empty item", "- -\n\n    x <b>", "- -\n\n    x \\<b>"},
		{"a tag after a pointy destination holding a <", "[x]: <a <b>", "[x]: <a \\<b>"},
		{"a tag after a pointy destination on the next line", "[x]:\n<a <b>", "[x]:\n<a \\<b>"},
		{"a block in a footnote", "a[^1]\n\n[^1]: x\n\n    <b>", "a[^1]\n\n[^1]: x\n\n    \\<b>"},
		{"a tag goldmark alone reads as a block stays in its code span", "- > a `\n  \t<meta>`", "- > a `\n  \t<meta>`"},
		{"a table header that continues a paragraph stays in its code span", "text `\n<x a='|'>\n| - | - | - |\n`", "text `\n<x a='|'>\n| - | - | - |\n`"},
		{"a block after a list item that holds only a reference definition", "-  [x]: /u\n\n\n    ```\n   <b>", "-  [x]: /u\n\n\n    ```\n   \\<b>"},
		{"a block after a closing fence of 256", strings.Repeat("`", 300) + "\nx\n" + strings.Repeat("`", 256) + "\n<b>", strings.Repeat("`", 300) + "\nx\n" + strings.Repeat("`", 256) + "\n\\<b>"},
		{"a tag in a row of 65,536 cells", "|a|\n|-|\n" + strings.Repeat("x|", 65535) + "<b>", "|a|\n|-|\n" + strings.Repeat("x|", 65535) + "\\<b>"},
		{"a tag after a row of 65,535 cells", "|a|\n|-|\n" + strings.Repeat("x|", 65534) + "<b>", "|a|\n|-|\n" + strings.Repeat("x|", 65534) + "<b>"},
		{"a code span's tag stays when a block start after it is kept", "`<b>\n<meta> `", "`<b>\n\\<meta> `"},
	} {
		if got := escapeRawHTML(newParser(), tt.in, nil, nil); got != tt.want {
			t.Errorf("%s: escapeRawHTML(%q) = %q, want %q", tt.name, tt.in, got, tt.want)
		}
	}
}

func TestEscapeRawHTML_LeavesTextTheParserReadsNoHTMLIn(t *testing.T) {
	t.Parallel()

	const alphabet = "<<<>>/!-?ab =\"'`\\\n\n "
	pieces := []string{"www.a.co", "http://a.co", "<b>", "</b>", "<!--", "-->", "<?", "<!X", "`", " ", "\n", "\n\n", "x", "<", ">", "\"", "<a x=\"", "<div>", "*", "\\"}
	md := newParser()
	rng := rand.New(rand.NewPCG(20261128, 2)) //nolint:gosec // a seeded generator makes the draws repeatable
	for range 20_000 {
		b := make([]byte, rng.IntN(24))
		for i := range b {
			b[i] = alphabet[rng.IntN(len(alphabet))]
		}
		checkEscape(t, md, string(b))
		var sb strings.Builder
		for range rng.IntN(10) {
			sb.WriteString(pieces[rng.IntN(len(pieces))])
		}
		checkEscape(t, md, sb.String())
	}
}

// checkEscape holds that the parser reads no raw HTML in the escape of in, which is in with escapes at some
// "<" alone, and that escaping it again changes nothing. No escape shows in code unless in holds an HTML
// block, which once escaped can join the paragraph before it.
func checkEscape(t *testing.T, md goldmark.Markdown, in string) {
	t.Helper()
	got := escapeRawHTML(md, in, nil, nil)
	if html := authorHTML(parseDocument(md, []byte(got)), []byte(got)); html != "" {
		t.Fatalf("escapeRawHTML(%q) = %q, which reads as the HTML %q", in, got, html)
	}
	if !escapesOnly(in, got) {
		t.Fatalf("escapeRawHTML(%q) = %q, which changes more than the escapes of a \"<\"", in, got)
	}
	if at, ok := shownEscape(in, got); ok && !holdsHTMLBlock(md, in) {
		t.Fatalf("escapeRawHTML(%q) = %q, whose escape at %d stands in code", in, got, at)
	}
	if again := escapeRawHTML(md, got, nil, nil); again != got {
		t.Fatalf("escapeRawHTML(%q) = %q, and its escape is %q", in, got, again)
	}
}

func escapesOnly(in, out string) bool {
	_, ok := writtenBytes(in, out)
	return ok
}

// writtenBytes returns the offsets in out of the bytes of each escape written at a "<" of in. It reports
// false when out is not in with such escapes.
func writtenBytes(in, out string) (map[int]bool, bool) {
	written := map[int]bool{}
	i := 0
	for j := 0; j < len(out); {
		afterLess := i > 0 && in[i-1] == '<' && i < len(in)
		ref := ""
		if afterLess {
			ref = "&#" + strconv.Itoa(int(in[i])) + ";"
		}
		switch {
		case i < len(in) && out[j] == in[i]:
			i, j = i+1, j+1
		case i < len(in) && in[i] == '<' && strings.HasPrefix(out[j:], `\<`),
			afterLess && strings.HasPrefix(out[j:], `\`+in[i:i+1]):
			written[j] = true
			j++
		case afterLess && strings.HasPrefix(out[j:], ref):
			for k := range len(ref) {
				written[j+k] = true
			}
			i, j = i+1, j+len(ref)
		default:
			return nil, false
		}
	}
	return written, i == len(in)
}

// shownEscape returns the offset of an escape's byte in out that GitHub reads inside a code span or a code
// block.
func shownEscape(in, out string) (int, bool) {
	written, _ := writtenBytes(in, out)
	src := []byte(out)
	read := readCmark(src, references{limit: math.MaxInt})
	for k := range src {
		if written[k] && read.inCode(k) {
			return k, true
		}
	}
	return 0, false
}

func holdsHTMLBlock(md goldmark.Markdown, doc string) bool {
	found := false
	_ = ast.Walk(parseDocument(md, []byte(doc)), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		_, found = n.(*ast.HTMLBlock)
		if found {
			return ast.WalkStop, nil
		}
		return ast.WalkContinue, nil
	})
	return found
}

// authorHTML returns the first HTML block, or raw HTML span the generator does not write, that the parser
// reads in the document, or "".
func authorHTML(root ast.Node, src []byte) string {
	var found string
	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering || found != "" {
			return ast.WalkContinue, nil
		}
		switch h := n.(type) {
		case *ast.HTMLBlock:
			found = string(h.Lines().Value(src))
		case *ast.RawHTML:
			if tag := string(h.Segments.Value(src)); !slices.Contains(ownHTML, tag) {
				found = tag
			}
		}
		return ast.WalkContinue, nil
	})
	return found
}

// An element the comment leaves open must take none of the text after it, and every heading after it keeps
// its anchor.
func TestMarshal_NoDocCommentWritesHTML(t *testing.T) {
	t.Parallel()

	for _, doc := range []string{
		"<div title=\"x\n\n# Heading",
		"<div>\n<!-- open\n\n# Heading",
		"<!-- a --> <!-- b",
		"<pre>\n<!-- x",
		"<p title=\"x",
		"text\n<p",
		"<frameset>\n<a href=\"",
		"<noscript>\nx",
		"<noscript>\n<!--\n</noscript>",
		"<svg>\n<![CDATA[ x",
		"<select>",
		"<select>\n<option>a",
		"<select>\n<template>\n<keygen>\n</template>",
		"<textarea>\nx",
		"<script>\nx",
		"<h2>Ze<textarea>ta</h2>",
		"<h2 data-yammm-heading=AAAA-0>Zeta</h2>",
		"See\n<H3>Zeta</H3>",
		strings.Repeat("<div>", 600),
	} {
		for _, position := range []string{"type", "relation", "property", "edge", "datatype", "imported"} {
			out := marshalSources(t, map[string]string{
				"entry.yammm": string(schemaWithDocs(map[string]string{position: doc})["entry.yammm"]),
				"far.yammm":   string(schemaWithDocs(map[string]string{position: doc})["far.yammm"]),
			})
			if html := authorHTML(parseDocument(newParser(), []byte(out)), []byte(out)); html != "" {
				t.Errorf("doc %q at the %s: the document reads the HTML %q", doc, position, html)
			}
			assertLines(t, out, "### B", "-   `--> TO (one)` [B](#b)")
		}
	}
}

// A heading element the comment writes as raw HTML is text and takes no anchor, so the link to Zeta lands on
// Zeta's own heading.
func TestMarshal_OnlyAMarkdownHeadingInADocCommentTakesAnAnchor(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ name, doc, link string }{
		{"an ATX heading", "# Zeta", "[Zeta](#zeta-1)"},
		{"a setext heading under a line of equals signs", "Zeta\n===", "[Zeta](#zeta-1)"},
		{"a setext heading under a line of hyphens", "Zeta\n---", "[Zeta](#zeta-1)"},
		{"a setext heading under an indented underline", "Zeta\n   ---  ", "[Zeta](#zeta-1)"},
		{"a setext heading in a quote", "> Zeta\n> ===", "[Zeta](#zeta-1)"},
		{"a heading after a list marker", "- # Zeta", "[Zeta](#zeta-1)"},
		{"a heading after an open comment", "<!-- x\n\n# Zeta", "[Zeta](#zeta-1)"},
		{"a heading element", "<h2>Zeta</h2>", "[Zeta](#zeta)"},
		{"an inline heading element", "Text <h3>Zeta</h3> after.", "[Zeta](#zeta)"},
		{"an upper-case heading element", "<H4>Zeta</H4>", "[Zeta](#zeta)"},
		{"a heading element left open", "<h2>Zeta\n\n# Other", "[Zeta](#zeta)"},
		{"a heading element under a select", "<select><h3>Zeta</h3></select>", "[Zeta](#zeta)"},
		{"a heading in code", "`# Zeta`", "[Zeta](#zeta)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			doc := marshalString(t, "schema \"s\"\n/* "+tt.doc+" */\ntype A {\n  id String primary\n  --> TO (one) Zeta\n}\ntype Zeta {\n  id String primary\n}\n")
			if !strings.Contains(doc, tt.link+"\n") {
				t.Errorf("the document does not link %s:\n%s", tt.link, doc)
			}
		})
	}
}

func TestMarshal_ADescriptionCellsRawHTMLIsText(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ name, doc, cell string }{
		{"a heading element", "<h2>Zeta</h2>", `\<h2>Zeta\</h2>`},
		{"a heading element after a line", "See\n<H3>Zeta</H3>", `See<br>\<H3>Zeta\</H3>`},
		{"an element whose start tag spans two lines", "<a\nhref=\"x\">y</a>", `\<a<br>href="x">y\</a>`},
		{"a tag in an attribute value", "<a title=\"<b>\">x", `\<a title="\<b>">x`},
		{"a tag in a code span", "`<b>`", "`<b>`"},
		{"an autolink", "<https://x.example>", "<https://x.example>"},
		{"a name no tag holds", "<issue_id>", "<issue_id>"},
		{"a comment", "a <!-- x --> b", `a \<!-- x --> b`},
		{"a select element", "<select><h3>Zeta</h3></select>", `\<select>\<h3>Zeta\</h3>\</select>`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out := marshalString(t, "schema \"s\"\ntype A {\n  /* "+tt.doc+" */\n  id String primary\n  --> TO (one) Zeta\n}\ntype Zeta {\n  id String primary\n}\n")
			if !strings.Contains(out, "| "+tt.cell+" |\n") {
				t.Errorf("the document has no cell %q:\n%s", tt.cell, out)
			}
			if !strings.Contains(out, "[Zeta](#zeta)\n") {
				t.Errorf("the link to Zeta does not target #zeta:\n%s", out)
			}
			if html := authorHTML(parseDocument(newParser(), []byte(out)), []byte(out)); html != "" {
				t.Errorf("the document reads the HTML %q:\n%s", html, out)
			}
		})
	}
}

// cmark-gfm and goldmark read a link reference definition over the whole document, so one doc comment's
// definition decides where another's raw HTML starts. goldmark judges blocks alone.
func TestMarshal_ADocCommentReadsEveryCommentsLinkDefinitions(t *testing.T) {
	t.Parallel()

	const use = "[a [b] ](<c>)"
	definitions := "[x]: /" + strings.Repeat("a", 999) + "\n[<b>]: /v"
	capped := "[z]: /" + strings.Repeat("a", 999) + "\n[d]: /u\n\n" + strings.Repeat("[z] ", 100)
	for _, tt := range []struct {
		name           string
		docs           map[string]string
		want, goldmark string
	}{
		{"no definition", map[string]string{"property": use}, "[a [b] ](<c>)", ""},
		{"a definition in a type's comment, a use in a cell", map[string]string{"type": "[b]: /u", "property": use}, `[a [b] ](\<c>)`, ""},
		{"a definition in the schema's comment, a use in a type's", map[string]string{"schema": "[b]: /u", "type": use}, `[a [b] ](\<c>)`, ""},
		{"a definition after its use", map[string]string{"type": use, "relation": "[b]: /u"}, `[a [b] ](\<c>)`, ""},
		{"a full reference whose label holds a tag", map[string]string{"type": "See [the spec][<b>].\n\n[<b>]: https://example.com"}, "See [the spec][<b>].", ""},
		{"lookups up to the cap", map[string]string{"type": definitions + "\n\n" + strings.Repeat("[x] ", 99) + "[t][<b>]"}, "[x] [t][<b>]", ""},
		{"lookups past the cap", map[string]string{"type": definitions + "\n\n" + strings.Repeat("[x] ", 101) + "[t][<b>]"}, `[x] [t][\<b>]`, ""},
		{"lookups past the cap in another comment", map[string]string{"type": definitions, "property": strings.Repeat("[x] ", 101) + "[t][<b>]"}, `[x] [t][\<b>]`, ""},
		{"a definition an escape makes past the cap", map[string]string{"schema": capped, "type": "[x]: <a [a [d] ](<b>\n)"}, "[x]: <a [a [d] ](\\<b>\n)", ""},
		{"two definitions escapes make past the cap", map[string]string{"schema": capped, "type": "[x]: <a [a [d] ](<b>\n)", "relation": "[w]: <a [a [x] ](<c>\n)"}, "[w]: <a [a [x] ](<c>\n", ""},
		{"a definition that moves a cell's code element", map[string]string{"type": "[`x|y`]: /u", "property": "[a][`x|y`] c\n\n   d `<e>`"}, "[a][`x\\|y`] c<br><br>d `<e>` |", ""},
		{"a label whose tag the escape takes out of another comment's definition, in a block", map[string]string{"schema": "[<b>]: /u", "type": "See [a [<b>] ](</b>)."}, `See [a [\<b>] ](</b>).`, ""},
		{"a label whose tag the escape takes out of another comment's definition, in a cell", map[string]string{"schema": "[<b>]: /u", "property": "[a [<b>] ](</b>)"}, `| [a [\<b>] ](</b>) |`, ""},
		{"a label whose code span the cell writes as an element", map[string]string{"type": "[`x|y`]: /d", "property": "[a [`x|y`] ](</b>)"}, `| [a [<code>x\|y</code>] ](</b>) |`, ""},
		{"a label only goldmark folds to a definition's, in a block", map[string]string{"type": "[\ua7c1]: /u", "relation": "[a [\ua7c0] ](<c>)"}, "[a [\ua7c0] ](\\<c>)", ""},
		{"a label only goldmark folds to a definition's, in a cell", map[string]string{"type": "[\ua7c1]: /u", "property": "[a [\ua7c0] ](<c>)"}, "[a [\ua7c0] ](<c>)", "<c>"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sources := schemaWithDocs(tt.docs)
			out := marshalSources(t, map[string]string{"entry.yammm": string(sources["entry.yammm"]), "far.yammm": string(sources["far.yammm"])})
			if !strings.Contains(out, tt.want) {
				t.Errorf("the document does not hold %q:\n%s", tt.want, out)
			}
			if html := authorHTML(parseDocument(newParser(), []byte(out)), []byte(out)); html != tt.goldmark {
				t.Errorf("goldmark reads the HTML %q, want %q:\n%s", html, tt.goldmark, out)
			}
		})
	}
}

// The table drops the backslash before a pipe inside a code span too, so a code span cannot show "\|".
func TestDescriptionCell_WritesACodeSpanHoldingAPipeAsACodeElement(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ name, in, want string }{
		{"a backslash before a pipe", "`a\\|b`", "<code>a&#92;\\|b</code>"},
		{"a pipe", "`a|b`", "<code>a\\|b</code>"},
		{"a pipe in a span of two backticks", "``a|`b``", "<code>a\\|&#96;b</code>"},
		{"one space each side goes", "` a|b `", "<code>a\\|b</code>"},
		{"a pipe between spaces", "` | `", "<code>\\|</code>"},
		{"a space at one end stays", "` a|b`", "<code> a\\|b</code>"},
		{"a space at the other end stays", "`a|b `", "<code>a\\|b </code>"},
		{"a tab at each end stays", "`\ta|b\t`", "<code>\ta\\|b\t</code>"},
		{"two spans holding a pipe", "`a|b` and `c|d`", "<code>a\\|b</code> and <code>c\\|d</code>"},
		{"a line break in the span is a space", "`a\n|b`", "<code>a \\|b</code>"},
		{"a span with no pipe stays a span", "`a\\b`", "`a\\b`"},
		{"a pipe in text keeps the parity rule", "a\\|b c\\\\|d", "a\\|b c\\\\\\|d"},
		{"an unclosed backtick is text", "`a|b", "`a\\|b"},
	} {
		if got := descriptionCell(tt.in, nil, nil); got != tt.want {
			t.Errorf("%s: descriptionCell(%q) = %q, want %q", tt.name, tt.in, got, tt.want)
		}
	}
}
