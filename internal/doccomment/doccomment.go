// Package doccomment reads a doc comment, a Go doc comment, and writes it as Markdown that holds no syntax
// beyond the printer's. go/doc/comment's Printer leaves text a reader can take as syntax, so [Markdown] also
// escapes math, strikethrough, a character reference, a block quote, a heading's "#", the "!" that would make
// a link an image, and an autolink.
package doccomment

import (
	"go/doc/comment"
	"strings"
	"unicode/utf8"
)

// Escapes is how [Markdown] writes a "$" outside code and a link break, which GitHub reads through a
// backslash.
type Escapes int

const (
	// HTML writes a "$" as [DollarSpan] and a link break as [LinkBreak], which GitHub needs.
	HTML Escapes = iota
	// Backslash writes a backslash before the "$" and before the character a link break precedes, for a
	// reader that drops raw HTML, such as an editor's hover.
	Backslash
)

const (
	// DollarSpan writes a dollar outside code, where GitHub reads a pair as math and a backslash does not stop
	// it. GitHub's documentation gives this span as the escape.
	DollarSpan = "<span>$</span>"
	// LinkBreak is an empty element. Inside a word it ends the text GitHub's autolink extension scans, and a
	// browser shows nothing for it; an empty comment would close a comment the author left open before it.
	LinkBreak = "<span></span>"
)

// BreaksLinkAt reports whether a link break goes before s[i], where GitHub would read an autolink: an at sign,
// the colon of "://", or a dot after "www" in any case.
func BreaksLinkAt[T ~string | ~[]byte](s T, i int) bool {
	switch s[i] {
	case '@':
		return true
	case ':':
		return i+2 < len(s) && s[i+1] == '/' && s[i+2] == '/'
	case '.':
		return i >= 3 && s[i-3]|0x20 == 'w' && s[i-2]|0x20 == 'w' && s[i-1]|0x20 == 'w'
	}
	return false
}

// Parse reads text as a Go doc comment whose doc links are those resolves accepts. Go also reads a package
// name and an import path in brackets as a doc link; each link resolves rejects is its text in brackets. A nil
// resolves accepts none.
func Parse(text string, resolves func(*comment.DocLink) bool) *comment.Doc {
	p := comment.Parser{
		LookupPackage: func(name string) (string, bool) { return name, true },
		LookupSym:     func(string, string) bool { return true },
	}
	d := p.Parse(text)
	for _, b := range d.Content {
		switch b := b.(type) {
		case *comment.Paragraph:
			b.Text = unlink(b.Text, resolves)
		case *comment.List:
			for _, item := range b.Items {
				for _, blk := range item.Content {
					if para, ok := blk.(*comment.Paragraph); ok {
						para.Text = unlink(para.Text, resolves)
					}
				}
			}
		}
	}
	return d
}

// unlink returns text with each doc link resolves rejects written as its text in brackets, joined to the plain
// text around it.
func unlink(text []comment.Text, resolves func(*comment.DocLink) bool) []comment.Text {
	var out []comment.Text
	add := func(t comment.Text) {
		if p, ok := t.(comment.Plain); ok && len(out) > 0 {
			if last, ok := out[len(out)-1].(comment.Plain); ok {
				out[len(out)-1] = last + p
				return
			}
		}
		out = append(out, t)
	}
	for _, t := range text {
		l, ok := t.(*comment.DocLink)
		if !ok || resolves != nil && resolves(l) {
			add(t)
			continue
		}
		add(comment.Plain("["))
		for _, lt := range l.Text {
			add(lt)
		}
		add(comment.Plain("]"))
	}
	return out
}

// Markdown prints d with p, and escapes what the printer leaves, each "$" and link break as e writes them.
func Markdown(p *comment.Printer, d *comment.Doc, e Escapes) string {
	marked := &comment.Doc{Links: d.Links}
	for _, b := range d.Content {
		switch b := b.(type) {
		case *comment.Paragraph:
			marked.Content = append(marked.Content, &comment.Paragraph{Text: markText(b.Text, false, false)})
		case *comment.Heading:
			marked.Content = append(marked.Content, &comment.Heading{Text: markText(b.Text, true, false)})
		case *comment.List:
			l := *b
			l.Items = make([]*comment.ListItem, len(b.Items))
			for i, item := range b.Items {
				l.Items[i] = &comment.ListItem{Number: item.Number}
				for _, text := range ItemTexts(item) {
					l.Items[i].Content = append(l.Items[i].Content, &comment.Paragraph{Text: markText(text, false, false)})
				}
			}
			marked.Content = append(marked.Content, &l)
		default:
			marked.Content = append(marked.Content, b)
		}
	}
	return unmark[e].Replace(string(p.Markdown(marked)))
}

// ItemTexts returns the text of each paragraph of item, which is all a list item holds.
func ItemTexts(item *comment.ListItem) [][]comment.Text {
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
			s := markPlain(string(t), heading, inLink)
			if i+1 < len(text) && isLink(text[i+1]) && strings.HasSuffix(s, "!") {
				s = s[:len(s)-1] + string(markRune) + "7"
			}
			out[i] = comment.Plain(s)
		case comment.Italic:
			out[i] = comment.Italic(markPlain(string(t), heading, inLink))
		case *comment.Link:
			out[i] = &comment.Link{Auto: t.Auto, URL: "<" + linkDestination.Replace(t.URL) + ">", Text: markText(t.Text, heading, true)}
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

// isLink reports whether the printer can write t as a link, which a "!" before it would make an image.
func isLink(t comment.Text) bool {
	switch t.(type) {
	case *comment.Link, *comment.DocLink:
		return true
	}
	return false
}

// markRune and a digit stand for a character the printer would leave or escape otherwise. unmark writes each
// mark's Markdown.
const markRune = ''

// markPlain writes s with a mark for each character GitHub reads as syntax that the printer leaves, each "#"
// of a heading, and a link break before each autolink outside a link.
func markPlain(s string, heading, inLink bool) string {
	var b strings.Builder
	for i, r := range s {
		if !inLink && r < utf8.RuneSelf && BreaksLinkAt(s, i) {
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
	unmark = [...]*strings.Replacer{
		HTML:      unmarker(DollarSpan, LinkBreak),
		Backslash: unmarker(`\$`, `\`),
	}
	// linkDestination escapes what would end a link's destination in angle brackets early, or start an escape, a
	// character reference or a mark in it.
	linkDestination = strings.NewReplacer(`\`, `\\`, "<", `\<`, ">", `\>`, "&", `\&`, string(markRune), string(markRune)+"0")
)

// unmarker returns the replacer that writes each mark, a "$" as dollar and a link break as linkBreak.
func unmarker(dollar, linkBreak string) *strings.Replacer {
	return strings.NewReplacer(
		string(markRune)+"0", string(markRune),
		string(markRune)+"1", dollar,
		string(markRune)+"2", `\~`,
		string(markRune)+"3", `\&`,
		string(markRune)+"4", `\>`,
		string(markRune)+"5", linkBreak,
		string(markRune)+"6", `\#`,
		string(markRune)+"7", `\!`,
	)
}
