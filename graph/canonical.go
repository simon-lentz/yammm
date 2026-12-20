package graph

import (
	"iter"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/value"
	"github.com/simon-lentz/yammm/schema"
)

// canonicalizer rewrites property values, and addresses a caller looks up, into the form a validator stores.
// Its maps hold each declared property and key position that has such a form, and nothing writes them after
// construction.
type canonicalizer struct {
	byType    map[schema.TypeID][]schema.Property
	byEdge    map[edgeKey][]schema.Property
	byKeyType map[schema.TypeID][]keyPosition
	inactive  bool
}

// keyPosition is one primary-key component whose kind has a canonical form, by its index in the key.
type keyPosition struct {
	index int
	prop  schema.Property
}

// edgeKey addresses a relation by the source type that declares it.
type edgeKey struct {
	source   schema.TypeID
	relation string
}

// newCanonicalizer walks every type in the closure of s, which is not zero.
func newCanonicalizer(s schema.Schema) *canonicalizer {
	c := &canonicalizer{
		byType:    make(map[schema.TypeID][]schema.Property),
		byEdge:    make(map[edgeKey][]schema.Property),
		byKeyType: make(map[schema.TypeID][]keyPosition),
		inactive:  true,
	}
	for sc := range s.Closure() {
		for t := range sc.Types() {
			id := t.ID()
			var props []schema.Property
			for p := range t.AllProperties() {
				if value.Canonicalizes(p.Constraint()) {
					props = append(props, p)
				}
			}
			c.byType[id] = props
			var positions []keyPosition
			i := 0
			for pk := range t.PrimaryKeys() {
				if value.Canonicalizes(pk.Constraint()) {
					positions = append(positions, keyPosition{index: i, prop: pk})
				}
				i++
			}
			c.byKeyType[id] = positions
			c.inactive = c.inactive && len(props) == 0 && len(positions) == 0
			for _, rels := range []iterRelations{t.AllAssociations(), t.AllCompositions()} {
				for rel := range rels {
					var eps []schema.Property
					for p := range rel.Properties() {
						if value.Canonicalizes(p.Constraint()) {
							eps = append(eps, p)
						}
					}
					c.byEdge[edgeKey{source: id, relation: rel.Name()}] = eps
					c.inactive = c.inactive && len(eps) == 0
				}
			}
		}
	}
	return c
}

type iterRelations = iter.Seq[schema.Relation]

// typeProps returns the declared properties of id whose kind canonicalizes.
func (c *canonicalizer) typeProps(id schema.TypeID) []schema.Property {
	return c.byType[id]
}

func (c *canonicalizer) edgeProps(source schema.TypeID, relation string) []schema.Property {
	return c.byEdge[edgeKey{source: source, relation: relation}]
}

func (c *canonicalizer) keyPositions(id schema.TypeID) []keyPosition {
	return c.byKeyType[id]
}

// address renders a [FormatKey] address as the index holds it. A key with no canonicalizing position, or one
// [ParseKey] refuses, is returned as spelled, and so is a component its constraint cannot render.
func (c *canonicalizer) address(id schema.TypeID, key string) string {
	positions := c.keyPositions(id)
	if len(positions) == 0 {
		return key
	}
	components, err := ParseKey(key)
	if err != nil {
		return key
	}
	for _, pos := range positions {
		if pos.index >= len(components) {
			break
		}
		if canonical, err := value.Canonical(components[pos.index], pos.prop.Constraint()); err == nil {
			components[pos.index] = canonical
		}
	}
	return FormatKey(components...)
}

// apply rewrites the properties named by ps. A value its constraint cannot render stays as it is, since a
// document read without revalidation must still load.
func apply(props immutable.Properties, ps []schema.Property) immutable.Properties {
	if len(ps) == 0 || props.Len() == 0 {
		return props
	}
	var m map[string]any
	for _, p := range ps {
		if _, ok := props.Get(p.Name()); !ok {
			continue
		}
		if m == nil {
			m = props.Clone()
		}
		if canonical, err := value.Canonical(m[p.Name()], p.Constraint()); err == nil {
			m[p.Name()] = canonical
		}
	}
	if m == nil {
		return props
	}
	return immutable.WrapProperties(m)
}

// instance rewrites the properties of an instance and of its composed children. Its key stays as the document
// wrote it.
func (c *canonicalizer) instance(ip snapparts.Instance) snapparts.Instance {
	if c.inactive {
		return ip
	}
	ip.Properties = apply(ip.Properties, c.typeProps(ip.TypeID))

	if len(ip.Composed) > 0 {
		composed := make(map[string][]snapparts.Instance, len(ip.Composed))
		for rel, children := range ip.Composed {
			out := make([]snapparts.Instance, len(children))
			for i, child := range children {
				out[i] = c.instance(child)
			}
			composed[rel] = out
		}
		ip.Composed = composed
	}
	return ip
}

// edgeProperties rewrites an edge's own properties. An edge with none holds the zero Properties on every
// path, since a document's {} cannot say which empty value the writer held.
func (c *canonicalizer) edgeProperties(source schema.TypeID, relation string, props immutable.Properties) immutable.Properties {
	if props.Len() == 0 {
		return immutable.Properties{}
	}
	return apply(props, c.edgeProps(source, relation))
}
