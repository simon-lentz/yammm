package schema

import (
	"iter"
	"slices"

	"github.com/simon-lentz/yammm/location"
)

// Closure returns this schema followed by every transitively imported schema, each once. The order is
// breadth-first over each schema's imports in declaration order, so it is deterministic.
func (s Schema) Closure() iter.Seq[Schema] {
	s.ensureClosure()
	return slices.Values(s.closure)
}

// TypeByID returns the type with the given identity from anywhere in this schema's import closure
// ([Schema.Closure]). A zero or unknown TypeID returns false.
func (s Schema) TypeByID(id TypeID) (Type, bool) {
	s.ensureClosure()
	t, ok := s.typeByID[id]
	return t, ok
}

// ensureClosure waits for first use because import wiring ([Import.setSchema]) completes after each schema's
// own completion.
func (s Schema) ensureClosure() {
	s.closureOnce.Do(func() {
		var closure []Schema
		seen := map[location.SourceID]bool{}
		queue := []Schema{s}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			if seen[cur.SourceID()] {
				continue
			}
			seen[cur.SourceID()] = true
			closure = append(closure, cur)
			for _, imp := range cur.imports {
				queue = append(queue, imp.Schema())
			}
		}

		typeByID := make(map[TypeID]Type)
		for _, sc := range closure {
			for _, t := range sc.types {
				typeByID[t.ID()] = t
			}
		}

		s.closure = closure
		s.typeByID = typeByID
	})
}
