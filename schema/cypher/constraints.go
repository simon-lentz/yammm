package cypher

import (
	"fmt"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/schema"
)

// ConstraintKind is a kind of Neo4j constraint. The zero ConstraintKind names no kind.
type ConstraintKind int

const (
	ConstraintUnique  ConstraintKind = iota + 1 // A primary key, or a part's composed key
	ConstraintNotNull                           // A required property, or a part's composed key
	ConstraintType
	ConstraintNodeKey
	ConstraintRelationshipNotNull
	ConstraintRelationshipType
)

// String returns the kind's SHOW CONSTRAINTS type under CYPHER 5, and ConstraintKind(n) for any other value.
func (k ConstraintKind) String() string {
	//exhaustive:enforce
	switch k {
	case ConstraintUnique:
		return "UNIQUENESS"
	case ConstraintNotNull:
		return "NODE_PROPERTY_EXISTENCE"
	case ConstraintType:
		return "NODE_PROPERTY_TYPE"
	case ConstraintNodeKey:
		return "NODE_KEY"
	case ConstraintRelationshipNotNull:
		return "RELATIONSHIP_PROPERTY_EXISTENCE"
	case ConstraintRelationshipType:
		return "RELATIONSHIP_PROPERTY_TYPE"
	default:
		return fmt.Sprintf("ConstraintKind(%d)", int(k))
	}
}

// OnRelationship reports whether the kind constrains a relationship type rather than a node label.
func (k ConstraintKind) OnRelationship() bool {
	return k == ConstraintRelationshipNotNull || k == ConstraintRelationshipType
}

// ComposedKeyProperty is the property that holds a part node's composed path, its identity. A part's declared
// primary key is unique among its siblings alone, so it cannot key the node. No declared property begins with
// an underscore, so none has this name.
const ComposedKeyProperty = "_composed_key"

// Constraint is one Neo4j constraint that [Config.Constraints] returns.
type Constraint struct {
	Name        string
	Kind        ConstraintKind
	LabelOrType string // The node label, or a relationship kind's relationship type
	Properties  []string
	TypeExpr    string // The enforced type, as "LIST<STRING NOT NULL>"; empty for a kind that enforces none
	Statement   string
}

// Constraints generates the Neo4j 5 constraint statements for s, in a deterministic order; the package doc
// states which constraints each type gets. A refused schema returns nil beside a *[diagnostic.ResultError].
// It takes [WithWarnings], and panics on a zero s.
func (c Config) Constraints(s schema.Schema, opts ...Option) ([]Constraint, error) {
	if s.IsZero() {
		panic("cypher.Config.Constraints: zero Schema")
	}
	if err := c.Check(); err != nil {
		return nil, fmt.Errorf("cypher.Config.Constraints: %w", err)
	}
	cfg := newCallConfig(opts)
	if err := c.CheckIdentifiers(s); err != nil {
		return nil, err
	}
	collector := diagnostic.NewCollector(diagnostic.NoLimit)
	collector.RouteWarnings(cfg.warnings)

	c.warnNodeKeyDegraded(collector)

	var constraints []Constraint
	for t, label := range c.Labels(s) {
		constraints = append(constraints, c.constraintsForType(s, t, label, collector)...)
	}
	for _, rel := range relationships(s) {
		constraints = append(constraints, c.relationshipConstraints(s, rel, collector)...)
	}

	disambiguateConstraintNames(constraints)

	total := len(constraints)
	omitted := make(map[ConstraintKind]int)
	constraints = slices.DeleteFunc(constraints, func(con Constraint) bool {
		if c.Edition.CanHold(con.Kind) {
			return false
		}
		omitted[con.Kind]++
		return true
	})
	warnEditionOmitted(collector, omitted, total)

	if err := collector.Err(); err != nil {
		return nil, err
	}
	return constraints, nil
}

// constraintsForType keys a part's node on its composed path, never on its declared primary key. That key is
// unique among siblings alone, so a UNIQUE on it would reject legal data.
func (c Config) constraintsForType(s schema.Schema, t schema.Type, label string, collector *diagnostic.Collector) []Constraint {
	var constraints []Constraint

	if t.Kind() == schema.TypePart {
		constraints = append(constraints, c.composedKeyConstraints(label)...)
	} else {
		constraints = append(constraints, c.primaryKeyConstraints(t, label)...)
	}

	constraints = append(constraints, c.notNullConstraints(t, label)...)

	// Runs under every setting: it also judges each list's element.
	constraints = append(constraints, c.listTypeConstraints(s, t, label, collector)...)
	return append(constraints, c.scalarTypeConstraints(t, label)...)
}

// useNodeKeyConstraints is the one source of whether a primary key is a NODE KEY. If the emitters that choose
// the kind and skip the key's NOT NULL disagreed, a Community key would lose its UNIQUE too.
func (c Config) useNodeKeyConstraints() bool {
	return c.NodeKeys && c.Edition.CanHold(ConstraintNodeKey)
}

func (c Config) warnNodeKeyDegraded(collector *diagnostic.Collector) {
	if !c.NodeKeys || c.useNodeKeyConstraints() {
		return
	}
	issue := diagnostic.NewIssue(diagnostic.Warning, W_NEO4J_NODE_KEY_UNSUPPORTED,
		"NODE KEY constraints require Neo4j Enterprise; emitting UNIQUE for primary keys instead").
		WithDetail(diagnostic.DetailKeyFormat, "neo4j").
		WithDetail(diagnostic.DetailKeyDetail,
			"Community edition supports UNIQUE constraints only, so primary keys are enforced "+
				"as unique but not as NOT NULL. Target Enterprise to emit NODE KEY.").
		Build()
	collector.Collect(issue)
}

// warnEditionOmitted reports, once per call, how many constraints of each kind the edition filter dropped.
func warnEditionOmitted(collector *diagnostic.Collector, omitted map[ConstraintKind]int, total int) {
	var parts []string
	dropped := 0
	for _, k := range allConstraintKinds {
		if n := omitted[k]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, constraintKindClause(k)))
			dropped += n
		}
	}
	if dropped == 0 {
		return
	}
	issue := diagnostic.NewIssue(diagnostic.Warning, W_NEO4J_EDITION_CONSTRAINT_OMITTED,
		fmt.Sprintf("the target Neo4j edition cannot hold %d of %d constraints; omitting %s",
			dropped, total, strings.Join(parts, ", "))).
		WithDetail(diagnostic.DetailKeyFormat, "neo4j").
		WithDetail(diagnostic.DetailKeyDetail,
			"Community edition supports UNIQUE constraints only: required properties are not "+
				"enforced as NOT NULL and property types are not enforced by the server. "+
				"Target Enterprise to emit them.").
		Build()
	collector.Collect(issue)
}

// constraintKindClause renders a kind in DDL vocabulary, not the SHOW CONSTRAINTS type String returns.
func constraintKindClause(k ConstraintKind) string {
	//exhaustive:enforce
	switch k {
	case ConstraintUnique:
		return "UNIQUE"
	case ConstraintNotNull:
		return "NOT NULL"
	case ConstraintType:
		return "PROPERTY_TYPE"
	case ConstraintNodeKey:
		return "NODE KEY"
	case ConstraintRelationshipNotNull:
		return "relationship NOT NULL"
	case ConstraintRelationshipType:
		return "relationship PROPERTY_TYPE"
	default:
		return k.String()
	}
}

func (c Config) primaryKeyConstraints(t schema.Type, label string) []Constraint {
	pks := slices.Collect(t.PrimaryKeys())

	kind := ConstraintUnique
	suffix := "IS UNIQUE"
	if c.useNodeKeyConstraints() {
		kind = ConstraintNodeKey
		suffix = "IS NODE KEY"
	}

	pkNames := make([]string, len(pks))
	for i, pk := range pks {
		pkNames[i] = pk.Name()
	}

	var propExpr string
	if len(pkNames) == 1 {
		propExpr = nodeProperty(pkNames[0])
	} else {
		refs := make([]string, len(pkNames))
		for i, pk := range pkNames {
			refs[i] = nodeProperty(pk)
		}
		propExpr = "(" + strings.Join(refs, ", ") + ")"
	}

	stmt := c.buildStatement(label, pkNames, kind,
		fmt.Sprintf("REQUIRE %s %s", propExpr, suffix))

	return []Constraint{{
		Name:        constraintName(label, pkNames, kind),
		Kind:        kind,
		LabelOrType: label,
		Properties:  pkNames,
		Statement:   stmt,
	}}
}

// composedKeyConstraints emits UNIQUE and NOT NULL on the composed key the write path assigns to every part
// node.
func (c Config) composedKeyConstraints(label string) []Constraint {
	props := []string{ComposedKeyProperty}
	unique := c.buildStatement(label, props, ConstraintUnique,
		"REQUIRE "+nodeProperty(ComposedKeyProperty)+" IS UNIQUE")
	notNull := c.buildStatement(label, props, ConstraintNotNull,
		"REQUIRE "+nodeProperty(ComposedKeyProperty)+" IS NOT NULL")
	return []Constraint{
		{
			Name:        constraintName(label, props, ConstraintUnique),
			Kind:        ConstraintUnique,
			LabelOrType: label,
			Properties:  []string{ComposedKeyProperty},
			Statement:   unique,
		},
		{
			Name:        constraintName(label, props, ConstraintNotNull),
			Kind:        ConstraintNotNull,
			LabelOrType: label,
			Properties:  []string{ComposedKeyProperty},
			Statement:   notNull,
		},
	}
}

func (c Config) notNullConstraints(t schema.Type, label string) []Constraint {
	var constraints []Constraint

	// A NODE KEY implies its key's NOT NULL, but a part's declared key gets no NODE KEY.
	useNodeKey := c.useNodeKeyConstraints() && t.Kind() != schema.TypePart

	for prop := range t.AllProperties() {
		if !prop.IsRequired() || useNodeKey && prop.IsPrimaryKey() {
			continue
		}
		props := []string{prop.Name()}
		constraints = append(constraints, Constraint{
			Name:        constraintName(label, props, ConstraintNotNull),
			Kind:        ConstraintNotNull,
			LabelOrType: label,
			Properties:  props,
			Statement: c.buildStatement(label, props, ConstraintNotNull,
				"REQUIRE "+nodeProperty(prop.Name())+" IS NOT NULL"),
		})
	}
	return constraints
}

// listTypeConstraints generates IS :: LIST<T> constraints for List properties. It refuses a list whose
// element Neo4j cannot hold under every setting, the ones that emit no such constraint included.
func (c Config) listTypeConstraints(s schema.Schema, t schema.Type, label string, collector *diagnostic.Collector) []Constraint {
	var constraints []Constraint
	for prop := range t.AllProperties() {
		if schema.ResolveAlias(prop.Constraint()).Kind() != schema.ConstraintList {
			continue
		}
		typeExpr, err := PropertyType(prop.Constraint())
		if err != nil {
			issue := diagnostic.NewIssue(diagnostic.Error, E_NEO4J_UNSUPPORTED_TYPE,
				fmt.Sprintf("unsupported list element type for property %q on type %q: %s", prop.Name(), schema.TagForm(s, t.ID()), err)).
				WithDetail(diagnostic.DetailKeyFormat, "neo4j").
				WithDetail(diagnostic.DetailKeyType, schema.TagForm(s, t.ID())).
				WithDetail(diagnostic.DetailKeyProperty, prop.Name()).
				WithDetail(diagnostic.DetailKeyDetail, err.Error()).
				Build()
			collector.Collect(issue)
			continue
		}
		if c.typeConstraintsFor(prop.IsRequired()) {
			constraints = append(constraints, c.typeConstraint(label, prop.Name(), typeExpr))
		}
	}
	return constraints
}

// scalarTypeConstraints generates IS :: T constraints for every property that is no List.
func (c Config) scalarTypeConstraints(t schema.Type, label string) []Constraint {
	var constraints []Constraint
	for prop := range t.AllProperties() {
		if schema.ResolveAlias(prop.Constraint()).Kind() == schema.ConstraintList || !c.typeConstraintsFor(prop.IsRequired()) {
			continue
		}
		if typeExpr, err := PropertyType(prop.Constraint()); err == nil {
			constraints = append(constraints, c.typeConstraint(label, prop.Name(), typeExpr))
		}
	}
	return constraints
}

func (c Config) typeConstraint(label, prop, typeExpr string) Constraint {
	props := []string{prop}
	return Constraint{
		Name:        constraintName(label, props, ConstraintType),
		Kind:        ConstraintType,
		LabelOrType: label,
		Properties:  props,
		TypeExpr:    typeExpr,
		Statement: c.buildStatement(label, props, ConstraintType,
			"REQUIRE "+nodeProperty(prop)+" IS :: "+typeExpr),
	}
}

func (c Config) buildStatement(label string, properties []string, kind ConstraintKind, requireClause string) string {
	var b strings.Builder
	b.WriteString("CREATE CONSTRAINT ")
	b.WriteString(QuoteIdentifier(constraintName(label, properties, kind)))
	b.WriteString(" IF NOT EXISTS FOR (n:")
	b.WriteString(QuoteIdentifier(label))
	b.WriteString(") ")
	b.WriteString(requireClause)
	return b.String()
}

func nodeProperty(name string) string {
	return "n." + QuoteIdentifier(name)
}

// constraintName joins names that can hold underscores, so [disambiguateConstraintNames] settles collisions.
func constraintName(label string, properties []string, kind ConstraintKind) string {
	var suffix string
	//exhaustive:enforce
	switch kind {
	case ConstraintUnique:
		suffix = "unique"
	case ConstraintNotNull:
		suffix = "not_null"
	case ConstraintType:
		suffix = "type"
	case ConstraintNodeKey:
		suffix = "node_key"
	case ConstraintRelationshipNotNull:
		suffix = "rel_not_null"
	case ConstraintRelationshipType:
		suffix = "rel_type"
	}
	return label + "_" + strings.Join(properties, "_") + "_" + suffix
}

// disambiguateConstraintNames adds a digest to each name two constraints share or that is too long, as
// [disambiguateIndexNames] does. The name is a statement's first quoted text, so one replacement renames it.
func disambiguateConstraintNames(constraints []Constraint) {
	counts := make(map[string]int, len(constraints))
	for _, c := range constraints {
		counts[c.Name]++
	}
	taken := make(map[string]bool, len(constraints))
	for _, c := range constraints {
		if keepsName(c.Name, counts) {
			taken[c.Name] = true
		}
	}
	for i, c := range constraints {
		if keepsName(c.Name, counts) {
			continue
		}
		renamed := uniqueDigestName(c.Name, desiredSemanticKey(c), taken)
		taken[renamed] = true
		constraints[i].Name = renamed
		constraints[i].Statement = strings.Replace(c.Statement, QuoteIdentifier(c.Name), QuoteIdentifier(renamed), 1)
	}
}

// desiredSemanticKey sorts the properties, since their order is no part of what a constraint constrains.
func desiredSemanticKey(con Constraint) string {
	return identityKey(con.LabelOrType, con.Kind.String(), slices.Sorted(slices.Values(con.Properties)))
}

// allConstraintKinds lists every [ConstraintKind], in the order the omission warning counts them.
var allConstraintKinds = []ConstraintKind{
	ConstraintUnique, ConstraintNotNull, ConstraintType, ConstraintNodeKey,
	ConstraintRelationshipNotNull, ConstraintRelationshipType,
}
