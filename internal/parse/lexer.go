package parse

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/alecthomas/participle/v2/lexer"
)

// rules is the token vocabulary. The order is load-bearing: the package doc's Lexical discipline section
// states why.
var rules = lexer.Rules{"Root": {
	{Name: "WS", Pattern: `[ \t\r\n]+`},
	{Name: "DOC_COMMENT", Pattern: `/\*(?s:.)*?\*/`},
	{Name: "SL_COMMENT", Pattern: `//[^\r\n]*`},
	{Name: "REGEXP", Pattern: `/(?:\\[^\r\n]|[^\\/\r\n])*/`},
	{Name: "STRING", Pattern: `"(?:\\[btnfrux0"'\\]|[^\\"\r\n])*"|'(?:\\[btnfrux0"'\\]|[^\\'\r\n])*'`},
	{Name: "VARIABLE", Pattern: `\$(?:[0-9]+|[a-zA-Z][a-zA-Z0-9_]*)`},
	{Name: "FLOAT", Pattern: `[0-9]+\.[0-9]+(?:[eE][-+]?[0-9]+)?\b`},
	{Name: "INVALID_NUMBER", Pattern: `[0-9]+(?:\.[0-9]+(?:[eE][-+]?[0-9]+)?)?[a-zA-Z_][a-zA-Z0-9_]*`},
	{Name: "INTEGER", Pattern: `[0-9]+`},
	{Name: "ASSOC", Pattern: `-->`},
	{Name: "COMP", Pattern: `\*->`},
	{Name: "ARROW", Pattern: `->`},
	{Name: "GTE", Pattern: `>=`},
	{Name: "LTE", Pattern: `<=`},
	{Name: "EQUAL", Pattern: `==`},
	{Name: "MATCH", Pattern: `=~`},
	{Name: "NOTEQUAL", Pattern: `!=`},
	{Name: "NOTMATCH", Pattern: `!~`},
	{Name: "AND", Pattern: `&&`},
	{Name: "OR", Pattern: `\|\|`},
	{Name: "ATAT", Pattern: `@@`},
	{Name: "UC_WORD", Pattern: `[A-Z][a-zA-Z0-9_]*`},
	{Name: "LC_WORD", Pattern: `[a-z][a-zA-Z0-9_]*`},
	{Name: "LBRACE", Pattern: `\{`},
	{Name: "RBRACE", Pattern: `\}`},
	{Name: "LBRACK", Pattern: `\[`},
	{Name: "RBRACK", Pattern: `\]`},
	{Name: "LPAR", Pattern: `\(`},
	{Name: "RPAR", Pattern: `\)`},
	{Name: "COLON", Pattern: `:`},
	{Name: "COMMA", Pattern: `,`},
	{Name: "EQUALS", Pattern: `=`},
	{Name: "SLASH", Pattern: `/`},
	{Name: "USCORE", Pattern: `_`},
	{Name: "STAR", Pattern: `\*`},
	{Name: "AT", Pattern: `@`},
	{Name: "EXCLAMATION", Pattern: `!`},
	{Name: "PLUS", Pattern: `\+`},
	{Name: "MINUS", Pattern: `-`},
	{Name: "QMARK", Pattern: `\?`},
	{Name: "GT", Pattern: `>`},
	{Name: "LT", Pattern: `<`},
	{Name: "DOLLAR", Pattern: `\$`},
	{Name: "PIPE", Pattern: `\|`},
	{Name: "PERIOD", Pattern: `\.`},
	{Name: "PERCENT", Pattern: `%`},
	{Name: "ANY_OTHER", Pattern: `(?s:.)`},
}}

// Token is one lexed token with its byte extent. Kind is its rule's name in the rule table.
type Token struct {
	Kind  string
	Value string
	Start int // byte offset, inclusive
	End   int // byte offset, exclusive
}

// byteOrderMark can start a source, as Go's scanner allows, and [lexStart] skips it.
const byteOrderMark = "\uFEFF"

// lexStart returns the byte offset the lexer starts at: past one leading byte order mark, else 0. Every
// offset the lexer reports is shifted by it, so a token's offsets index the whole source.
func lexStart(src string) int {
	if strings.HasPrefix(src, byteOrderMark) {
		return len(byteOrderMark)
	}
	return 0
}

// textFault is one run of source text the source rules refuse, as byte offsets into the text scanned.
type textFault struct {
	start, end int
	why        string
}

const (
	faultNone = iota
	faultInvalid
	faultMark
	faultNUL
)

var faultMessages = [...]string{
	faultInvalid: "invalid UTF-8 encoding",
	faultMark:    "byte order mark (U+FEFF) past the start of the source",
	faultNUL:     `NUL character (U+0000) in the source; a string writes it as \0`,
}

// faultAt returns the kind of refused text s starts with, and its length in bytes.
func faultAt(s string) (kind, size int) {
	r, size := utf8.DecodeRuneInString(s)
	switch {
	case r == utf8.RuneError && size == 1:
		return faultInvalid, 1
	case strings.HasPrefix(s, byteOrderMark):
		return faultMark, size
	case r == 0 && size == 1:
		return faultNUL, 1
	}
	return faultNone, size
}

// nextTextFault returns the first run at or after from that the source rules refuse. Adjacent faults of one
// kind are one run.
func nextTextFault(s string, from int) (textFault, bool) {
	for i := from; i < len(s); {
		kind, size := faultAt(s[i:])
		if kind == faultNone {
			i += size
			continue
		}
		j := i + size
		for j < len(s) {
			next, n := faultAt(s[j:])
			if next != kind {
				break
			}
			j += n
		}
		return textFault{i, j, faultMessages[kind]}, true
	}
	return textFault{}, false
}

// FirstToken returns the first token of src that is neither white space nor a comment, or "" when there is
// none.
func FirstToken(src string) string {
	for _, t := range Lex(src) {
		switch t.Kind {
		case "WS", "SL_COMMENT", "DOC_COMMENT":
			continue
		}
		return t.Value
	}
	return ""
}

// Lex returns every token in src, in source order, white space and comments included and the end-of-input
// token excluded. It never rejects src, because the last rule matches any single rune. One leading byte order
// mark is no token, and the first token's offsets count its bytes. A caller that needs the node tree too uses
// [LexAndParse].
func Lex(src string) []Token {
	ps := mustParsers()
	toks, err := lexAll(ps, src)
	if err != nil {
		panic("parse: " + err.Error())
	}
	out := make([]Token, 0, len(toks))
	for _, t := range toks {
		if t.EOF() {
			break
		}
		out = append(out, Token{
			Kind:  ps.names[t.Type],
			Value: t.Value,
			Start: t.Pos.Offset,
			End:   t.Pos.Offset + len(t.Value),
		})
	}
	return out
}

// definition matches the rule table as participle's stateful lexer does, and is safe for concurrent lexing. A
// failed scan records how far it proved its rule cannot match, since rescanning from every unterminated
// opener costs the square of the source's length.
type definition struct {
	rules   []compiledRule
	symbols map[string]lexer.TokenType
}

// compiledRule is one entry of the rule table, anchored at the scan position.
type compiledRule struct {
	name string
	typ  lexer.TokenType
	re   *regexp.Regexp
	kind scanKind
}

// scanKind names the rules whose failed scan can run past one token: to the end of the source for a block
// comment, to the line's end for a literal.
type scanKind int

const (
	boundedScan scanKind = iota
	blockCommentScan
	regexpScan
	stringScan
)

var unboundedRules = map[string]scanKind{
	"DOC_COMMENT": blockCommentScan,
	"REGEXP":      regexpScan,
	"STRING":      stringScan,
}

// newDefinition compiles table's one state, numbering token types as participle does: EOF is -1 and the rules
// count down from -2. It refuses another state, a rule's action, and a lower-case name, whose tokens
// participle drops.
func newDefinition(table lexer.Rules) (*definition, error) {
	root := table["Root"]
	if len(table) != 1 || len(root) == 0 {
		return nil, errors.New("compile lexer rules: the table must hold the one state Root")
	}
	d := &definition{symbols: map[string]lexer.TokenType{"EOF": lexer.EOF}}
	for i, r := range root {
		re, err := regexp.Compile("^(?:" + r.Pattern + ")")
		if err != nil {
			return nil, fmt.Errorf("compile lexer rule %s: %w", r.Name, err)
		}
		if _, dup := d.symbols[r.Name]; dup {
			return nil, fmt.Errorf("compile lexer rules: %s is listed twice", r.Name)
		}
		if r.Action != nil {
			return nil, fmt.Errorf("compile lexer rule %s: a rule takes no action", r.Name)
		}
		// participle reads the name's first byte as a rune, as this does.
		if r.Name != "" && unicode.IsLower(rune(r.Name[0])) {
			return nil, fmt.Errorf("compile lexer rule %s: a rule's name begins with no lower-case letter", r.Name)
		}
		typ := lexer.EOF - 1 - lexer.TokenType(i)
		d.symbols[r.Name] = typ
		d.rules = append(d.rules, compiledRule{name: r.Name, typ: typ, re: re, kind: unboundedRules[r.Name]})
	}
	return d, nil
}

func (d *definition) Symbols() map[string]lexer.TokenType {
	return d.symbols
}

func (d *definition) Lex(filename string, r io.Reader) (lexer.Lexer, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("read source: %w", err)
	}
	return d.LexString(filename, string(b))
}

// LexString lexes src. Positions count from line 1, column 1, offset 0.
func (d *definition) LexString(filename, src string) (lexer.Lexer, error) {
	return &scanner{
		d:   d,
		src: src,
		pos: lexer.Position{Filename: filename, Line: 1, Column: 1},
	}, nil
}

// scanner is one lex of one source. Its extents are what failed scans proved: no opener inside one can begin
// a match of its rule.
type scanner struct {
	d   *definition
	src string
	pos lexer.Position

	// noBlockClose is set once a "/*" finds no "*/" after it: none after it can.
	noBlockClose bool
	// A '/', '"' or '\'' opener before its bound cannot close on its line.
	regexpFailsBefore, doubleFailsBefore, singleFailsBefore int
}

func (s *scanner) Next() (lexer.Token, error) {
	off := s.pos.Offset
	if off >= len(s.src) {
		return lexer.EOFToken(s.pos), nil
	}
	data := s.src[off:]
	for i := range s.d.rules {
		r := &s.d.rules[i]
		if s.provedFailing(r.kind, off, data) {
			continue
		}
		m := r.re.FindStringIndex(data)
		if m == nil {
			s.recordFailure(r.kind, off, data)
			continue
		}
		if m[1] == 0 {
			return lexer.Token{}, fmt.Errorf("lexer rule %s matched no input at offset %d", r.name, off)
		}
		span := data[:m[1]]
		pos := s.pos
		s.pos.Advance(span)
		return lexer.Token{Type: r.typ, Value: span, Pos: pos}, nil
	}
	return lexer.Token{}, fmt.Errorf("no lexer rule matches at offset %d", off)
}

// provedFailing reports whether an earlier failed scan proved that the rule of kind cannot match at off,
// where data begins.
func (s *scanner) provedFailing(kind scanKind, off int, data string) bool {
	switch kind {
	case blockCommentScan:
		return s.noBlockClose && strings.HasPrefix(data, "/*")
	case regexpScan:
		return data[0] == '/' && off < s.regexpFailsBefore
	case stringScan:
		return data[0] == '"' && off < s.doubleFailsBefore ||
			data[0] == '\'' && off < s.singleFailsBefore
	}
	return false
}

// recordFailure records what the failed scan of the rule of kind at off proved. An opener of the same kind
// before a literal's stop is an escaped character the scan stepped over, so a scan from it fails there too.
func (s *scanner) recordFailure(kind scanKind, off int, data string) {
	switch kind {
	case blockCommentScan:
		if strings.HasPrefix(data, "/*") {
			s.noBlockClose = true
		}
	case regexpScan:
		if data[0] == '/' {
			s.regexpFailsBefore = off + failedLiteralEnd(data, '/', regexpEscape)
		}
	case stringScan:
		switch data[0] {
		case '"':
			s.doubleFailsBefore = off + failedLiteralEnd(data, '"', stringEscape)
		case '\'':
			s.singleFailsBefore = off + failedLiteralEnd(data, '\'', stringEscape)
		}
	}
}

// failedLiteralEnd returns where a literal opened at data[0] stops scanning when it does not close: the first
// line break, the end of data, or a backslash before a character escapes cannot take.
func failedLiteralEnd(data string, closer byte, escapes func(byte) bool) int {
	i := 1
	for i < len(data) {
		c := data[i]
		switch {
		case c == '\\' && i+1 < len(data) && escapes(data[i+1]):
			i += 2
		case c != '\\' && c != closer && c != '\r' && c != '\n':
			i++
		default:
			return i
		}
	}
	return i
}

func regexpEscape(c byte) bool { return c != '\r' && c != '\n' }

func stringEscape(c byte) bool { return strings.IndexByte(`btnfrux0"'\`, c) >= 0 }

// tokenTypes holds every rule name this package looks up, resolved once. A map lookup yields 0 for an absent
// name, which matches no token, so a renamed rule would degrade silently.
type tokenTypes struct {
	ws, slComment                   lexer.TokenType
	lbrace, rbrace, lbrack, rbrack  lexer.TokenType
	lpar, rpar                      lexer.TokenType
	arrow, period, qmark, colon     lexer.TokenType
	comma, pipe, minus, exclamation lexer.TokenType
	uscore, variable                lexer.TokenType
	str, integer, float, regexp     lexer.TokenType
	ucWord, lcWord, invalidNumber   lexer.TokenType
	docComment                      lexer.TokenType
}

// trivia reports whether t is a token the grammar never sees.
func (tok tokenTypes) trivia(t *lexer.Token) bool {
	return t.Type == tok.ws || t.Type == tok.slComment || t.Type == tok.docComment
}

func resolveTokens(syms map[string]lexer.TokenType) (tokenTypes, error) {
	var t tokenTypes
	var missing []string
	get := func(name string) lexer.TokenType {
		tt, ok := syms[name]
		if !ok {
			missing = append(missing, name)
		}
		return tt
	}
	t.ws, t.slComment = get("WS"), get("SL_COMMENT")
	t.lbrace, t.rbrace = get("LBRACE"), get("RBRACE")
	t.lbrack, t.rbrack = get("LBRACK"), get("RBRACK")
	t.lpar, t.rpar = get("LPAR"), get("RPAR")
	t.arrow, t.period = get("ARROW"), get("PERIOD")
	t.qmark, t.colon = get("QMARK"), get("COLON")
	t.comma, t.pipe = get("COMMA"), get("PIPE")
	t.minus, t.exclamation = get("MINUS"), get("EXCLAMATION")
	t.uscore, t.variable = get("USCORE"), get("VARIABLE")
	t.str, t.integer = get("STRING"), get("INTEGER")
	t.float, t.regexp = get("FLOAT"), get("REGEXP")
	t.ucWord, t.lcWord = get("UC_WORD"), get("LC_WORD")
	t.invalidNumber = get("INVALID_NUMBER")
	t.docComment = get("DOC_COMMENT")
	if len(missing) > 0 {
		return t, fmt.Errorf("lexer rule table is missing %s", strings.Join(missing, ", "))
	}
	return t, nil
}

func tokenNames(syms map[string]lexer.TokenType) map[lexer.TokenType]string {
	out := make(map[lexer.TokenType]string, len(syms))
	for name, t := range syms {
		out[t] = name
	}
	return out
}

// lexerOnce guards the one-time build of shared and sharedErr, which are read-only afterwards.
var (
	lexerOnce sync.Once
	shared    *parsers
	sharedErr error
)
