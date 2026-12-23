package format

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
)

type tokenRange struct {
	start int
	end   int
}

// The token kinds the pair rules name, as the parser's lexer table spells them. A keyword has no kind of its
// own: it is told apart by its text.
const (
	kindWS         = "WS"
	kindSLComment  = "SL_COMMENT"
	kindDocComment = "DOC_COMMENT"
	kindSTRING     = "STRING"
	kindREGEXP     = "REGEXP"
	kindLBRACE     = "LBRACE"
	kindRBRACE     = "RBRACE"
	kindLBRACK     = "LBRACK"
	kindRBRACK     = "RBRACK"
	kindLPAR       = "LPAR"
	kindRPAR       = "RPAR"
	kindAT         = "AT"
	kindATAT       = "ATAT"
	kindEQUALS     = "EQUALS"
	kindPERIOD     = "PERIOD"
	kindCOMMA      = "COMMA"
	kindMINUS      = "MINUS"
	kindCOLON      = "COLON"
	kindLT         = "LT"
	kindGT         = "GT"
)

type spacingAction int

const (
	spacingNone spacingAction = iota
	spacingSpace
	spacingNewline
)

var lineEndingReplacer = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// Source formats src, the text of a .yammm file, canonically, into a new slice. It returns an error, and no
// output, when the grammar does not match src ([*SyntaxError]) or when the output would not carry src's
// tokens and comments. The second error wraps [ErrNotPreserved] and is a defect in the formatter.
func Source(src []byte) ([]byte, error) {
	out, err := tokenStream(string(src), rewrite)
	if err != nil {
		return nil, err
	}
	return []byte(out), nil
}

// SyntaxError is [Source]'s error for a source that does not parse. Issue is the parser's first diagnostic
// for text the grammar does not match or an escape the language does not have, and it names no source. Its
// line and column are positions in the text Source was given. Its byte offset counts each CRLF and each lone
// CR of that text as one byte.
type SyntaxError struct {
	Issue diagnostic.Issue
}

func (e *SyntaxError) Error() string { return "parse failed: " + e.Issue.Message() }

func rewrite(ls []line) (string, error) {
	ls = collapseBlankLines(ls)
	ls, err := recordsAfterWrap(ls, wrapLongLines(ls))
	if err != nil {
		return "", err
	}
	return finalizeFormattedText(joinLines(alignColumns(ls))), nil
}

// recordsAfterWrap returns the lines phase 4 reads. When phase 3 changed the text, phase 1 runs again over it,
// since a line can have moved from under a bracket it opens.
func recordsAfterWrap(before, after []line) ([]line, error) {
	text := joinLines(after)
	if text == joinLines(before) {
		return before, nil
	}
	ls, _, err := lexicalLines(text)
	if err != nil {
		// The source parsed, so its caller must find no [*SyntaxError] here.
		return nil, fmt.Errorf("%w: the wrapped text: %s", ErrNotPreserved, err.Error())
	}
	return ls, nil
}

// tokenStream is [Source] over text, with phases 2 to 5 as a parameter so a test can break the postcondition.
func tokenStream(text string, phases func([]line) (string, error)) (string, error) {
	normalized := lineEndingReplacer.Replace(text)
	ls, tokens, err := lexicalLines(normalized)
	if err != nil {
		return "", err
	}
	rewritten, err := phases(ls)
	if err != nil {
		return "", err
	}
	out := reindentDocs(normalized, tokens, rewritten)
	if out != normalized {
		if err := preservesTokens(normalized, tokens, out); err != nil {
			return "", fmt.Errorf("%w: %w", ErrNotPreserved, err)
		}
	}
	return out, nil
}

// lexicalLines runs phase 1 over text, whose line ends are LF, and returns its lines and the text's tokens.
func lexicalLines(text string) ([]line, []parse.Token, error) {
	// Only a grammar failure is refused: a semantically invalid source still formats.
	file, allTokens, _ := parse.LexAndParse(text, location.SourceID{})
	if len(file.Unparsed) > 0 {
		return nil, nil, &SyntaxError{Issue: file.Unparsed[0]}
	}

	ranges := invariantExpressionRanges(file)
	starts := lineStarts(file, allTokens)
	parents := extendsKeywords(file, allTokens)
	headWords := typeHeadWords(file, allTokens)

	enumWords := enumStarts(file)
	e := newEmitter(text, memberStarts(file), enumWords, parents, declarationEnds(file))
	pending := "" // the white space since prev, outside an expression
	indentLevel := 0
	// opened holds, for each bracket open at this point, the depth of the line it stands on.
	var opened []int
	depth := 0
	inParents := false
	var prev *parse.Token
	prevInExpr := false
	prevAtSigil := false
	prevAnnotationName := false

	for i := range allTokens {
		tok := &allTokens[i]
		inExpr := offsetInRanges(tok.Start, ranges)

		if tok.Kind == kindWS {
			if inExpr {
				e.writeExprWhitespace(tok.Value)
			} else {
				pending = tok.Value
			}
			continue
		}

		if inExpr {
			if !prevInExpr {
				// tryWrapInvariant set the indentation of an expression that starts a line, and the indent level
				// tracks only braces.
				if strings.Contains(pending, "\n") {
					e.writeExprWhitespace(pending)
				} else {
					e.write(" ", chunkPlain)
				}
				pending = ""
			}

			e.inExpr = true
			e.writeToken(tok)
			e.inExpr = false
			prev = tok
			prevInExpr = true
			continue
		}

		if tok.Kind == kindLBRACE {
			inParents = false
		}
		lineDepth := indentLevel
		if len(opened) > 0 {
			lineDepth = opened[len(opened)-1]
		}
		if inParents || len(opened) > 0 && !closesBracket(tok.Kind) {
			lineDepth++
		}
		sep := declarationSeparator(prev, tok, pending, lineDepth)
		// Two declarations on one line would move on a second pass. A member's doc comment keeps its place,
		// since the token after it begins a line.
		if starts[tok.Start] && (indentLevel == 0 || !isCommentToken(tok.Kind)) && !strings.Contains(sep, "\n") {
			sep = newlineSeparator(1, indentLevel)
		}
		// The same (name, LPAR) pair is a relation multiplicity elsewhere and keeps its space there.
		if prevAnnotationName && tok.Kind == kindLPAR {
			sep = ""
		}
		// Phase 3 reads each list from its keyword's line. A comment between the two keeps its line.
		if prev != nil && !isCommentToken(prev.Kind) && strings.Contains(sep, "\n") {
			switch {
			case tok.Kind == kindLBRACK && enumWords[prev.Start]:
				sep = ""
			case parents[tok.Start], headWords[tok.Start]:
				sep = " "
			}
		}
		if i := strings.LastIndexByte(sep, '\n'); i >= 0 {
			depth = len(sep) - i - 1
		}
		pending = ""
		e.write(sep, chunkPlain)
		e.writeToken(tok)
		if parents[tok.Start] {
			inParents = true
		}

		switch {
		case tok.Kind == kindLBRACE:
			indentLevel++
		case tok.Kind == kindRBRACE:
			indentLevel--
		case opensBracket(tok.Kind):
			opened = append(opened, depth)
		case closesBracket(tok.Kind):
			opened = opened[:len(opened)-1]
		}

		prevAnnotationName = prevAtSigil
		prevAtSigil = tok.Kind == kindAT || tok.Kind == kindATAT
		prev = tok
		prevInExpr = false
	}

	return e.lines(), allTokens, nil
}

// lineStarts returns the byte offset at which each file-scope declaration and each type-body member begins:
// its doc comment when it has one. A property's own annotations start no line.
func lineStarts(file *parse.File, tokens []parse.Token) map[int]bool {
	starts := map[int]bool{}
	begin := func(span location.Span) {
		at := span.Start.Offset
		if doc, ok := docStart(tokens, at); ok {
			at = doc
		}
		starts[at] = true
	}
	for _, d := range file.Imports {
		begin(d.Span)
	}
	for _, d := range file.DataTypes {
		begin(d.Span)
	}
	for _, t := range file.Types {
		begin(t.Span)
		for _, p := range t.Properties {
			begin(p.Span)
		}
		for _, r := range t.Relations {
			begin(r.Span)
			for _, p := range r.Properties {
				begin(p.Span)
			}
		}
		for _, inv := range t.Invariants {
			begin(inv.Span)
		}
		for _, a := range t.Annotations {
			begin(a.Span)
		}
	}
	return starts
}

// extendsKeywords returns the offset of each extends clause's "extends": the last code token before the
// clause's first parent.
func extendsKeywords(file *parse.File, tokens []parse.Token) map[int]bool {
	out := map[int]bool{}
	for _, t := range file.Types {
		if len(t.Extends) == 0 {
			continue
		}
		first := t.Extends[0].Span.Start.Offset
		i, _ := slices.BinarySearchFunc(tokens, first, func(tok parse.Token, at int) int { return cmp.Compare(tok.Start, at) })
		for i--; i >= 0; i-- {
			if k := tokens[i].Kind; k != kindWS && !isCommentToken(k) {
				out[tokens[i].Start] = true
				break
			}
		}
	}
	return out
}

// typeHeadWords returns the offset of each word of a type's head after its first, through its name.
func typeHeadWords(file *parse.File, tokens []parse.Token) map[int]bool {
	out := map[int]bool{}
	for _, t := range file.Types {
		i, _ := slices.BinarySearchFunc(tokens, t.Span.Start.Offset, func(tok parse.Token, at int) int { return cmp.Compare(tok.Start, at) })
		for i++; i < len(tokens) && tokens[i].Start <= t.NameSpan.Start.Offset; i++ {
			if k := tokens[i].Kind; k != kindWS && !isCommentToken(k) {
				out[tokens[i].Start] = true
			}
		}
	}
	return out
}

// invariantExpressionRanges returns the byte extent of every invariant expression, in source order.
func invariantExpressionRanges(file *parse.File) []tokenRange {
	var ranges []tokenRange
	for _, t := range file.Types {
		for _, inv := range t.Invariants {
			ranges = append(ranges, tokenRange{start: inv.ExprSpan.Start.Offset, end: inv.ExprSpan.End.Offset})
		}
	}
	return ranges
}

func offsetInRanges(off int, ranges []tokenRange) bool {
	i, _ := slices.BinarySearchFunc(ranges, off, func(r tokenRange, target int) int {
		return cmp.Compare(r.end-1, target)
	})
	return i < len(ranges) && ranges[i].start <= off
}

func declarationSeparator(
	prev *parse.Token,
	curr *parse.Token,
	pendingWS string,
	indentLevel int,
) string {
	newlineCount := strings.Count(pendingWS, "\n")
	currIndent := indentLevel
	if curr.Kind == kindRBRACE {
		currIndent--
	}

	if prev == nil {
		if newlineCount > 0 {
			return newlineSeparator(newlineCount, currIndent)
		}
		return ""
	}

	if isCommentToken(curr.Kind) {
		if newlineCount > 0 {
			return newlineSeparator(newlineCount, currIndent)
		}
		return " "
	}

	action := declarationSpacingAction(prev, curr)
	if action == spacingNewline {
		return newlineSeparator(max(1, newlineCount), currIndent)
	}
	if newlineCount > 0 {
		return newlineSeparator(newlineCount, currIndent)
	}
	if action == spacingNone {
		return ""
	}
	return " "
}

func declarationSpacingAction(prev *parse.Token, curr *parse.Token) spacingAction {
	prevType := prev.Kind
	currType := curr.Kind

	if currType == kindRBRACE {
		return spacingNewline
	}
	if prevType == kindLBRACE {
		return spacingNewline
	}
	if prevType == kindRBRACE {
		return spacingNewline
	}
	if prevType == kindDocComment {
		return spacingNewline
	}

	if currType == kindRBRACK || currType == kindRPAR {
		return spacingNone
	}

	// The name-to-"(" pair is decided in lexicalLines, since a relation multiplicity (`worksAt (one)`) shares
	// it.
	if prevType == kindAT || prevType == kindATAT {
		return spacingNone
	}

	if currType == kindLBRACE {
		return spacingSpace
	}
	if prevType == kindEQUALS || currType == kindEQUALS {
		return spacingSpace
	}
	if prevType == kindPERIOD || currType == kindPERIOD {
		return spacingNone
	}
	if prevType == kindCOMMA {
		return spacingSpace
	}
	if currType == kindCOMMA {
		return spacingNone
	}
	if prevType == kindMINUS {
		return spacingNone
	}
	if prevType == kindLPAR {
		return spacingNone
	}
	if prevType == kindCOLON || currType == kindCOLON {
		return spacingNone
	}
	if prevType == kindLBRACK {
		return spacingNone
	}
	if currType == kindLBRACK && isConstraintBracketLeft(prev.Value) {
		return spacingNone
	}
	if currType == kindLT && isListAngleBracketLeft(prev.Value) {
		return spacingNone
	}
	if prevType == kindLT {
		return spacingNone
	}
	if currType == kindGT {
		return spacingNone
	}
	if prevType == kindGT {
		if currType == kindLBRACK {
			return spacingNone
		}
		return spacingSpace
	}
	return spacingSpace
}

func isConstraintBracketLeft(text string) bool {
	switch text {
	case "Integer", "Float", "String", "Enum", "Pattern", "Vector":
		return true
	default:
		return false
	}
}

func isListAngleBracketLeft(text string) bool {
	return text == "List"
}

func opensBracket(kind string) bool { return kind == kindLPAR || kind == kindLBRACK || kind == kindLT }

func closesBracket(kind string) bool { return kind == kindRPAR || kind == kindRBRACK || kind == kindGT }

func isCommentToken(kind string) bool {
	return kind == kindSLComment || kind == kindDocComment
}

// formatDocComment writes a block comment's white space canonically and keeps the text [parse.DocText]
// returns for it when its content moves from column from to column to. A line indented past the others keeps
// the difference.
func formatDocComment(comment string, from, to int) string {
	l := parse.LayoutDoc(comment[len("/*"):len(comment)-len("*/")], from)
	indent := normalizeIndentation(l.Indent)
	if l.First == 1 {
		indent = indentation(continuationColumn(l, to))
	}

	var b strings.Builder
	b.Grow(len(comment))
	b.WriteString("/*")
	b.WriteString(strings.Repeat("\n", l.Before))
	b.WriteString(l.Open)
	for i, line := range l.Lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		if i >= l.First && line != "" {
			b.WriteString(indent)
		}
		b.WriteString(line)
	}
	b.WriteString(strings.Repeat("\n", l.After))
	if l.After > 0 {
		b.WriteString(normalizeIndentation(l.Close))
	} else {
		b.WriteString(l.Close)
	}
	b.WriteString("*/")
	return b.String()
}

// continuationColumn returns the column the continuation lines of l start at when its content starts at column
// col: level with the first line's text when the lines keep blanks past it, else where they were but never
// past that text. Either way the comment reads as before.
func continuationColumn(l parse.DocLayout, col int) int {
	text := parse.Advance(col, l.Open)
	if keepsBlanks(l.Lines[l.First:]) {
		return text
	}
	return min(parse.Advance(0, l.Indent), text)
}

// keepsBlanks reports whether the lines that hold text share a leading space or tab.
func keepsBlanks(lines []string) bool {
	var lead byte
	for _, line := range lines {
		if line == "" {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' || lead != 0 && line[0] != lead {
			return false
		}
		lead = line[0]
	}
	return true
}

// docColumn returns the column the content of doc, a doc comment token of text, starts at, or 0 when its
// documentation does not depend on that column, which skips the scan back to the line's start.
func docColumn(text string, doc parse.Token) int {
	if !followsItsOpener(doc.Value) {
		return 0
	}
	return parse.Column(text, doc.Start+len("/*"))
}

// followsItsOpener reports whether the documentation of comment depends on the column of its "/*": the
// comment spans lines, and text follows "/*" on its first.
func followsItsOpener(comment string) bool {
	first, _, spans := strings.Cut(comment[len("/*"):], "\n")
	return spans && strings.TrimLeft(first, " \t") != ""
}

// reindentDocs rewrites each doc comment of out whose content starts at another column than in src, whose
// tokens are in, so that the comment keeps its documentation.
func reindentDocs(src string, in []parse.Token, out string) string {
	var from []parse.Token
	for _, tok := range in {
		if tok.Kind == kindDocComment && followsItsOpener(tok.Value) {
			from = append(from, tok)
		}
	}
	if len(from) == 0 {
		return out
	}
	var to []parse.Token
	for _, tok := range parse.Lex(out) {
		if tok.Kind == kindDocComment && followsItsOpener(tok.Value) {
			to = append(to, tok)
		}
	}
	if len(to) != len(from) {
		return out
	}
	var b strings.Builder
	last := 0
	for i, a := range from {
		was, is := docColumn(src, a), docColumn(out, to[i])
		if was == is {
			continue
		}
		b.WriteString(out[last:to[i].Start])
		b.WriteString(formatDocComment(a.Value, was, is))
		last = to[i].End
	}
	if last == 0 {
		return out
	}
	b.WriteString(out[last:])
	return b.String()
}

// writeExprWhitespace keeps an expression's own spacing and normalizes only the indentation that starts a
// line.
func (e *emitter) writeExprWhitespace(ws string) {
	i := 0
	for i < len(ws) {
		if ws[i] == '\n' {
			e.write("\n", chunkPlain)
			i++
			continue
		}

		j := i
		for j < len(ws) && ws[j] != '\n' {
			j++
		}
		seg := ws[i:j]
		if e.lineStart {
			seg = normalizeIndentation(seg)
		}
		e.write(seg, chunkPlain)
		i = j
	}
}

func (e *emitter) writeToken(tok *parse.Token) {
	text := tok.Value
	kind := chunkPlain
	switch tok.Kind {
	case kindDocComment:
		col := docColumn(e.src, *tok)
		text = formatDocComment(text, col, col)
		kind = chunkComment
	case kindSLComment:
		kind = chunkComment
	case kindSTRING, kindREGEXP:
		kind = chunkLiteral
	}
	e.beginToken(tok)
	e.write(text, kind)
	e.endToken(tok)
}

func newlineSeparator(count int, indentLevel int) string {
	return strings.Repeat("\n", count) + strings.Repeat("\t", indentLevel)
}
