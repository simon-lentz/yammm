package format

import (
	"strings"

	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
)

// lineTokens groups the significant tokens of out by line.
func lineTokens(out string) ([]string, [][]parse.Token) {
	lines := strings.Split(out, "\n")
	starts := make([]int, len(lines))
	off := 0
	for i, l := range lines {
		starts[i] = off
		off += len(l) + 1
	}
	byLine := make([][]parse.Token, len(lines))
	li := 0
	for _, tok := range parse.Lex(out) {
		if tok.Kind == kindWS || tok.Kind == kindSLComment || tok.Kind == kindDocComment {
			continue
		}
		for li+1 < len(lines) && starts[li+1] <= tok.Start {
			li++
		}
		byLine[li] = append(byLine[li], tok)
	}
	return lines, byLine
}

// declared places, by source offset, the name of each property and edge property and the message of each
// invariant written on one line. headerEnd and importsEnd are the 1-based lines on which the schema header
// and the last import end, or 0.
type declared struct {
	properties map[int]bool
	oneLine    map[int]bool
	headerEnd  int
	importsEnd int
}

func declarationsOf(out string) declared {
	file, _, _ := parse.LexAndParse(out, location.SourceID{})
	d := declared{properties: map[int]bool{}, oneLine: map[int]bool{}, headerEnd: file.Span.End.Line}
	for _, imp := range file.Imports {
		d.importsEnd = max(d.importsEnd, imp.Span.End.Line)
	}
	for _, t := range file.Types {
		for _, p := range t.Properties {
			d.properties[p.NameSpan.Start.Offset] = true
		}
		for _, r := range t.Relations {
			for _, p := range r.Properties {
				d.properties[p.NameSpan.Start.Offset] = true
			}
		}
		for _, inv := range t.Invariants {
			if inv.Span.Start.Line == inv.Span.End.Line {
				d.oneLine[inv.MessageSpan.Start.Offset] = true
			}
		}
	}
	return d
}

// layoutViolations checks three layout rules from a lex and a parse of the output, sharing no code with the
// phases: a blank line after schema and the last import, one type column per property group, and a long
// invariant wrapped.
func layoutViolations(out string) []string {
	lines, toks := lineTokens(out)
	decl := declarationsOf(out)
	var v []string

	// A 1-based end line is the 0-based index of the line after it.
	if h := decl.headerEnd; h > 0 && h < len(lines) && strings.TrimSpace(lines[h]) != "" {
		v = append(v, "no blank line after schema")
	}
	if h := decl.importsEnd; h > 0 && h < len(lines) && strings.TrimSpace(lines[h]) != "" {
		v = append(v, "no blank line after the last import")
	}

	depth := 0
	var run []int
	flush := func() {
		if len(run) > 1 {
			col := run[0]
			for _, c := range run[1:] {
				if c != col {
					v = append(v, "a property group is not aligned")
					break
				}
			}
		}
		run = nil
	}
	lineStart := 0
	for i, ts := range toks {
		lineDepth := 0
		for _, t := range ts {
			switch t.Kind {
			case kindLBRACK:
				lineDepth++
			case kindRBRACK:
				lineDepth--
			}
		}
		isProp := depth == 0 && lineDepth == 0 && len(ts) >= 2 && decl.properties[ts[0].Start]
		if isProp {
			run = append(run, displayWidth(lines[i][:ts[1].Start-lineStart]))
		} else {
			flush()
		}
		depth += lineDepth
		lineStart += len(lines[i]) + 1
	}
	flush()

	for i, ts := range toks {
		if len(ts) < 3 || ts[0].Kind != "EXCLAMATION" || !decl.oneLine[ts[1].Start] {
			continue
		}
		if displayWidth(lines[i]) <= lineWidthThreshold {
			continue
		}
		nesting := 0
		for _, t := range ts[2:] {
			switch t.Kind {
			case kindLPAR, kindLBRACK, kindLBRACE:
				nesting++
			case kindRPAR, kindRBRACK, kindRBRACE:
				nesting--
			case "AND", "OR":
				if nesting == 0 {
					v = append(v, "a long invariant is not wrapped")
				}
			}
		}
	}
	return v
}
