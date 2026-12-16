package markdown

import (
	"go/doc/comment"
	"strings"

	"github.com/simon-lentz/yammm/internal/doccomment"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// parseDoc reads text, a doc comment declared in sch, as a Go doc comment whose doc links name the types sch
// declares or imports. Go reads an upper-case alias as a receiver.
func parseDoc(sch schema.Schema, text string) *comment.Doc {
	var p comment.Parser
	if !sch.IsZero() {
		p.LookupPackage = func(name string) (string, bool) {
			_, ok := sch.ImportByAlias(name)
			return name, ok
		}
		p.LookupSym = func(recv, name string) bool {
			_, ok := docLinkType(sch, &comment.DocLink{Recv: recv, Name: name})
			return ok
		}
	}
	return p.Parse(text)
}

// docLinkType returns the type a doc link in a doc comment declared in sch names.
func docLinkType(sch schema.Schema, l *comment.DocLink) (schema.Type, bool) {
	name := l.Name
	switch {
	case sch.IsZero() || name == "" || l.ImportPath != "" && l.Recv != "":
		return schema.Type{}, false
	case l.ImportPath != "":
		name = l.ImportPath + "." + name
	case l.Recv != "":
		name = l.Recv + "." + name
	}
	return sch.ResolveTypeName(name)
}

// printer returns the Markdown printer of a doc comment declared in sch, its headings at level. A doc link
// names its type's section, and a link to anything else is its text.
func (g *generator) printer(sch schema.Schema, level int) *comment.Printer {
	return &comment.Printer{
		HeadingLevel: level,
		HeadingID:    func(*comment.Heading) string { return "" },
		DocLinkURL: func(l *comment.DocLink) string {
			t, ok := docLinkType(sch, l)
			if !ok {
				return ""
			}
			return "#" + g.types[t.ID()].anchor
		},
	}
}

// declaring returns the schema whose source holds span, which a doc comment there is read in.
func (g *generator) declaring(span location.Span) schema.Schema {
	return g.bySource[span.Source]
}

// writeDocBlock writes a doc comment declared in sch as blocks after a blank line, its headings at level,
// indented under its bullet when underBullet is set, and records each heading.
func (g *generator) writeDocBlock(sch schema.Schema, text string, level int, underBullet bool) {
	if text == "" {
		return
	}
	d := parseDoc(sch, text)
	md := doccomment.Markdown(g.printer(sch, level), d, doccomment.HTML)
	if md == "" {
		return
	}
	for _, b := range d.Content {
		if h, ok := b.(*comment.Heading); ok {
			g.headings = append(g.headings, writtenHeading{text: plainText(h.Text), outline: -1})
		}
	}
	if underBullet {
		md = indentUnderBullet(md)
	}
	g.buf.WriteString("\n" + md)
}

// docCell writes a doc comment declared in sch as one table cell line: a heading as its text, blocks apart by
// two <br> elements, list items and the paragraphs of an item by one, and a code block as a <code> element.
func (g *generator) docCell(sch schema.Schema, text string) string {
	if text == "" {
		return ""
	}
	p := g.printer(sch, 0)
	var b strings.Builder
	for i, blk := range parseDoc(sch, text).Content {
		if i > 0 {
			if l, ok := blk.(*comment.List); ok && !l.BlankBefore() {
				b.WriteString("<br>")
			} else {
				b.WriteString("<br><br>")
			}
		}
		switch blk := blk.(type) {
		case *comment.Paragraph:
			b.WriteString(cellText(p, blk.Text))
		case *comment.Heading:
			b.WriteString(cellText(p, blk.Text))
		case *comment.Code:
			b.WriteString("<code>" + codeTagText(strings.TrimSuffix(blk.Text, "\n")) + "</code>")
		case *comment.List:
			for j, item := range blk.Items {
				if j > 0 {
					b.WriteString("<br>")
				}
				if item.Number != "" {
					b.WriteString(item.Number + ". ")
				} else {
					b.WriteString("- ")
				}
				for k, text := range doccomment.ItemTexts(item) {
					if k > 0 {
						b.WriteString("<br>")
					}
					b.WriteString(cellText(p, text))
				}
			}
		}
	}
	return b.String()
}

// cellText writes text as Markdown on one line, every pipe escaped so the row keeps its cells. The printer
// escapes every backslash, so no pipe follows an escaping one.
func cellText(p *comment.Printer, text []comment.Text) string {
	md := doccomment.Markdown(p, &comment.Doc{Content: []comment.Block{&comment.Paragraph{Text: text}}}, doccomment.HTML)
	return strings.ReplaceAll(strings.TrimSuffix(md, "\n"), "|", `\|`)
}

// plainText returns the text GitHub shows for text, which its heading anchor is derived from.
func plainText(text []comment.Text) string {
	var b strings.Builder
	for _, t := range text {
		switch t := t.(type) {
		case comment.Plain:
			b.WriteString(string(t))
		case comment.Italic:
			b.WriteString(string(t))
		case *comment.Link:
			b.WriteString(plainText(t.Text))
		case *comment.DocLink:
			b.WriteString(plainText(t.Text))
		}
	}
	return strings.TrimSpace(strings.ReplaceAll(b.String(), "\n", " "))
}
