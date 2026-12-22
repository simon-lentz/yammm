package cypher

import (
	"iter"

	"github.com/simon-lentz/yammm/schema"
)

// nodeTypes yields the non-abstract types of the import closure of s. Every generator, the write path and
// [Config.Ownership] walk it, since one that walked less would make a plan drop an object another writes.
func nodeTypes(s schema.Schema) iter.Seq[schema.Type] {
	return func(yield func(schema.Type) bool) {
		for member := range s.Closure() {
			for t := range member.Types() {
				if t.Kind() != schema.TypeAbstract && !yield(t) {
					return
				}
			}
		}
	}
}

// relationship is one relationship type the closure's types write, and each association and composition that
// writes it, once each, in walk order.
type relationship struct {
	name      string
	relations []schema.Relation
}

// relationships returns each relationship type the [nodeTypes] of s write, in the order the walk first reaches
// it. A relation's name is never namespaced, so every relation of one name in the closure writes one type.
func relationships(s schema.Schema) []relationship {
	var out []relationship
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
			out = append(out, relationship{name: r.Name()})
		}
		out[i].relations = append(out[i].relations, r)
	}
	for t := range nodeTypes(s) {
		for r := range t.AllAssociations() {
			add(r)
		}
		for r := range t.AllCompositions() {
			add(r)
		}
	}
	return out
}
