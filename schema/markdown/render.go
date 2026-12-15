package markdown

import (
	"bytes"
	"iter"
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

// lfLineEndings makes every CR LF and every lone CR of s an LF, each of which CommonMark reads as a line end.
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
		if breaksLinkAt(s, i) {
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
	'$':  "&#36;",
	'!':  "&#33;",
	'|':  `\|`,
	'\n': "<br>",
}

// linkBreak is an empty element. Inside a word it ends the text GitHub's autolink extension scans, and a browser
// shows nothing for it; an empty comment would close a comment the author left open before it.
const linkBreak = "<span></span>"

// breaksLinkAt reports whether a linkBreak goes before s[i], where GitHub would read an autolink: an at sign,
// the colon of "://", or a dot after "www" in any case.
func breaksLinkAt[T ~string | ~[]byte](s T, i int) bool {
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

// dollarSpan writes a dollar outside code, where GitHub reads a pair as math and a backslash does not stop
// it. GitHub's documentation gives this span as the escape.
const dollarSpan = "<span>$</span>"

// escapeInline makes text such as a schema name render literally in a heading, a link or a table cell. An
// underscore between two letters or digits opens no emphasis in GFM and stays.
func escapeInline(s string) string {
	var b strings.Builder
	for i, r := range s {
		if r < utf8.RuneSelf && breaksLinkAt(s, i) {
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

// bulletMarker starts a list item whose content sits at column 4, a tab stop, so a code block's tab under it
// reads as the item's own indentation.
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
	g.writeDocBlock(g.declaredIn[t.ID()], t.Documentation(), 4, false)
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
		g.writePropertyRow(tw, p, strings.Join(mods, ", "))
	}
}

func (g *generator) writeEdgePropertyTable(props []schema.Property) {
	tw := g.newTable(bulletIndent, "Property", "Type", "Modifiers", "Description")
	for _, p := range props {
		mods := ""
		if p.IsRequired() {
			mods = "required"
		}
		g.writePropertyRow(tw, p, mods)
	}
}

// writePropertyRow writes one property-table row. mods is Markdown already, its owner names escaped by
// escapeInline.
func (g *generator) writePropertyRow(tw *tableWriter, p schema.Property, mods string) {
	doc := g.docCell(g.declaring(p.Origin().Span()), p.Documentation())
	tw.row(codeCell(p.Name()), codeCell(p.Constraint().String()), mods, doc)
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
		g.writeDocBlock(g.declaring(rel.Span()), rel.Documentation(), 4, true)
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
		g.writeDocBlock(g.declaring(inv.Span()), inv.Documentation(), 4, true)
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
