package markdown

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// TestEscapeRawHTML pins which "<" the escape writes a backslash before: the
// one that starts a raw HTML span or an HTML block as the parser reads the
// text, read again after each escape, and no other.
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
	} {
		if got := escapeRawHTML(newParser(), tt.in); got != tt.want {
			t.Errorf("%s: escapeRawHTML(%q) = %q, want %q", tt.name, tt.in, got, tt.want)
		}
	}
}

// TestEscapeRawHTML_LeavesTextTheParserReadsNoHTMLIn draws texts of the
// characters raw HTML and code spans are made of, and of the pieces a www link
// or a URL before a tag is made of, and holds the escape to checkEscape's rules.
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

// checkEscape holds the escape of in to four rules: the parser reads no raw
// HTML in its result, the result is in with escapes written at some "<" and
// nothing else, no escape it writes stands in a code span or a code block,
// where it would show, when in holds no HTML block, and the result is its own
// escape. An escaped HTML block can join the paragraph before it, where a code
// span can open over its escape; that escape shows and the HTML stays text.
func checkEscape(t *testing.T, md goldmark.Markdown, in string) {
	t.Helper()
	got := escapeRawHTML(md, in)
	if html := authorHTML(parse(md, []byte(got)), []byte(got)); html != "" {
		t.Fatalf("escapeRawHTML(%q) = %q, which reads as the HTML %q", in, got, html)
	}
	if !escapesOnly(in, got) {
		t.Fatalf("escapeRawHTML(%q) = %q, which changes more than the escapes of a \"<\"", in, got)
	}
	if at, ok := shownEscape(md, in, got); ok && !holdsHTMLBlock(md, in) {
		t.Fatalf("escapeRawHTML(%q) = %q, whose escape at %d stands in code", in, got, at)
	}
	if again := escapeRawHTML(md, got); again != got {
		t.Fatalf("escapeRawHTML(%q) = %q, and its escape is %q", in, got, again)
	}
}

// escapesOnly reports whether out is in with escapes written at some of its
// "<" and nothing else.
func escapesOnly(in, out string) bool {
	_, ok := writtenBytes(in, out)
	return ok
}

// writtenBytes returns the offsets in out of the bytes of each escape written
// at a "<" of in: a backslash before it, or after it a backslash before
// punctuation or a letter's character reference. It reports false when out is
// not in with such escapes.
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

// shownEscape returns the offset of a byte of an escape escapeRawHTML wrote
// into out, from in, that the parser reads inside a code span or a code block.
func shownEscape(md goldmark.Markdown, in, out string) (int, bool) {
	written, _ := writtenBytes(in, out)
	src := []byte(out)
	at, found := 0, false
	_ = ast.Walk(parse(md, src), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering || found {
			return ast.WalkContinue, nil
		}
		var segs []text.Segment
		switch n.(type) {
		case *ast.CodeSpan:
			for c := n.FirstChild(); c != nil; c = c.NextSibling() {
				if t, ok := c.(*ast.Text); ok {
					segs = append(segs, t.Segment)
				}
			}
		case *ast.CodeBlock, *ast.FencedCodeBlock:
			for i := range n.Lines().Len() {
				segs = append(segs, n.Lines().At(i))
			}
		default:
			return ast.WalkContinue, nil
		}
		for _, seg := range segs {
			for k := seg.Start; k < seg.Stop; k++ {
				if written[k] {
					at, found = k, true
				}
			}
		}
		return ast.WalkSkipChildren, nil
	})
	return at, found
}

// holdsHTMLBlock reports whether the parser reads an HTML block in doc.
func holdsHTMLBlock(md goldmark.Markdown, doc string) bool {
	found := false
	_ = ast.Walk(parse(md, []byte(doc)), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		_, found = n.(*ast.HTMLBlock)
		if found {
			return ast.WalkStop, nil
		}
		return ast.WalkContinue, nil
	})
	return found
}

// authorHTML returns the first HTML block, or raw HTML span the generator does
// not write, that the parser reads in the document, or "" when it reads none.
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

// TestMarshal_NoDocCommentWritesHTML pins that the HTML a doc comment holds
// reaches the document as text, wherever the comment stands: the parser reads
// no HTML block and no raw HTML but the generator's own tags in the whole
// document, so an element the comment leaves open takes none of the text after
// it, and every heading after it keeps its anchor.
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
			if html := authorHTML(parse(newParser(), []byte(out)), []byte(out)); html != "" {
				t.Errorf("doc %q at the %s: the document reads the HTML %q", doc, position, html)
			}
			assertLines(t, out, "### B", "-   `--> TO (one)` [B](#b)")
		}
	}
}

// TestMarshal_OnlyAMarkdownHeadingInADocCommentTakesAnAnchor pins that a
// heading a doc comment writes as a block takes its anchor in document order,
// as GitHub gives it one, so a link to type Zeta lands on Zeta's own heading,
// and that a heading element the comment writes as raw HTML is text and takes
// none.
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

// TestMarshal_ADescriptionCellsRawHTMLIsText pins that a doc comment in a
// table cell writes its raw HTML as text, as one written as a block does, and
// keeps a code span and an autolink as they are.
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
			if html := authorHTML(parse(newParser(), []byte(out)), []byte(out)); html != "" {
				t.Errorf("the document reads the HTML %q:\n%s", html, out)
			}
		})
	}
}

// TestDescriptionCell_WritesACodeSpanHoldingAPipeAsACodeElement pins the cell
// a code span with a pipe takes: the table drops the backslash before a pipe
// inside a code span too, so a code span cannot show "\|". A <code> element
// whose text is written by codeTagText shows every character.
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
		if got := descriptionCell(tt.in); got != tt.want {
			t.Errorf("%s: descriptionCell(%q) = %q, want %q", tt.name, tt.in, got, tt.want)
		}
	}
}
