package gogen

import (
	"fmt"
	"strconv"

	"github.com/simon-lentz/yammm/schema"
)

// graphNames holds what [WithLabels] writes a constant for, in closure order then declaration order: each
// non-abstract type, and one relation for each relation name that such a type declares or inherits.
type graphNames struct {
	types []schema.Type
	rels  []schema.Relation
}

func graphNamesOf(types []schema.Type) graphNames {
	var out graphNames
	seen := map[string]bool{}
	add := func(rel schema.Relation) {
		if !seen[rel.Name()] {
			seen[rel.Name()] = true
			out.rels = append(out.rels, rel)
		}
	}
	for _, t := range types {
		if t.Kind() == schema.TypeAbstract {
			continue
		}
		out.types = append(out.types, t)
		for rel := range t.AllAssociations() {
			add(rel)
		}
		for rel := range t.AllCompositions() {
			add(rel)
		}
	}
	return out
}

// emitLabels writes the constants of [WithLabels].
func (g *generator) emitLabels() {
	if len(g.written.types) > 0 {
		g.buf.WriteString("// The label of each type's nodes.\nconst (\n")
		for _, t := range g.written.types {
			fmt.Fprintf(g.buf, "%s = %s\n", g.names.labels[t.ID()], strconv.Quote(g.label(t)))
		}
		g.buf.WriteString(")\n\n")
	}
	if len(g.written.rels) > 0 {
		g.buf.WriteString("// The type of each relationship.\nconst (\n")
		for _, rel := range g.written.rels {
			fmt.Fprintf(g.buf, "%s = %s\n", g.names.rels[rel.Name()], strconv.Quote(rel.Name()))
		}
		g.buf.WriteString(")\n\n")
	}
}
