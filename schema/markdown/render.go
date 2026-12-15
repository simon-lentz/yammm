package markdown

import (
	"bytes"
	"iter"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// multiplicity renders the DSL's canonical short multiplicity of a relation's forward direction.
func multiplicity(optional, many bool) string {
	switch {
	case optional && many:
		return "many"
	case many:
		return "one:many"
	case optional:
		return "_"
	default:
		return "one"
	}
}

// slug derives a heading's anchor as GitHub does: lowercased, every character outside \p{Word}, the hyphen
// and the space removed, and each space made a hyphen. Lowercasing maps U+0130 to "i" and a combining dot, as
// GitHub's full case mapping does.
func slug(heading string) string {
	var b strings.Builder
	b.Grow(len(heading))
	for _, r := range strings.ToLower(strings.ReplaceAll(heading, "\u0130", "i\u0307")) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r == '-' || isWordRune(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// isWordRune reports whether r is in GitHub's \p{Word}, the two join controls included.
func isWordRune(r rune) bool {
	return r == '\u200c' || r == '\u200d' || unicode.In(r, unicode.L, unicode.M, unicode.Nd, unicode.Nl, unicode.Pc, unicode.Other_Alphabetic)
}

// descriptionCell writes a doc comment as a table cell, which GitHub reads as inline Markdown on one line, labels
// looked up in refs and the "<" at each ordinal of forced escaped. A pipe after an even backslash run gains one
// backslash, so the row keeps its cells.
func descriptionCell(s string, refs map[string]int, forced []int) string {
	if strings.ContainsAny(s, "\n<`") {
		s, _ = foldLines(s, refs, false)
	}
	s = escapeOrdinals(s, forced)
	pipes := strings.Count(s, "|")
	if pipes == 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + pipes)
	run := 0
	for i := range len(s) {
		c := s[i]
		if c == '|' && run%2 == 0 {
			b.WriteByte('\\')
		}
		if c == '\\' {
			run++
		} else {
			run = 0
		}
		b.WriteByte(c)
	}
	return b.String()
}

// cellTags returns the ordinal of each "<" that descriptionCell writes itself in the cell of s, labels looked up
// in refs.
func cellTags(s string, refs map[string]int) []int {
	if !strings.ContainsAny(s, "\n<`") {
		return nil
	}
	_, own := foldLines(s, refs, true)
	return own
}

// escapeOrdinals returns s with the "<" at each ordinal of forced, ascending, escaped, save one s escapes.
func escapeOrdinals(s string, forced []int) string {
	if len(forced) == 0 {
		return s
	}
	out := make([]byte, 0, len(s)+2*len(forced))
	k, from := 0, 0
	for ordinal, at := range lessOffsets(s) {
		if k == len(forced) {
			break
		}
		if ordinal != forced[k] {
			continue
		}
		if k++; at < from {
			continue // the escape of the "<" before took this one too
		}
		out, from = append(out, s[from:at]...), at
		if !endsInOddBackslashRun(out) {
			text, n := escapeHTMLStart(out, s[at+1:min(at+2, len(s))])
			out, from = append(out, text...), at+n
		}
	}
	return string(append(out, s[from:]...))
}

// lessOffsets returns the offset of each "<" in s, by its ordinal.
func lessOffsets[S ~string | ~[]byte](s S) []int {
	var at []int
	for i := range len(s) {
		if s[i] == '<' {
			at = append(at, i)
		}
	}
	return at
}

// foldLines writes a doc comment as one cell line of inline Markdown, which reads as the comment does, labels
// looked up in refs, and with tags set the ordinal of each "<" it writes itself. The package doc's Doc Comments
// section states the rules.
func foldLines(s string, refs map[string]int, tags bool) (string, []int) {
	// A line break adds at most five bytes, a "<" five, a failed tail's "(" one, and with a pipe a backtick
	// its entity's four and a code span's <code> element its tags and its entities.
	grow := 5*strings.Count(s, "\n") + 5*strings.Count(s, "<") + strings.Count(s, "](")
	if strings.Contains(s, "|") {
		grow += 7*strings.Count(s, "`") + codeTagGrowth(s)
	}
	var labels *references
	if len(refs) > 0 {
		labels = &references{size: refs, limit: math.MaxInt}
	}
	f := lineFolder{src: s, out: make([]byte, 0, len(s)+grow), refs: labels, tags: tags}
	f.fold()
	codeTags := f.wroteCodeTag && f.wroteTextRun
	declarationsBefore := 0
	if f.openDeclaration && f.openDeclarationAt < f.lastOwnTag {
		declarationsBefore = f.lastOwnTag
	}
	if codeTags || declarationsBefore > 0 {
		f = lineFolder{src: s, out: f.out[:0], refs: labels, tags: tags, own: f.own[:0], codeTags: codeTags, declarationsBefore: declarationsBefore}
		f.fold()
	}
	own := f.own[:0]
	ordinal, from := 0, 0
	for _, at := range f.own {
		ordinal += bytes.Count(f.out[from:at], []byte("<"))
		own, from = append(own, ordinal), at
	}
	// The table trims only ASCII white space from a cell, so a no-break space at either end is the author's
	// text.
	return string(bytes.Trim(f.out, " \t")), own
}

type lineFolder struct {
	inlineScanner
	out []byte
	// reading, when set, records what the fold reads as raw HTML and as code spans.
	reading *inlineRead
	// refs is the definitions a link label is looked up in. With tags set, own records the offset in out of each
	// "<" the fold writes itself.
	refs *references
	tags bool
	own  []int
	// codeTags is set when the cell holds a <code> element and a run the fold reads as text: the element takes its
	// span's backticks out of the cell, so a run left there could close on a run the comment reads elsewhere.
	codeTags, wroteCodeTag, wroteTextRun bool
	// lastOwnTag is the offset in src of the last text written as an element of the fold's own, and
	// openDeclarationAt that of the first declaration with no ">" left unescaped. The fold escapes each such
	// declaration before declarationsBefore.
	lastOwnTag, openDeclarationAt, declarationsBefore int
	openDeclaration                                   bool
	// span holds the code span writeCodeTag writes, reused from span to span.
	span []byte
	// brackets holds the open "[" and "![", innermost last. linkFormed is set when a link formed after the last
	// "[": cmark-gfm then reads no "[" before it as a link's start.
	brackets   []bracket
	linkFormed bool
	// escapes holds, in a reading, each escape the fold writes while a bracket is open.
	escapes []foldEscape
	// autolinkEnd is the length of out after the last extended autolink: a backslash that ends one is the
	// link's, never an escape or a hard break.
	autolinkEnd int
	parens      parenRun
	// The title and end of the tail read after the destination that ends at lastDestTo.
	lastDestTo, lastTitleFrom, lastTitleTo, lastEnd int
}

func (f *lineFolder) fold() {
	s := f.src
	for i := 0; i < len(s); {
		switch c := s[i]; {
		case c == '\\' && i+1 < len(s) && isASCIIPunct(s[i+1]):
			f.out = append(f.out, c, s[i+1])
			i += 2
		case c == '`':
			n := runLength(s, i, '`')
			end := f.codeSpanEnd(i+n, n)
			if end >= 0 && f.reading != nil {
				f.reading.code = append(f.reading.code, [2]int{i, end})
			}
			switch {
			case end < 0 && f.codeTags:
				for range n {
					f.out = append(f.out, codeTagEntities['`']...)
				}
				i += n
			case end < 0:
				// A reference label matches on its raw text, so a run stays raw unless codeTags needs it out.
				f.writeSpan(s[i : i+n])
				f.wroteTextRun = true
				i += n
			case strings.Contains(s[i:end], "|"):
				f.lastOwnTag = i
				f.writeCodeTag(s[i+n : end-n])
				i = end
			default:
				f.writeSpan(s[i:end])
				i = end
			}
		case c == '<':
			end, autolink := f.htmlEnd(i)
			if end >= 0 && !autolink && f.reading != nil {
				f.reading.html = append(f.reading.html, i)
			}
			switch {
			case autolink:
				f.writeSpan(s[i:end])
				i = end
			case end >= 0, f.escapesOpenDeclaration(i):
				text, n := escapeHTMLStart(f.out, s[i+1:i+2])
				if f.reading != nil && len(f.brackets) > 0 {
					f.escapes = append(f.escapes, foldEscape{i, n, text})
				}
				f.out = append(f.out, text...)
				i += n
			default:
				f.out = append(f.out, c)
				i++
			}
		case c == '\n':
			i = f.lineBreak(i)
		case c == '[':
			f.out = append(f.out, c)
			f.openBracket(i, false)
			f.linkFormed = false
			i++
		case c == '!' && strings.HasPrefix(s[i+1:], "[") && !strings.HasPrefix(s[i+1:], "[^"):
			f.out = append(f.out, "!["...)
			f.openBracket(i+1, true)
			i += 2
		case c == ']' && len(f.brackets) > 0:
			i = f.closeBracket(i)
		case (c == 'w' || c == ':') && len(f.brackets) == 0:
			if n := extendedAutolinkLength(s, i); n > 0 {
				f.out = append(f.out, s[i:i+n]...)
				f.autolinkEnd = len(f.out)
				i += n
				break
			}
			f.out = append(f.out, c)
			i++
		default:
			f.out = append(f.out, c)
			i++
		}
	}
}

// escapesOpenDeclaration reports whether the fold escapes the "<" at src[i] of a declaration with no ">". The
// ">" of an element the fold writes after it would end it, unless a comment with no end comes before it.
func (f *lineFolder) escapesOpenDeclaration(i int) bool {
	if declarationNameLength(f.src[i+1:]) == 0 || f.absent[commentCloser] {
		return false
	}
	if i < f.declarationsBefore {
		return true
	}
	if !f.openDeclaration {
		f.openDeclaration, f.openDeclarationAt = true, i
	}
	return false
}

// bracket is an open "[" or "![": where its text starts in src and in out, and whether it opens an image.
type bracket struct {
	text, out int
	image     bool
}

// foldEscape is the escape text the fold wrote for the n bytes of src at at, the first a "<".
type foldEscape struct {
	at, n int
	text  string
}

// openBracket opens the link or image opener whose "[" is src[i]. The stack is made once, to hold every "["
// from the first.
func (f *lineFolder) openBracket(i int, image bool) {
	if f.brackets == nil {
		f.brackets = make([]bracket, 0, strings.Count(f.src[i:], "["))
	}
	f.brackets = append(f.brackets, bracket{text: i + 1, out: len(f.out), image: image})
}

// writtenLabel returns the text of b up to the "]" at src[i] as the fold writes it, which GitHub looks up: the
// cell's own text, or in a reading the source with the fold's escapes in it. A label too long to look up is "".
func (f *lineFolder) writtenLabel(b bracket, i int) string {
	if f.reading == nil {
		if len(f.out)-1-b.out > maxLabelLength {
			return ""
		}
		return string(f.out[b.out : len(f.out)-1])
	}
	if i-b.text > maxLabelLength {
		return ""
	}
	k, _ := slices.BinarySearchFunc(f.escapes, b.text, func(e foldEscape, at int) int { return e.at - at })
	if k == len(f.escapes) || f.escapes[k].at >= i {
		return f.src[b.text:i]
	}
	var label []byte
	from := b.text
	for ; k < len(f.escapes) && f.escapes[k].at < i; k++ {
		e := f.escapes[k]
		label = append(append(label, f.src[from:e.at]...), e.text...)
		from = e.at + e.n
	}
	return string(append(label, f.src[from:i]...))
}

// closeBracket reads the "]" at src[i] as cmark-gfm's handle_close_bracket does, a reference link's label taken
// as written, and returns where the text after it starts. Where cmark-gfm reads no inline tail after it, the
// fold escapes the "(".
func (f *lineFolder) closeBracket(i int) int {
	b := f.brackets[len(f.brackets)-1]
	f.brackets = f.brackets[:len(f.brackets)-1]
	f.out = append(f.out, ']')
	end := i + 1
	if !b.image && f.linkFormed {
		return end
	}
	paren := end < len(f.src) && f.src[end] == '('
	if paren {
		if t, ok := f.linkTailAt(end); ok {
			f.writeLinkTail(end, t)
			f.linkFormed = f.linkFormed || !b.image
			return t.end
		}
	}
	labelEnd, label := -1, ""
	if end < len(f.src) && f.src[end] == '[' {
		if labelEnd = linkLabelEnd(f.src, end); labelEnd >= 0 {
			label = string(trimCmarkSpace([]byte(f.src[end+1 : labelEnd-1])))
		}
	}
	// cmark-gfm skips a lookup of the text when a "[" opened inside it, which no definition's label holds anyway.
	if (labelEnd < 0 || label == "") && f.refs != nil {
		label = f.writtenLabel(b, i)
	}
	if f.refs.lookup(label) {
		if labelEnd >= 0 {
			f.writeSpan(f.src[end:labelEnd])
			end = labelEnd
		}
		f.linkFormed = f.linkFormed || !b.image
		return end
	}
	if paren {
		// The fold can join what cmark-gfm reads apart, so the cell would read a tail here that the doc
		// comment does not hold.
		f.out = append(f.out, '\\', '(')
		return end + 1
	}
	return end
}

// writeCodeTag writes the content of a code span as a <code> element, as CommonMark reads it: a line end is a
// space, and one space at each end goes. The content holds a pipe, so it is never all spaces.
func (f *lineFolder) writeCodeTag(content string) {
	f.wroteCodeTag = true
	start := len(f.out)
	f.writeSpan(content)
	f.span = append(f.span[:0], f.out[start:]...)
	f.out = f.out[:start]
	c := f.span
	if len(c) >= 2 && c[0] == ' ' && c[len(c)-1] == ' ' {
		c = c[1 : len(c)-1]
	}
	tag := len(f.out)
	f.out = append(f.out, "<code>"...)
	f.out = appendCodeTagText(f.out, c)
	f.out = append(f.out, "</code>"...)
	for k := tag; f.tags && k < len(f.out); k++ {
		if f.out[k] == '<' {
			f.own = append(f.own, k)
		}
	}
}

func (f *lineFolder) writeSpan(span string) {
	for {
		line, rest, more := strings.Cut(span, "\n")
		f.out = append(f.out, line...)
		if !more {
			return
		}
		f.out = append(f.out, ' ')
		span = strings.TrimLeft(rest, " \t")
	}
}

// lineBreak folds the line break at src[i] and returns where the next line's text starts. A <br> is
// punctuation where the break was white space, so a space beside it keeps an emphasis delimiter's flanking
// and a www link's start.
func (f *lineFolder) lineBreak(i int) int {
	next := i + 1
	for next < len(f.src) && (f.src[next] == ' ' || f.src[next] == '\t') {
		next++
	}
	switch {
	case !endsInOddBackslashRun(f.out) || len(f.out) == f.autolinkEnd:
		f.spaceAfterDelimiter()
	case next < len(f.src) && f.src[next] != '\n':
		// Markdown reads this backslash as the hard break itself.
		f.out = f.out[:len(f.out)-1]
	default:
		// A lone backslash would escape the "<" of the <br>.
		f.out = append(f.out, '\\')
	}
	if f.tags {
		f.own = append(f.own, len(f.out))
	}
	f.out = append(f.out, "<br>"...)
	f.lastOwnTag = i
	if next < len(f.src) && (isEmphasisDelimiter(f.src[next]) || strings.HasPrefix(f.src[next:], "www.")) {
		f.out = append(f.out, ' ')
	}
	return next
}

// spaceAfterDelimiter writes a space when the text written so far ends in an emphasis delimiter no backslash
// escapes.
func (f *lineFolder) spaceAfterDelimiter() {
	if n := len(f.out); n > 0 && isEmphasisDelimiter(f.out[n-1]) && !endsInOddBackslashRun(f.out[:n-1]) {
		f.out = append(f.out, ' ')
	}
}

func isEmphasisDelimiter(c byte) bool { return c == '*' || c == '_' || c == '~' }

// endsInOddBackslashRun reports whether b ends in a backslash that no backslash before it escapes.
func endsInOddBackslashRun(b []byte) bool {
	return (len(b)-len(bytes.TrimRight(b, `\`)))%2 == 1
}

// lfLineEndings makes every CR LF and every lone CR of s an LF. CommonMark ends a line at each, and the
// self-check's parser at LF alone.
func lfLineEndings(s string) string {
	if !strings.Contains(s, "\r") {
		return s
	}
	return lineEndings.Replace(s)
}

var lineEndings = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// codeCell renders s as code inside a table cell, byte for byte. A code span cannot carry a backtick, a
// backslash before a pipe or a line break exactly, so text holding one takes a <code> element.
func codeCell(s string) string {
	if s == "" {
		return ""
	}
	if !strings.ContainsAny(s, "`\r\n") && !strings.Contains(s, `\|`) {
		return "`" + strings.ReplaceAll(s, "|", `\|`) + "`"
	}
	return "<code>" + codeTagText(s) + "</code>"
}

// codeTagText makes text literal inside a raw HTML <code> element in a table cell, whose content Markdown
// parses.
func codeTagText(s string) string {
	s = lfLineEndings(s)
	return string(appendCodeTagText(make([]byte, 0, len(s)+codeTagGrowth(s)), s))
}

// appendCodeTagText appends s to dst as codeTagText writes it. Every character it rewrites is ASCII, so it
// reads s byte by byte.
func appendCodeTagText[T ~string | ~[]byte](dst []byte, s T) []byte {
	for i := range len(s) {
		c := s[i]
		if breaksLinkAt(s[:i], c) {
			dst = append(dst, linkBreak...)
		}
		if e := codeTagEntities[c]; e != "" {
			dst = append(dst, e...)
			continue
		}
		dst = append(dst, c)
	}
	return dst
}

// codeTagGrowth returns how many bytes appendCodeTagText can add to s at most.
func codeTagGrowth(s string) int {
	n := 0
	for i := range len(s) {
		n += max(len(codeTagEntities[s[i]])-1, 0)
		if c := s[i]; c == ':' || c == '@' || c == '.' {
			n += len(linkBreak)
		}
	}
	return n
}

var codeTagEntities = [256]string{
	'&':  "&amp;",
	'<':  "&lt;",
	'>':  "&gt;",
	'`':  "&#96;",
	'\\': "&#92;",
	'*':  "&#42;",
	'_':  "&#95;",
	'[':  "&#91;",
	']':  "&#93;",
	'~':  "&#126;",
	'!':  "&#33;",
	'|':  `\|`,
	'\n': "<br>",
}

// linkBreak is an empty element. Inside a word it ends the text GitHub's autolink extension scans, and a browser
// shows nothing for it; an empty comment would close a comment the author left open before it.
const linkBreak = "<span></span>"

// breaksLinkAt reports whether a linkBreak goes before c, the byte after before, where GitHub would read an
// autolink: a colon, an at sign, or a dot after "www" in any case.
func breaksLinkAt[T ~string | ~[]byte](before T, c byte) bool {
	switch c {
	case ':', '@':
		return true
	case '.':
		n := len(before)
		return n >= 3 && before[n-3]|0x20 == 'w' && before[n-2]|0x20 == 'w' && before[n-1]|0x20 == 'w'
	}
	return false
}

// dollarSpan writes a dollar outside code, where GitHub reads a pair as math and a backslash does not stop
// it. GitHub's documentation gives this span as the escape.
const dollarSpan = "<span>$</span>"

// escapeInline makes text such as a schema name render literally in a heading, a link or a table cell. An
// underscore between two letters or digits opens no emphasis in GFM and stays.
func escapeInline(s string) string {
	var b strings.Builder
	for i, r := range s {
		if r < utf8.RuneSelf && breaksLinkAt(s[:i], s[i]) {
			b.WriteString(linkBreak)
		}
		if r == '$' {
			b.WriteString(dollarSpan)
			continue
		}
		escape := strings.ContainsRune("\\`*[]<>&~|!#", r)
		if r == '_' {
			before, _ := utf8.DecodeLastRuneInString(s[:i])
			after, _ := utf8.DecodeRuneInString(s[i+1:])
			escape = i == 0 || i == len(s)-1 || !isAlnum(before) || !isAlnum(after)
		}
		if escape {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isAlnum(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// mermaidID sanitizes a display name into a Mermaid class id, which Mermaid lexes as \w+ and so as ASCII.
// "direction" becomes "direc_tion", since Mermaid reads a line ending in it and a direction keyword on the
// next as one statement.
func mermaidID(name string) string {
	id := strings.Map(func(r rune) rune {
		if r == '_' || isASCIIAlnum(r) {
			return r
		}
		return '_'
	}, name)
	return strings.ReplaceAll(id, "direction", "direc_tion")
}

func isASCIIAlnum(r rune) bool {
	return 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9'
}

// mermaidLabel writes a class label with every character an entity code but an ASCII letter or digit, a dot,
// and an underscore between two of them. Mermaid 11 reads a label as Markdown.
func mermaidLabel(s string) string {
	rs := []rune(s)
	var b strings.Builder
	for i, r := range rs {
		keep := isASCIIAlnum(r) || r == '.'
		if r == '_' {
			keep = i > 0 && i < len(rs)-1 && isASCIIAlnum(rs[i-1]) && isASCIIAlnum(rs[i+1])
		}
		if keep {
			b.WriteRune(r)
			continue
		}
		b.WriteString("#" + strconv.Itoa(int(r)) + ";")
	}
	return b.String()
}

// mermaidChars writes each character Mermaid reads as syntax in an edge label or a member line as an entity
// code, which Mermaid decodes when it renders.
func mermaidChars(s string) string {
	return mermaidTextEscaper.Replace(s)
}

var mermaidTextEscaper = strings.NewReplacer(
	`"`, "#quot;",
	"#", "#35;",
	":", "#58;",
	";", "#59;",
	"%", "#37;",
	"<", "#60;",
	">", "#62;",
	"&", "#38;",
)

// bulletMarker starts a list item whose content sits at column 4, a tab stop, so a doc comment there reads as
// at column 0, where closeAuthorText judges it.
const bulletMarker = "-   "

// bulletIndent is the continuation indent of a bulletMarker item.
const bulletIndent = len(bulletMarker)

// indentUnderBullet indents every line of s that is not empty by bulletIndent.
func indentUnderBullet(s string) string {
	prefix := strings.Repeat(" ", bulletIndent)
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if line != "" {
			lines[i] = prefix + line
		}
	}
	return strings.Join(lines, "\n")
}

// emitTypeSection writes one type's reference section straight to the document, so each doc comment's place
// in it is recorded.
func (g *generator) emitTypeSection(t schema.Type) {
	e := g.types[t.ID()]

	g.buf.WriteString("### " + e.displayMD + "\n")
	block := func() { g.buf.WriteString("\n") }
	if b := g.typeBadges(t); b != "" {
		block()
		g.buf.WriteString(b + "\n")
	}
	if doc := t.Documentation(); doc != "" {
		block()
		g.writeAuthorText(doc, false)
		g.buf.WriteString("\n")
	}
	if props := slices.Collect(t.AllProperties()); len(props) > 0 {
		block()
		g.writePropertyTable(t, props)
	}
	// Associations and compositions share one relation namespace, so one resolver marks inherited relations
	// of either kind.
	relFrom := inheritedFrom(g, t, func(st schema.Type) iter.Seq[schema.Relation] {
		return slices.Values(slices.Concat(slices.Collect(st.Associations()), slices.Collect(st.Compositions())))
	})
	for _, list := range []struct {
		label string
		rels  []schema.Relation
	}{
		{"**Associations**", slices.Collect(t.AllAssociations())},
		{"**Compositions**", slices.Collect(t.AllCompositions())},
	} {
		if len(list.rels) > 0 {
			block()
			g.writeRelationList(list.label, list.rels, relFrom)
		}
	}
	if invs := slices.Collect(t.AllInvariants()); len(invs) > 0 {
		block()
		g.writeInvariantList(t, invs)
	}
}

// inheritedOwners maps every member a type inherits, keyed by record, to the Markdown display name of the
// ancestor that declares it. own extracts a type's own members of the relevant kind.
func inheritedOwners[T comparable](g *generator, t schema.Type, own func(schema.Type) iter.Seq[T]) map[T]string {
	owners := make(map[T]string)
	for super := range t.SuperTypes() {
		se, ok := g.types[super]
		if !ok {
			continue
		}
		for m := range own(se.typ) {
			owners[m] = se.displayMD
		}
	}
	return owners
}

// inheritedFrom returns a function that gives " — from <Owner>" for a member the type inherits and "" for one
// it declares itself.
func inheritedFrom[T comparable](g *generator, t schema.Type, own func(schema.Type) iter.Seq[T]) func(T) string {
	owners := inheritedOwners(g, t, own)
	return func(m T) string {
		if owner, ok := owners[m]; ok {
			return " — from " + owner
		}
		return ""
	}
}

// typeBadges renders the abstract or part marker and the Extends links, or "" when the type has none.
func (g *generator) typeBadges(t schema.Type) string {
	var parts []string
	if t.IsAbstract() {
		parts = append(parts, "*Abstract type* — no direct instances.")
	}
	if t.IsPart() {
		parts = append(parts, "*Part type* — instances exist only as composed children.")
	}
	if inherits := slices.Collect(t.Inherits()); len(inherits) > 0 {
		links := make([]string, len(inherits))
		for i, ref := range inherits {
			links[i] = g.superLink(t, ref)
		}
		parts = append(parts, "Extends: "+strings.Join(links, ", ")+".")
	}
	return strings.Join(parts, " ")
}

// superLink links an extends reference to the parent type's section. When the document lacks the parent, it
// writes the reference's own spelling, escaped.
func (g *generator) superLink(t schema.Type, ref schema.TypeRef) string {
	if e, ok := g.resolveSuper(t, ref); ok {
		return g.link(e)
	}
	return escapeInline(ref.String())
}

// writePropertyTable writes the flattened property table over all, the type's full property set, own rows
// first.
func (g *generator) writePropertyTable(t schema.Type, all []schema.Property) {
	ownProps := slices.Collect(t.Properties())
	own := make(map[schema.Property]bool, len(ownProps))
	for _, p := range ownProps {
		own[p] = true
	}
	// A row whose annotations were merged across ancestors is a copy absent from every own slice, so the
	// lookup goes through Origin().
	ownerOf := inheritedOwners(g, t, schema.Type.Properties)

	tw := g.newTable(0, "Property", "Type", "Modifiers", "Description")
	for _, p := range all {
		var mods []string
		switch {
		case p.IsPrimaryKey():
			mods = append(mods, "primary")
		case p.IsRequired():
			mods = append(mods, "required")
		}
		if !own[p.Origin()] {
			mods = append(mods, "from "+ownerOf[p.Origin()])
		}
		writePropertyRow(tw, p, strings.Join(mods, ", "))
	}
}

func (g *generator) writeEdgePropertyTable(props []schema.Property) {
	tw := g.newTable(bulletIndent, "Property", "Type", "Modifiers", "Description")
	for _, p := range props {
		mods := ""
		if p.IsRequired() {
			mods = "required"
		}
		writePropertyRow(tw, p, mods)
	}
}

// writePropertyRow writes one property-table row. mods is Markdown already, its owner names escaped by
// escapeInline.
func writePropertyRow(tw *tableWriter, p schema.Property, mods string) {
	tw.row(codeCellOf(p.Name()), codeCellOf(p.Constraint().String()), tableCell{md: mods}, tw.g.descriptionCellOf(p.Documentation()))
}

// writeRelationList writes a labelled bullet list of relations in DSL notation, with each relation's
// documentation and edge-property table under its bullet.
func (g *generator) writeRelationList(label string, rels []schema.Relation, origin func(schema.Relation) string) {
	g.buf.WriteString(label + "\n")
	for _, rel := range rels {
		g.buf.WriteString("\n")
		arrow := "-->"
		if rel.IsComposition() {
			arrow = "*->"
		}
		mult := multiplicity(rel.IsOptional(), rel.IsMany())
		g.buf.WriteString(bulletMarker + "`" + arrow + " " + rel.Name() + " (" + mult + ")` " + g.relationTarget(rel) + origin(rel) + "\n")
		if doc := rel.Documentation(); doc != "" {
			g.buf.WriteString("\n")
			g.writeAuthorText(doc, true)
			g.buf.WriteString("\n")
		}
		if props := slices.Collect(rel.Properties()); len(props) > 0 {
			g.buf.WriteString("\n")
			g.writeEdgePropertyTable(props)
		}
	}
}

// relationTarget links the relation's target type. When the document lacks the target, it writes the
// reference's own spelling, escaped.
func (g *generator) relationTarget(rel schema.Relation) string {
	if e, ok := g.types[rel.TargetID()]; ok {
		return g.link(e)
	}
	return escapeInline(rel.Target().String())
}

func (g *generator) writeInvariantList(t schema.Type, invs []schema.Invariant) {
	from := inheritedFrom(g, t, schema.Type.Invariants)
	g.buf.WriteString("**Invariants**\n")
	for _, inv := range invs {
		g.buf.WriteString("\n" + bulletMarker + escapeInline(parse.Quote(inv.Name())) + from(inv) + "\n")
		if doc := inv.Documentation(); doc != "" {
			g.buf.WriteString("\n")
			g.writeAuthorText(doc, true)
			g.buf.WriteString("\n")
		}
		var fence bytes.Buffer
		writeFence(&fence, "yammm", g.invariantSource(inv))
		g.buf.WriteString("\n" + indentUnderBullet(fence.String()))
	}
}

// invariantSource returns the invariant's declaration text: its span starts at the "!" and leaves out the doc
// comment.
func (g *generator) invariantSource(inv schema.Invariant) string {
	span := inv.Span()
	content := g.sourceContent(span.Source)
	text := string(content[span.Start.Offset:span.End.Offset])
	return dedent(lfLineEndings(text), lineIndent(content, span.Start.Offset))
}

// lineIndent returns the source line holding pos up to pos, with every character but a tab written as a
// space, whatever precedes the declaration on its line.
func lineIndent(content []byte, pos int) string {
	begin := bytes.LastIndexAny(content[:pos], "\r\n") + 1
	return strings.Map(func(r rune) rune {
		if r == '\t' {
			return r
		}
		return ' '
	}, string(content[begin:pos]))
}

// sourceContent reads a source's content from the schema once, since each read copies the whole source.
func (g *generator) sourceContent(id location.SourceID) []byte {
	if content, ok := g.contents[id]; ok {
		return content
	}
	content, _ := g.sources.ContentBySource(id)
	g.contents[id] = content
	return content
}

// dedent removes from each continuation line the part of indent, the declaration line's own indentation, that
// the line starts with.
func dedent(s, indent string) string {
	if indent == "" {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, line := range lines[1:] {
		lead := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		lines[i+1] = line[len(commonPrefix(indent, lead)):]
	}
	return strings.Join(lines, "\n")
}

func commonPrefix(a, b string) string {
	n := min(len(a), len(b))
	for i := range n {
		if a[i] != b[i] {
			return a[:i]
		}
	}
	return a[:n]
}

// writeFence writes a fenced code block whose fence is longer than any backtick run in body.
func writeFence(b *bytes.Buffer, lang, body string) {
	fenceLen := 3
	run := 0
	for _, r := range body {
		if r == '`' {
			run++
			if run >= fenceLen {
				fenceLen = run + 1
			}
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", fenceLen)
	b.WriteString(fence)
	b.WriteString(lang)
	b.WriteByte('\n')
	b.WriteString(body)
	if !strings.HasSuffix(body, "\n") {
		b.WriteByte('\n')
	}
	b.WriteString(fence)
	b.WriteByte('\n')
}
