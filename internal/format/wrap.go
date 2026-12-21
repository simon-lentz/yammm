package format

import (
	"strings"

	"golang.org/x/text/width"
)

const lineWidthThreshold = 100

// displayWidth counts the display width of a line in terminal cells: a tab counts as 4, an East Asian Wide or
// Fullwidth rune as 2, every other rune as 1.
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

// isWideRune reports whether r occupies two terminal cells. East Asian Ambiguous counts as one.
func isWideRune(r rune) bool {
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return true
	default:
		return false
	}
}

// wrapLongLines lays out each Enum type and extends clause by its joined width and wraps each long invariant
// at its top-level logical operators.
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

// collapseDeclaration lays out again the multiline Enum type or extends clause that starts at ls[i], and
// returns the index after it.
func collapseDeclaration(ls []line, i int) ([]line, int, bool) {
	ln := ls[i]
	switch {
	case ln.lex.enumAt != noEnum && bracketDelta(ln) > 0:
		collected, next := collectMultilineConstruct(ls, i)
		return tryCollapseEnum(collected), next, true
	case ln.lex.extendsAt != noExtends && !strings.Contains(ln.trimmedCode(), "{"):
		collapsed, next := collapseMultilineExtends(ls, i)
		return collapsed, next, true
	}
	return nil, i, false
}

// wrapLongLine lays out the line ls[i], which is past the width. An invariant whose expression goes on past
// its line is laid out by its author.
func wrapLongLine(ls []line, i int) ([]line, bool) {
	ln := ls[i]
	m := ln.lex.member
	switch {
	case ln.lex.enumAt != noEnum:
		return wrapEnum(ln)
	case ln.lex.extendsAt != noExtends:
		return wrapExtends(ln), true
	case m.kind == memberInvariant && !continues(ls, i):
		return tryWrapInvariant(ln)
	}
	return nil, false
}

// continues reports whether the invariant that begins on ls[i] has tokens of its expression on a later line.
// The "}" of the type's body is always a later line.
func continues(ls []line, i int) bool {
	i++
	for ls[i].class != lineContent {
		i++
	}
	return ls[i].lex.expr && ls[i].lex.member.kind == memberNone
}

// listLayout is a list phase 3 lays out: an Enum type's values or an extends clause's parents.
type listLayout struct {
	indent string   // the declaration's indentation
	open   string   // the first line: the declaration through "Enum[" or "extends"
	items  []string // the values or the parents
	close  string   // the closing "]" or "{" and what follows it on its line
	pad    string   // the white space after open and before close on one line
}

// lines returns the list on one line when that line fits the width, and otherwise one item a line. Every
// layout of a list has the same joined form, so laying out the output gives the output.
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

// enumList is the layout of an Enum type: prefix runs through "Enum[", and suffix is what follows the closing
// "]".
func enumList(indent, prefix string, values []string, suffix string) listLayout {
	return listLayout{indent: indent, open: prefix, items: values, close: joinWords("]", suffix)}
}

// extendsList is the layout of a type head: header runs through "extends", and comment follows the body's
// "{".
func extendsList(indent, header string, types []string, comment string) listLayout {
	return listLayout{indent: indent, open: indent + header, items: types, close: joinWords("{", comment), pad: " "}
}

func joinWords(a, b string) string {
	if b == "" {
		return a
	}
	return a + " " + b
}

// enumValues returns the values in the code of ln from from to to, split at the commas outside a literal.
func enumValues(ln line, from, to int) []string {
	text, masked := ln.text[:to], ln.mask()[:to]
	var values []string
	for from <= to {
		end := to
		if n := strings.IndexByte(masked[from:], ','); n >= 0 {
			end = from + n
		}
		if val := trimBlanks(text[from:end]); val != "" {
			values = append(values, val)
		}
		from = end + 1
	}
	return values
}

// wrapEnum reports false for an Enum type with no values, and for one whose bracket a comment keeps on a
// later line.
func wrapEnum(ln line) ([]line, bool) {
	if !strings.HasPrefix(ln.text[ln.lex.enumAt:], "Enum[") {
		return nil, false
	}
	openEnd := ln.lex.enumAt + len("Enum[")
	closeAt := openEnd + closingBracketIndex(ln.mask()[openEnd:])
	values := enumValues(ln, openEnd, closeAt)
	if len(values) == 0 {
		return nil, false
	}
	return enumList(extractIndent(ln.text), ln.text[:openEnd], values, trimBlanks(ln.text[closeAt+1:])).lines(), true
}

// tryCollapseEnum lays out a multiline Enum type again by its joined width. One that holds a comment or a
// blank line keeps its lines, and so does one with no values.
func tryCollapseEnum(ls []line) []line {
	if !foldsLosslessly(ls) {
		return ls
	}
	first, last := ls[0], ls[len(ls)-1]
	openEnd := first.lex.enumAt + len("Enum[")
	closeAt := closingBracketIndex(last.mask())

	values := enumValues(first, openEnd, first.codeEnd())
	for _, ln := range ls[1 : len(ls)-1] {
		values = append(values, enumValues(ln, 0, ln.codeEnd())...)
	}
	values = append(values, enumValues(last, 0, closeAt)...)
	if len(values) == 0 {
		return ls
	}
	return enumList(extractIndent(first.text), first.text[:openEnd], values, trimBlanks(last.text[closeAt+1:])).lines()
}

// foldsLosslessly reports whether a multiline construct can be joined onto one line without moving a comment:
// every line is code, and only the closing line carries a trailing comment.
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

func closingBracketIndex(masked string) int { return strings.IndexByte(masked, ']') }

func splitParents(list string) []string {
	var types []string
	for t := range strings.SplitSeq(list, ",") {
		if t = trimBlanks(t); t != "" {
			types = append(types, t)
		}
	}
	return types
}

func wrapExtends(ln line) []line {
	after := ln.lex.extendsAt + len("extends")
	list := strings.TrimSuffix(trimBlanks(ln.text[after:ln.codeEnd()]), "{")
	return extendsList(extractIndent(ln.text), trimBlanks(ln.text[:after]), splitParents(list), trimBlanks(ln.text[ln.codeEnd():])).lines()
}

func collapseMultilineExtends(ls []line, startIdx int) ([]line, int) {
	first := ls[startIdx]
	after := first.lex.extendsAt + len("extends")
	// A parent's name spans lines only at its dot, so the lines' code is joined with nothing between.
	var list strings.Builder
	list.WriteString(trimBlanks(first.text[after:first.codeEnd()]))

	end := startIdx
	for braceFound := false; !braceFound; {
		end++
		ln := ls[end]
		if ln.class != lineContent {
			continue
		}
		var part string
		part, braceFound = strings.CutSuffix(trimBlanks(ln.text[:ln.codeEnd()]), "{")
		list.WriteString(trimBlanks(part))
	}

	construct, last := ls[startIdx:end+1], ls[end]
	if !foldsLosslessly(construct) {
		return construct, end + 1
	}
	comment := trimBlanks(last.text[last.codeEnd():])
	return extendsList(extractIndent(first.text), trimBlanks(first.text[:after]), splitParents(list.String()), comment).lines(), end + 1
}

// tryWrapInvariant splits the invariant on ln after each of its top-level logical operators. It reports false
// when there is none.
func tryWrapInvariant(ln line) ([]line, bool) {
	start := ln.lex.member.messageEnd
	ends := topLevelOperatorEnds(ln.mask(), start)
	if len(ends) == 0 {
		return nil, false
	}
	indent := extractIndent(ln.text) + "\t"
	out := []line{contentLine(ln.text[:start])}
	for _, end := range append(ends, len(ln.text)) {
		out = append(out, contentLine(indent+trimBlanks(ln.text[start:end])))
		start = end
	}
	return out, true
}

// topLevelOperatorEnds returns the offset just past each && and || of masked from start on that stands
// outside all brackets.
func topLevelOperatorEnds(masked string, start int) []int {
	var ends []int
	depth := 0
	for i := start; i < len(masked); i++ {
		switch masked[i] {
		case '(', '{', '[':
			depth++
		case ')', '}', ']':
			depth--
		case '&', '|':
			if depth == 0 && (strings.HasPrefix(masked[i:], "&&") || strings.HasPrefix(masked[i:], "||")) {
				i++
				ends = append(ends, i+1)
			}
		}
	}
	return ends
}

func extractIndent(line string) string {
	trimmed := strings.TrimLeft(line, "\t ")
	return line[:len(line)-len(trimmed)]
}

// collectMultilineConstruct gathers the lines from startIdx until bracket depth returns to zero, and returns
// the index after them. Only content lines move the depth.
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
