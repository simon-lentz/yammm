package mdsnippet

import (
	"strings"

	"github.com/simon-lentz/yammm/internal/parse"
)

// probeKey is the primary key injected into a synthesized type shell. Every
// concrete type needs one and a bare property fragment has no way to carry it,
// so without this the shell — not the example — is what fails to load.
const probeKey = "probe_id UUID primary"

// WrapForParsing wraps the block's content in the minimal schema context the
// parser needs, whose root production is the schema header.
//
// Content that already declares a schema is returned untouched. Content that
// starts with a top-level keyword gets a schema declaration. Everything else —
// property lines, relation lines, invariants — additionally gets a type shell.
func (b Block) WrapForParsing() string { return b.wrap(false) }

// WrapForLoading wraps as [Block.WrapForParsing] does, and additionally gives a
// synthesized type shell a primary key.
//
// The key is injected ONLY into a shell this package synthesized; a block that
// brings its own type declarations is untouched and keeps whatever keys it
// declares.
func (b Block) WrapForLoading() string { return b.wrap(true) }

func (b Block) wrap(withKey bool) string {
	content := b.Content
	if strings.TrimSpace(content) == "" {
		return content
	}
	if firstToken(content) == "schema" {
		return content
	}
	// The wrapping goes before the content, where a byte order mark is refused.
	content = strings.TrimPrefix(content, "\uFEFF")

	// Import declarations belong at schema level, but a fragment may pair one
	// with a member line that belongs inside a type ("import ./products as
	// products" followed by "--> PRODUCT (one) products.Product"). That is
	// legal prose spanning two scopes, so the two are separated before
	// wrapping rather than being forced into one.
	imports, body := hoistImports(content)

	var b2 strings.Builder
	b2.WriteString("schema \"Test\"\n")
	for _, imp := range imports {
		b2.WriteString(imp)
		b2.WriteByte('\n')
	}
	if isTopLevelKeyword(firstToken(body)) {
		b2.WriteString(body)
		return b2.String()
	}
	b2.WriteString("type W {\n")
	if withKey {
		b2.WriteString(probeKey)
		b2.WriteByte('\n')
	}
	b2.WriteString(body)
	b2.WriteString("}\n")
	return b2.String()
}

// hoistImports splits the leading import declarations out of a fragment,
// returning them and the remaining content. A declaration is "import" and a
// string, with the "as" clause that follows it, wherever its lines break, and
// it carries a block comment before it, which the parser refuses there. An
// import after any other token stays, as the parser refuses it too. The word
// after "as" belongs to the declaration, as the parser reads a refused alias,
// unless the parser resumes at it: at "type", or at "abstract" or "part" that
// begins a line.
func hoistImports(content string) (imports []string, body string) {
	var code []parse.Token
	var startsLine []bool
	var from []int
	broke, doc := true, -1
	for _, t := range parse.Lex(content) {
		switch t.Kind {
		case "WS", "SL_COMMENT":
			broke = broke || strings.ContainsAny(t.Value, "\r\n")
		case "DOC_COMMENT":
			if doc < 0 {
				doc = t.Start
			}
		default:
			start := t.Start
			if doc >= 0 {
				start = doc
			}
			code = append(code, t)
			startsLine = append(startsLine, broke)
			from = append(from, start)
			broke, doc = false, -1
		}
	}
	var rest strings.Builder
	next := 0
	for i := 0; i+1 < len(code) && code[i].Value == "import" && code[i+1].Kind == "STRING"; i++ {
		last := i + 1
		if last+1 < len(code) && code[last+1].Value == "as" {
			last++
			if n := last + 1; n < len(code) && (code[n].Kind == "LC_WORD" || code[n].Kind == "UC_WORD") &&
				!recoveryResumesAt(code[n], startsLine[n]) {
				last = n
			}
		}
		imports = append(imports, content[from[i]:code[last].End])
		rest.WriteString(content[next:from[i]])
		next = code[last].End
		i = last
	}
	rest.WriteString(content[next:])
	return imports, rest.String()
}

// recoveryResumesAt reports whether the parser's recovery from a failed import
// resumes at t, a word after "as": at "type", or at "abstract" or "part" that
// begins a line.
func recoveryResumesAt(t parse.Token, startsLine bool) bool {
	return t.Value == "type" || startsLine && (t.Value == "abstract" || t.Value == "part")
}

// firstToken returns the first token of s that is neither white space nor a
// comment, as the parser's lexer reads it, or "" when there is none. A byte
// order mark is no token, and a token ends where the lexer ends it, so
// `schema"a"` and "schema\n\"a\"" each begin with schema.
func firstToken(s string) string {
	for _, t := range parse.Lex(s) {
		switch t.Kind {
		case "WS", "SL_COMMENT", "DOC_COMMENT":
			continue
		}
		return t.Value
	}
	return ""
}

// isTopLevelKeyword reports whether token introduces a top-level declaration.
// Every import declaration is hoisted before it is asked, so "import" here is
// a property's name.
func isTopLevelKeyword(token string) bool {
	switch token {
	case "type", "abstract", "part":
		return true
	}
	return false
}

// Indent indents every line of s by four spaces, for embedding a wrapped
// example in a failure message.
func Indent(s string) string {
	var b strings.Builder
	for line := range strings.SplitSeq(strings.TrimRight(s, "\n"), "\n") {
		b.WriteString("    ")
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String()
}
