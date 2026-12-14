package markdown

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/schema"
)

// emitClassDiagram writes the "## Class Diagram" section: one Mermaid classDiagram fence covering the entire
// import closure. It uses no namespaces, since some Markdown renderers do not support them.
func (g *generator) emitClassDiagram(h outlineEntry) {
	var b strings.Builder
	b.WriteString("classDiagram\n")
	b.WriteString("    direction TB\n")
	for _, sch := range g.closure {
		for t := range sch.Types() {
			g.writeClass(&b, t)
		}
	}
	for _, sch := range g.closure {
		for t := range sch.Types() {
			g.writeEdges(&b, t)
		}
	}

	g.buf.WriteString("## " + h.md + "\n\n")
	if g.labelled {
		g.buf.WriteString(mermaidFloorSentence + "\n\n")
	}
	g.diagramAt = g.buf.Len()
	writeFence(&g.buf, "mermaid", b.String())
}

// mermaidFloorSentence states the renderer floor the labelled class form needs. Mermaid 10.1.0 is the oldest
// release the mermaid build tag's test runs, and 9.x fails the form with a lexical error.
const mermaidFloorSentence = "This diagram uses Mermaid's labelled class form and needs Mermaid 10.1.0 or later."

// writeClass writes one class declaration. Members are the type's own properties only, since the inheritance
// edges convey the rest.
func (g *generator) writeClass(b *strings.Builder, t schema.Type) {
	e := g.types[t.ID()]
	head := "class " + e.mermaidID
	if e.display != e.mermaidID {
		head += `["` + mermaidLabel(e.display) + `"]`
		g.labelled = true
	}

	annotation := ""
	switch {
	case t.IsAbstract():
		annotation = "<<Abstract>>"
	case t.IsPart():
		annotation = "<<Part>>"
	}

	var props []schema.Property
	if g.cfg.classMembers {
		props = slices.Collect(t.Properties())
	}
	if annotation == "" && len(props) == 0 {
		b.WriteString("    " + head + "\n")
		return
	}
	b.WriteString("    " + head + " {\n")
	if annotation != "" {
		b.WriteString("        " + annotation + "\n")
	}
	for _, p := range props {
		b.WriteString("        " + mermaidChars(p.Name()+" "+kindLabel(p.Constraint())) + "\n")
	}
	b.WriteString("    }\n")
}

// writeEdges writes the type's inheritance edges, then its own association and composition edges.
func (g *generator) writeEdges(b *strings.Builder, t schema.Type) {
	id := g.types[t.ID()].mermaidID
	for ref := range t.Inherits() {
		if parent, ok := g.resolveSuper(t, ref); ok {
			b.WriteString("    " + parent.mermaidID + " <|-- " + id + "\n")
		}
	}
	for rel := range t.Associations() {
		g.writeRelationEdge(b, id, rel, "-->")
	}
	for rel := range t.Compositions() {
		g.writeRelationEdge(b, id, rel, "*--")
	}
}

// writeRelationEdge writes one labelled relation edge. It skips a target absent from the document's type map.
func (g *generator) writeRelationEdge(b *strings.Builder, ownerID string, rel schema.Relation, arrow string) {
	target, ok := g.types[rel.TargetID()]
	if !ok {
		return
	}
	label := mermaidChars(rel.Name() + " (" + multiplicity(rel.IsOptional(), rel.IsMany()) + ")")
	b.WriteString("    " + ownerID + " " + arrow + " " + target.mermaidID + " : " + label + "\n")
}

// kindLabel returns the diagram member label for a constraint: a named DataType's name, or else the bare
// ConstraintKind word.
func kindLabel(c schema.Constraint) string {
	if alias, ok := c.(schema.AliasConstraint); ok {
		return alias.String()
	}
	return c.Kind().String()
}

// jsSpace is the set a JavaScript regular expression's \s matches, which is how Mermaid's lexer reads white
// space.
const jsSpace = "\t\n\v\f\r \u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

// The line forms the emitter writes, a subset of Mermaid's class-diagram grammar from 10.1.0 on and stricter
// than it.
var (
	mermaidEntity     = regexp.MustCompile(`#\w+;`)
	mermaidNumeric    = regexp.MustCompile(`^\d+$`)
	diagramClassLine  = regexp.MustCompile(`^    class [A-Za-z0-9_]+(\["[^"]*"\])?( \{)?$`)
	diagramEdgeLine   = regexp.MustCompile(`^    [A-Za-z0-9_]+ (<\|--|-->|\*--) [A-Za-z0-9_]+( : [^:;]+)?$`)
	diagramMemberLine = regexp.MustCompile(`^        [^{}]+$`)
	// Mermaid's direction rule reads white space across line breaks, so the keyword can start a later line.
	directionFrom = regexp.MustCompile(`^[^\n]*direction[` + jsSpace + `]+(TB|BT|RL|LR)`)
)

// encodeEntities replaces each entity code as Mermaid's render does before it parses a diagram. No
// placeholder holds white space or joins letters around it.
func encodeEntities(body string) string {
	return mermaidEntity.ReplaceAllStringFunc(body, func(code string) string {
		inner := code[1 : len(code)-1]
		if mermaidNumeric.MatchString(inner) {
			return "ﬂ°°" + inner + "¶ß"
		}
		return "ﬂ°" + inner + "¶ß"
	})
}

// checkDiagram reports a line of the diagram's body that is no form the emitter writes, or a class body left
// open. It also refuses "%%", which Mermaid's render reads as a directive or a comment, and a direction
// statement outside a class body.
func checkDiagram(body string) error {
	encoded := strings.TrimSuffix(encodeEntities(body), "\n")
	lines := strings.Split(encoded, "\n")
	written := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
	if len(lines) < 2 || lines[0] != "classDiagram" || lines[1] != "    direction TB" {
		return errors.New("the class diagram does not open with its header lines")
	}
	inClass := false
	at := len(lines[0]) + 1 + len(lines[1]) + 1
	for i, line := range lines[2:] {
		ok := false
		switch {
		case strings.Contains(line, "%%"), !inClass && directionFrom.MatchString(encoded[at:]):
		case inClass && line == "    }":
			inClass, ok = false, true
		case inClass:
			ok = diagramMemberLine.MatchString(line)
		case diagramClassLine.MatchString(line):
			inClass, ok = strings.HasSuffix(line, " {"), true
		default:
			ok = diagramEdgeLine.MatchString(line)
		}
		if !ok {
			return fmt.Errorf("class diagram line %q is not a form the emitter writes", written[i+2])
		}
		at += len(line) + 1
	}
	if inClass {
		return errors.New("the class diagram leaves a class body open")
	}
	return nil
}
