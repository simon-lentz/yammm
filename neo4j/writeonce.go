package neo4j

import (
	"slices"

	"github.com/simon-lentz/yammm/schema"
)

// immutableKeysFor returns the names of t's @writeOnce properties, own and inherited, sorted. No key property
// is among them, since a load refuses @writeOnce on a primary key.
func immutableKeysFor(t schema.Type) []string {
	if t.IsZero() {
		return nil
	}
	var keys []string
	for p := range t.AllProperties() {
		if _, ok := p.Annotation("writeOnce"); !ok {
			continue
		}
		keys = append(keys, p.Name())
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}
