package completion

import (
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/internal/annotation"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/internal/typekind"
)

// Context is where the cursor stands, for completion.
type Context int

const (
	None           Context = iota // in a comment or literal, or where nothing can be offered
	TopLevel                      // at a declaration's start, outside every body
	TypeBody                      // inside a type body
	EdgeBody                      // inside an association's edge-property block
	Extends                       // at a name of an extends clause
	PropertyType                  // at a property's type
	RelationTarget                // at a relation's target, after its arrow, name and multiplicity
	ImportPath                    // after the import keyword, before the path
	AnnotationName                // after @ or @@
	AnnotationArgs                // inside an annotation's argument list
)

// Site is what DetectContext recovers about the context. An annotation context sets the annotation head, and
// an Extends or RelationTarget context the relation's kind and the declaring type's name and kind, each zero
// where the text does not state it.
type Site struct {
	placement annotation.Placement
	name      string

	relation      typekind.Relation
	declaring     string
	declaringKind typekind.Kind
}

// scope is one open brace: a type's body, an association's edge block, or a brace nothing owns.
type scope struct {
	body     Context // TypeBody, EdgeBody or None
	typeName string
	typeKind typekind.Kind
}

// DetectContext returns the context of the cursor at byte offset in text and the [Site] it read. It reads the
// tokens the parser reads, so a brace, keyword or "@" in a comment or literal counts for nothing.
func DetectContext(text string, offset int) (Context, Site) {
	offset = min(max(offset, 0), len(text))
	toks := parse.Lex(text)
	if inCommentOrLiteral(toks, text, offset) {
		return None, Site{}
	}

	var stack []scope
	var stmt []parse.Token
	var typing *parse.Token
	nesting := 0       // parentheses and brackets
	lineEnded := false // a body's member ended at a line break, unless a "{" follows and opens its block
	for i := range toks {
		t := &toks[i]
		if t.Start >= offset {
			break
		}
		if isWord(t.Kind) && t.End >= offset {
			typing = t
			break
		}
		switch t.Kind {
		case "WS":
			if len(stack) > 0 && nesting == 0 && strings.Contains(t.Value, "\n") {
				lineEnded = true
			}
		case "DOC_COMMENT", "SL_COMMENT":
		case "LBRACE":
			stack = append(stack, opened(stack, stmt))
			stmt, nesting, lineEnded = nil, 0, false
		case "RBRACE":
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			stmt, nesting, lineEnded = nil, 0, false
		default:
			if lineEnded {
				stmt = nil
			}
			lineEnded = false
			switch t.Kind {
			case "LPAR", "LBRACK":
				nesting++
			case "RPAR", "RBRACK":
				nesting = max(nesting-1, 0)
			}
			if len(stack) == 0 && startsDeclaration(stmt, t) {
				stmt = nil
			}
			stmt = append(stmt, *t)
		}
	}

	if lineEnded {
		stmt = nil
	}
	if len(stack) == 0 {
		return topLevel(stmt)
	}
	top := stack[len(stack)-1]
	if top.body == None {
		return None, Site{}
	}
	return member(top, stmt, typing, offset)
}

// inCommentOrLiteral reports whether offset is inside a comment, a string or a regex, closed or not. A string
// that does not close on its line lexes as a lone quote, and a block comment that never closes as "/" and "*".
func inCommentOrLiteral(toks []parse.Token, text string, offset int) bool {
	lineStart := strings.LastIndexByte(text[:offset], '\n') + 1
	for _, t := range toks {
		if t.Start >= offset {
			return false
		}
		switch t.Kind {
		case "DOC_COMMENT", "STRING", "REGEXP":
			if offset < t.End {
				return true
			}
		case "SL_COMMENT":
			if offset <= t.End {
				return true
			}
		case "ANY_OTHER":
			if t.Start >= lineStart && (t.Value == "\"" || t.Value == "'") {
				return true
			}
		}
		if strings.HasPrefix(text[t.Start:], "/*") && t.Kind != "DOC_COMMENT" {
			return true
		}
	}
	return false
}

func isWord(kind string) bool {
	return kind == "LC_WORD" || kind == "UC_WORD"
}

// startsDeclaration reports whether t begins a top-level declaration after stmt.
func startsDeclaration(stmt []parse.Token, t *parse.Token) bool {
	if t.Kind != "LC_WORD" {
		return false
	}
	switch t.Value {
	case "schema", "import", "abstract", "part":
		return true
	case "type":
		return len(stmt) != 1 || (stmt[0].Value != "abstract" && stmt[0].Value != "part")
	}
	return false
}

// opened returns the scope a "{" after stmt opens: a type's body after its header, an edge block after an
// association in a type body, and otherwise a brace nothing owns.
func opened(stack []scope, stmt []parse.Token) scope {
	if len(stack) == 0 {
		if h, ok := typeHeader(stmt); ok && !h.datatype {
			return scope{body: TypeBody, typeName: h.name, typeKind: h.kind}
		}
		return scope{body: None}
	}
	top := stack[len(stack)-1]
	if top.body == TypeBody && len(stmt) > 0 && stmt[0].Kind == "ASSOC" {
		return scope{body: EdgeBody, typeName: top.typeName, typeKind: top.typeKind}
	}
	return scope{body: None}
}

// header is a type declaration's header as far as it is written.
type header struct {
	name     string
	kind     typekind.Kind
	datatype bool
	extends  int // the index in the statement of "extends", or -1
}

func typeHeader(stmt []parse.Token) (header, bool) {
	at := slices.IndexFunc(stmt, func(t parse.Token) bool { return t.Kind == "LC_WORD" && t.Value == "type" })
	if at < 0 || at > 1 {
		return header{}, false
	}
	h := header{extends: -1}
	modifier := ""
	if at == 1 {
		modifier = stmt[0].Value
	}
	h.kind = typekind.Of(modifier == "abstract", modifier == "part")
	if at+1 < len(stmt) && stmt[at+1].Kind == "UC_WORD" {
		h.name = stmt[at+1].Value
	}
	for i := at + 1; i < len(stmt); i++ {
		switch {
		case stmt[i].Kind == "EQUALS":
			h.datatype = true
		case stmt[i].Kind == "LC_WORD" && stmt[i].Value == "extends" && h.extends < 0:
			h.extends = i
		}
	}
	return h, true
}

// topLevel classifies a cursor outside every body.
func topLevel(stmt []parse.Token) (Context, Site) {
	if len(stmt) == 0 {
		return TopLevel, Site{}
	}
	hasString := slices.ContainsFunc(stmt, func(t parse.Token) bool { return t.Kind == "STRING" })
	switch first := stmt[0].Value; {
	case first == "import":
		if hasString {
			return TopLevel, Site{}
		}
		return ImportPath, Site{}
	case first == "schema":
		if hasString {
			return TopLevel, Site{}
		}
		return None, Site{}
	case len(stmt) == 1 && (first == "abstract" || first == "part"):
		return TopLevel, Site{}
	}
	h, ok := typeHeader(stmt)
	switch {
	case !ok:
		return TopLevel, Site{}
	case h.datatype:
		return TopLevel, Site{}
	case h.extends >= 0 && atName(stmt[h.extends:]):
		return Extends, Site{declaring: h.name, declaringKind: h.kind}
	}
	return None, Site{}
}

// atName reports whether a type name can follow toks, which begin with the word that introduces a list of
// names: after that word, after a comma, or after an alias and its period.
func atName(toks []parse.Token) bool {
	last := toks[len(toks)-1]
	return len(toks) == 1 || last.Kind == "COMMA" ||
		(last.Kind == "PERIOD" && len(toks) >= 2 && isWord(toks[len(toks)-2].Kind))
}

// member classifies a cursor inside a type body or an edge block. stmt is the member before the cursor and
// typing the word the cursor is in or just after, if any.
func member(top scope, stmt []parse.Token, typing *parse.Token, offset int) (Context, Site) {
	if len(stmt) == 0 {
		return top.body, Site{}
	}
	if ctx, site, ok := annotationAt(stmt, typing, offset); ok {
		return ctx, site
	}
	switch first := stmt[0]; {
	case first.Kind == "EXCLAMATION" || first.Kind == "AT" || first.Kind == "ATAT":
		return None, Site{}
	case first.Kind == "ASSOC" || first.Kind == "COMP":
		if top.body != TypeBody {
			return None, Site{}
		}
		rel := typekind.Association
		if first.Kind == "COMP" {
			rel = typekind.Composition
		}
		if relationTargetNext(stmt[1:]) {
			return RelationTarget, Site{relation: rel, declaring: top.typeName, declaringKind: top.typeKind}
		}
		return None, Site{}
	case isWord(first.Kind):
		if len(stmt) == 1 || (len(stmt) == 3 && isWord(stmt[1].Kind) && stmt[2].Kind == "PERIOD") {
			return PropertyType, Site{}
		}
	}
	return top.body, Site{}
}

// relationTargetNext reports whether a relation's target comes next after rest, the tokens after its arrow:
// its name, then its multiplicity in parentheses if written, then at most an alias and a period.
func relationTargetNext(rest []parse.Token) bool {
	if len(rest) == 0 || !isWord(rest[0].Kind) {
		return false
	}
	target := rest[1:]
	if len(target) > 0 && target[0].Kind == "LPAR" {
		closing := slices.IndexFunc(target, func(t parse.Token) bool { return t.Kind == "RPAR" })
		if closing < 0 {
			return false
		}
		target = target[closing+1:]
	}
	return len(target) == 0 || (len(target) == 2 && isWord(target[0].Kind) && target[1].Kind == "PERIOD")
}

// annotationAt reads the annotation whose head the cursor is in: right after "@" or "@@", in the name
// that touches it, or inside its open argument list.
func annotationAt(stmt []parse.Token, typing *parse.Token, offset int) (Context, Site, bool) {
	at := -1
	for i, t := range stmt {
		if t.Kind == "AT" || t.Kind == "ATAT" {
			at = i
		}
	}
	if at < 0 {
		return None, Site{}, false
	}
	placement := annotation.Property
	if stmt[at].Kind == "ATAT" {
		placement = annotation.Type
	}
	rest := stmt[at+1:]
	switch {
	case len(rest) == 0:
		site, end := Site{placement: placement}, offset
		if typing != nil {
			site.name, end = typing.Value[:offset-typing.Start], typing.Start
		}
		if stmt[at].End == end {
			return AnnotationName, site, true
		}
	case len(rest) >= 2 && isWord(rest[0].Kind) && rest[0].Start == stmt[at].End && rest[1].Kind == "LPAR":
		if !slices.ContainsFunc(rest, func(t parse.Token) bool { return t.Kind == "RPAR" }) {
			return AnnotationArgs, Site{placement: placement, name: rest[0].Value}, true
		}
	}
	return None, Site{}, false
}
