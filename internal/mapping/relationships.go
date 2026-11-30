package mapping

import (
	"iter"

	"github.com/simon-lentz/yammm/schema"
)

// Types yields the non-abstract types of s and of every schema in its import
// closure, in closure order then schema declaration order: every type a node is
// written for. [Labels.LabeledTypes] and [Relationships] walk it.
func Types(s schema.Schema) iter.Seq[schema.Type] {
	return func(yield func(schema.Type) bool) {
		for member := range s.Closure() {
			for t := range member.Types() {
				if !t.IsAbstract() && !yield(t) {
					return
				}
			}
		}
	}
}

// Relationship is one relationship type the closure's types write: its name as
// written, and each association and composition that writes it, each record
// once, in walk order.
type Relationship struct {
	Type      string
	Relations []schema.Relation
}

// Relationships returns each relationship type the [Types] of s write, in the
// order the walk first reaches it. The write path writes a relation's edges
// under its name as written, never namespaced, so every relation of the closure
// that one name declares writes one relationship type.
func Relationships(s schema.Schema) []Relationship {
	var out []Relationship
	at := make(map[string]int)
	seen := make(map[schema.Relation]struct{})
	add := func(r schema.Relation) {
		if _, dup := seen[r]; dup {
			return
		}
		seen[r] = struct{}{}
		i, known := at[r.Name()]
		if !known {
			i = len(out)
			at[r.Name()] = i
			out = append(out, Relationship{Type: r.Name()})
		}
		out[i].Relations = append(out[i].Relations, r)
	}
	for t := range Types(s) {
		for r := range t.AllAssociations() {
			add(r)
		}
		for r := range t.AllCompositions() {
			add(r)
		}
	}
	return out
}
