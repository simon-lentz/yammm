package schema

import (
	"fmt"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
)

// importResolution is one import alias's resolution outcome. An import that failed to load or was rejected is
// deferred and has no sourceID, and its cause is already reported.
type importResolution struct {
	deferred bool
	sourceID location.SourceID
}

// resolvedImportMap maps an import alias to its resolution. A declared alias that is absent is a loader bug.
type resolvedImportMap map[string]importResolution

// completeModel completes a parsed model, collecting every independent issue into collector. It returns the
// zero Schema when this completion contributed a Fatal or Error issue.
func completeModel(
	m *model,
	sourceID location.SourceID,
	collector *diag.Collector,
	loaded map[location.SourceID]Schema,
	resolvedImports resolvedImportMap,
) Schema {
	if m == nil {
		collector.Collect(diag.NewIssue(diag.Fatal, diag.E_INTERNAL, "no model to complete").Build())
		return Schema{}
	}

	c := &completer{
		model:                m,
		sourceID:             sourceID,
		collector:            collector,
		loaded:               loaded,
		resolvedImports:      resolvedImports,
		typeIndex:            make(map[string]Type),
		dataIndex:            make(map[string]DataType),
		gate:                 newErrorGate(collector),
		incompleteMemo:       make(map[Type]bool),
		diagnosedAnnotations: make(map[Annotation]bool),
		conflictedProperties: make(map[Property]bool),
		failedProperties:     make(map[propertyKey][]Property),
		failedRelations:      make(map[relationKey][]Relation),
		failedInvariants:     make(map[invariantKey][]Invariant),
		failedInvariantNames: make(map[Type][]string),
		dataTypeReferences:   make(map[DataType]location.Span),
	}

	return c.complete()
}

// errorGate reports whether an operation added an error to a collector that a whole load shares. It is
// correct only while the operation and the loads it starts are the collector's sole writers.
type errorGate struct {
	collector *diag.Collector
	entry     int
}

func newErrorGate(c *diag.Collector) errorGate {
	return errorGate{collector: c, entry: c.ErrorCount()}
}

func (g errorGate) tripped() bool {
	return g.collector.ErrorCount() > g.entry
}

type completer struct {
	model           *model
	sourceID        location.SourceID
	collector       *diag.Collector
	loaded          map[location.SourceID]Schema
	resolvedImports resolvedImportMap
	schema          Schema
	typeIndex       map[string]Type
	dataIndex       map[string]DataType
	gate            errorGate

	// declared holds the first declaration of each name. Types and datatypes share one namespace.
	declared map[string]declaration
	// invalidNames holds each declared name that names no type or datatype, since its declaration was refused
	// or did not parse. A reference to one is silent, because the declaration's issue is its cause.
	invalidNames map[string]bool

	// cycleGroup numbers, from 1, the inheritance cycle group of each local type in one.
	cycleGroup map[Type]int
	// cycleMembers is indexed by group number.
	cycleMembers [][]Type

	// incompleteMemo caches [completer.chainIncomplete] per type.
	incompleteMemo map[Type]bool

	// staticMembers caches [completer.membersOf] per type.
	staticMembers map[Type]staticMembers
	invariantSeen map[string]bool // names already reported for the invariant being typed
	// patternPosition counts the operands being typed where a pattern literal goes and something else stands.
	// A pattern literal inside one draws no issue of its own.
	patternPosition int
	// noValue maps each literal that stands in for one with no value to the kind the source wrote.
	noValue map[*expr.Literal]parse.LiteralKind

	// pendingShadowed holds the annotations own re-declarations dropped, for
	// [completer.flushShadowedAnnotations].
	pendingShadowed []shadowedAnnotation

	// diagnosedAnnotations marks the annotations that drew a diagnostic, so the shadow warning does not
	// advise re-stating one.
	diagnosedAnnotations map[Annotation]bool

	// conflictedProperties marks own declarations the merge refused, whether reported or withheld for an
	// unknown type. The shadow warning does not advise editing one.
	conflictedProperties map[Property]bool

	// failedProperties, failedRelations and failedInvariants hold the definitions each reported conflict
	// judged, so a descendant that reaches no other draws nothing. A type that inherits a failed invariant
	// holds its record too.
	failedProperties map[propertyKey][]Property
	failedRelations  map[relationKey][]Relation
	failedInvariants map[invariantKey][]Invariant
	// failedInvariantNames lists, per type, the names failedInvariants holds a record for.
	failedInvariantNames map[Type][]string
	// expressionForms caches [completer.expressionForm] per definition.
	expressionForms map[Invariant]string

	dtStates map[DataType]dtState

	// dataTypeReferences holds the span of the datatype name each local datatype's constraint reads.
	dataTypeReferences map[DataType]location.Span
}

func (c *completer) complete() Schema {
	c.schema = newSchema(
		c.model.Name,
		c.sourceID,
		c.model.Span,
		c.model.Documentation,
	)

	// Each phase collects what it can, and the final gate decides whether a schema is produced.

	c.indexDeclarations()
	c.indexTypes()
	c.indexDataTypes()

	c.indexImports()

	c.resolveAliasConstraints()

	// It reads resolved alias constraints.
	c.validateRelationProperties()

	// It precedes the merges, since Relation.equal compares target identities.
	c.resolveRelationTargets()

	// Linearization does not follow an extends reference inside a cycle.
	c.markCycles()

	c.completeTypes()

	c.validatePrimaryKeys()

	c.validatePropertyNames()

	c.detectCollisions()

	c.validateRelationTargets()

	c.validateInvariantExpressions()

	c.validateAnnotations()

	// It follows validateAnnotations, since re-stating an annotation the load rejects is wrong advice.
	c.flushShadowedAnnotations()

	if c.gate.tripped() {
		return Schema{}
	}

	c.sealOwnDeclarations()

	return c.schema
}

// sealOwnDeclarations closes this schema's own declarations to mutation. A merged set also holds an
// ancestor's [Relation] records, which their own schema sealed.
func (c *completer) sealOwnDeclarations() {
	for _, t := range c.schema.types {
		t.seal()
		for rel := range t.Associations() {
			rel.seal()
		}
		for rel := range t.Compositions() {
			rel.seal()
		}
	}

	for _, dt := range c.schema.dataTypes {
		dt.seal()
	}
}

type declaration struct {
	kind  string // "type" or "datatype", as a message writes it
	index int    // its place in the model's Types or DataTypes, or -1-i for Lost[i]
	span  location.Span
}

// indexDeclarations records the first declaration of each type and datatype name in source order, one that
// did not parse included.
func (c *completer) indexDeclarations() {
	c.declared = make(map[string]declaration, len(c.model.Types)+len(c.model.DataTypes))
	c.invalidNames = make(map[string]bool)
	declare := func(kind, name string, index int, span location.Span) {
		if first, ok := c.declared[name]; ok && first.span.Compare(span) <= 0 {
			return
		}
		c.declared[name] = declaration{kind: kind, index: index, span: span}
	}
	for i, td := range c.model.Types {
		if td != nil {
			declare("type", td.Name, i, td.Span)
		}
	}
	for i, dd := range c.model.DataTypes {
		if dd != nil {
			declare("datatype", dd.Name, i, dd.Span)
		}
	}
	for i, ld := range c.model.Lost {
		declare(lostKind(ld), ld.Name, -1-i, ld.Span)
	}
	for i, ld := range c.model.Lost {
		// A reference to a name a lost declaration declares first defers to the E_SYNTAX.
		if !c.redeclared(lostKind(ld), ld.Name, -1-i, ld.Span) {
			c.invalidNames[ld.Name] = true
		}
	}
}

func lostKind(ld parse.LostDecl) string {
	if ld.DataType {
		return "datatype"
	}
	return "type"
}

// redeclared reports whether the declaration is not its name's first one, and reports it as a duplicate. The
// name is invalid when the first is of the other kind.
func (c *completer) redeclared(kind, name string, index int, span location.Span) bool {
	first := c.declared[name]
	if first.kind == kind && first.index == index {
		return false
	}
	related := []diag.RelatedInfo{{Span: first.span, Message: "first defined here"}}
	if first.kind == kind {
		c.errorfRelated(span, diag.E_DUPLICATE_TYPE, related,
			"%s %q is defined multiple times", kind, name)
		return true
	}
	c.errorfRelated(span, diag.E_DUPLICATE_TYPE, related,
		"%s %q is defined multiple times; the name is first defined as a %s", kind, name, first.kind)
	c.invalidNames[name] = true
	return true
}

func (c *completer) indexTypes() {
	types := make([]Type, 0, len(c.model.Types))

	for i, td := range c.model.Types {
		if td == nil {
			continue
		}

		if c.redeclared("type", td.Name, i, td.Span) {
			continue
		}

		t := newType(
			td.Name,
			c.sourceID,
			td.Span,
			td.Documentation,
			td.IsAbstract,
			td.IsPart,
		)

		if !td.NameSpan.IsZero() {
			t.setNameSpan(td.NameSpan)
		}
		t.lostMember = td.LostMember

		clause := make([]TypeRef, 0, len(td.Inherits))
		for _, ref := range td.Inherits {
			if ref != nil {
				clause = append(clause, newTypeRef(ref.Qualifier, ref.Name, ref.Span))
			}
		}
		t.setInherits(clause)

		props := c.convertProperties(td.Properties, td.Name)
		t.setProperties(props)

		assocs, comps := c.convertRelations(td.Relations, td.Name)
		t.setAssociations(assocs)
		t.setCompositions(comps)

		invariants := c.convertInvariants(td.Name, td.Invariants)
		t.setInvariants(invariants)

		t.setAnnotations(convertAnnotations(td.Annotations))

		c.typeIndex[td.Name] = t
		types = append(types, t)
	}

	c.schema.setTypes(types)
}

func (c *completer) indexDataTypes() {
	dataTypes := make([]DataType, 0, len(c.model.DataTypes))

	for i, dd := range c.model.DataTypes {
		if dd == nil {
			continue
		}

		if c.redeclared("datatype", dd.Name, i, dd.Span) {
			continue
		}

		dt := newDataType(
			dd.Name,
			dd.Constraint,
			dd.Span,
			dd.Documentation,
		)

		c.dataIndex[dd.Name] = dt
		c.dataTypeReferences[dt] = dd.Reference
		dataTypes = append(dataTypes, dt)
	}

	c.schema.setDataTypes(dataTypes)
}

// indexImports validates and indexes import declarations, keeping the first of each alias. A refused alias is
// deferred, so a reference through it draws no second issue and cannot resolve to the import the loader
// found.
func (c *completer) indexImports() {
	imports := make([]Import, 0, len(c.model.Imports))
	aliasIndex := make(map[string]*importDecl)

	for _, id := range c.model.Imports {
		if id.unnamed() {
			continue
		}

		// The slot is claimed before the collision check, so a repeat of a colliding alias is reported as a
		// duplicate.
		if existing, dup := aliasIndex[id.Alias]; dup {
			c.errorf(id.Span, diag.E_DUPLICATE_IMPORT,
				"alias %q already used for import %s; use explicit 'as' to disambiguate\n    existing: import %s\n    new:      import %s",
				id.Alias, existing.shownPath(), existing.shownPath(), id.shownPath())
			continue
		}
		aliasIndex[id.Alias] = id

		if local, collides := c.declared[id.Alias]; collides {
			c.errorf(id.Span, diag.E_IMPORT_ALIAS_COLLISION,
				"import alias %q collides with local %s name", id.Alias, local.kind)
			c.resolvedImports[id.Alias] = importResolution{deferred: true}
			continue
		}

		// The loader binds or fails every alias before completion.
		resolved, present := c.resolvedImports[id.Alias]
		if !present {
			c.collector.Collect(diag.NewIssue(diag.Fatal, diag.E_INTERNAL,
				fmt.Sprintf("import alias %q has no resolved SourceID; ensure loader provides all import resolutions", id.Alias)).
				WithSpan(id.Span).
				WithDetail(diag.DetailKeyAlias, id.Alias).
				WithDetail(diag.DetailKeyImportPath, id.Path).Build())
			continue
		}
		// A deferred entry yields an Import with no resolved SourceID, whose cause the loader already
		// reported.
		imports = append(imports, newImport(id.Path, id.Alias, resolved.sourceID, id.Span))
	}

	// A refused path's alias claims no slot, so a declaration that holds the alias keeps its binding.
	for _, id := range c.model.Imports {
		if id.RefusedAlias == "" {
			continue
		}
		if _, held := aliasIndex[id.RefusedAlias]; !held {
			c.resolvedImports[id.RefusedAlias] = importResolution{deferred: true}
		}
	}

	c.schema.setImports(imports)
}

func (c *completer) convertProperties(decls []*propertyDecl, ownerType string) []Property {
	props := make([]Property, 0, len(decls))
	seen := make(map[string]*propertyDecl)

	for _, pd := range decls {
		if pd == nil {
			continue
		}

		if existing, ok := seen[pd.Name]; ok {
			c.collector.Collect(diag.NewIssue(diag.Error, diag.E_DUPLICATE_PROPERTY,
				fmt.Sprintf("property %q is defined multiple times in type %q", pd.Name, ownerType)).
				WithSpan(pd.Span).
				WithRelated(diag.RelatedInfo{
					Span:    existing.Span,
					Message: "first defined here",
				}).Build())
			continue
		}
		seen[pd.Name] = pd

		scope := typeScope(TypeID{schemaPath: c.sourceID, name: ownerType})
		p := newProperty(
			pd.Name,
			pd.Span,
			pd.Documentation,
			pd.Constraint,
			pd.DataTypeRef,
			pd.Optional,
			pd.IsPrimaryKey,
			scope,
			convertAnnotations(pd.Annotations),
		)
		props = append(props, p)
	}

	return props
}

// convertRelations splits relations by kind. A type declares one relation per field, of either kind, and the
// first is kept.
func (c *completer) convertRelations(decls []*relationDecl, ownerType string) (assocs, comps []Relation) {
	seen := make(map[string]*relationDecl)

	for _, rd := range decls {
		if rd == nil {
			continue
		}

		fieldName := strings.ToLower(rd.Name)
		if existing, ok := seen[fieldName]; ok {
			msg := fmt.Sprintf("relation %q is defined multiple times in type %q", rd.Name, ownerType)
			if existing.Name != rd.Name {
				msg += fmt.Sprintf(" (first as %q)", existing.Name)
			}
			c.collector.Collect(diag.NewIssue(diag.Error, diag.E_DUPLICATE_RELATION, msg).WithSpan(rd.Span).
				WithRelated(diag.RelatedInfo{
					Span:    existing.Span,
					Message: "first defined here",
				}).Build())
			continue
		}
		seen[fieldName] = rd

		var target TypeRef
		if rd.Target != nil {
			target = newTypeRef(rd.Target.Qualifier, rd.Target.Name, rd.Target.Span)
		}

		var props []Property
		if rd.Kind == RelationAssociation && len(rd.Properties) > 0 {
			props = make([]Property, 0, len(rd.Properties))
			seenProp := make(map[string]*propertyDecl, len(rd.Properties))
			for _, pd := range rd.Properties {
				if pd == nil {
					continue
				}
				if existing, ok := seenProp[pd.Name]; ok {
					c.collector.Collect(diag.NewIssue(diag.Error, diag.E_DUPLICATE_PROPERTY,
						fmt.Sprintf("edge property %q is defined multiple times on relation %q in type %q", pd.Name, rd.Name, ownerType)).
						WithSpan(pd.Span).
						WithRelated(diag.RelatedInfo{Span: existing.Span, Message: "first defined here"}).Build())
					continue
				}
				seenProp[pd.Name] = pd
				scope := relationScope(rd.Name)
				p := newProperty(
					pd.Name,
					pd.Span,
					pd.Documentation,
					pd.Constraint,
					pd.DataTypeRef,
					pd.Optional,
					pd.IsPrimaryKey,
					scope,
					nil, // relation edge properties take no annotations
				)
				props = append(props, p)
			}
		}

		var kind RelationKind
		switch rd.Kind {
		case RelationAssociation:
			kind = RelationAssociation
		case RelationComposition:
			kind = RelationComposition
		}

		r := newRelation(
			kind,
			rd.Name,
			fieldName,
			target,
			TypeID{},
			rd.Span,
			rd.Documentation,
			rd.Optional,
			rd.Many,
			TypeID{schemaPath: c.sourceID, name: ownerType},
			props,
		)

		if kind == RelationAssociation {
			assocs = append(assocs, r)
		} else {
			comps = append(comps, r)
		}
	}

	return assocs, comps
}

func (c *completer) convertInvariants(typeName string, decls []*invariantDecl) []Invariant {
	invs := make([]Invariant, 0, len(decls))
	first := make(map[string]*invariantDecl, len(decls))

	for _, id := range decls {
		if id == nil {
			continue
		}
		if id.Name == "" {
			c.errorf(id.Span, diag.E_INVALID_INVARIANT,
				"invariant message must not be empty in type %q", typeName)
			continue
		}
		if id.Expr == nil {
			c.errorf(id.Span, diag.E_INVALID_INVARIANT,
				"invariant %q in type %q has no expression", id.Name, typeName)
			continue
		}
		if prior, dup := first[id.Name]; dup {
			c.errorfRelated(id.Span, diag.E_DUPLICATE_INVARIANT,
				[]diag.RelatedInfo{{Span: prior.Span, Message: "first declared here"}},
				"type %q declares invariant %q twice", typeName, id.Name)
			continue
		}
		first[id.Name] = id
		for _, nv := range id.NoValue {
			if c.noValue == nil {
				c.noValue = make(map[*expr.Literal]parse.LiteralKind)
			}
			c.noValue[nv.Literal] = nv.Kind
		}
		invs = append(invs, newInvariant(id.Name, id.Text, id.Expr, id.Span, id.Documentation))
	}

	return invs
}

func convertAnnotations(decls []*annotationDecl) []Annotation {
	if len(decls) == 0 {
		return nil
	}
	anns := make([]Annotation, 0, len(decls))
	for _, d := range decls {
		if d == nil {
			continue
		}
		var args []AnnotationArg
		if len(d.Args) > 0 {
			args = make([]AnnotationArg, 0, len(d.Args))
			for _, a := range d.Args {
				args = append(args, AnnotationArg{
					text:      a.Text,
					tokenKind: a.Token,
					span:      a.Span,
					raw:       a.Raw,
				})
			}
		}
		ann := newAnnotation(d.Name, args, d.Documentation, d.Span)
		ann.setDetachedFrom(d.DetachedFromLine)
		anns = append(anns, ann)
	}
	return anns
}

// resolveAliasConstraints resolves every datatype reference in datatypes, properties and edge properties. A
// datatype is complete before any reference copies its constraint.
func (c *completer) resolveAliasConstraints() {
	c.dtStates = make(map[DataType]dtState, len(c.schema.dataTypes))
	for _, dt := range c.schema.dataTypes {
		c.resolveDataType(dt)
	}
	for _, t := range c.schema.types {
		for p := range t.Properties() {
			if resolved, ok := c.resolveConstraint(p.Constraint(), p.DataTypeRef().Span()); ok && c.listWithinBound(resolved, p.Span()) {
				p.setConstraint(resolved)
			}
		}
		for rel := range t.Associations() {
			for p := range rel.Properties() {
				if resolved, ok := c.resolveConstraint(p.Constraint(), p.DataTypeRef().Span()); ok {
					p.setConstraint(resolved)
				}
			}
		}
	}
}

type dtState uint8

const (
	dtUnvisited dtState = iota
	dtResolving
	dtResolved
	dtFailed
	dtTooDeep // failed: its List nests past the bound, which one issue reports
)

// resolveDataType resolves dt's constraint after that of each datatype the chain from dt names, without
// recursion. A datatype that fails keeps its declared constraint.
func (c *completer) resolveDataType(dt DataType) {
	var chain []DataType
walk:
	for next, named := dt, true; named; next, named = c.namedDataType(next) {
		switch c.dtStates[next] {
		case dtUnvisited:
			c.dtStates[next] = dtResolving
			chain = append(chain, next)
		case dtResolving:
			cycle := chain[slices.Index(chain, next):]
			for _, member := range cycle {
				c.dtStates[member] = dtFailed
			}
			c.reportDataTypeCycle(cycle)
			break walk
		case dtResolved, dtFailed, dtTooDeep:
			break walk
		}
	}
	for _, member := range slices.Backward(chain) {
		if c.dtStates[member] == dtFailed {
			continue
		}
		resolved, ok := c.resolveConstraint(member.Constraint(), c.dataTypeReferences[member])
		switch {
		case !ok:
			c.dtStates[member] = dtFailed
		case !c.listWithinBound(resolved, member.Span()):
			c.dtStates[member] = dtTooDeep
		default:
			member.setConstraint(resolved)
			c.dtStates[member] = dtResolved
		}
	}
}

// reportDataTypeCycle reports a cycle once, at its first-declared member. An issue per member would let a
// long cycle meet the issue limit.
func (c *completer) reportDataTypeCycle(cycle []DataType) {
	first := 0
	for i, member := range cycle {
		if member.Span().Compare(cycle[first].Span()) < 0 {
			first = i
		}
	}
	ordered := append(slices.Clone(cycle[first:]), cycle[:first]...)
	names := make([]string, 0, len(ordered)+1)
	related := make([]diag.RelatedInfo, 0, len(ordered))
	for i, member := range ordered {
		names = append(names, member.Name())
		related = append(related, diag.RelatedInfo{
			Span:    c.dataTypeReferences[member],
			Message: fmt.Sprintf("%s names %s", member.Name(), ordered[(i+1)%len(ordered)].Name()),
		})
	}
	names = append(names, ordered[0].Name())
	c.errorfRelated(ordered[0].Span(), diag.E_INVALID_CONSTRAINT, related,
		"datatype %q forms a cycle: %s", ordered[0].Name(), strings.Join(names, " -> "))
}

// namedDataType returns the local datatype that dt's constraint names under its List levels.
func (c *completer) namedDataType(dt DataType) (DataType, bool) {
	con := dt.Constraint()
	for {
		list, ok := con.(ListConstraint)
		if !ok {
			break
		}
		con = list.Element()
	}
	alias, ok := con.(AliasConstraint)
	if !ok {
		return DataType{}, false
	}
	qualifier, name, _ := referenceParts(alias.DataTypeName())
	if qualifier != "" {
		return DataType{}, false
	}
	named, found := c.dataIndex[name]
	return named, found
}

// listWithinBound reports whether con nests within [parse.MaxNesting] through the datatypes it names, and
// reports one past it at span. One that names a datatype already reported as too deep draws no issue.
func (c *completer) listWithinBound(con Constraint, span location.Span) bool {
	levels := 0
	for {
		switch x := con.(type) {
		case ListConstraint:
			levels++
			con = x.Element()
			continue
		case AliasConstraint:
			if dt, local := c.dataIndex[x.DataTypeName()]; local && c.dtStates[dt] == dtTooDeep {
				return false
			}
			con = x.Resolved()
			continue
		}
		break
	}
	if levels <= parse.MaxNesting {
		return true
	}
	c.errorf(span, diag.E_INVALID_CONSTRAINT, "List nests deeper than %d levels", parse.MaxNesting)
	return false
}

func (c *completer) resolveConstraint(con Constraint, span location.Span) (Constraint, bool) {
	switch x := con.(type) {
	case AliasConstraint:
		return c.resolveReference(x.DataTypeName(), span)
	case ListConstraint:
		elem, ok := c.resolveConstraint(x.Element(), span)
		if !ok {
			return con, false
		}
		x.element = held(elem)
		return x, true
	}
	return con, true
}

// resolveReference resolves one datatype name to an alias of its constraint. The alias of a local datatype
// that failed carries the declared constraint, so a later phase still judges its shape.
func (c *completer) resolveReference(dataTypeName string, span location.Span) (Constraint, bool) {
	qualifier, name, _ := referenceParts(dataTypeName)
	if qualifier == "" {
		dt, found := c.dataIndex[name]
		if !found {
			if c.invalidNames[name] {
				return nil, false
			}
			c.errorf(span, diag.E_UNKNOWN_TYPE,
				"unknown type %q in datatype reference; a property type must be a built-in or a declared datatype",
				dataTypeName)
			return nil, false
		}
		c.resolveDataType(dt)
		return newAliasConstraint(dataTypeName, dt.Constraint()), true
	}
	state, sourceID := c.classifyQualifier(qualifier)
	switch state {
	case aliasDeferred:
		return nil, false
	case aliasAbsent:
		c.errorf(span, diag.E_UNKNOWN_TYPE,
			"unknown type %q in datatype reference: no import declared with alias %q",
			dataTypeName, qualifier)
		return nil, false
	}
	dt, found := c.loaded[sourceID].DataType(name)
	if !found {
		c.errorf(span, diag.E_UNKNOWN_TYPE,
			"unknown type %q in datatype reference: datatype %q does not exist in the schema imported as %q",
			dataTypeName, name, qualifier)
		return nil, false
	}
	return newAliasConstraint(dataTypeName, dt.Constraint()), true
}

type aliasResolution int

const (
	// aliasAbsent: the qualifier names no declared import.
	aliasAbsent aliasResolution = iota
	// aliasDeferred: the import failed or was rejected, which is already reported.
	aliasDeferred
	aliasResolved
)

func (c *completer) classifyQualifier(qualifier string) (aliasResolution, location.SourceID) {
	res, declared := c.resolvedImports[qualifier]
	switch {
	case !declared:
		return aliasAbsent, location.SourceID{}
	case res.deferred:
		return aliasDeferred, location.SourceID{}
	default:
		return aliasResolved, res.sourceID
	}
}

// referenceDeferred reports whether the cause of a reference's failure to resolve is already reported. It is
// asked only once the reference has failed.
func (c *completer) referenceDeferred(ref TypeRef) bool {
	if ref.Qualifier() == "" {
		return c.invalidNames[ref.Name()]
	}
	state, _ := c.classifyQualifier(ref.Qualifier())
	return state == aliasDeferred
}

// constraintKindUnknown reports whether a constraint is nil or ends in an alias that did not resolve, which
// is already reported. A rule that judges a property by its kind defers on one.
func constraintKindUnknown(constraint Constraint) bool {
	if constraint == nil {
		return true
	}
	terminal, isAlias := ResolveAlias(constraint).(AliasConstraint)
	return isAlias && !terminal.isResolved()
}

// referenceParts splits a reference written Name or alias.Name into its qualifier and its datatype name. ok
// is false for any other text, which is returned whole as the name.
func referenceParts(ref string) (qualifier, name string, ok bool) {
	before, after, qualified := strings.Cut(ref, ".")
	if !qualified {
		return "", ref, isDataTypeName(ref)
	}
	if parse.IsIdentifier(before) && !parse.IsReserved(before) && isDataTypeName(after) {
		return before, after, true
	}
	return "", ref, false
}

// isDataTypeName reports whether s is a name the DSL declares a datatype by.
func isDataTypeName(s string) bool {
	return parse.IsIdentifier(s) && s[0] <= 'Z' && !parse.IsDatatypeKeyword(s)
}

func (c *completer) validateRelationProperties() {
	for _, t := range c.schema.types {
		for rel := range t.Associations() {
			for p := range rel.Properties() {
				kind := ""
				switch {
				case isVectorConstraint(p.Constraint()):
					kind = "Vector"
				case isListConstraint(p.Constraint()):
					kind = "List"
				}
				if kind != "" {
					c.errorf(p.Span(), diag.E_INVALID_EDGE_PROPERTY_TYPE,
						"relationship property %q cannot use %s type", p.Name(), kind)
				}
			}
		}
	}
}

func isVectorConstraint(constraint Constraint) bool {
	if constraint == nil {
		return false
	}
	for {
		if constraint.Kind() == KindVector {
			return true
		}
		alias, ok := constraint.(AliasConstraint)
		if !ok || alias.Resolved() == nil {
			return false
		}
		constraint = alias.Resolved()
	}
}

func isListConstraint(constraint Constraint) bool {
	if constraint == nil {
		return false
	}
	for {
		if constraint.Kind() == KindList {
			return true
		}
		alias, ok := constraint.(AliasConstraint)
		if !ok || alias.Resolved() == nil {
			return false
		}
		constraint = alias.Resolved()
	}
}

func isPrimaryKeyAllowed(constraint Constraint) bool {
	//exhaustive:enforce
	switch ResolveAlias(constraint).Kind() {
	case KindString, KindUUID, KindDate, KindTimestamp:
		return true
	case KindInteger, KindFloat, KindBoolean, KindEnum,
		KindPattern, KindVector, KindList, KindAlias:
		return false
	default:
		return false
	}
}

// validatePropertyNames refuses an own property named self, which an invariant binds to the instance. An
// inherited one was refused where it was declared.
func (c *completer) validatePropertyNames() {
	const why = "the bare name and $self resolve to the instance first, so the member is unreachable by its own name and readable only as self.self"
	for _, t := range c.schema.types {
		for _, p := range t.properties {
			if p.Name() != expr.SelfVariable {
				continue
			}
			c.errorf(p.Span(), diag.E_INVALID_NAME,
				"property %q in type %q cannot be named %s: %s",
				p.Name(), c.typeRef(t), expr.SelfVariable, why)
		}
	}
}

func (c *completer) validatePrimaryKeys() {
	for _, t := range c.schema.types {
		if t.IsAbstract() || t.IsPart() || t.HasPrimaryKey() {
			continue
		}
		// A declared primary that key extraction rejected already drew E_INVALID_PRIMARY_KEY_TYPE.
		if hasDeclaredPrimary(t) {
			continue
		}
		if c.chainIncomplete(t) {
			continue
		}
		c.errorf(t.Span(), diag.E_NO_PRIMARY_KEY,
			"concrete type %q has no primary key; declare a 'primary' property or inherit one from a parent type",
			c.typeRef(t))
	}
}

// hasDeclaredPrimary reports whether any merged property is declared primary, one that key extraction
// rejected included.
func hasDeclaredPrimary(t Type) bool {
	for p := range t.AllProperties() {
		if p.IsPrimaryKey() {
			return true
		}
	}
	return false
}

// chainIncomplete reports whether t's merged view may lack a member, for a cause already reported: a lost
// member, an unresolved supertype, or a cycle with another type. A verdict a missing member decides defers on
// it.
func (c *completer) chainIncomplete(t Type) bool {
	if cached, ok := c.incompleteMemo[t]; ok {
		return cached
	}
	if t.SourceID() != c.schema.SourceID() {
		return false
	}
	result := t.lostMember || len(c.cycleMembers[c.cycleGroup[t]]) > 1
	for ref := range t.Inherits() {
		if result {
			break
		}
		super := c.resolveTypeRef(ref)
		result = super.IsZero() || !c.cycleEdge(t, super) && c.chainIncomplete(super)
	}
	c.incompleteMemo[t] = result
	return result
}

// errorf reports an error at span. A message names a type by [completer.typeRef], which
// TestCompleterMessages_NameATypeByTypeRef enforces.
func (c *completer) errorf(span location.Span, code diag.Code, format string, args ...any) {
	c.collector.Collect(diag.NewIssue(diag.Error, code, fmt.Sprintf(format, args...)).WithSpan(span).Build())
}

func (c *completer) errorfRelated(
	span location.Span, code diag.Code, related []diag.RelatedInfo, format string, args ...any,
) {
	c.collector.Collect(diag.NewIssue(diag.Error, code, fmt.Sprintf(format, args...)).
		WithSpan(span).WithRelated(related...).Build())
}
