package markdown

import (
	"go/doc/comment"
	"strings"
	"unicode/utf8"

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
	md := markdownOf(g.printer(sch, level), d)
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
				for k, text := range itemTexts(item) {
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
	md := markdownOf(p, &comment.Doc{Content: []comment.Block{&comment.Paragraph{Text: text}}})
	return strings.ReplaceAll(strings.TrimSuffix(md, "\n"), "|", `\|`)
}

// markdownOf prints d with p, and escapes what GitHub reads as syntax and the printer leaves: math,
// strikethrough, a character reference, a block quote, a heading's closing "#" and an autolink.
func markdownOf(p *comment.Printer, d *comment.Doc) string {
	marked := &comment.Doc{Links: d.Links}
	for _, b := range d.Content {
		switch b := b.(type) {
		case *comment.Paragraph:
			b = &comment.Paragraph{Text: markText(b.Text, false, false)}
			marked.Content = append(marked.Content, b)
		case *comment.Heading:
			marked.Content = append(marked.Content, &comment.Heading{Text: markText(b.Text, true, false)})
		case *comment.List:
			l := *b
			l.Items = make([]*comment.ListItem, len(b.Items))
			for i, item := range b.Items {
				l.Items[i] = &comment.ListItem{Number: item.Number}
				for _, text := range itemTexts(item) {
					l.Items[i].Content = append(l.Items[i].Content, &comment.Paragraph{Text: markText(text, false, false)})
				}
			}
			marked.Content = append(marked.Content, &l)
		default:
			marked.Content = append(marked.Content, b)
		}
	}
	return unmark.Replace(string(p.Markdown(marked)))
}

// itemTexts returns the text of each paragraph of item, which is all a list item holds.
func itemTexts(item *comment.ListItem) [][]comment.Text {
	var texts [][]comment.Text
	for _, blk := range item.Content {
		if para, ok := blk.(*comment.Paragraph); ok {
			texts = append(texts, para.Text)
		}
	}
	return texts
}

// markText returns a copy of text with marks. GitHub reads no autolink inside a link, so a link's own text
// takes no link break.
func markText(text []comment.Text, heading, inLink bool) []comment.Text {
	out := make([]comment.Text, len(text))
	for i, t := range text {
		switch t := t.(type) {
		case comment.Plain:
			out[i] = comment.Plain(markPlain(string(t), heading, inLink))
		case comment.Italic:
			out[i] = comment.Italic(markPlain(string(t), heading, inLink))
		case *comment.Link:
			out[i] = &comment.Link{Auto: t.Auto, URL: linkDestination.Replace(t.URL), Text: markText(t.Text, heading, true)}
		case *comment.DocLink:
			l := *t
			l.Text = markText(t.Text, heading, inLink)
			out[i] = &l
		default:
			out[i] = t
		}
	}
	return out
}

// markRune and a digit stand for a character the printer would leave or escape otherwise. unmark writes each
// mark's Markdown.
const markRune = '\uE000'

// markPlain writes s with a mark for each character GitHub reads as syntax that the printer leaves, each "#"
// of a heading, and a link break before each autolink outside a link.
func markPlain(s string, heading, inLink bool) string {
	var b strings.Builder
	for i, r := range s {
		if !inLink && r < utf8.RuneSelf && breaksLinkAt(s, i) {
			b.WriteString(string(markRune) + "5")
		}
		digit := ""
		switch r {
		case markRune:
			digit = "0"
		case '$':
			digit = "1"
		case '~':
			digit = "2"
		case '&':
			digit = "3"
		case '>':
			digit = "4"
		case '#':
			if heading {
				digit = "6"
			}
		}
		if digit == "" {
			b.WriteRune(r)
			continue
		}
		b.WriteString(string(markRune) + digit)
	}
	return b.String()
}

var (
	unmark = strings.NewReplacer(
		string(markRune)+"0", string(markRune),
		string(markRune)+"1", dollarSpan,
		string(markRune)+"2", `\~`,
		string(markRune)+"3", `\&`,
		string(markRune)+"4", `\>`,
		string(markRune)+"5", linkBreak,
		string(markRune)+"6", `\#`,
	)
	// linkDestination escapes what would end a link's destination early, or start an escape or a character
	// reference in it.
	linkDestination = strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`, "&", `\&`)
)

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
