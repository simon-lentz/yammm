package cypher

import (
	"iter"
	"slices"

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

// relationship is one relationship type the closure's types write, with each association and composition that
// writes it and each type at either end, once each, in walk order.
type relationship struct {
	name             string
	relations        []schema.Relation
	sources, targets []schema.TypeID
}

// relationships returns each relationship type the [nodeTypes] of s write, in the order the walk first reaches
// it. A relation's name is never namespaced, so every relation of one name in the closure writes one type.
func relationships(s schema.Schema) []relationship {
	var out []relationship
	at := make(map[string]int)
	add := func(t schema.Type, r schema.Relation) {
		i, known := at[r.Name()]
		if !known {
			i = len(out)
			at[r.Name()] = i
			out = append(out, relationship{name: r.Name()})
		}
		rel := &out[i]
		rel.relations = appendNew(rel.relations, r)
		rel.sources = appendNew(rel.sources, t.ID())
		rel.targets = appendNew(rel.targets, r.TargetID())
	}
	for t := range nodeTypes(s) {
		for r := range t.AllAssociations() {
			add(t, r)
		}
		for r := range t.AllCompositions() {
			add(t, r)
		}
	}
	return out
}

func appendNew[T comparable](list []T, v T) []T {
	if slices.Contains(list, v) {
		return list
	}
	return append(list, v)
}
