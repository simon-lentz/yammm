package cypher

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/mapping"
	"github.com/simon-lentz/yammm/schema"
)

// edgeProperty is one edge property name of a relationship type and each
// declaration of it, one per relation that declares it, in walk order.
type edgeProperty struct {
	name  string
	decls []schema.Property
}

// edgeProperties gathers the edge properties of rel's relations by name, in the
// order the walk first reaches each name.
func edgeProperties(rel mapping.Relationship) []edgeProperty {
	var out []edgeProperty
	at := make(map[string]int)
	for _, r := range rel.Relations {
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

// relationshipConstraints derives the constraints of one relationship type from
// every relation of the closure that writes it. A property is required on the
// type only when every one of those relations declares it required: an edge of
// a relation that omits it, or holds it optional, can be written without it.
// Its type constraint admits the type of every declaration.
func (c Config) relationshipConstraints(s schema.Schema, rel mapping.Relationship, collector *diag.Collector) []Constraint {
	var notNull, typed []Constraint
	for _, p := range edgeProperties(rel) {
		required := requiredOnType(s, rel, p, collector)
		if required {
			notNull = append(notNull, relationshipConstraint(rel.Type, p.name, ConstraintRelationshipNotNull, ""))
		}
		if c.typeConstraintsFor(required) {
			typed = append(typed, relationshipConstraint(rel.Type, p.name, ConstraintRelationshipType, edgeTypeUnion(p)))
		}
	}
	return append(notNull, typed...)
}

// serverTypeOrder is the order Neo4j writes a union's members in, as SHOW
// CONSTRAINTS reads it back on 5.26 and 2026.05. An edge property's union is
// emitted in it, so the statement generated is the statement the server reports.
var serverTypeOrder = []string{"BOOLEAN", "STRING", "INTEGER", "FLOAT", "DATE", "ZONED DATETIME"}

// edgeTypeUnion returns the Neo4j types p's declarations map to, as one type
// or a union in [serverTypeOrder]. One relationship type holds the edges of
// every relation that writes it, so its constraint admits each declaration's
// type; an Enum and a String are one STRING.
func edgeTypeUnion(p edgeProperty) string {
	members := make([]string, 0, len(p.decls))
	for _, d := range p.decls {
		// A load refuses a List or Vector edge property (E_INVALID_EDGE_PROPERTY_TYPE),
		// so every declaration a loaded schema holds maps to a scalar.
		t, _ := neo4jScalarType(d.Constraint())
		if !slices.Contains(members, t) {
			members = append(members, t)
		}
	}
	slices.SortFunc(members, func(a, b string) int {
		return cmp.Compare(slices.Index(serverTypeOrder, a), slices.Index(serverTypeOrder, b))
	})
	return strings.Join(members, " | ")
}

// requiredOnType reports whether every relation of rel declares p required. A
// relation that does not, beside one that does, draws
// [W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED], which names its declaring type as s
// reads it ([schema.TagForm]).
func requiredOnType(s schema.Schema, rel mapping.Relationship, p edgeProperty, collector *diag.Collector) bool {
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
	for _, r := range rel.Relations {
		d, declared := r.Property(p.name)
		if declared && d.IsRequired() {
			continue
		}
		at := r.Span()
		how := "does not declare it"
		if declared {
			at, how = d.Span(), "holds it optional"
		}
		collector.Collect(diag.NewIssue(diag.Warning, W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED,
			fmt.Sprintf("edge property %q of relationship type %q is required in one declaration, and the relation %s declared on type %q %s; one relationship type holds one NOT NULL for every edge, so its NOT NULL is omitted",
				p.name, rel.Type, r.Name(), schema.TagForm(s, r.OwnerID()), how)).
			WithSpan(at).
			WithRelated(diag.RelatedInfo{Span: requiring.Span(), Message: "declared required here"}).
			WithDetail(diag.DetailKeyFormat, "neo4j").
			WithDetail(diag.DetailKeyRelationName, rel.Type).
			WithDetail(diag.DetailKeyPropertyName, p.name).
			Build())
		return false
	}
	return true
}

// relationshipConstraint builds one constraint of a relationship kind on prop
// of relType, every name quoted.
func relationshipConstraint(relType, prop string, kind ConstraintKind, typeExpr string) Constraint {
	props := []string{prop}
	require := "IS NOT NULL"
	if kind == ConstraintRelationshipType {
		require = "IS :: " + typeExpr
	}
	name := constraintName(relType, props, kind)
	return Constraint{
		Name:        name,
		Kind:        kind,
		LabelOrType: relType,
		Properties:  props,
		TypeExpr:    typeExpr,
		Statement: "CREATE CONSTRAINT " + mapping.QuoteIdentifier(name) +
			" IF NOT EXISTS FOR ()-[r:" + mapping.QuoteIdentifier(relType) + "]-() REQUIRE r." +
			mapping.QuoteIdentifier(prop) + " " + require,
	}
}
