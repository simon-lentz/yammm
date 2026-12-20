package neo4j

import (
	"slices"

	"github.com/simon-lentz/yammm/schema"
)

// writeOnceNames returns the names of t's @writeOnce properties, own and inherited, sorted. No key property
// is among them, since a load refuses @writeOnce on a primary key.
func writeOnceNames(t schema.Type) []string {
	var names []string
	for p := range t.AllProperties() {
		if _, ok := p.Annotation("writeOnce"); ok {
			names = append(names, p.Name())
		}
	}
	slices.Sort(names)
	return names
}
