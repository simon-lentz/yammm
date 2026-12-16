package format

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/diag"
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
	kindSLASH      = "SLASH"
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
	Issue diag.Issue
}

func (e *SyntaxError) Error() string { return "parse failed: " + e.Issue.Message() }

func rewrite(ls []line) string {
	ls = collapseBlankLines(ls)
	ls = recordsAfterWrap(ls, wrapLongLines(ls))
	ls = alignColumns(ls)
	return finalizeFormattedText(joinLines(ls))
}

// recordsAfterWrap returns the lines phase 4 reads. Phase 3 has no record for the lines it builds, so when it
// changed the text the records are built by parsing that text.
func recordsAfterWrap(before, after []line) []line {
	text := joinLines(after)
	if text == joinLines(before) {
		return before
	}
	return recordLines(text)
}

// tokenStream is [Source] over text, with phases 2 to 5 as a parameter so a test can break the postcondition.
func tokenStream(text string, phases func([]line) string) (string, error) {
	normalized := lineEndingReplacer.Replace(text)
	ls, tokens, err := lexicalLines(normalized)
	if err != nil {
		return "", err
	}
	out := reindentDocs(normalized, tokens, phases(ls))
	if out != normalized {
		if err := preservesTokens(normalized, tokens, out); err != nil {
			return "", fmt.Errorf("%w: %w", ErrNotPreserved, err)
		}
	}
	return out, nil
}

// lexicalLines runs phase 1 and returns its lines and the source's tokens.
func lexicalLines(text string) ([]line, []parse.Token, error) {
	normalized := lineEndingReplacer.Replace(text)

	// Only a grammar failure is refused: a semantically invalid source still formats.
	file, allTokens, _ := parse.LexAndParse(normalized, location.SourceID{})
	if len(file.Unparsed) > 0 {
		return nil, nil, &SyntaxError{Issue: file.Unparsed[0]}
	}

	ranges := invariantExpressionRanges(file)
	starts := lineStarts(file, allTokens)
	parents := extendsKeywords(file, allTokens)
	headWords := typeHeadWords(file, allTokens)

	enumWords := enumStarts(file)
	e := newEmitter(normalized, memberStarts(file), enumWords, parents, declarationEnds(file))
	var pendingWS strings.Builder
	indentLevel := 0
	// brackets holds the "[" open at this point, true for an Enum's. Its values, and the lines between
	// "extends" and "{", stand one level deeper, so a formatted file passes phases 1 and 3 unchanged.
	var brackets []bool
	listDepth := 0
	inParents := false
	// prevCode is the last token written that is no comment.
	var prev, prevCode *parse.Token
	prevInExpr := false
	prevAtSigil := false
	prevAnnotationName := false

	for i := range allTokens {
		tok := &allTokens[i]
		inExpr := offsetInRanges(tok.Start, ranges)

		if tok.Kind == kindWS {
			if inExpr {
				if pendingWS.Len() > 0 {
					e.writeExprWhitespace(pendingWS.String())
					pendingWS.Reset()
				}
				e.writeExprWhitespace(tok.Value)
			} else {
				pendingWS.WriteString(tok.Value)
			}
			continue
		}

		pendingStr := pendingWS.String()

		if inExpr {
			if pendingWS.Len() > 0 {
				if prev != nil && !prevInExpr {
					// wrapInvariantAtOps set this line's indentation, and the indent level tracks only
					// braces.
					if strings.Contains(pendingStr, "\n") {
						e.writeExprWhitespace(pendingStr)
					} else {
						sep := declarationSeparator(prev, tok, pendingStr, indentLevel, true)
						e.write(sep, chunkPlain)
					}
				} else {
					e.writeExprWhitespace(pendingStr)
				}
				pendingWS.Reset()
			} else if prev != nil && !prevInExpr {
				sep := declarationSeparator(prev, tok, "", indentLevel, true)
				e.write(sep, chunkPlain)
			}

			e.inExpr = true
			e.writeToken(tok)
			e.inExpr = false
			prev = tok
			if !isCommentToken(tok.Kind) {
				prevCode = tok
			}
			prevInExpr = true
			continue
		}

		if tok.Kind == kindLBRACE {
			inParents = false
		}
		listIndent := listDepth
		if inParents {
			listIndent++
		}
		if tok.Kind == kindRBRACK && len(brackets) > 0 && brackets[len(brackets)-1] {
			listIndent--
		}
		sep := declarationSeparator(prev, tok, pendingStr, indentLevel+listIndent, false)
		// Two declarations on one line would move on a second pass. A member's doc comment keeps its place,
		// since the token after it begins a line.
		if prev != nil && starts[tok.Start] && (indentLevel == 0 || !isCommentToken(tok.Kind)) && !strings.Contains(sep, "\n") {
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
		pendingWS.Reset()
		e.write(sep, chunkPlain)
		e.writeToken(tok)
		if parents[tok.Start] {
			inParents = true
		}

		switch {
		case tok.Kind == kindLBRACE:
			indentLevel++
		case tok.Kind == kindRBRACE && indentLevel > 0:
			indentLevel--
		case tok.Kind == kindLBRACK:
			enum := prevCode != nil && enumWords[prevCode.Start]
			brackets = append(brackets, enum)
			if enum {
				listDepth++
			}
		case tok.Kind == kindRBRACK && len(brackets) > 0:
			if brackets[len(brackets)-1] {
				listDepth--
			}
			brackets = brackets[:len(brackets)-1]
		}

		prevAnnotationName = prevAtSigil
		prevAtSigil = tok.Kind == kindAT || tok.Kind == kindATAT
		prev = tok
		if !isCommentToken(tok.Kind) {
			prevCode = tok
		}
		prevInExpr = false
	}

	if pendingWS.Len() > 0 {
		e.write(pendingWS.String(), chunkPlain)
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

// invariantExpressionRanges returns the byte extent of every invariant expression, sorted and merged.
func invariantExpressionRanges(file *parse.File) []tokenRange {
	var ranges []tokenRange
	for _, span := range file.Expressions {
		if span.End.Offset <= span.Start.Offset {
			continue
		}
		ranges = append(ranges, tokenRange{start: span.Start.Offset, end: span.End.Offset})
	}
	if len(ranges) == 0 {
		return nil
	}

	slices.SortFunc(ranges, func(a, b tokenRange) int {
		return cmp.Or(
			cmp.Compare(a.start, b.start),
			cmp.Compare(a.end, b.end),
		)
	})

	merged := make([]tokenRange, 0, len(ranges))
	current := ranges[0]
	for _, r := range ranges[1:] {
		if r.start <= current.end {
			if r.end > current.end {
				current.end = r.end
			}
			continue
		}
		merged = append(merged, current)
		current = r
	}
	return append(merged, current)
}

func offsetInRanges(off int, ranges []tokenRange) bool {
	if off < 0 || len(ranges) == 0 {
		return false
	}
	i, _ := slices.BinarySearchFunc(ranges, off, func(r tokenRange, target int) int {
		return cmp.Compare(r.end-1, target)
	})
	if i >= len(ranges) {
		return false
	}
	return ranges[i].start <= off
}

func declarationSeparator(
	prev *parse.Token,
	curr *parse.Token,
	pendingWS string,
	indentLevel int,
	currInExpr bool,
) string {
	newlineCount := strings.Count(pendingWS, "\n")
	currIndent := indentLevel
	if !currInExpr && curr.Kind == kindRBRACE && currIndent > 0 {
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
	if prev == nil {
		return spacingNone
	}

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
	if prevType == kindSLASH || currType == kindSLASH {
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
	if prevType == kindLPAR || currType == kindRPAR {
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
	return lead != 0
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
	if ws == "" {
		return
	}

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

func updateLineStart(lineStart bool, text string) bool {
	state := lineStart
	for i := range len(text) {
		switch text[i] {
		case '\n':
			state = true
		case ' ', '\t', '\r':
		default:
			state = false
		}
	}
	return state
}

func newlineSeparator(count int, indentLevel int) string {
	if count <= 0 {
		count = 1
	}
	if indentLevel < 0 {
		indentLevel = 0
	}
	return strings.Repeat("\n", count) + strings.Repeat("\t", indentLevel)
}
