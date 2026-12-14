package completion

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/internal/annotation"
	"github.com/simon-lentz/yammm/internal/lsp/internal/docstate"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/internal/typekind"
)

// Context is where the cursor stands, for completion.
type Context int

const (
	Unknown        Context = iota
	TopLevel               // outside every body
	TypeBody               // inside a type body
	Extends                // after the extends keyword
	PropertyType           // at a property's type
	RelationTarget         // after a --> or *-> arrow
	ImportPath             // in an import statement's path
	AnnotationName         // after @ or @@
	AnnotationArgs         // inside an annotation's argument list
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

// DetectContext returns the context of the cursor and the [Site] it read. character is a byte offset in the
// line. doc's LineState, when current, makes the type-body test constant time.
func DetectContext(doc *docstate.Snapshot, line, character int) (Context, Site) {
	lines := strings.Split(doc.Text, "\n")
	if line < 0 || line >= len(lines) {
		return Unknown, Site{}
	}

	currentLine := lines[line]

	if character > len(currentLine) {
		character = len(currentLine)
	}
	beforeCursor := currentLine[:character]

	// Before the property-type check, which would match "import ".
	if isImportContext(beforeCursor) {
		return ImportPath, Site{}
	}

	cursor := len(beforeCursor)
	for _, l := range lines[:line] {
		cursor += len(l) + 1
	}

	if isExtendsContext(beforeCursor, lines, line) {
		name, kind := declaringType(doc.Text, cursor)
		return Extends, Site{declaring: name, declaringKind: kind}
	}

	if rel, ok := relationTarget(beforeCursor); ok {
		name, kind := declaringType(doc.Text, cursor)
		return RelationTarget, Site{relation: rel, declaring: name, declaringKind: kind}
	}

	// Before the property-type check, since @-prefixed text is no bare identifier.
	if placement, name, inArgs, ok := annotationHead(beforeCursor, doc.LineStartsInBlockComment(line)); ok {
		ann := Site{placement: placement, name: name}
		if inArgs {
			return AnnotationArgs, ann
		}
		return AnnotationName, ann
	}

	if isPropertyTypeContext(beforeCursor) {
		return PropertyType, Site{}
	}

	if IsInsideTypeBody(doc, lines, line, character) {
		return TypeBody, Site{}
	}

	return TopLevel, Site{}
}

// declaringType returns the name and kind of the type whose declaration holds the cursor at offset in text,
// or "" and the zero Kind. It reads tokens, so a brace in a string or comment does not count.
func declaringType(text string, offset int) (string, typekind.Kind) {
	var significant []parse.Token
	for _, tok := range parse.Lex(text[:offset]) {
		if tok.Kind != "WS" && tok.Kind != "DOC_COMMENT" && tok.Kind != "SL_COMMENT" {
			significant = append(significant, tok)
		}
	}
	name, kind, depth := "", typekind.Kind(0), 0
	for i, tok := range significant {
		switch {
		case tok.Kind == "LBRACE":
			depth++
		case tok.Kind == "RBRACE":
			if depth = max(depth-1, 0); depth == 0 {
				name, kind = "", 0
			}
		case depth == 0 && tok.Kind == "LC_WORD" && tok.Value == "type" && i+1 < len(significant) && significant[i+1].Kind == "UC_WORD":
			modifier := ""
			if i > 0 && significant[i-1].Kind == "LC_WORD" {
				modifier = significant[i-1].Value
			}
			name, kind = significant[i+1].Value, typekind.Of(modifier == "abstract", modifier == "part")
		}
	}
	return name, kind
}

func isExtendsContext(beforeCursor string, lines []string, currentLine int) bool {
	trimmed := strings.TrimSpace(beforeCursor)

	if strings.HasSuffix(trimmed, "extends") ||
		strings.Contains(trimmed, "extends ") {
		return true
	}

	if strings.HasSuffix(trimmed, ",") || trimmed == "" {
		for i := currentLine; i >= 0 && i > currentLine-3; i-- {
			prevLine := strings.TrimSpace(lines[i])
			if strings.Contains(prevLine, "extends") && !strings.HasSuffix(prevLine, "{") {
				return true
			}
			if strings.HasSuffix(prevLine, "{") {
				break
			}
		}
	}

	return false
}

// relationTarget reports whether the cursor is at a relation's target, and the relation's kind. The target
// follows the arrow, the relation's name and its optional multiplicity.
func relationTarget(beforeCursor string) (typekind.Relation, bool) {
	assoc, comp := strings.LastIndex(beforeCursor, "-->"), strings.LastIndex(beforeCursor, "*->")
	rel, at := typekind.Association, assoc
	if comp > assoc {
		rel, at = typekind.Composition, comp
	}
	if at < 0 {
		return 0, false
	}
	rest := beforeCursor[at+len("-->"):]
	last, _ := utf8.DecodeLastRuneInString(rest)
	typing := rest != "" && !unicode.IsSpace(last)
	var target string
	if open := strings.IndexByte(rest, '('); open >= 0 {
		closing := strings.LastIndexByte(rest, ')')
		if closing < open || len(strings.Fields(rest[:open])) != 1 {
			return 0, false
		}
		target = rest[closing+1:]
	} else {
		fields := strings.Fields(rest)
		if len(fields) == 0 || (len(fields) == 1 && typing) {
			return 0, false
		}
		target = rest[strings.Index(rest, fields[0])+len(fields[0]):]
	}
	words := len(strings.Fields(target))
	return rel, words == 0 || (words == 1 && typing)
}

func isPropertyTypeContext(beforeCursor string) bool {
	trimmed := strings.TrimSpace(beforeCursor)

	parts := strings.Fields(trimmed)
	if len(parts) == 1 && isIdentifier(parts[0]) {
		if strings.HasSuffix(beforeCursor, " ") {
			return true
		}
	}

	return false
}

// annotationHead parses the annotation being typed, anchored on the last '@' that is outside a string or
// comment and is not the second of a '@@'. An annotation needs no whitespace before it, as in `state
// String@index`.
func annotationHead(beforeCursor string, startInBlockComment bool) (placement annotation.Placement, name string, inArgs, ok bool) {
	at := -1
	for i := range len(beforeCursor) {
		if beforeCursor[i] == '@' &&
			(i == 0 || beforeCursor[i-1] != '@') &&
			!docstate.InStringOrComment(beforeCursor, i, startInBlockComment) {
			at = i
		}
	}
	if at < 0 {
		return 0, "", false, false
	}
	placement = annotation.Property
	body := beforeCursor[at+1:]
	if strings.HasPrefix(body, "@") {
		placement = annotation.Type
		body = body[1:]
	}
	// An open paren with no close means the cursor is inside the argument list.
	if open := strings.IndexByte(body, '('); open >= 0 {
		if strings.IndexByte(body[open:], ')') >= 0 {
			return 0, "", false, false // the argument list is already closed
		}
		return placement, body[:open], true, true
	}
	// Whitespace after the name means the cursor has moved past the head.
	if strings.ContainsAny(body, " \t") {
		return 0, "", false, false
	}
	return placement, body, false, true
}

// isImportContext reports whether the cursor is in an import statement's path: after the "import" keyword,
// and before the closing quote or an alias.
func isImportContext(beforeCursor string) bool {
	trimmed := strings.TrimSpace(beforeCursor)

	if !strings.HasPrefix(trimmed, "import") {
		return false
	}

	rest := trimmed[6:]
	if len(rest) == 0 {
		return true
	}
	if rest[0] != ' ' && rest[0] != '\t' {
		return false // e.g., "imported_name"
	}

	afterImport := strings.TrimLeft(rest, " \t")

	if containsAsKeyword(afterImport) {
		return false
	}

	if isQuotedStringComplete(afterImport) {
		return false
	}

	return true
}

// isQuotedStringComplete reports whether s holds a closed string literal in single or double quotes.
func isQuotedStringComplete(s string) bool {
	i := 0
	for i < len(s) {
		if s[i] == '"' || s[i] == '\'' {
			quoteChar := s[i]
			i++
			for i < len(s) {
				if s[i] == '\\' && i+1 < len(s) {
					i += 2
					continue
				}
				if s[i] == quoteChar {
					return true
				}
				i++
			}
			return false
		}
		i++
	}
	return false
}

// containsAsKeyword reports whether s holds "as" after whitespace or at its start, and before whitespace or
// at its end.
func containsAsKeyword(s string) bool {
	idx := 0
	for {
		pos := strings.Index(s[idx:], "as")
		if pos == -1 {
			return false
		}
		absPos := idx + pos

		// A quote is no boundary: in `import "as` the path starts with "as".
		if absPos > 0 {
			prevChar := s[absPos-1]
			if prevChar != ' ' && prevChar != '\t' {
				idx = absPos + 2
				continue
			}
		}

		afterAs := absPos + 2
		if afterAs < len(s) {
			nextChar := s[afterAs]
			if nextChar != ' ' && nextChar != '\t' {
				idx = absPos + 2
				continue
			}
		}

		return true
	}
}

// IsInsideTypeBody reports whether the cursor is inside a type body. It reads doc's cached brace depth when
// LineState matches the document's version, and scans lines otherwise. cursorCol is a byte offset in the
// current line.
func IsInsideTypeBody(doc *docstate.Snapshot, lines []string, currentLine, cursorCol int) bool {
	if doc != nil && doc.LineState != nil && doc.LineState.Version == doc.Version {
		if currentLine < len(doc.LineState.BraceDepth) {
			// The state at the start of this line is the state at the end of the previous one.
			startDepth := 0
			startInBlockComment := false
			if currentLine > 0 && currentLine-1 < len(doc.LineState.BraceDepth) {
				startDepth = doc.LineState.BraceDepth[currentLine-1]
				if currentLine-1 < len(doc.LineState.InBlockComment) {
					startInBlockComment = doc.LineState.InBlockComment[currentLine-1]
				}
			}

			if startDepth <= 0 {
				if currentLine < len(lines) {
					return hasNetPositiveDepthUpToColumn(lines[currentLine], cursorCol, startInBlockComment)
				}
				return false
			}

			if currentLine < len(lines) {
				return depthAtColumn(lines[currentLine], cursorCol, startDepth, startInBlockComment) > 0
			}
			return startDepth > 0
		}
		return false
	}

	return isInsideTypeBodyDirect(lines, currentLine, cursorCol)
}

// isInsideTypeBodyDirect is [IsInsideTypeBody] computed from the lines alone.
func isInsideTypeBodyDirect(lines []string, currentLine, cursorCol int) bool {
	var bs docstate.BraceScanner
	for i := range min(currentLine+1, len(lines)) {
		maxCol := len(lines[i])
		if i == currentLine && cursorCol < maxCol {
			maxCol = cursorCol
		}
		bs.ScanLine(lines[i], maxCol)
	}
	return bs.Depth > 0
}

// hasNetPositiveDepthUpToColumn reports whether a line that starts at depth 0 is inside a brace at cursorCol.
func hasNetPositiveDepthUpToColumn(line string, cursorCol int, startInBlockComment bool) bool {
	return depthAtColumn(line, cursorCol, 0, startInBlockComment) > 0
}

// depthAtColumn returns the brace depth at cursorCol of a line that starts at startDepth, skipping braces in
// comments and string literals.
func depthAtColumn(line string, cursorCol, startDepth int, startInBlockComment bool) int {
	bs := docstate.BraceScanner{Depth: startDepth, InBlockComment: startInBlockComment}
	return bs.ScanLine(line, cursorCol)
}

func isIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if i == 0 {
			if !isLetter(r) && r != '_' {
				return false
			}
		} else {
			if !isLetter(r) && !isDigit(r) && r != '_' {
				return false
			}
		}
	}
	return true
}

func isLetter(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

func isDigit(r rune) bool {
	return r >= '0' && r <= '9'
}
