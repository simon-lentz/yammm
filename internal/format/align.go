package format

import "strings"

type alignKind int

const (
	alignProperty     alignKind = iota // field_name Type [modifier], on a type or a relation
	alignRelationship                  // --> or *-> REL_NAME [(mult)] Target
	alignAlias                         // type Name = TypeExpr
)

type alignableLine struct {
	indent string
	kind   alignKind
	arrow  string // "-->" or "*->" for relationships, empty otherwise
	name   string // the column to be padded
	rest   string // what stands between name and annotations
	// annotations runs from a property's first annotation to the end of its code.
	annotations string
	comment     string // inline // comment (includes "//"), empty if none
	raw         string
}

// alignColumns pads the columns of each run of one kind of declaration. A blank line, a comment line, any
// other line and a change of kind end a run.
func alignColumns(ls []line) []line {
	result := make([]line, 0, len(ls))
	var group []alignableLine

	i := 0
	for i < len(ls) {
		ln := ls[i]

		if ln.class != lineContent {
			result = flushAlignGroup(result, group)
			group = nil
			result = append(result, ln)
			i++
			continue
		}

		if isMultilineStart(ln) {
			result = flushAlignGroup(result, group)
			group = nil
			result, i = emitMultilineConstruct(result, ls, i)
			continue
		}

		parsed, ok := parseAlignableLine(ln)
		if !ok {
			result = flushAlignGroup(result, group)
			group = nil
			result = append(result, ln)
			i++
			continue
		}

		if len(group) > 0 && group[0].kind != parsed.kind {
			result = flushAlignGroup(result, group)
			group = nil
		}

		group = append(group, parsed)
		i++
	}
	return flushAlignGroup(result, group)
}

func parseAlignableLine(ln line) (alignableLine, bool) {
	var kind alignKind
	switch ln.lex.member.kind {
	case memberProperty:
		kind = alignProperty
	case memberRelation:
		kind = alignRelationship
	case memberAlias:
		kind = alignAlias
	default:
		return alignableLine{}, false
	}
	if ln.lex.expr {
		return alignableLine{}, false
	}

	raw := ln.text
	trimmed := strings.TrimLeft(raw, "\t ")
	indent := raw[:len(raw)-len(trimmed)]
	content := trimmed
	comment := ""
	if ln.hasComment() {
		idx := ln.lex.commentAt - len(indent)
		if idx >= 0 && idx <= len(trimmed) {
			content = strings.TrimRight(trimmed[:idx], " ")
			comment = trimmed[idx:]
		}
	}

	al := alignableLine{indent: indent, kind: kind, comment: comment, raw: raw}
	switch kind {
	case alignRelationship:
		if len(content) < 4 || content[3] != ' ' {
			return alignableLine{}, false
		}
		al.arrow, content = content[:3], content[4:]
	case alignAlias:
		after, ok := strings.CutPrefix(content, "type ")
		if !ok {
			return alignableLine{}, false
		}
		content = after
	case alignProperty:
		if at := strings.IndexByte(ln.mask(), '@'); at >= 0 {
			content, al.annotations = content[:at-len(indent)], content[at-len(indent):]
		}
	}
	name, rest, ok := strings.Cut(content, " ")
	if !ok {
		if kind != alignRelationship {
			return alignableLine{}, false
		}
		name, rest = content, ""
	}
	al.name, al.rest = name, strings.Trim(rest, " ")
	return al, true
}

func flushAlignGroup(result []line, group []alignableLine) []line {
	if len(group) <= 1 {
		for _, al := range group {
			result = append(result, contentLine(al.raw))
		}
		return result
	}

	maxNameWidth := 0
	for _, al := range group {
		if w := displayWidth(al.name); w > maxNameWidth {
			maxNameWidth = w
		}
	}

	// A line with no annotation leaves the annotation column where it is.
	annotatedWidth := 0
	for _, al := range group {
		if al.annotations != "" {
			annotatedWidth = max(annotatedWidth, displayWidth(al.rest))
		}
	}

	type rebuiltLine struct {
		content string
		comment string
	}
	rebuilt := make([]rebuiltLine, len(group))
	hasComments := false
	maxContentWidth := 0

	for i, al := range group {
		var b strings.Builder
		b.WriteString(al.indent)

		switch al.kind {
		case alignProperty:
			b.WriteString(al.name)
			b.WriteString(strings.Repeat(" ", maxNameWidth-displayWidth(al.name)))
			b.WriteByte(' ')
			b.WriteString(al.rest)
			if al.annotations != "" {
				b.WriteString(strings.Repeat(" ", annotatedWidth-displayWidth(al.rest)+1))
				b.WriteString(al.annotations)
			}

		case alignRelationship:
			b.WriteString(al.arrow)
			b.WriteByte(' ')
			b.WriteString(al.name)
			b.WriteString(strings.Repeat(" ", maxNameWidth-displayWidth(al.name)))
			b.WriteByte(' ')
			b.WriteString(al.rest)

		case alignAlias:
			b.WriteString("type ")
			b.WriteString(al.name)
			b.WriteString(strings.Repeat(" ", maxNameWidth-displayWidth(al.name)))
			b.WriteByte(' ')
			b.WriteString(al.rest)
		}

		content := b.String()
		rebuilt[i] = rebuiltLine{content: content, comment: al.comment}
		if al.comment != "" {
			hasComments = true
		}
		if w := displayWidth(content); w > maxContentWidth {
			maxContentWidth = w
		}
	}

	for _, rl := range rebuilt {
		if hasComments && rl.comment != "" {
			padding := max(maxContentWidth-displayWidth(rl.content)+1, 1)
			result = append(result, contentLine(rl.content+strings.Repeat(" ", padding)+rl.comment))
		} else {
			result = append(result, contentLine(rl.content))
		}
	}

	return result
}

// isMultilineStart returns true if a content line has unbalanced [ brackets.
func isMultilineStart(ln line) bool {
	return bracketDelta(ln) > 0
}

// emitMultilineConstruct copies the lines from startIdx until bracket depth returns to zero, and returns the
// index after them. Only content lines move the depth.
func emitMultilineConstruct(result, ls []line, startIdx int) ([]line, int) {
	depth := 0
	i := startIdx
	for i < len(ls) {
		result = append(result, ls[i])
		if ls[i].class == lineContent {
			depth += bracketDelta(ls[i])
		}
		i++
		if depth <= 0 {
			break
		}
	}
	return result, i
}

// bracketDelta returns the number of [ minus the number of ] in the line's code.
func bracketDelta(ln line) int {
	depth := 0
	for _, ch := range []byte(ln.mask()) {
		switch ch {
		case '[':
			depth++
		case ']':
			depth--
		}
	}
	return depth
}
