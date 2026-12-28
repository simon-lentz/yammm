package cypher

import (
	"fmt"
	"strings"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/schema"
)

// Element is one element type of a graph type: the rules that every node of a label, or every relationship of a
// type, must meet. [Config.GraphType] returns them.
type Element struct {
	EntityType     string // [EntityNode] or [EntityRelationship]
	LabelOrType    string
	Source, Target string // The label at each end of a relationship; empty where the schema has more than one
	Properties     []ElementProperty
	Statement      string // Adds the element
}

// ElementProperty is the rule an [Element] holds one property to.
type ElementProperty struct {
	Name     string
	TypeExpr string // "STRING", "LIST<STRING NOT NULL>" or "STRING | INTEGER"
	Required bool
}

// The two values of an EntityType, as the server reports them.
const (
	EntityNode         = "NODE"
	EntityRelationship = "RELATIONSHIP"
)

// GraphType returns the elements that hold a database to s, the nodes' first, since a relationship's element
// names them. On [Community], which has no graph type, it returns none and warns. A refused schema returns nil
// beside a *[diagnostic.ResultError]. It takes [WithWarnings], and panics on a zero s.
func (c Config) GraphType(s schema.Schema, opts ...Option) ([]Element, error) {
	if s.IsZero() {
		panic("cypher.Config.GraphType: zero Schema")
	}
	if err := c.Check(); err != nil {
		return nil, fmt.Errorf("cypher.Config.GraphType: %w", err)
	}
	if err := c.CheckIdentifiers(s); err != nil {
		return nil, err
	}
	collector := diagnostic.NewCollector(diagnostic.NoLimit)
	collector.RouteWarnings(newCallConfig(opts).warnings)

	var elements []Element
	for t, label := range c.Labels(s) {
		elements = append(elements, nodeElement(s, t, label, collector))
	}
	for _, rel := range relationships(s) {
		// The server refuses an element that states no rule.
		if e := c.relationshipElement(s, rel, collector); e.Source != "" || e.Target != "" || len(e.Properties) > 0 {
			elements = append(elements, e)
		}
	}
	if c.Edition == Community && len(elements) > 0 {
		warnGraphTypeOmitted(collector, len(elements))
	}
	if err := collector.Err(); err != nil {
		return nil, err
	}
	if c.Edition == Community {
		return nil, nil
	}
	for i, e := range elements {
		elements[i].Statement = alterGraphType("ADD", e.pattern())
	}
	return elements, nil
}

// nodeElement reports each property of t whose type Neo4j cannot store.
func nodeElement(s schema.Schema, t schema.Type, label string, collector *diagnostic.Collector) Element {
	e := Element{EntityType: EntityNode, LabelOrType: label}
	if t.Kind() == schema.TypePart {
		e.Properties = append(e.Properties, ElementProperty{Name: ComposedKeyProperty, TypeExpr: "STRING", Required: true})
	}
	for p := range t.AllProperties() {
		typeExpr, err := PropertyType(p.Constraint())
		if err != nil {
			collector.Collect(unsupportedType(schema.TagForm(s, t.ID()), p.Name(), err))
			continue
		}
		e.Properties = append(e.Properties, ElementProperty{Name: p.Name(), TypeExpr: typeExpr, Required: p.IsRequired()})
	}
	return e
}

func unsupportedType(typeName, property string, err error) diagnostic.Issue {
	return diagnostic.NewIssue(diagnostic.Error, E_NEO4J_UNSUPPORTED_TYPE,
		fmt.Sprintf("unsupported type for property %q on type %q: %s", property, typeName, err)).
		WithDetail(diagnostic.DetailKeyFormat, "neo4j").
		WithDetail(diagnostic.DetailKeyType, typeName).
		WithDetail(diagnostic.DetailKeyProperty, property).
		WithDetail(diagnostic.DetailKeyDetail, err.Error()).
		Build()
}

func warnGraphTypeOmitted(collector *diagnostic.Collector, omitted int) {
	collector.Collect(diagnostic.NewIssue(diagnostic.Warning, W_NEO4J_EDITION_CONSTRAINT_OMITTED,
		fmt.Sprintf("the target Neo4j edition has no graph type; omitting %d element(s)", omitted)).
		WithDetail(diagnostic.DetailKeyFormat, "neo4j").
		WithDetail(diagnostic.DetailKeyDetail,
			"Community edition holds uniqueness constraints and indexes only: the server enforces no required "+
				"property, no property type and no relationship end. Target Enterprise to emit them.").
		Build())
}

// AlterStatement returns the Cypher that gives the element of e's label or relationship type the rules of e. The
// server refuses it when no such element exists.
func (e Element) AlterStatement() string {
	return alterGraphType("ALTER", e.pattern())
}

// DropStatement returns the Cypher that removes the element.
func (e Element) DropStatement() string {
	return DropElementStatement(e.EntityType, e.LabelOrType)
}

// DropElementStatement returns the Cypher that removes the element of a label, or of a relationship type when
// entityType is [EntityRelationship] in any case. The server refuses it for a label that a relationship's element names.
func DropElementStatement(entityType, labelOrType string) string {
	e := Element{EntityType: EntityNode, LabelOrType: labelOrType}
	if strings.EqualFold(entityType, EntityRelationship) {
		e.EntityType = EntityRelationship
	}
	return alterGraphType("DROP", e.pattern())
}

// alterGraphType names the Cypher version, since a database's default language can be one with no graph type.
func alterGraphType(verb, pattern string) string {
	return "CYPHER 25 ALTER CURRENT GRAPH TYPE " + verb + " { " + pattern + " }"
}

func (e Element) pattern() string {
	rules := ":" + QuoteIdentifier(e.LabelOrType) + " =>"
	if len(e.Properties) > 0 {
		clauses := make([]string, len(e.Properties))
		for i, p := range e.Properties {
			clauses[i] = p.clause()
		}
		rules += " {" + strings.Join(clauses, ", ") + "}"
	}
	if e.EntityType == EntityNode {
		return "(" + rules + ")"
	}
	return endPattern(e.Source) + "-[" + rules + "]->" + endPattern(e.Target)
}

func endPattern(label string) string {
	if label == "" {
		return "()"
	}
	return "(:" + QuoteIdentifier(label) + " =>)"
}

// clause puts NOT NULL on each member of a union, where the server requires it.
func (p ElementProperty) clause() string {
	typeExpr := p.TypeExpr
	if p.Required {
		typeExpr = strings.Join(unionMembers(typeExpr), " NOT NULL"+unionSeparator) + " NOT NULL"
	}
	return QuoteIdentifier(p.Name) + " :: " + typeExpr
}

// unionMembers splits typeExpr at each "|" that is not inside a LIST<...>.
func unionMembers(typeExpr string) []string {
	var members []string
	depth, start := 0, 0
	for i, c := range typeExpr {
		switch c {
		case '<':
			depth++
		case '>':
			depth--
		case '|':
			if depth == 0 {
				members = append(members, strings.TrimSpace(typeExpr[start:i]))
				start = i + 1
			}
		}
	}
	return append(members, strings.TrimSpace(typeExpr[start:]))
}
