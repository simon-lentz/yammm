package cypher

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/schema"
)

// edgeProperty is one edge property name of a relationship type and each declaration of it, in walk order.
type edgeProperty struct {
	name  string
	decls []schema.Property
}

func edgeProperties(rel relationship) []edgeProperty {
	var out []edgeProperty
	at := make(map[string]int)
	for _, r := range rel.relations {
		for p := range r.Properties() {
			i, known := at[p.Name()]
			if !known {
				i = len(out)
				at[p.Name()] = i
				out = append(out, edgeProperty{name: p.Name()})
			}
			out[i].decls = append(out[i].decls, p)
		}
	}
	return out
}

// relationshipElement derives the element of one relationship type from every relation of the closure that writes
// it. An end takes one label, so an end with several stays open.
func (c Config) relationshipElement(s schema.Schema, rel relationship, collector *diagnostic.Collector) Element {
	e := Element{
		EntityType: entityRelationship, LabelOrType: rel.name,
		Source: c.soleLabel(s, rel.sources), Target: c.soleLabel(s, rel.targets),
	}
	for _, p := range edgeProperties(rel) {
		e.Properties = append(e.Properties, ElementProperty{
			Name: p.name, TypeExpr: edgeTypeUnion(p), Required: requiredOnType(s, rel, p, collector),
		})
	}
	return e
}

func (c Config) soleLabel(s schema.Schema, ids []schema.TypeID) string {
	if len(ids) != 1 {
		return ""
	}
	t, _ := s.TypeByID(ids[0])
	return c.Label(t)
}

// unionSeparator joins a union's members as the server writes them.
const unionSeparator = " | "

// serverTypeOrder is the order SHOW CONSTRAINTS reports a union's members in, so a generated type is the one the
// server reports.
var serverTypeOrder = []string{"BOOLEAN", "STRING", "INTEGER", "FLOAT", "DATE", "ZONED DATETIME"}

// edgeTypeUnion returns the Neo4j types p's declarations map to, as one type or a union in [serverTypeOrder].
func edgeTypeUnion(p edgeProperty) string {
	members := make([]string, 0, len(p.decls))
	for _, d := range p.decls {
		// A load refuses a List or Vector edge property, so every declaration maps to a scalar.
		t, _ := scalarType(schema.ResolveAlias(d.Constraint()))
		if !slices.Contains(members, t) {
			members = append(members, t)
		}
	}
	slices.SortFunc(members, func(a, b string) int {
		return cmp.Compare(slices.Index(serverTypeOrder, a), slices.Index(serverTypeOrder, b))
	})
	return strings.Join(members, unionSeparator)
}

// requiredOnType reports whether every relation of rel declares p required. A relation that does not, beside
// one that does, draws [W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED].
func requiredOnType(s schema.Schema, rel relationship, p edgeProperty, collector *diagnostic.Collector) bool {
	var requiring schema.Property
	for _, d := range p.decls {
		if d.IsRequired() {
			requiring = d
			break
		}
	}
	if requiring.IsZero() {
		return false
	}
	for _, r := range rel.relations {
		d, declared := r.Property(p.name)
		if declared && d.IsRequired() {
			continue
		}
		at := r.Span()
		how := "does not declare it"
		if declared {
			at, how = d.Span(), "holds it optional"
		}
		collector.Collect(diagnostic.NewIssue(diagnostic.Warning, W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED,
			fmt.Sprintf("edge property %q of relationship type %q is required in one declaration, and the relation %s declared on type %q %s; one relationship type holds one NOT NULL for every edge, so its NOT NULL is omitted",
				p.name, rel.name, r.Name(), schema.TagForm(s, r.OwnerID()), how)).
			WithSpan(at).
			WithRelated(diagnostic.RelatedInfo{Span: requiring.Span(), Message: "declared required here"}).
			WithDetail(diagnostic.DetailKeyFormat, "neo4j").
			WithDetail(diagnostic.DetailKeyRelation, rel.name).
			WithDetail(diagnostic.DetailKeyProperty, p.name).
			Build())
		return false
	}
	return true
}
