// Package gfm reads Markdown as GitHub does: CommonMark with GitHub's extensions, through goldmark. It is the
// module's one reader of Markdown, so every caller finds the same fenced code blocks.
package gfm

import (
	"bufio"
	"bytes"
	stdhtml "html"
	"slices"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
)

// New returns goldmark configured to read Markdown as GitHub does.
func New() goldmark.Markdown {
	return goldmark.New(goldmark.WithExtensions(extension.GFM, extension.Footnote))
}

// Document is a parsed Markdown document.
type Document struct {
	// Root is the document's syntax tree, whose segments index Source.
	Root ast.Node
	// Source is the document with each CR LF and lone CR made LF, as CommonMark reads them.
	Source []byte
	// lineStarts holds the offset in Source where each line starts.
	lineStarts []int
}

// Parse parses doc.
func Parse(doc []byte) *Document {
	src := bytes.ReplaceAll(bytes.ReplaceAll(doc, []byte("\r\n"), []byte("\n")), []byte("\r"), []byte("\n"))
	starts := []int{0}
	for i, b := range src {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	root := New().Parser().Parse(text.NewReader(src))
	return &Document{Root: root, Source: src, lineStarts: starts}
}

// Line returns the 0-based line that holds the byte at offset in Source.
func (d *Document) Line(offset int) int {
	i, found := slices.BinarySearch(d.lineStarts, offset)
	if found {
		return i
	}
	return i - 1
}

// FencedBlock is a fenced code block. Its content lines are the document's lines Open+1 to Close-1.
type FencedBlock struct {
	// Info is the info string after the opening fence with its escapes and references decoded, "" when there is
	// none.
	Info string
	// Open is the 0-based line of the opening fence. Close is the line of the closing fence, or the line after
	// the block's last when the document or the block's container ends it.
	Open, Close int
	Lines       []Line
}

// Line is one content line of a fenced block.
type Line struct {
	// Text is the line's content without its newline. A tab its container took part of is the spaces left of
	// it, which Pad counts.
	Text string
	// Column is the byte offset, in the document's line, of the first byte of Text that the line holds.
	Column int
	Pad    int
}

// Language returns the first word of the info string.
func (b FencedBlock) Language() string {
	lang, _, _ := strings.Cut(b.Info, " ")
	lang, _, _ = strings.Cut(lang, "\t")
	return lang
}

// Text returns the block's content, each line ended by a newline.
func (b FencedBlock) Text() string {
	var s strings.Builder
	for _, l := range b.Lines {
		s.WriteString(l.Text)
		s.WriteByte('\n')
	}
	return s.String()
}

// FencedBlock returns n's block. It reports false for a block with neither an info string nor a line, whose
// fence no segment locates.
func (d *Document) FencedBlock(n *ast.FencedCodeBlock) (FencedBlock, bool) {
	var b FencedBlock
	lines := n.Lines()
	switch {
	case n.Info != nil:
		b.Info = decode(n.Info.Segment.Value(d.Source))
		b.Open = d.Line(n.Info.Segment.Start)
	case lines.Len() > 0:
		b.Open = d.Line(lines.At(0).Start) - 1
	default:
		return FencedBlock{}, false
	}
	for i := range lines.Len() {
		seg := lines.At(i)
		b.Lines = append(b.Lines, Line{
			Text:   strings.TrimSuffix(string(seg.Value(d.Source)), "\n"),
			Column: seg.Start - d.lineStarts[d.Line(seg.Start)],
			Pad:    seg.Padding,
		})
	}
	b.Close = b.Open + 1 + len(b.Lines)
	return b, true
}

// FencedBlocks returns the document's fenced code blocks in document order, those inside containers included.
func (d *Document) FencedBlocks() []FencedBlock {
	var out []FencedBlock
	var visit func(n ast.Node)
	visit = func(n ast.Node) {
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			f, fenced := c.(*ast.FencedCodeBlock)
			if !fenced {
				visit(c)
				continue
			}
			if b, ok := d.FencedBlock(f); ok {
				out = append(out, b)
			}
		}
	}
	visit(d.Root)
	// The footnote extension moves each definition to the document's end.
	slices.SortStableFunc(out, func(a, b FencedBlock) int { return a.Open - b.Open })
	return out
}

// Text returns the text a reader sees in n, a block or an inline: its code spans and links are their text, and
// its raw HTML is left out.
func (d *Document) Text(n ast.Node) string {
	var b strings.Builder
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch t := c.(type) {
		case *ast.Text:
			if n.Kind() == ast.KindCodeSpan {
				b.Write(t.Segment.Value(d.Source))
			} else {
				b.WriteString(decode(t.Segment.Value(d.Source)))
			}
			if t.SoftLineBreak() || t.HardLineBreak() {
				b.WriteByte(' ')
			}
		case *ast.AutoLink:
			b.Write(t.Label(d.Source))
		default:
			b.WriteString(d.Text(c))
		}
	}
	return b.String()
}

// decode returns s with its backslash escapes and character references decoded, through the writer goldmark
// renders text with.
func decode(s []byte) string {
	var b bytes.Buffer
	w := bufio.NewWriter(&b)
	html.DefaultWriter.Write(w, s)
	_ = w.Flush()
	return stdhtml.UnescapeString(b.String())
}
