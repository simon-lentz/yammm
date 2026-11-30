package format

import (
	"strings"

	"golang.org/x/text/width"
)

const lineWidthThreshold = 100

// displayWidth counts the display width of a line in terminal cells: a tab
// counts as 4, an East Asian Wide or Fullwidth rune as 2, every other rune as 1.
//
// It is the single width function. The wrap threshold and the alignment columns
// both measure through it, because they are measuring one quantity: how wide the
// line is on screen. Identifiers are ASCII, but enum values and comments are not,
// and a value counted in runes or bytes puts the columns somewhere the reader
// does not see them.
func displayWidth(line string) int {
	w := 0
	for _, r := range line {
		switch {
		case r == '\t':
			w += 4
		case isWideRune(r):
			w += 2
		default:
			w++
		}
	}
	return w
}

// isWideRune reports whether r occupies two terminal cells. East Asian
// Ambiguous is deliberately not wide: it is one cell in the locales this
// formatter's output is read in.
func isWideRune(r rune) bool {
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return true
	default:
		return false
	}
}

// wrapLongLines lays out each Enum type and extends clause by its joined width
// and wraps each long invariant at its top-level logical operators. It reads
// which declaration a line begins from the line's record, never from its text,
// so an expression line that spells a declaration is not one. A blank or
// comment line passes through untouched, whatever its text looks like.
func wrapLongLines(ls []line) []line {
	result := make([]line, 0, len(ls))
	for i := 0; i < len(ls); {
		ln := ls[i]
		if ln.class != lineContent {
			result = append(result, ln)
			i++
			continue
		}
		if collapsed, next, ok := collapseDeclaration(ls, i); ok {
			result = append(result, collapsed...)
			i = next
			continue
		}
		if displayWidth(ln.text) > lineWidthThreshold {
			if wrapped, ok := wrapLongLine(ls, i); ok {
				result = append(result, wrapped...)
			} else {
				result = append(result, ln)
			}
		} else {
			result = append(result, ln)
		}
		i++
	}
	return result
}

// collapseDeclaration lays out the multiline Enum type or extends clause that
// starts at ls[i] again, and returns the index after it.
func collapseDeclaration(ls []line, i int) ([]line, int, bool) {
	ln := ls[i]
	switch {
	case ln.lex.enumAt != noEnum && bracketDelta(ln) > 0:
		collected, next := collectMultilineConstruct(ls, i)
		return tryCollapseEnum(collected), next, true
	case ln.lex.extendsAt != noExtends && !strings.Contains(ln.maskedSub(0, ln.codeEnd()), "{"):
		collapsed, next := collapseMultilineExtends(ls, i)
		return collapsed, next, true
	}
	return nil, i, false
}

// wrapLongLine lays out the line ls[i], past the threshold, by the rule of the
// declaration it begins. An invariant whose expression goes on past its line
// is laid out by its author and passes through.
func wrapLongLine(ls []line, i int) ([]line, bool) {
	ln := ls[i]
	m := ln.lex.member
	switch {
	case ln.lex.enumAt != noEnum:
		return wrapEnum(ln)
	case ln.lex.extendsAt != noExtends:
		return wrapExtends(ln)
	case m.kind == memberInvariant && !continues(ls, i):
		wrapped, ok := tryWrapInvariant(ln)
		return contentLines(wrapped), ok
	}
	return nil, false
}

// continues reports whether the invariant that begins on ls[i] has tokens of
// its expression on a later line: the next content line holds expression and
// begins no declaration. Phase 1 writes each declaration on a line of its
// own, so an expression line that begins none is this invariant's.
func continues(ls []line, i int) bool {
	for _, ln := range ls[i+1:] {
		if ln.class == lineContent {
			return ln.lex.expr && ln.lex.member.kind == memberNone
		}
	}
	return false
}

// listLayout is a list phase 3 lays out: an Enum type's values or an extends
// clause's parents.
type listLayout struct {
	indent string   // the declaration's indentation
	open   string   // the first line: the declaration through "Enum[" or "extends"
	items  []string // the values or the parents
	close  string   // the closing "]" or "{" and what follows it on its line
	pad    string   // the white space after open and before close on one line
}

// lines returns the list on one line when that line fits the width, and
// otherwise open, one item a line with a trailing comma, and close. The choice
// reads the joined form alone, which every layout of the list gives again, so
// laying out the output gives the output.
func (l listLayout) lines() []line {
	single := l.open + l.pad + strings.Join(l.items, ", ") + l.pad + l.close
	if displayWidth(single) <= lineWidthThreshold {
		return []line{contentLine(single)}
	}
	out := make([]line, 0, len(l.items)+2)
	out = append(out, contentLine(l.open))
	for _, item := range l.items {
		out = append(out, contentLine(l.indent+"\t"+item+","))
	}
	return append(out, contentLine(l.indent+l.close))
}

// enumList is the layout of an Enum type whose line starts with prefix, through
// "Enum[", and whose closing "]" is followed by suffix: modifiers, annotations
// and a comment.
func enumList(indent, prefix string, values []string, suffix string) listLayout {
	return listLayout{indent: indent, open: prefix, items: values, close: joinWords("]", suffix)}
}

// extendsList is the layout of a type head, header being its words through
// "extends", whose body's "{" is followed by comment.
func extendsList(indent, header string, types []string, comment string) listLayout {
	return listLayout{indent: indent, open: indent + header, items: types, close: joinWords("{", comment), pad: " "}
}

// joinWords joins a and b with one space, or returns a when b is empty.
func joinWords(a, b string) string {
	if b == "" {
		return a
	}
	return a + " " + b
}

// contentLines classifies the lines a wrapper emitted in place of one
// declaration line.
func contentLines(texts []string) []line {
	out := make([]line, len(texts))
	for i, t := range texts {
		out[i] = contentLine(t)
	}
	return out
}

// extractEnumBracketContent splits the line of the Enum type its record places
// into beforeBracket (through "Enum["), content (inside the brackets) and
// afterBracket (after "]"). It reports false when the line does not hold the
// whole type.
func extractEnumBracketContent(ln line) (beforeBracket, content, afterBracket string, closeAt int, ok bool) {
	bracketStart, ok := enumOpenEnd(ln)
	if !ok {
		return "", "", "", 0, false
	}

	m := ln.mask()
	depth := 1
	for i := bracketStart; i < len(m); i++ {
		switch m[i] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return ln.text[:bracketStart], ln.text[bracketStart:i], ln.text[i+1:], i, true
			}
		}
	}
	return "", "", "", 0, false // unbalanced — multiline
}

// splitEnumValues splits bracket content at the commas that are code. masked is
// content with its literals blanked, so a comma inside a value is not a
// separator; the values themselves are sliced from content.
func splitEnumValues(content, masked string) []string {
	var values []string
	start := 0
	for i := 0; i < len(masked) && i < len(content); i++ {
		if masked[i] != ',' {
			continue
		}
		if val := trimBlanks(content[start:i]); val != "" {
			values = append(values, val)
		}
		start = i + 1
	}
	if val := trimBlanks(content[start:]); val != "" {
		values = append(values, val)
	}
	return values
}

// enumOpenEnd returns the offset just past the "Enum[" of the Enum type the
// line's record places, and whether the line holds it.
func enumOpenEnd(ln line) (int, bool) {
	at := ln.lex.enumAt
	if at == noEnum || !strings.HasPrefix(ln.text[at:], "Enum[") {
		return 0, false
	}
	return at + len("Enum["), true
}

// wrapEnum lays out a single-line Enum type, of a property, an edge property
// or a data type, by its joined width: the values without a trailing comma.
func wrapEnum(ln line) ([]line, bool) {
	beforeBracket, content, afterBracket, closeAt, ok := extractEnumBracketContent(ln)
	if !ok {
		return nil, false
	}
	values := splitEnumValues(content, ln.maskedSub(len(beforeBracket), closeAt))
	if len(values) == 0 {
		return nil, false
	}
	return enumList(extractIndent(ln.text), beforeBracket, values, trimBlanks(afterBracket)).lines(), true
}

// tryCollapseEnum lays out a multiline Enum type again by its joined width. A
// construct holding a comment line is not a list of values: it keeps the lines
// phase 1 wrote.
func tryCollapseEnum(collectedLines []line) []line {
	if len(collectedLines) < 2 {
		return collectedLines
	}
	if !foldsLosslessly(collectedLines) {
		return collectedLines
	}
	collected := textsOf(collectedLines)

	firstLine := collected[0]
	indent := extractIndent(firstLine)

	openEnd, ok := enumOpenEnd(collectedLines[0])
	if !ok {
		return collectedLines
	}
	prefix := firstLine[:openEnd]

	// The values start on the opening line, after "Enum[", when one shares it,
	// then run through the value lines; the closing line carries the suffix.
	var values []string
	first := collectedLines[0]
	if trimBlanks(first.text[openEnd:first.codeEnd()]) != "" {
		values = splitEnumValues(first.text[openEnd:first.codeEnd()], first.maskedSub(openEnd, first.codeEnd()))
	}
	suffix := ""
	lastLine := collected[len(collected)-1]

	for _, vln := range collectedLines[1 : len(collectedLines)-1] {
		values = append(values, splitEnumValues(vln.text[:vln.codeEnd()], vln.maskedSub(0, vln.codeEnd()))...)
	}

	// Parse closing line: may have "]" followed by modifier/comment. The
	// bracket is the one in the code — a "]" inside a value is data.
	lastLn := collectedLines[len(collectedLines)-1]
	trimmedLast := trimBlanks(lastLine)
	closeAt := closingBracketIndex(lastLn)
	if strings.HasPrefix(trimmedLast, "]") {
		suffix = trimBlanks(trimmedLast[1:])
	} else if beforeClose, afterClose, found := cutAt(lastLn.text, closeAt); found {
		values = append(values, splitEnumValues(beforeClose, lastLn.maskedSub(0, closeAt))...)
		suffix = trimBlanks(afterClose)
	}

	if len(values) == 0 {
		return collectedLines
	}
	return enumList(indent, prefix, values, suffix).lines()
}

// foldsLosslessly reports whether a multiline construct can be joined onto one
// line without moving a comment: every line is code, and only the closing line
// carries a trailing comment, which the joined line keeps at its end. Folding a
// comment from any earlier line would put it in front of everything after it.
func foldsLosslessly(ls []line) bool {
	for i, ln := range ls {
		if ln.class != lineContent {
			return false
		}
		if ln.hasComment() && i < len(ls)-1 {
			return false
		}
	}
	return true
}

// closingBracketIndex returns the offset of the first "]" in the line's code.
func closingBracketIndex(ln line) int {
	return strings.IndexByte(ln.mask(), ']')
}

// cutAt splits text at i, reporting whether i is a position in it.
func cutAt(text string, i int) (before, after string, ok bool) {
	if i < 0 || i >= len(text) {
		return "", "", false
	}
	return text[:i], text[i+1:], true
}

// extractExtendsInfo parses a single-line extends declaration into components.
// Returns indent, header ("type Name extends"), types list, the trailing
// comment (empty when there is none), and ok. It reads the line's code: a
// comment that ends in "{" is not the body's brace.
func extractExtendsInfo(ln line) (indent, header string, types []string, comment string, ok bool) {
	indent = extractIndent(ln.text)
	if ln.hasComment() {
		comment = trimBlanks(ln.text[ln.lex.commentAt:])
	}

	list, ok := strings.CutSuffix(trimBlanks(ln.text[ln.lex.extendsAt+len("extends"):ln.codeEnd()]), "{")
	if !ok {
		return "", "", nil, "", false
	}
	header = trimBlanks(ln.text[:ln.lex.extendsAt+len("extends")])
	types = splitParents(list, types)
	if len(types) == 0 {
		return "", "", nil, "", false
	}
	return indent, header, types, comment, true
}

// splitParents appends the parent names of an extends list's text to types.
func splitParents(list string, types []string) []string {
	for t := range strings.SplitSeq(list, ",") {
		if t = trimBlanks(t); t != "" {
			types = append(types, t)
		}
	}
	return types
}

// wrapExtends lays out a single-line extends clause by its joined width.
func wrapExtends(ln line) ([]line, bool) {
	indent, header, types, comment, ok := extractExtendsInfo(ln)
	if !ok {
		return nil, false
	}
	return extendsList(indent, header, types, comment).lines(), true
}

// collapseMultilineExtends collects a multiline extends clause and lays it out
// again by its joined width.
func collapseMultilineExtends(ls []line, startIdx int) ([]line, int) {
	first := ls[startIdx]
	indent := extractIndent(first.text)
	// Read the header from the code: a trailing comment on an extends line is
	// not part of the parent list, and treating it as one folds both away.
	code := first.mask()[:first.codeEnd()]
	after := first.lex.extendsAt + len("extends")
	header := trimBlanks(code[:after])
	// A parent's name spans lines only at its dot, so the list is the lines'
	// code joined with nothing between, split at its commas.
	var list strings.Builder
	list.WriteString(trimBlanks(code[after:]))

	// Collect lines until one's code ends in "{". A comment or blank line in
	// the list is not a type name, and neither is a trailing comment.
	i := startIdx + 1
	braceFound := false
	for i < len(ls) {
		ln := ls[i]
		i++
		if ln.class != lineContent {
			continue
		}
		code := trimBlanks(ln.text[:ln.codeEnd()])
		typePart, hasBrace := strings.CutSuffix(code, "{")
		list.WriteString(trimBlanks(typePart))
		if hasBrace {
			braceFound = true
			break
		}
	}

	construct := ls[startIdx:i]
	types := splitParents(list.String(), nil)
	if !braceFound || len(types) == 0 {
		// Can't parse, pass through
		return construct, i
	}
	if !foldsLosslessly(construct) {
		return construct, i
	}
	comment := ""
	if closing := construct[len(construct)-1]; closing.hasComment() {
		comment = trimBlanks(closing.text[closing.lex.commentAt:])
	}
	return extendsList(indent, header, types, comment).lines(), i
}

// tryWrapInvariant wraps a long single-line invariant at its top-level
// logical operators. Its record says where the message ends.
func tryWrapInvariant(ln line) ([]string, bool) {
	msgEnd := ln.lex.member.messageEnd
	if msgEnd == 0 {
		return nil, false
	}
	indent := extractIndent(ln.text)
	exprStart := ln.skipSpace(msgEnd)
	expr := strings.TrimRight(ln.text[exprStart:], " \t")
	if expr == "" {
		return nil, false // no expression — not wrappable
	}

	// The operators must be found in the expression's CODE: a && inside a
	// trailing comment is prose, and breaking there destroys the comment.
	ops := findTopLevelLogicalOps(expr, ln.maskedSub(exprStart, exprStart+len(expr)))
	if len(ops) == 0 {
		return nil, false // no operators -> leave as-is
	}

	return wrapInvariantAtOps(indent, ln.text[:msgEnd], expr, ops), true
}

// logicalOp records a top-level logical operator's position in an expression.
type logicalOp struct {
	offset int    // byte offset in expression
	length int    // length of operator ("&&" = 2, "||" = 2)
	op     string // "&&" or "||"
}

// findTopLevelLogicalOps finds the offsets of top-level && and || in expr.
// masked is expr with its literals and any comment blanked, so an operator
// inside either is not an operator; depth is counted on the mask for the same
// reason.
func findTopLevelLogicalOps(expr, masked string) []logicalOp {
	var ops []logicalOp
	parenDepth, braceDepth, bracketDepth := 0, 0, 0

	for i := 0; i+1 < len(masked) && i+1 < len(expr); i++ {
		switch masked[i] {
		case '(':
			parenDepth++
			continue
		case ')':
			parenDepth = max(parenDepth-1, 0)
			continue
		case '{':
			braceDepth++
			continue
		case '}':
			braceDepth = max(braceDepth-1, 0)
			continue
		case '[':
			bracketDepth++
			continue
		case ']':
			bracketDepth = max(bracketDepth-1, 0)
			continue
		}
		if parenDepth != 0 || braceDepth != 0 || bracketDepth != 0 {
			continue
		}
		if two := masked[i : i+2]; two == "&&" || two == "||" {
			ops = append(ops, logicalOp{offset: i, length: 2, op: expr[i : i+2]})
			i++
		}
	}
	return ops
}

// wrapInvariantAtOps splits an invariant expression at operator positions.
// The operator stays at the END of the line (break AFTER operator).
func wrapInvariantAtOps(indent, prefix, expr string, ops []logicalOp) []string {
	var out []string
	// First line: just the prefix (! "message")
	out = append(out, prefix)

	deeperIndent := indent + "\t"
	prevEnd := 0

	for _, op := range ops {
		segEnd := op.offset + op.length
		segment := trimBlanks(expr[prevEnd:segEnd])
		out = append(out, deeperIndent+segment)
		prevEnd = segEnd
	}

	// Emit the remainder after the last operator
	if prevEnd < len(expr) {
		remainder := trimBlanks(expr[prevEnd:])
		if remainder != "" {
			out = append(out, indent+"\t"+remainder)
		}
	}

	return out
}

// extractIndent returns the leading whitespace of a line.
func extractIndent(line string) string {
	trimmed := strings.TrimLeft(line, "\t ")
	return line[:len(line)-len(trimmed)]
}

// collectMultilineConstruct gathers lines starting at startIdx until bracket depth
// returns to 0. Only content lines move the depth. Returns the collected lines
// and the next index to process.
func collectMultilineConstruct(ls []line, startIdx int) ([]line, int) {
	depth := 0
	i := startIdx

	for i < len(ls) {
		if ls[i].class == lineContent {
			depth += bracketDelta(ls[i])
		}
		i++
		if depth <= 0 {
			break
		}
	}
	return ls[startIdx:i], i
}
