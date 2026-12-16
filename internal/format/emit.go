package format

import (
	"strings"

	"github.com/simon-lentz/yammm/internal/parse"
)

type chunkKind int

const (
	chunkPlain   chunkKind = iota // separators, identifiers, punctuation
	chunkLiteral                  // a STRING or REGEXP token
	chunkComment                  // a SL_COMMENT or DOC_COMMENT token
)

// emitter builds phase 1's lines and the lexical record of each.
type emitter struct {
	src       string // the text the tokens written index
	lineStart bool
	inExpr    bool // what is written is a token of an invariant's expression
	cur       strings.Builder
	curLex    lexical
	done      []line
	// members, enums and parents are keyed by source offset: a declaration's first token, an Enum type's
	// "Enum" and an extends clause's "extends". begun is the member that begins on the current line.
	members map[int]member
	begun   member
	enums   map[int]bool
	parents map[int]bool
	ends    map[int]declarationEnd
}

func newEmitter(src string, members map[int]member, enums, parents map[int]bool, ends map[int]declarationEnd) *emitter {
	return &emitter{src: src, lineStart: true, curLex: newLexical(), members: members, enums: enums, parents: parents, ends: ends}
}

func (e *emitter) beginToken(tok *parse.Token) {
	if m, ok := e.members[tok.Start]; ok {
		e.begun = m
		e.curLex.member = member{kind: m.kind}
	}
	if e.enums[tok.Start] {
		e.curLex.enumAt = e.cur.Len()
	}
	if e.parents[tok.Start] {
		e.curLex.extendsAt = e.cur.Len()
	}
}

func (e *emitter) endToken(tok *parse.Token) {
	e.ends[tok.End].mark(&e.curLex)
	if e.begun.messageEnd != 0 && tok.End == e.begun.messageEnd && e.curLex.member.kind == memberInvariant {
		e.curLex.member.messageEnd = e.cur.Len()
	}
}

// write appends text, closing a line record at every newline it contains.
func (e *emitter) write(text string, kind chunkKind) {
	if text == "" {
		return
	}
	for {
		nl := strings.IndexByte(text, '\n')
		if nl < 0 {
			e.append(text, kind)
			break
		}
		e.append(text[:nl], kind)
		// A blank line inside a block comment is comment text, not a section break.
		if kind == chunkComment && e.curLex.commentAt == noComment {
			e.curLex.commentAt = e.cur.Len()
		}
		e.closeLine()
		text = text[nl+1:]
	}
}

func (e *emitter) append(text string, kind chunkKind) {
	if text == "" {
		return
	}
	start := e.cur.Len()
	e.cur.WriteString(text)
	e.curLex.expr = e.curLex.expr || e.inExpr
	switch kind {
	case chunkLiteral:
		e.curLex.literals = append(e.curLex.literals, span{start: start, end: start + len(text)})
	case chunkComment:
		// A doc comment's later lines start at column 0, and only a line's first run opens its comment.
		if e.curLex.commentAt == noComment {
			e.curLex.commentAt = start
		}
	case chunkPlain:
	}
	e.lineStart = updateLineStart(e.lineStart, text)
}

func (e *emitter) closeLine() {
	text := e.cur.String()
	e.done = append(e.done, line{text: text, class: classOf(text, e.curLex), lex: e.curLex})
	e.cur.Reset()
	e.curLex = newLexical()
	e.begun = member{}
	e.lineStart = true
}

func (e *emitter) lines() []line {
	e.closeLine()
	return e.done
}

// classOf decides a line's class from its record, since a value can look like a comment. A line is a comment
// when its comment starts at or before its first non-space byte.
func classOf(text string, lex lexical) lineClass {
	if lex.commentAt >= 0 && trimBlanks(text[:lex.commentAt]) == "" {
		return lineComment
	}
	if trimBlanks(text) == "" {
		return lineBlank
	}
	return lineContent
}
