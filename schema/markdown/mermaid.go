package markdown

import (
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/internal/parse"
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
	label := mermaidChars(rel.Name() + " (" + parse.Multiplicity(rel.IsOptional(), rel.IsMany()) + ")")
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
