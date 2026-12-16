package format

import (
	"errors"
	"fmt"
	"strings"

	"github.com/simon-lentz/yammm/internal/parse"
)

// ErrNotPreserved reports that formatting would have changed the source's tokens or comments. It is a defect
// in the formatter, never in the input.
var ErrNotPreserved = errors.New("format: output does not preserve the source")

// preservesTokens is the formatter's postcondition: out carries the tokens and comment texts of src, whose
// tokens are in, whitespace and a trailing comma before "]" or "{" set aside.
func preservesTokens(src string, in []parse.Token, out string) error {
	a := significant(in)
	b := significant(parse.Lex(out))
	n := min(len(a), len(b))
	for i := range n {
		if !sameToken(src, a[i], out, b[i]) {
			return fmt.Errorf("token %d: source %s %q, output %s %q", i, a[i].Kind, a[i].Value, b[i].Kind, b[i].Value)
		}
	}
	if len(a) != len(b) {
		return fmt.Errorf("source has %d significant tokens, output %d", len(a), len(b))
	}
	return nil
}

func significant(toks []parse.Token) []parse.Token {
	out := make([]parse.Token, 0, len(toks))
	for i, tok := range toks {
		if tok.Kind == kindWS {
			continue
		}
		if tok.Kind == kindCOMMA && closesList(toks[i+1:]) {
			continue
		}
		out = append(out, tok)
	}
	return out
}

// closesList reports whether the next token that is not trivia closes a list.
func closesList(rest []parse.Token) bool {
	for _, tok := range rest {
		switch tok.Kind {
		case kindWS, kindSLComment, kindDocComment:
			continue
		case kindRBRACK, kindLBRACE:
			return true
		default:
			return false
		}
	}
	return false
}

// sameToken reports whether a, a token of src, and b, a token of out, are the same token.
func sameToken(src string, a parse.Token, out string, b parse.Token) bool {
	if a.Kind != b.Kind {
		return false
	}
	switch a.Kind {
	case kindSLComment:
		return strings.TrimRight(a.Value, " \t") == strings.TrimRight(b.Value, " \t")
	case kindDocComment:
		return commentLines(a.Value) == commentLines(b.Value) && docText(src, a) == docText(out, b)
	default:
		return a.Value == b.Value
	}
}

// docText returns the documentation of doc, a doc comment token of text.
func docText(text string, doc parse.Token) string {
	return parse.DocText(text, doc.Start+len("/*"), doc.End-len("*/"))
}

// commentLines returns a comment's lines without the blanks around each. It holds what [docText] does not:
// the lines before and after the text.
func commentLines(text string) string {
	ls := strings.Split(text, "\n")
	for i, l := range ls {
		ls[i] = trimBlanks(l)
	}
	return strings.Join(ls, "\n")
}
