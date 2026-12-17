package format

import (
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
)

type lineClass int

const (
	lineBlank   lineClass = iota // empty or whitespace-only
	lineComment                  // a // line, or any line of a /* */ block
	lineContent                  // declaration tokens, possibly with a trailing comment
)

type span struct {
	start int
	end   int
}

// lexical is what the lexer and the parse tree say about one line. Phases read it, since text alone cannot
// tell a comma in a literal from a separator, or an expression line from a property.
type lexical struct {
	commentAt int    // byte offset of the trailing comment, or noComment
	literals  []span // literal extents, in source order
	expr      bool   // the line holds a token of an invariant's expression
	member    member // the declaration that begins on the line
	// enumAt is the offset of an Enum type's "Enum" on the line, and extendsAt of a type's "extends". Neither
	// need stand on its declaration's first line.
	enumAt    int
	extendsAt int
	// endsHeader and endsImport mark the line on which the schema header or an import declaration ends.
	endsHeader bool
	endsImport bool
}

func newLexical() lexical {
	return lexical{commentAt: noComment, enumAt: noEnum, extendsAt: noExtends}
}

const (
	noEnum    = -1
	noExtends = -1
)

// memberKind names the declaration whose first token stands on a line.
type memberKind int

const (
	memberNone     memberKind = iota // no declaration begins on the line
	memberProperty                   // a type's or a relation's
	memberRelation
	memberAlias
	memberInvariant
	memberTypeHead
)

type member struct {
	kind memberKind
	// messageEnd is the offset just past an invariant's message literal, or 0.
	messageEnd int
}

const noComment = -1

type line struct {
	text  string
	class lineClass
	lex   lexical
}

// codeEnd returns the offset at which this line's code stops.
func (ln line) codeEnd() int {
	if ln.lex.commentAt >= 0 && ln.lex.commentAt <= len(ln.text) {
		return ln.lex.commentAt
	}
	return len(ln.text)
}

func (ln line) hasComment() bool { return ln.lex.commentAt >= 0 }

// mask returns the line's text with every literal and any trailing comment blanked out, byte for byte, so an
// offset found in it indexes the real text.
func (ln line) mask() string {
	if len(ln.lex.literals) == 0 && !ln.hasComment() {
		return ln.text
	}
	b := []byte(ln.text)
	blank := func(from, to int) {
		from = max(from, 0)
		to = min(to, len(b))
		for i := from; i < to; i++ {
			if b[i] != '\t' {
				b[i] = ' '
			}
		}
	}
	for _, lit := range ln.lex.literals {
		blank(lit.start, lit.end)
	}
	if ln.hasComment() {
		blank(ln.lex.commentAt, len(b))
	}
	return string(b)
}

// skipSpace returns the offset of the first byte at or after off that is not a space or a tab.
func (ln line) skipSpace(off int) int {
	off = max(off, 0)
	for off < len(ln.text) && (ln.text[off] == ' ' || ln.text[off] == '\t') {
		off++
	}
	return off
}

func (ln line) trimmedCode() string {
	m := ln.mask()
	return trimBlanks(m[:min(ln.codeEnd(), len(m))])
}

func (ln line) maskedSub(start, end int) string {
	m := ln.mask()
	start = max(start, 0)
	end = min(end, len(m))
	if start >= end {
		return ""
	}
	return m[start:end]
}

// recordLines parses text and records what the lexer and the parse tree say of each line, as phase 1 does
// while it emits.
func recordLines(text string) []line {
	file, tokens, _ := parse.LexAndParse(text, location.SourceID{})
	raw := strings.Split(text, "\n")
	starts := make([]int, len(raw))
	off := 0
	for i, r := range raw {
		starts[i] = off
		off += len(r) + 1
	}

	lexes := make([]lexical, len(raw))
	for i := range lexes {
		lexes[i] = newLexical()
	}
	ends := declarationEnds(file)
	ranges := invariantExpressionRanges(file)
	members := memberStarts(file)
	enums := enumStarts(file)
	parents := extendsKeywords(file, tokens)
	first := 0
	for _, tok := range tokens {
		if tok.Kind == kindWS {
			continue
		}
		for first+1 < len(starts) && starts[first+1] <= tok.Start {
			first++
		}
		if m, ok := members[tok.Start]; ok {
			lexes[first].member = m.on(starts, first)
		}
		if enums[tok.Start] {
			lexes[first].enumAt = tok.Start - starts[first]
		}
		if parents[tok.Start] {
			lexes[first].extendsAt = tok.Start - starts[first]
		}
		ends[tok.End].mark(&lexes[first])
		kind := chunkPlain
		switch tok.Kind {
		case kindSTRING, kindREGEXP:
			kind = chunkLiteral
		case kindSLComment, kindDocComment:
			kind = chunkComment
		}
		markToken(lexes, starts, raw, first, tok.Start, tok.End, kind, offsetInRanges(tok.Start, ranges))
	}

	ls := make([]line, len(raw))
	for i, r := range raw {
		ls[i] = line{text: r, class: classOf(r, lexes[i]), lex: lexes[i]}
	}
	return ls
}

// on returns m, whose offsets are a text's, for the line at index at of that text. An offset on another line
// is dropped, as phase 1 drops it.
func (m member) on(starts []int, at int) member {
	if m.messageEnd == 0 {
		return m
	}
	// The literal's last byte, its closing quote, decides the line the message ends on.
	i, found := slices.BinarySearch(starts, m.messageEnd-1)
	if !found {
		i--
	}
	if i != at {
		m.messageEnd = 0
	} else {
		m.messageEnd -= starts[at]
	}
	return m
}

// markToken records one token against every line it covers, from first, the line it starts on.
func markToken(lexes []lexical, starts []int, raw []string, first, start, end int, kind chunkKind, expr bool) {
	for i := first; i < len(raw) && starts[i] < end; i++ {
		lineStart := starts[i]
		lineEnd := lineStart + len(raw[i])
		from := max(start-lineStart, 0)
		to := min(end-lineStart, len(raw[i]))
		if to <= from {
			// An empty line a block comment runs through is part of the comment.
			if kind == chunkComment && raw[i] == "" && start < lineStart && end > lineEnd {
				lexes[i].commentAt = 0
			}
			continue
		}
		lexes[i].expr = lexes[i].expr || expr
		switch kind {
		case chunkLiteral:
			lexes[i].literals = append(lexes[i].literals, span{start: from, end: to})
		case chunkComment:
			if lexes[i].commentAt == noComment || from < lexes[i].commentAt {
				lexes[i].commentAt = from
			}
		case chunkPlain:
		}
	}
}

// memberStarts returns each declaration the tree holds, keyed by the source offset of its first token.
func memberStarts(file *parse.File) map[int]member {
	out := map[int]member{}
	add := func(span location.Span, m member) {
		out[span.Start.Offset] = m
	}
	for _, d := range file.DataTypes {
		add(d.Span, member{kind: memberAlias})
	}
	for _, t := range file.Types {
		add(t.Span, member{kind: memberTypeHead})
		for _, p := range t.Properties {
			add(p.Span, member{kind: memberProperty})
		}
		for _, r := range t.Relations {
			add(r.Span, member{kind: memberRelation})
			for _, p := range r.Properties {
				add(p.Span, member{kind: memberProperty})
			}
		}
		for _, inv := range t.Invariants {
			add(inv.Span, member{kind: memberInvariant, messageEnd: inv.MessageSpan.End.Offset})
		}
	}
	return out
}

// declarationEnd names the declarations whose last token ends at one source offset.
type declarationEnd struct{ header, imports bool }

func (d declarationEnd) mark(lex *lexical) {
	lex.endsHeader = lex.endsHeader || d.header
	lex.endsImport = lex.endsImport || d.imports
}

// declarationEnds returns the schema header and each import, keyed by the source offset just past its last
// token.
func declarationEnds(file *parse.File) map[int]declarationEnd {
	out := map[int]declarationEnd{}
	if end := file.Span.End.Offset; end > file.Span.Start.Offset {
		out[end] = declarationEnd{header: true}
	}
	for _, imp := range file.Imports {
		d := out[imp.Span.End.Offset]
		d.imports = true
		out[imp.Span.End.Offset] = d
	}
	return out
}

func enumStarts(file *parse.File) map[int]bool {
	out := map[int]bool{}
	add := func(c *parse.Constraint) {
		if c != nil && c.Kind == parse.ConstraintEnum {
			out[c.Span.Start.Offset] = true
		}
	}
	for _, d := range file.DataTypes {
		add(d.Constraint)
	}
	for _, t := range file.Types {
		for _, p := range t.Properties {
			add(p.Constraint)
		}
		for _, r := range t.Relations {
			for _, p := range r.Properties {
				add(p.Constraint)
			}
		}
	}
	return out
}

// docStart returns the offset of the doc comment the parser attached to the declaration at off: the block
// comment directly before it, past white space and line comments.
func docStart(tokens []parse.Token, off int) (int, bool) {
	i, _ := slices.BinarySearchFunc(tokens, off, func(t parse.Token, off int) int { return t.Start - off })
	for i--; i >= 0; i-- {
		switch tokens[i].Kind {
		case kindWS, kindSLComment:
			continue
		case kindDocComment:
			return tokens[i].Start, true
		}
		return 0, false
	}
	return 0, false
}

// trimBlanks removes the spaces and tabs around s. Any other white space, such as a no-break space, is text.
func trimBlanks(s string) string { return strings.Trim(s, " \t") }

func joinLines(ls []line) string {
	var b strings.Builder
	for i, ln := range ls {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(ln.text)
	}
	return b.String()
}

// blankLine builds its record with newLexical, since the zero lexical means a comment at offset 0.
func blankLine() line {
	return line{class: lineBlank, lex: newLexical()}
}

func contentLine(text string) line {
	return line{text: text, class: lineContent, lex: newLexical()}
}

func textsOf(ls []line) []string {
	out := make([]string, len(ls))
	for i, ln := range ls {
		out[i] = ln.text
	}
	return out
}
