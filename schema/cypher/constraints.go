package cypher

import (
	"fmt"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/mapping"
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
	if s := constraintKindToRemoteType(k); s != mapping.UnknownRemoteType {
		return s
	}
	return fmt.Sprintf("ConstraintKind(%d)", int(k))
}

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
// states which constraints each type gets. A refused schema returns nil beside a *[diag.ResultError]. It
// takes [WithWarnings], and panics on a zero s.
func (c Config) Constraints(s schema.Schema, opts ...Option) ([]Constraint, error) {
	if s.IsZero() {
		panic("cypher.Config.Constraints: zero Schema")
	}
	if err := c.check("cypher.Config.Constraints"); err != nil {
		return nil, err
	}
	cfg := newCallConfig(opts)
	if err := c.CheckLabels(s); err != nil {
		return nil, err
	}
	collector := diag.NewCollector(diag.NoLimit)
	collector.RouteWarnings(cfg.warnings)

	c.warnNodeKeyDegraded(collector)

	var constraints []Constraint
	for t, label := range c.labels().LabeledTypes(s) {
		constraints = append(constraints, c.constraintsForType(s, t, label, collector)...)
	}
	for _, rel := range mapping.Relationships(s) {
		constraints = append(constraints, c.relationshipConstraints(s, rel, collector)...)
	}

	disambiguateConstraintNames(constraints)

	// The neo4j package's diff decides declarability by the same list.
	if kinds := c.declarableConstraintKinds(); len(kinds) < len(allConstraintKinds) {
		filtered := make([]Constraint, 0, len(constraints))
		omitted := make(map[ConstraintKind]int, len(allConstraintKinds))
		for _, con := range constraints {
			if slices.Contains(kinds, con.Kind) {
				filtered = append(filtered, con)
				continue
			}
			omitted[con.Kind]++
		}
		warnEditionOmitted(collector, omitted, len(constraints))
		constraints = filtered
	}

	if err := collector.Err(); err != nil {
		return nil, err
	}
	return constraints, nil
}

// constraintsForType keys a part's node on its composed path, never on its declared primary key. That key is
// unique among siblings alone, so a UNIQUE on it would reject legal data.
func (c Config) constraintsForType(s schema.Schema, t schema.Type, label string, collector *diag.Collector) []Constraint {
	var constraints []Constraint

	if t.IsPart() {
		constraints = append(constraints, c.composedKeyConstraints(label)...)
	} else {
		constraints = append(constraints, c.primaryKeyConstraints(t, label)...)
	}

	constraints = append(constraints, c.notNullConstraints(t, label)...)

	// Runs under every setting: it also judges each list's element.
	constraints = append(constraints, c.listTypeConstraints(s, t, label, collector)...)
	if c.TypeConstraints != NoProperties {
		constraints = append(constraints, c.scalarTypeConstraints(t, label)...)
	}

	return constraints
}

// useNodeKeyConstraints is the one source of whether a primary key is a NODE KEY. If the emitters that choose
// the kind and skip the key's NOT NULL disagreed, a Community key would lose its UNIQUE too.
func (c Config) useNodeKeyConstraints() bool {
	return c.NodeKeys && !c.community()
}

func (c Config) warnNodeKeyDegraded(collector *diag.Collector) {
	if !c.NodeKeys || c.useNodeKeyConstraints() {
		return
	}
	issue := diag.NewIssue(diag.Warning, W_NEO4J_NODE_KEY_UNSUPPORTED,
		"NODE KEY constraints require Neo4j Enterprise; emitting UNIQUE for primary keys instead").
		WithDetail(diag.DetailKeyFormat, "neo4j").
		WithDetail(diag.DetailKeyDetail,
			"Community edition supports UNIQUE constraints only, so primary keys are enforced "+
				"as unique but not as NOT NULL. Target Enterprise to emit NODE KEY.").
		Build()
	collector.Collect(issue)
}

// warnEditionOmitted reports, once per call, how many constraints of each kind the edition filter dropped.
func warnEditionOmitted(collector *diag.Collector, omitted map[ConstraintKind]int, total int) {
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
	issue := diag.NewIssue(diag.Warning, W_NEO4J_EDITION_CONSTRAINT_OMITTED,
		fmt.Sprintf("the target Neo4j edition cannot hold %d of %d constraints; omitting %s",
			dropped, total, strings.Join(parts, ", "))).
		WithDetail(diag.DetailKeyFormat, "neo4j").
		WithDetail(diag.DetailKeyDetail,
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
	if len(pks) == 0 {
		return nil
	}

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
	props := []string{mapping.ComposedKeyProp}
	unique := c.buildStatement(label, props, ConstraintUnique,
		"REQUIRE "+nodeProperty(mapping.ComposedKeyProp)+" IS UNIQUE")
	notNull := c.buildStatement(label, props, ConstraintNotNull,
		"REQUIRE "+nodeProperty(mapping.ComposedKeyProp)+" IS NOT NULL")
	return []Constraint{
		{
			Name:        constraintName(label, props, ConstraintUnique),
			Kind:        ConstraintUnique,
			LabelOrType: label,
			Properties:  []string{mapping.ComposedKeyProp},
			Statement:   unique,
		},
		{
			Name:        constraintName(label, props, ConstraintNotNull),
			Kind:        ConstraintNotNull,
			LabelOrType: label,
			Properties:  []string{mapping.ComposedKeyProp},
			Statement:   notNull,
		},
	}
}

func (c Config) notNullConstraints(t schema.Type, label string) []Constraint {
	var constraints []Constraint
	seen := make(map[string]struct{})

	// A NODE KEY implies its key's NOT NULL, but a part's declared key gets no NODE KEY.
	useNodeKey := c.useNodeKeyConstraints() && !t.IsPart()
	pkNames := make(map[string]struct{})
	if useNodeKey {
		for pk := range t.PrimaryKeys() {
			pkNames[pk.Name()] = struct{}{}
		}
	}

	for prop := range t.AllProperties() {
		propName := prop.Name()
		if propName == "" || !prop.IsRequired() {
			continue
		}
		if _, exists := seen[propName]; exists {
			continue
		}
		if useNodeKey {
			if _, isPK := pkNames[propName]; isPK {
				continue
			}
		}
		seen[propName] = struct{}{}

		props := []string{propName}
		stmt := c.buildStatement(label, props, ConstraintNotNull,
			"REQUIRE "+nodeProperty(propName)+" IS NOT NULL")

		constraints = append(constraints, Constraint{
			Name:        constraintName(label, props, ConstraintNotNull),
			Kind:        ConstraintNotNull,
			LabelOrType: label,
			Properties:  props,
			Statement:   stmt,
		})
	}
	return constraints
}

// listTypeConstraints generates IS :: LIST<T> constraints for List properties. It refuses a list whose
// element Neo4j cannot hold under every setting, the ones that emit no such constraint included.
func (c Config) listTypeConstraints(s schema.Schema, t schema.Type, label string, collector *diag.Collector) []Constraint {
	var constraints []Constraint
	seen := make(map[string]struct{})

	for prop := range t.AllProperties() {
		propName := prop.Name()
		if propName == "" {
			continue
		}
		if _, exists := seen[propName]; exists {
			continue
		}
		pc := schema.ResolveAlias(prop.Constraint())
		lc, ok := pc.(schema.ListConstraint)
		if !ok {
			continue
		}

		elemType, err := mapping.ListElementType(lc.Element())
		if err != nil {
			issue := diag.NewIssue(diag.Error, E_NEO4J_UNSUPPORTED_TYPE,
				fmt.Sprintf("unsupported list element type for property %q on type %q: %s", propName, schema.TagForm(s, t.ID()), err)).
				WithDetail(diag.DetailKeyFormat, "neo4j").
				WithDetail(diag.DetailKeyType, schema.TagForm(s, t.ID())).
				WithDetail(diag.DetailKeyProperty, propName).
				WithDetail(diag.DetailKeyDetail, err.Error()).
				Build()
			collector.Collect(issue)
			seen[propName] = struct{}{}
			continue
		}
		if !c.typeConstraintsFor(prop.IsRequired()) {
			continue
		}
		seen[propName] = struct{}{}

		typeExpr := "LIST<" + elemType + ">"
		props := []string{propName}
		stmt := c.buildStatement(label, props, ConstraintType,
			"REQUIRE "+nodeProperty(propName)+" IS :: "+typeExpr)

		constraints = append(constraints, Constraint{
			Name:        constraintName(label, props, ConstraintType),
			Kind:        ConstraintType,
			LabelOrType: label,
			Properties:  props,
			TypeExpr:    typeExpr,
			Statement:   stmt,
		})
	}
	return constraints
}

// scalarTypeConstraints generates IS :: T constraints for every property that is no List.
func (c Config) scalarTypeConstraints(t schema.Type, label string) []Constraint {
	var constraints []Constraint
	seen := make(map[string]struct{})

	for prop := range t.AllProperties() {
		propName := prop.Name()
		if propName == "" {
			continue
		}
		if _, exists := seen[propName]; exists {
			continue
		}
		if !c.typeConstraintsFor(prop.IsRequired()) {
			continue
		}

		pc := schema.ResolveAlias(prop.Constraint())

		if pc.Kind() == schema.KindList {
			seen[propName] = struct{}{}
			continue
		}

		typeExpr, ok := neo4jScalarType(pc)
		if !ok {
			seen[propName] = struct{}{}
			continue
		}

		seen[propName] = struct{}{}

		props := []string{propName}
		stmt := c.buildStatement(label, props, ConstraintType,
			"REQUIRE "+nodeProperty(propName)+" IS :: "+typeExpr)

		constraints = append(constraints, Constraint{
			Name:        constraintName(label, props, ConstraintType),
			Kind:        ConstraintType,
			LabelOrType: label,
			Properties:  props,
			TypeExpr:    typeExpr,
			Statement:   stmt,
		})
	}
	return constraints
}

func (c Config) buildStatement(label string, properties []string, kind ConstraintKind, requireClause string) string {
	var b strings.Builder
	b.WriteString("CREATE CONSTRAINT ")
	b.WriteString(mapping.QuoteIdentifier(constraintName(label, properties, kind)))
	b.WriteString(" IF NOT EXISTS FOR (n:")
	b.WriteString(mapping.QuoteIdentifier(label))
	b.WriteString(") ")
	b.WriteString(requireClause)
	return b.String()
}

func nodeProperty(name string) string {
	return "n." + mapping.QuoteIdentifier(name)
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

// neo4jScalarType maps a yammm constraint to a Neo4j property type, or returns false where
// [listTypeConstraints] owns the mapping.
func neo4jScalarType(c schema.Constraint) (string, bool) {
	c = schema.ResolveAlias(c)
	//exhaustive:enforce
	switch c.Kind() {
	case schema.KindString:
		return "STRING", true
	case schema.KindUUID:
		return "STRING", true
	case schema.KindEnum:
		return "STRING", true
	case schema.KindPattern:
		return "STRING", true
	case schema.KindInteger:
		return "INTEGER", true
	case schema.KindFloat:
		return "FLOAT", true
	case schema.KindBoolean:
		return "BOOLEAN", true
	case schema.KindTimestamp:
		return "ZONED DATETIME", true
	case schema.KindDate:
		return "DATE", true
	case schema.KindVector:
		// The write path sends a list of floats, which Neo4j 2026's native VECTOR type refuses. A list of any
		// length satisfies this type, so the declared dimension is held by validation alone.
		return "LIST<FLOAT NOT NULL>", true
	case schema.KindList:
		return "", false
	case schema.KindAlias:
		// Unreachable: c is alias-resolved.
		return "", false
	default:
		return "", false
	}
}

// disambiguateConstraintNames adds a digest to each name two constraints share, as [disambiguateIndexNames]
// does. The name is a statement's first quoted text, so one replacement renames it.
func disambiguateConstraintNames(constraints []Constraint) {
	counts := make(map[string]int, len(constraints))
	for _, c := range constraints {
		if c.Name != "" {
			counts[c.Name]++
		}
	}
	taken := make(map[string]bool, len(constraints))
	for _, c := range constraints {
		if c.Name != "" && counts[c.Name] < 2 {
			taken[c.Name] = true
		}
	}
	for i, c := range constraints {
		if c.Name == "" || counts[c.Name] < 2 {
			continue
		}
		renamed := uniqueDigestName(c.Name, desiredSemanticKey(c), taken)
		taken[renamed] = true
		constraints[i].Name = renamed
		constraints[i].Statement = strings.Replace(c.Statement, mapping.QuoteIdentifier(c.Name), mapping.QuoteIdentifier(renamed), 1)
	}
}

func desiredSemanticKey(con Constraint) string {
	return mapping.ConstraintKey(con.LabelOrType, constraintKindToRemoteType(con.Kind), con.Properties)
}

func constraintKindToRemoteType(kind ConstraintKind) string {
	//exhaustive:enforce
	switch kind {
	case ConstraintUnique:
		return mapping.Uniqueness
	case ConstraintNotNull:
		return mapping.NodePropertyExistence
	case ConstraintType:
		return mapping.NodePropertyType
	case ConstraintNodeKey:
		return mapping.NodeKey
	case ConstraintRelationshipNotNull:
		return mapping.RelationshipPropertyExistence
	case ConstraintRelationshipType:
		return mapping.RelationshipPropertyType
	default:
		return mapping.UnknownRemoteType
	}
}

// declarableConstraintKinds returns the kinds whose remote type [mapping.DeclarableConstraintTypes] lists for
// the edition.
func (c Config) declarableConstraintKinds() []ConstraintKind {
	types := mapping.DeclarableConstraintTypes(c.community())
	var kinds []ConstraintKind
	for _, k := range allConstraintKinds {
		if slices.Contains(types, constraintKindToRemoteType(k)) {
			kinds = append(kinds, k)
		}
	}
	return kinds
}

// allConstraintKinds lists every [ConstraintKind]. A kind missing from it is never emitted.
var allConstraintKinds = []ConstraintKind{
	ConstraintUnique, ConstraintNotNull, ConstraintType, ConstraintNodeKey,
	ConstraintRelationshipNotNull, ConstraintRelationshipType,
}
