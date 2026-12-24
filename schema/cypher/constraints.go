package cypher

import (
	"fmt"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/schema"
)

// ComposedKeyProperty is the property that holds a part node's composed path, its identity. A part's declared
// primary key is unique among its siblings alone, so it cannot key the node. No declared property begins with
// an underscore, so none has this name.
const ComposedKeyProperty = "_composed_key"

// Constraint is the uniqueness constraint over one label's key.
type Constraint struct {
	Name       string
	Label      string
	Properties []string
	Statement  string
}

// Constraints returns one uniqueness constraint for each label of s: over the type's primary key, or over
// [ComposedKeyProperty] for a part. A refused schema returns nil beside a *[diagnostic.ResultError]. It panics
// on a zero s.
func (c Config) Constraints(s schema.Schema) ([]Constraint, error) {
	if s.IsZero() {
		panic("cypher.Config.Constraints: zero Schema")
	}
	if err := c.Check(); err != nil {
		return nil, fmt.Errorf("cypher.Config.Constraints: %w", err)
	}
	if err := c.CheckIdentifiers(s); err != nil {
		return nil, err
	}
	var constraints []Constraint
	for t, label := range c.Labels(s) {
		properties := keyProperties(t)
		constraints = append(constraints, Constraint{Name: label + "_" + strings.Join(properties, "_") + "_unique", Label: label, Properties: properties})
	}
	disambiguateConstraintNames(constraints)
	for i, con := range constraints {
		constraints[i].Statement = con.createStatement()
	}
	return constraints, nil
}

// keyProperties never returns a part's declared primary key. It is unique among siblings alone, so a uniqueness
// constraint over it would reject legal data.
func keyProperties(t schema.Type) []string {
	if t.Kind() == schema.TypePart {
		return []string{ComposedKeyProperty}
	}
	var names []string
	for pk := range t.PrimaryKeys() {
		names = append(names, pk.Name())
	}
	return names
}

func (con Constraint) createStatement() string {
	refs := make([]string, len(con.Properties))
	for i, p := range con.Properties {
		refs[i] = nodeProperty(p)
	}
	key := strings.Join(refs, ", ")
	if len(refs) > 1 {
		key = "(" + key + ")"
	}
	return "CREATE CONSTRAINT " + QuoteIdentifier(con.Name) + " IF NOT EXISTS FOR (n:" + QuoteIdentifier(con.Label) + ") REQUIRE " + key + " IS UNIQUE"
}

func nodeProperty(name string) string {
	return "n." + QuoteIdentifier(name)
}

// disambiguateConstraintNames adds a digest to each name two constraints share, as [disambiguateIndexNames]
// does. A name joins parts that can hold underscores, so two definitions can spell one.
func disambiguateConstraintNames(constraints []Constraint) {
	counts := make(map[string]int, len(constraints))
	for _, c := range constraints {
		counts[c.Name]++
	}
	taken := make(map[string]bool)
	for i, c := range constraints {
		if counts[c.Name] == 1 {
			continue
		}
		// The digest reads the properties sorted, since their order is no part of what a constraint constrains.
		key := identityKey(c.Label, "NODE_PROPERTY_UNIQUENESS", slices.Sorted(slices.Values(c.Properties)))
		constraints[i].Name = uniqueDigestName(c.Name, key, taken)
		taken[constraints[i].Name] = true
	}
}
