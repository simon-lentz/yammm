package format

import (
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
)

// lineClass classifies a source line. The three text passes read this
// classification and never re-derive it from the text: a pass that decides
// on its own whether a line is a comment is how a doc-comment continuation
// line came to be padded as a property.
type lineClass int

const (
	lineBlank   lineClass = iota // empty or whitespace-only
	lineComment                  // a // line, or any line of a /* */ block
	lineContent                  // declaration tokens, possibly with a trailing comment
)

// span is a half-open byte range within one line's text.
type span struct {
	start int
	end   int
}

// lexical is what the lexer and the parse tree say about one line: where a
// trailing comment begins, where the string and regex literals are, whether
// the line holds a token of an invariant's expression, and which declaration
// begins on it. Phases read it instead of re-deriving it from the text, which
// is how a comma inside a literal came to be read as a value separator and an
// expression line as a property.
type lexical struct {
	commentAt int    // byte offset of the trailing comment, or noComment
	literals  []span // literal extents, in source order
	expr      bool   // the line holds a token of an invariant's expression
	member    member // the declaration that begins on the line
	// enumAt is the offset of the "Enum" of a property's, an edge property's
	// or a data type's Enum type on the line, or noEnum, and extendsAt that of
	// a type's "extends", or noExtends. Neither need stand on its
	// declaration's first line.
	enumAt    int
	extendsAt int
}

// newLexical is the record of a line that holds nothing yet.
func newLexical() lexical {
	return lexical{commentAt: noComment, enumAt: noEnum, extendsAt: noExtends}
}

// noEnum is enumAt's value on a line that holds no Enum type, and noExtends
// extendsAt's on a line that holds no extends clause's keyword.
const (
	noEnum    = -1
	noExtends = -1
)

// memberKind names the declaration whose first token stands on a line.
type memberKind int

const (
	memberNone      memberKind = iota // no declaration begins on the line
	memberProperty                    // a type's property or a relation's edge property
	memberRelation                    // an association or a composition
	memberAlias                       // a data type declaration
	memberInvariant                   // an invariant
	memberTypeHead                    // a type declaration's head
)

// member is the declaration that begins on a line, as the parse tree reads it,
// with the offset on that line that phase 3 lays out around. The offset is 0
// when the line does not hold it, which no declaration's first token leaves
// room for.
type member struct {
	kind memberKind
	// messageEnd is the offset just past an invariant's message literal.
	messageEnd int
}

// noComment is commentAt's value on a line with no trailing comment.
const noComment = -1

// line is one source line, its class, and the lexer's view of it.
type line struct {
	text  string
	class lineClass
	lex   lexical
}

// codeEnd returns the offset at which this line's code stops: the trailing
// comment's start, or the end of the text.
func (ln line) codeEnd() int {
	if ln.lex.commentAt >= 0 && ln.lex.commentAt <= len(ln.text) {
		return ln.lex.commentAt
	}
	return len(ln.text)
}

// hasComment reports whether the line carries a trailing comment.
func (ln line) hasComment() bool { return ln.lex.commentAt >= 0 }

// mask returns the line's text with every literal and any trailing comment
// blanked out, byte for byte. A scan over the mask sees code alone and every
// offset it finds still indexes the real text, which is what lets one lexical
// view serve rules that were each scanning for themselves.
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

// declaresWith reports whether the line's code is the declaration keyword kw
// followed immediately by a string literal. It is what tells `import "./x"`
// from a property legally named import: both start with the same word, and only
// the declaration takes a literal there.
func (ln line) declaresWith(kw string) bool {
	m := ln.mask()
	start := min(ln.skipSpace(0), ln.codeEnd())
	if !strings.HasPrefix(m[start:ln.codeEnd()], kw) {
		return false
	}
	after := start + len(kw)
	for _, lit := range ln.lex.literals {
		if lit.start >= after && trimBlanks(m[after:lit.start]) == "" {
			return true
		}
	}
	return false
}

// skipSpace returns the offset of the first byte at or after off that is not a
// space or a tab. Every offset a phase computes on a line indexes the line's
// text; one derived from the lengths of trimmed substrings drifts by whatever
// the trim removed.
func (ln line) skipSpace(off int) int {
	off = max(off, 0)
	for off < len(ln.text) && (ln.text[off] == ' ' || ln.text[off] == '\t') {
		off++
	}
	return off
}

// trimmedCode returns the line's code with surrounding whitespace removed, so a
// rule reading how a line ends is not answered by its comment.
func (ln line) trimmedCode() string {
	m := ln.mask()
	return trimBlanks(m[:min(ln.codeEnd(), len(m))])
}

// maskedSub returns the mask of ln[start:end], for a rule that scans one region
// of a line and then slices the real text at the offsets it found.
func (ln line) maskedSub(start, end int) string {
	m := ln.mask()
	start = max(start, 0)
	end = min(end, len(m))
	if start >= end {
		return ""
	}
	return m[start:end]
}

// recordLines splits text into lines and records what the lexer and the
// parse tree say of each. It parses, because text that phase 3 changed has no
// token stream to inherit, where phase 1 builds the same record during its
// emission. The tokens arrive in source order, so one forward cursor finds
// each token's first line.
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
	ranges := invariantExpressionRanges(file)
	members := memberStarts(file, tokens)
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

// on returns the record of m, whose offsets are a text's, for the line at
// index at of that text, whose lines start at starts. An offset on another
// line is not the line's: phase 1 records it only while it writes the
// declaration's first line.
func (m member) on(starts []int, at int) member {
	if m.messageEnd == 0 {
		return m
	}
	// The message ends after its closing quote, which is the literal's last byte.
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

// markToken records one token's extent against every line it covers, from
// first, the line it starts on, so a block comment spanning lines marks each
// of them. A token of an invariant's expression marks each line it writes text
// on as expression.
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

// memberStarts returns each declaration the tree holds, with the source's
// offsets, keyed by the source offset of its first token after its doc
// comment. A property's own annotations trail it, so none of them begins a
// declaration.
func memberStarts(file *parse.File, tokens []parse.Token) map[int]member {
	out := map[int]member{}
	add := func(span location.Span, m member) {
		if at, ok := firstCodeToken(tokens, span.Start.Offset); ok {
			out[at] = m
		}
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

// enumStarts returns the source offset of the "Enum" of each property's, edge
// property's and data type's Enum type.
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

// firstCodeToken returns the offset of the first token at or after off that
// is neither white space nor a comment: a declaration's span starts at its doc
// comment when it has one.
func firstCodeToken(tokens []parse.Token, off int) (int, bool) {
	i, _ := slices.BinarySearchFunc(tokens, off, func(t parse.Token, off int) int { return t.Start - off })
	for ; i < len(tokens); i++ {
		switch tokens[i].Kind {
		case kindWS, kindSLComment, kindDocComment:
			continue
		}
		return tokens[i].Start, true
	}
	return 0, false
}

// trimBlanks removes the spaces and tabs around s. They are the white space a
// line holds, as the lexer reads it; every other character, a no-break space
// among them, is text the formatter keeps.
func trimBlanks(s string) string { return strings.Trim(s, " \t") }

// joinLines is the inverse of the split over the text.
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

// blankLine is a blank line with an empty record. The zero lexical value means
// a comment at offset 0, so an inserted blank line must not be built bare.
func blankLine() line {
	return line{class: lineBlank, lex: newLexical()}
}

// contentLine wraps rewritten text a pass emits in place of declaration
// lines; a pass rewrites content only, so the class is fixed.
func contentLine(text string) line {
	return line{text: text, class: lineContent, lex: newLexical()}
}

// textsOf returns the lines' texts, for a pass that reads a construct's text.
func textsOf(ls []line) []string {
	out := make([]string, len(ls))
	for i, ln := range ls {
		out[i] = ln.text
	}
	return out
}
