package markdown

import (
	"bytes"
	"fmt"
	"html"
	"slices"
	"strconv"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

// newParser returns a reader of CommonMark with GitHub's extensions, which is how GitHub reads a committed
// document's blocks.
func newParser() goldmark.Markdown {
	return goldmark.New(goldmark.WithExtensions(extension.GFM))
}

// sentinel is a paragraph appended after a blank line. A block still open at the end of the text takes it as
// content, and a closed text leaves it a top-level paragraph.
const sentinel = "yammm-end-of-text"

func parseDocument(md goldmark.Markdown, src []byte) ast.Node {
	return md.Parser().Parse(text.NewReader(src))
}

// probe is a text parsed with the sentinel appended after a blank line.
type probe struct {
	root ast.Node
	src  []byte
}

// probeText parses src with the sentinel appended, which moves no offset inside src.
func probeText(md goldmark.Markdown, src []byte) probe {
	p := make([]byte, 0, len(src)+2+len(sentinel))
	p = append(append(append(p, src...), "\n\n"...), sentinel...)
	return probe{root: parseDocument(md, p), src: p}
}

// open reports whether the text leaves a block open at its end, and returns the top-level block that took the
// sentinel.
func (p probe) open() (ast.Node, bool) {
	last := p.root.LastChild()
	if para, ok := last.(*ast.Paragraph); ok && para.Lines().Len() == 1 {
		if line := para.Lines().At(0); string(line.Value(p.src)) == sentinel {
			return nil, false
		}
	}
	return last, true
}

// leavesBlockOpen reports whether src leaves a block open at its end, and returns the top-level block that
// takes the text after it.
func leavesBlockOpen(md goldmark.Markdown, src string) (ast.Node, bool) {
	return probeText(md, []byte(src)).open()
}

// escapeRawHTML returns doc with the "<" that starts each raw HTML span and HTML block escaped. An escape
// changes how the text after it reads, so it reads the text again until a read finds no raw HTML.
func escapeRawHTML(md goldmark.Markdown, doc string) string {
	src := []byte(doc)
	var written []escape
	for {
		root := parseDocument(md, src)
		starts := everyRawHTMLStart(root, src)
		if len(starts) == 0 {
			return string(undoShownEscapes(md, root, src, written))
		}
		src, written = writeEscapes(src, written, starts)
	}
}

// escape is one escape escapeRawHTML wrote: text stands at offset at for the bytes was, which start with the
// "<" it escapes.
type escape struct {
	at        int
	text, was string
}

// writeEscapes returns src with the "<" at each of starts, in order, escaped, and written, ascending by
// offset, with the new escapes and its offsets moved to the new text.
func writeEscapes(src []byte, written []escape, starts []int) ([]byte, []escape) {
	out := make([]byte, 0, len(src)+len(starts))
	merged := make([]escape, 0, len(written)+len(starts))
	from, w, shift := 0, 0, 0
	for _, at := range starts {
		text, n := escapeHTMLStart(src[:at], string(src[at+1:min(at+2, len(src))]))
		for ; w < len(written) && written[w].at < at; w++ {
			merged = append(merged, escape{written[w].at + shift, written[w].text, written[w].was})
		}
		merged = append(merged, escape{at + shift, text, string(src[at : at+n])})
		out = append(append(out, src[from:at]...), text...)
		from = at + n
		shift += len(text) - n
	}
	for ; w < len(written); w++ {
		merged = append(merged, escape{written[w].at + shift, written[w].text, written[w].was})
	}
	return append(out, src[from:]...), merged
}

// undoShownEscapes undoes each escape of written that root reads in a code span or a code block, where it
// would show. It keeps one whose "<" would then start a line that opens an HTML block, since that block
// breaks the code span.
func undoShownEscapes(md goldmark.Markdown, root ast.Node, src []byte, written []escape) []byte {
	shown := shownEscapes(root, written)
	for len(shown) > 0 {
		out, less := undoEscapes(src, written, shown)
		blocks, starts := htmlStarts(parseDocument(md, out), out)
		if len(starts) == 0 {
			return out
		}
		k := firstAt(less, blocks)
		if k < 0 {
			return src
		}
		shown = slices.Delete(shown, k, k+1)
	}
	return src
}

// firstAt returns the index of the first offset of less that at, which is sorted, holds, or -1.
func firstAt(less, at []int) int {
	return slices.IndexFunc(less, func(off int) bool {
		_, found := slices.BinarySearch(at, off)
		return found
	})
}

// shownEscapes returns, ascending, the index in written of each escape root reads in a code span's or a code
// block's text.
func shownEscapes(root ast.Node, written []escape) []int {
	var shown []int
	collect := func(start, stop int) {
		i, _ := slices.BinarySearchFunc(written, start, func(e escape, at int) int { return e.at - at })
		for ; i < len(written) && written[i].at < stop; i++ {
			shown = append(shown, i)
		}
	}
	var walk func(n ast.Node)
	walk = func(n ast.Node) {
		switch n.(type) {
		case *ast.CodeSpan:
			for c := n.FirstChild(); c != nil; c = c.NextSibling() {
				if t, ok := c.(*ast.Text); ok {
					collect(t.Segment.Start, t.Segment.Stop)
				}
			}
			return
		case *ast.CodeBlock, *ast.FencedCodeBlock:
			lines := n.Lines()
			for i := range lines.Len() {
				collect(lines.At(i).Start, lines.At(i).Stop)
			}
			return
		}
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			walk(c)
		}
	}
	walk(root)
	slices.Sort(shown)
	return slices.Compact(shown)
}

// undoEscapes returns src with the escapes of written at the indices undo holds, ascending, undone, and the
// offset of each one's "<" in the result.
func undoEscapes(src []byte, written []escape, undo []int) ([]byte, []int) {
	out := make([]byte, 0, len(src))
	less := make([]int, 0, len(undo))
	from := 0
	for _, k := range undo {
		e := written[k]
		out = append(out, src[from:e.at]...)
		less = append(less, len(out))
		out = append(out, e.was...)
		from = e.at + len(e.text)
	}
	return append(out, src[from:]...), less
}

// escapeHTMLStart returns the escape of the "<" between before and next, and how many bytes from the "<" on
// it stands for. The escape is "\<", but a link that before may end in would take that backslash, so there it
// escapes the byte after the "<".
func escapeHTMLStart(before []byte, next string) (string, int) {
	switch {
	case next == "" || !mayEndAutolink(before):
		return `\<`, 1
	case isASCIILetter(next[0]):
		return "<&#" + strconv.Itoa(int(next[0])) + ";", 2
	}
	return `<\` + next, 2
}

// mayEndAutolink reports whether text may end in a www link or a URL that cmark-gfm's autolink extension
// reads. Such a link takes every byte up to white space or "<", a backslash among them.
func mayEndAutolink(text []byte) bool {
	from := len(text)
	for from > 0 && !isCmarkSpace(text[from-1]) && text[from-1] != '<' {
		from--
	}
	run := text[from:]
	return bytes.Contains(run, []byte("www.")) || bytes.Contains(run, []byte("://"))
}

// everyRawHTMLStart returns, in order, the "<" that starts each raw HTML span of root and each line of an
// HTML block, save an autolink's. Escaping a block's lines all at once keeps the rounds of escapeRawHTML from
// growing with them.
func everyRawHTMLStart(root ast.Node, src []byte) []int {
	_, starts := htmlStarts(root, src)
	return starts
}

// htmlStarts returns, in source order, the "<" that starts each HTML block's line, and every start
// [everyRawHTMLStart] reads.
func htmlStarts(root ast.Node, src []byte) (blocks, starts []int) {
	var walk func(n ast.Node)
	walk = func(n ast.Node) {
		switch h := n.(type) {
		case *ast.HTMLBlock:
			lines := h.Lines()
			for i := range lines.Len() {
				line := lines.At(i)
				text := bytes.TrimLeft(src[line.Start:line.Stop], " \t")
				if len(text) > 0 && text[0] == '<' && autolinkLength(string(text[1:])) == 0 {
					blocks = append(blocks, line.Stop-len(text))
					starts = append(starts, line.Stop-len(text))
				}
			}
			return
		case *ast.RawHTML:
			starts = append(starts, h.Segments.At(0).Start)
			return
		}
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			walk(c)
		}
	}
	walk(root)
	return blocks, starts
}

// closeAuthorText returns doc with the fenced code block it leaves open closed, so a doc comment cannot
// swallow the text after it. With raw HTML escaped, no other block stays open across a blank line.
func closeAuthorText(md goldmark.Markdown, doc string) string {
	open, ok := leavesBlockOpen(md, doc)
	if !ok {
		return doc
	}
	for _, closer := range closers(open, []byte(doc)) {
		if _, stillOpen := leavesBlockOpen(md, doc+"\n"+closer); !stillOpen {
			return doc + "\n" + closer
		}
	}
	return doc
}

// closers lists the lines that can close block, in the order to try them. A fence closes on a run of its own
// character at least as long as its opener, and the longest run in the text is never shorter.
func closers(block ast.Node, src []byte) []string {
	if _, ok := block.(*ast.FencedCodeBlock); !ok {
		return nil
	}
	return []string{
		strings.Repeat("`", max(3, longestRun(src, '`'))),
		strings.Repeat("~", max(3, longestRun(src, '~'))),
	}
}

func longestRun(src []byte, c byte) int {
	longest, run := 0, 0
	for _, b := range src {
		if b == c {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return longest
}

// parsedHeading is one heading of a document: its line's offset (-1 when it has no text) and its text
// content, which GitHub derives the anchor from.
type parsedHeading struct {
	offset int
	text   string
}

// documentHeadings returns every heading GitHub anchors, in document order, each a doc comment holds
// included. No doc comment writes raw HTML, so every heading is a Markdown one.
func documentHeadings(md goldmark.Markdown, root ast.Node, src []byte) ([]parsedHeading, error) {
	var headings []parsedHeading
	err := ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		h, ok := n.(*ast.Heading)
		if !ok || !entering {
			return ast.WalkContinue, nil
		}
		text, err := textContent(md, h, src)
		if err != nil {
			return ast.WalkStop, err
		}
		headings = append(headings, parsedHeading{offset: headingOffset(h, src), text: text})
		return ast.WalkSkipChildren, nil
	})
	if err != nil {
		return nil, fmt.Errorf("reading headings: %w", err)
	}
	return headings, nil
}

func lineStart(src []byte, pos int) int {
	pos = min(max(pos, 0), len(src))
	return bytes.LastIndexByte(src[:pos], '\n') + 1
}

// markdownHeadings maps the offset of each Markdown heading's line, or -1 when it has no text, to the
// heading.
func markdownHeadings(root ast.Node, src []byte) (map[int]*ast.Heading, error) {
	out := map[int]*ast.Heading{}
	if err := ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if h, ok := n.(*ast.Heading); ok && entering {
			out[headingOffset(h, src)] = h
		}
		return ast.WalkContinue, nil
	}); err != nil {
		return nil, fmt.Errorf("reading headings: %w", err)
	}
	return out, nil
}

// headingOffset returns the offset of the line a Markdown heading's text starts on, or -1 when it has no
// text.
func headingOffset(h *ast.Heading, src []byte) int {
	if h.Lines().Len() == 0 {
		return -1
	}
	return lineStart(src, h.Lines().At(0).Start)
}

// textContent returns what a browser shows of n's inline content: every tag dropped and every character
// reference decoded. n holds no raw HTML but the tags of ownHTML.
func textContent(md goldmark.Markdown, n ast.Node, src []byte) (string, error) {
	var b bytes.Buffer
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if err := md.Renderer().Render(&b, src, c); err != nil {
			return "", fmt.Errorf("rendering a heading's text: %w", err)
		}
	}
	return html.UnescapeString(stripTags(b.String())), nil
}

// stripTags drops every "<…>" run. The renderer writes a literal "<" as "&lt;", so every "<" in its output
// opens a tag or a comment.
func stripTags(s string) string {
	var b strings.Builder
	for {
		i := strings.IndexByte(s, '<')
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		j := strings.IndexByte(s[i:], '>')
		if j < 0 {
			return b.String()
		}
		s = s[i+j+1:]
	}
}

// ownHTML are the tags the generator writes.
var ownHTML = []string{"<code>", "</code>", "<br>", "<span>", "</span>"}

// ownInlines counts each internal link "#anchor" of a document that holds the generator's own text alone. Any
// other link, image, autolink or raw HTML outside ownHTML is schema text read as syntax, and is an error.
func ownInlines(root ast.Node, src []byte) (map[string]int, error) {
	out := map[string]int{}
	err := ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch l := n.(type) {
		case *ast.Link:
			dest := string(l.Destination)
			if anchor, ok := strings.CutPrefix(dest, "#"); ok {
				out[anchor]++
				return ast.WalkContinue, nil
			}
			return ast.WalkStop, fmt.Errorf("text outside doc comments is read as a link to %q", dest)
		case *ast.Image:
			return ast.WalkStop, fmt.Errorf("text outside doc comments is read as an image of %q", l.Destination)
		case *ast.AutoLink:
			return ast.WalkStop, fmt.Errorf("text outside doc comments is read as the autolink %q", l.URL(src))
		case *ast.RawHTML:
			if tag := string(l.Segments.Value(src)); !slices.Contains(ownHTML, tag) {
				return ast.WalkStop, fmt.Errorf("text outside doc comments is read as the HTML %q", tag)
			}
		case *ast.HTMLBlock:
			return ast.WalkStop, fmt.Errorf("text outside doc comments is read as an HTML block: %q", l.Lines().Value(src))
		}
		return ast.WalkContinue, nil
	})
	if err != nil {
		return nil, fmt.Errorf("reading inline text: %w", err)
	}
	return out, nil
}

func fencedCodeAt(root ast.Node, src []byte, offset int) (string, bool) {
	for n := root.FirstChild(); n != nil; n = n.NextSibling() {
		f, ok := n.(*ast.FencedCodeBlock)
		if !ok || f.Info == nil || lineStart(src, f.Info.Segment.Start) != offset {
			continue
		}
		var b strings.Builder
		for i := range f.Lines().Len() {
			line := f.Lines().At(i)
			b.Write(line.Value(src))
		}
		return b.String(), true
	}
	return "", false
}

// parsedTable is one table as the parser reads it: its header's cell count and its body's row count.
type parsedTable struct {
	cols, rows int
}

func tables(root ast.Node, src []byte) (map[int]parsedTable, error) {
	out := map[int]parsedTable{}
	err := ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		t, ok := n.(*extast.Table)
		if !entering || !ok {
			return ast.WalkContinue, nil
		}
		header, ok := t.FirstChild().(*extast.TableHeader)
		if !ok {
			return ast.WalkSkipChildren, nil
		}
		pos := -1
		if err := ast.Walk(header, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
			if tx, ok := c.(*ast.Text); ok && entering && pos < 0 {
				pos = tx.Segment.Start
			}
			return ast.WalkContinue, nil
		}); err != nil {
			return ast.WalkStop, fmt.Errorf("reading a table header: %w", err)
		}
		if pos >= 0 {
			out[lineStart(src, pos)] = parsedTable{cols: header.ChildCount(), rows: t.ChildCount() - 1}
		}
		return ast.WalkSkipChildren, nil
	})
	if err != nil {
		return nil, fmt.Errorf("reading tables: %w", err)
	}
	return out, nil
}
