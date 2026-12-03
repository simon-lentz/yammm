package cypher

import (
	"strings"

	"github.com/simon-lentz/yammm/internal/mapping"
	"github.com/simon-lentz/yammm/schema"
)

// Ownership is the set of Neo4j labels and relationship types one schema owns.
// Construct via [Config.Ownership]; the zero value and a nil pointer own
// nothing. The package doc's Ownership section says why a diff reads
// membership and never a rule applied to a label string.
type Ownership struct {
	labels map[string]struct{}
	types  map[string]struct{}
}

// Ownership returns what s owns under c: the label of every non-abstract type
// in the import closure of s, and every relationship type those types write,
// from the walk [Config.Constraints] and [Config.Indexes] take. It judges no
// label, so where [Config.CheckLabels] refuses s it still names every label. A
// zero Schema is a programmer error, and Ownership panics on one.
func (c Config) Ownership(s schema.Schema) *Ownership {
	if s.IsZero() {
		panic("cypher.Config.Ownership: zero Schema")
	}
	o := &Ownership{labels: make(map[string]struct{}), types: make(map[string]struct{})}
	for _, label := range c.labels().LabeledTypes(s) {
		o.labels[label] = struct{}{}
	}
	for _, rel := range mapping.Relationships(s) {
		o.types[rel.Type] = struct{}{}
	}
	return o
}

// Lookup returns the first of a remote object's labelsOrTypes that the set
// owns in the namespace its entityType names, and whether there is one.
// entityType is the SHOW CONSTRAINTS and SHOW INDEXES column, "NODE" or
// "RELATIONSHIP" in any case; any other value owns nothing. neo4j.Diff
// resolves each remote row it pairs this way.
func (o *Ownership) Lookup(entityType string, labelsOrTypes []string) (string, bool) {
	if o == nil {
		return "", false
	}
	var names map[string]struct{}
	switch {
	case strings.EqualFold(entityType, "NODE"):
		names = o.labels
	case strings.EqualFold(entityType, "RELATIONSHIP"):
		names = o.types
	default:
		return "", false
	}
	for _, name := range labelsOrTypes {
		if _, ok := names[name]; ok {
			return name, true
		}
	}
	return "", false
}
