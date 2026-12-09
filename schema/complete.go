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

// importResolution is one import alias's resolution outcome, handed from the
// loader to completion. A deferred entry — the import was
// declared but its load failed or was structurally rejected — carries no
// SourceID; references through the alias defer to the root-cause diagnostic. A
// resolved entry carries the imported schema's SourceID. The explicit deferred
// flag replaces an earlier in-band convention (a zero SourceID meaning
// "deferred"), so the state is read, not inferred.
//
// "Deferred" has one source, not parallel representations that must be kept
// in agreement by hand: the loader folds each importBinding into this map (a
// failed binding becomes a deferred entry; see loadSource),
// [completer.indexImports] marks deferred in it the alias of each declaration
// it rejects as invalid or colliding (a repeated alias keeps its first
// declaration's state) and then builds each schema Import from the map (a
// deferred entry yields a zero-ResolvedSourceID Import that the loader's wiring
// loop leaves schema-less), and completion reads an alias's state from the map
// alone, never from an Import — via [completer.classifyQualifier], through
// which every qualifier-resolving site routes.
type importResolution struct {
	deferred bool
	sourceID location.SourceID
}

// resolvedImportMap maps an import alias to its resolution. An alias is present
// iff its declaration was seen; an absent alias was never resolved, which is a
// loader bug. [completer.classifyQualifier] interprets it for every qualifier-resolving
// site; [completer.indexImports] reads it to build each Import.
type resolvedImportMap map[string]importResolution

// completeModel transforms a parsed AST model into a completed Schema.
//
// Completion runs a fixed sequence of phases: it indexes the declared types and
// datatypes, validates and indexes imports, resolves datatype-alias constraints,
// and linearizes inheritance to merge inherited members; it then validates
// primary keys, relation edge properties, name collisions, relation targets, and
// invariant expressions. Every phase collects its diagnostics and continues, so
// one schema reports every independent error in a single pass. An inheritance
// cycle is reported and its inner references are not followed, so linearization
// walks an acyclic graph; a type whose merged view is partial for it, or for a
// supertype that did not resolve or a member lost to a syntax error, is judged
// on what it holds ([completer.chainIncomplete]).
//
// Errors are collected in the provided collector. completeModel returns the
// completed Schema, or the zero Schema if this completion contributed any Fatal or Error
// issue — a per-completion error gate, so when the collector is shared across a
// multi-schema load each schema is judged by its own error delta. A qualified
// reference resolves or is reported — only a declared-but-failed import defers.
// The resolvedImports map carries each import alias's resolution (or deferral)
// from the loader, and loaded holds the schema of each resolved one.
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
		model:           m,
		sourceID:        sourceID,
		collector:       collector,
		loaded:          loaded,
		resolvedImports: resolvedImports,
		typeIndex:       make(map[string]Type),
		dataIndex:       make(map[string]DataType),
		// The collector may be shared across a whole multi-schema load, so
		// this completion is judged on the errors IT contributes, not on
		// errors collected before it began (a sibling import's failure must
		// not zero an unrelated clean schema).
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

// errorGate snapshots a collector's Fatal+Error count so a later check reports
// whether the guarded operation contributed any error. When a collector is
// shared across nested schema loads, "any error" ([diag.Collector.HasErrors])
// conflates a schema's own failures with a sibling's; the gate judges each
// schema by the errors IT contributed. tripped is the single load-bearing
// comparison, so a nested caller cannot reintroduce the conflation by forgetting
// to snapshot.
//
// INVARIANT: the gate is an entry/exit delta on one shared collector, so it is
// correct only while accumulation into that collector is serial — the guarded
// operation and the nested loads it triggers are the sole writers between
// newErrorGate and tripped. A sibling writing errors to the same collector
// concurrently within that window would be miscounted against this gate. The
// loader is serial today (loadImports walks imports in sequence, one collector
// per Load); parallelizing import loading would break this assumption, and the
// fix would then be per-schema sub-collectors merged upward
// ([diag.Collector.Merge] already folds counts and truncation losslessly for
// exactly that), not a delta on a shared collector.
type errorGate struct {
	collector *diag.Collector
	entry     int
}

func newErrorGate(c *diag.Collector) errorGate {
	return errorGate{collector: c, entry: c.ErrorCount()}
}

// tripped reports whether any Fatal+Error issue was collected since the gate was
// taken.
func (g errorGate) tripped() bool {
	return g.collector.ErrorCount() > g.entry
}

// completer holds state during schema completion.
type completer struct {
	model           *model
	sourceID        location.SourceID
	collector       *diag.Collector
	loaded          map[location.SourceID]Schema
	resolvedImports resolvedImportMap
	schema          Schema
	typeIndex       map[string]Type
	dataIndex       map[string]DataType
	gate            errorGate // judges this completion by the errors it contributes

	// declared holds the first declaration of each name. A schema's types and
	// datatypes share one namespace.
	declared map[string]declaration
	// invalidNames holds each name the source declares that names no type or
	// datatype: one whose declaration is refused because the name's first
	// declaration is of the other kind, and one whose declaration the parser
	// lost after its name. A reference that finds no declaration of it is
	// silent, since the refused declaration's issue is its root cause.
	invalidNames map[string]bool

	// cycleGroup numbers, from 1, the inheritance cycle group of each local type
	// in one ([completer.markCycles]); a type in none is absent.
	cycleGroup map[Type]int
	// cycleMembers lists each cycle group's members, indexed by group number.
	cycleMembers [][]Type

	// incompleteMemo caches [completer.chainIncomplete] per type: the
	// inheritance graph and resolution state are fixed once completeTypes has
	// run, so a type's answer cannot change between calls.
	incompleteMemo map[Type]bool

	// staticMembers caches [completer.membersOf] per type: the merged members
	// keyed as an invariant expression writes them.
	staticMembers map[Type]staticMembers
	invariantSeen map[string]bool // diagnostics already reported for the invariant being typed
	// patternPosition counts the operands being typed where a pattern literal
	// goes and something else stands: that position's issue is the one break,
	// so a pattern literal inside the operand draws none of its own.
	patternPosition int
	// noValue maps each literal that stands in for one with no value, in any
	// invariant this completion converts, to the kind of literal the source
	// wrote. Only a load that is refused holds one.
	noValue map[*expr.Literal]parse.LiteralKind

	// pendingShadowed holds the annotations own re-declarations dropped, queued
	// during linearization and emitted by [completer.flushShadowedAnnotations]
	// once validation has established which of them are usable.
	pendingShadowed []shadowedAnnotation

	// diagnosedAnnotations marks the annotations that drew a diagnostic of their
	// own during validation, so the shadow warning does not advise re-stating an
	// annotation this same load rejects.
	diagnosedAnnotations map[Annotation]bool

	// conflictedProperties marks own declarations the merge refused, whether
	// E_PROPERTY_CONFLICT reports the refusal or an unknown type withholds the
	// report. The shadow warning does not advise editing such a declaration.
	conflictedProperties map[Property]bool

	// failedProperties, failedRelations and failedInvariants hold, for each
	// type and member the merge found a conflict on, the definitions it judged,
	// so a descendant that reaches no other draws nothing: the conflict is
	// reported where it forms. failedInvariants also holds, for a type that
	// inherits such a member and does not re-declare it, the records of its
	// direct supertypes.
	failedProperties map[propertyKey][]Property
	failedRelations  map[relationKey][]Relation
	failedInvariants map[invariantKey][]Invariant
	// failedInvariantNames lists, per type, the names failedInvariants holds a
	// record for, so a subtype carries the records without probing every name.
	failedInvariantNames map[Type][]string
	// expressionForms caches [completer.expressionForm] per definition.
	expressionForms map[Invariant]string

	// dtStates holds each datatype's resolution state, for
	// [completer.resolveDataType].
	dtStates map[DataType]dtState

	// dataTypeReferences holds the span of the datatype name each local
	// datatype's constraint reads, for [completer.reportDataTypeCycle].
	dataTypeReferences map[DataType]location.Span
}

func (c *completer) complete() Schema {
	// Create the schema shell
	c.schema = newSchema(
		c.model.Name,
		c.sourceID,
		c.model.Span,
		c.model.Documentation,
	)

	// Phases run in dependency order. Each phase collects every independent
	// finding it can and skips the entities it has already reported
	// (keep-first indexing, deferred references, poisoned-chain skips), so
	// one phase's failures do not hide another phase's findings. The final
	// error gate — not per-phase aborts — decides whether a schema is
	// produced. A type whose merged view is partial — in or below an
	// inheritance cycle of two or more types, below a supertype that did not
	// resolve, or holding a member lost to a syntax error — is judged on what
	// it holds, and every verdict that a missing member would decide reads
	// chainIncomplete.

	// Phase 1: Index types and datatypes
	c.indexDeclarations()
	c.indexTypes()
	c.indexDataTypes()

	// Phase 2: Validate and index imports
	c.indexImports()

	// Phase 3: Resolve alias constraints
	c.resolveAliasConstraints()

	// Phase 3b: Validate relation edge properties (must be after alias resolution)
	c.validateRelationProperties()

	// Phase 3c: Bind every own relation to its target's identity. This runs
	// before inheritance merges so Relation.equal compares identities, and a
	// relation that shadows an inherited one under the same name collides
	// when the targets differ.
	c.resolveRelationTargets()

	// Phase 4: Report inheritance cycles. Linearization does not follow an
	// extends reference inside a cycle, so it walks an acyclic graph.
	c.markCycles()

	// Phase 5: Complete each type (linearize, merge, validate)
	c.completeTypes()

	// Phase 5b: Concrete types must declare or inherit a primary key. Collected
	// (not aborted here) so collision/relation/invariant diagnostics still surface
	// in the same pass; the final error gate below ends completion.
	c.validatePrimaryKeys()

	// Phase 5c: A property may not carry the name the evaluator binds.
	c.validatePropertyNames()

	// Phase 6: Detect collisions
	c.detectCollisions()

	// Phase 7: Validate relation targets against the rules that need the
	// merged view — a composition reaches a concrete part, an association a
	// concrete non-part, and a part type carries no association.
	c.validateRelationTargets()

	// Phase 7b: Validate invariant expressions (static property checking)
	c.validateInvariantExpressions()

	// Phase 7c: Validate annotations (name, placement, args, target eligibility).
	// Runs after linearization so property-reference arguments can resolve
	// against inherited properties.
	c.validateAnnotations()

	// Phase 7d: Emit the shadowed-annotation warnings linearization queued. It
	// must follow 7c: the warning tells the user to re-state the annotation, which
	// is wrong advice for one this same load rejects, and only 7c knows which
	// those are.
	c.flushShadowedAnnotations()

	// Final check for any errors THIS completion collected — its own error
	// delta, not the shared collector's total: errors collected before this
	// completion began belong to other schemas in the same load.
	if c.gate.tripped() {
		return Schema{}
	}

	// Phase 8: Seal this schema's own declarations.
	c.sealOwnDeclarations()

	return c.schema
}

// sealOwnDeclarations closes this schema's own declarations to mutation.
// Relations come from the own sets: a merged set carries an ancestor's
// [Relation] records, already sealed by their owning schema.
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

// declaration is a name's first declaration in a schema.
type declaration struct {
	kind  string // "type" or "datatype", as a message writes it
	index int    // its place in the model's Types or DataTypes, or -1-i for Lost[i]
	span  location.Span
}

// indexDeclarations records the first declaration of each type and datatype
// name: the earliest in the source, whatever its kind, a declaration that did
// not parse included. Of two declarations at one span, which only a model built
// by hand holds, the first is the one visited first: a type before a datatype,
// then the model's order. A declaration that did not parse and is not its
// name's first is reported here, since no later phase visits it.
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
		// A name a lost declaration declares first resolves to nothing, so a
		// reference to it defers to the E_SYNTAX; a later one leaves the
		// name to its first declaration.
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

// redeclared reports whether the declaration of name at index of its kind's
// list is not the name's first one. It reports a later one as a duplicate, and
// records the name as invalid when the first is of the other kind.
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

// indexTypes creates Type objects and indexes them by name. A declaration
// that is not its name's first is reported and skipped, so every duplicate
// is diagnosed in one pass and downstream phases see one declaration per
// name.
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

		// Set precise name span for go-to-definition accuracy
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

		// Convert and set declared properties
		props := c.convertProperties(td.Properties, td.Name)
		t.setProperties(props)

		// Convert and set declared relations (split into associations/compositions)
		assocs, comps := c.convertRelations(td.Relations, td.Name)
		t.setAssociations(assocs)
		t.setCompositions(comps)

		// Convert and set invariants
		invariants := c.convertInvariants(td.Name, td.Invariants)
		t.setInvariants(invariants)

		// Convert and set type-level annotations (@@name members)
		t.setAnnotations(convertAnnotations(td.Annotations))

		c.typeIndex[td.Name] = t
		types = append(types, t)
	}

	c.schema.setTypes(types)
}

// indexDataTypes creates DataType objects and indexes them by name. It skips
// a later declaration as indexTypes does.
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

// indexImports validates and indexes import declarations. Every declaration is
// validated and one bad declaration does not hide another. A later declaration
// of a duplicated alias is dropped keep-first (no Import), so references resolve
// against the kept first binding. A declaration rejected for colliding with a
// local type/datatype name is marked deferred instead, so references through its
// alias defer to the rejection's single root-cause diagnostic rather than
// silently resolving against the import the loader did resolve, or re-blaming
// E_UNKNOWN_TYPE at each reference site. A reference through the alias a
// refused path would derive defers the same way ([importDecl.RefusedAlias]).
func (c *completer) indexImports() {
	imports := make([]Import, 0, len(c.model.Imports))
	aliasIndex := make(map[string]*importDecl)

	for _, id := range c.model.Imports {
		if id.unnamed() {
			continue
		}

		// Duplicate alias (keep-first): the first declaration of an alias owns
		// the slot — even one later rejected as colliding — so a repeat is
		// reported once here as E_DUPLICATE_IMPORT and stays inert. The slot is
		// claimed before the collision check below; otherwise two imports whose
		// alias collides with a local name would each draw
		// E_IMPORT_ALIAS_COLLISION and never the duplicate report.
		if existing, dup := aliasIndex[id.Alias]; dup {
			c.errorf(id.Span, diag.E_DUPLICATE_IMPORT,
				"alias %q already used for import %s; use explicit 'as' to disambiguate\n    existing: import %s\n    new:      import %s",
				id.Alias, existing.shownPath(), existing.shownPath(), id.shownPath())
			continue
		}
		aliasIndex[id.Alias] = id

		// An alias may not be a local type's or datatype's name: a qualified
		// reference's qualifier would be ambiguous against it. The deferred entry
		// overwrites any resolution the loader made, so a reference through the
		// alias cannot silently resolve against the rejected import.
		if local, collides := c.declared[id.Alias]; collides {
			c.errorf(id.Span, diag.E_IMPORT_ALIAS_COLLISION,
				"import alias %q collides with local %s name", id.Alias, local.kind)
			c.resolvedImports[id.Alias] = importResolution{deferred: true}
			continue
		}

		// Key-absent: the resolution map reached completion without an entry for
		// this alias — a loader bug, not a user error, which is why it is
		// E_INTERNAL rather than a member of the import-resolution family. The
		// loader binds or fails every alias before completion. Reported and skipped.
		resolved, present := c.resolvedImports[id.Alias]
		if !present {
			c.collector.Collect(diag.NewIssue(diag.Fatal, diag.E_INTERNAL,
				fmt.Sprintf("import alias %q has no resolved SourceID; ensure loader provides all import resolutions", id.Alias)).
				WithSpan(id.Span).
				WithDetail(diag.DetailKeyAlias, id.Alias).
				WithDetail(diag.DetailKeyImportPath, id.Path).Build())
			continue
		}
		// A deferred entry holds no SourceID and yields a zero-ResolvedSourceID
		// Import, with no further diagnostic: the loader already reported why the
		// alias has no resolution.
		imports = append(imports, newImport(id.Path, id.Alias, resolved.sourceID, id.Span))
	}

	// A refused path's alias claims no slot, so one a declaration holds keeps
	// its binding; any other defers its references to the refusal.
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

// convertProperties converts propertyDecl to Property.
// Detects duplicate property declarations within the same type.
func (c *completer) convertProperties(decls []*propertyDecl, ownerType string) []Property {
	props := make([]Property, 0, len(decls))
	seen := make(map[string]*propertyDecl) // Track first occurrence for related info

	for _, pd := range decls {
		if pd == nil {
			continue
		}

		// Check for duplicate property within same type
		if existing, ok := seen[pd.Name]; ok {
			c.collector.Collect(diag.NewIssue(diag.Error, diag.E_DUPLICATE_PROPERTY,
				fmt.Sprintf("property %q is defined multiple times in type %q", pd.Name, ownerType)).
				WithSpan(pd.Span).
				WithRelated(diag.RelatedInfo{
					Span:    existing.Span,
					Message: "first defined here",
				}).Build())
			continue // Skip duplicate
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

// convertRelations converts relationDecl to Relation, splitting by kind. A
// type declares one relation per field, of either kind, as go/types keeps the
// first of two declarations of one name: a later relation of a field is
// E_DUPLICATE_RELATION and is not a member. A relation name is UPPER_SNAKE, so
// each spelling of a field that is not also drew E_INVALID_NAME.
func (c *completer) convertRelations(decls []*relationDecl, ownerType string) (assocs, comps []Relation) {
	seen := make(map[string]*relationDecl) // the first relation of each field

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

		// Convert edge properties (associations only). A name declared twice
		// is one error, as it is for a node property.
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

		// Map relationDecl kind to RelationKind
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
			TypeID{}, // Resolved during completion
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

// convertInvariants converts invariantDecl to Invariant. An invariant's
// message is its identity, so a message declared twice on one type is a
// duplicate: the first declaration with a message and an expression is kept,
// and each later one reported.
func (c *completer) convertInvariants(typeName string, decls []*invariantDecl) []Invariant {
	invs := make([]Invariant, 0, len(decls))
	first := make(map[string]*invariantDecl, len(decls))

	for _, id := range decls {
		if id == nil {
			continue
		}
		// An invariant's message is its identity and the text a failure
		// reports; its expression is what it checks. Either absent is refused
		// here, once, and nothing downstream tolerates the state.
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

// convertAnnotations turns parsed annotationDecls into model Annotations,
// mirroring convertInvariants. Argument semantic kinds start at the zero kind;
// validateAnnotations stamps them after linearization, before sealing. Used for
// both type-level annotations (in indexTypes) and property-trailing ones (in
// convertProperties), so property and type annotations share one conversion.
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

// resolveAliasConstraints resolves every datatype reference in datatypes,
// properties and edge properties. Datatypes resolve depth-first over the
// reference graph, each once, so a datatype is complete before any reference
// copies its constraint, whatever the declaration order. A reference cycle
// runs through List elements alone, since no door admits a datatype declared as
// another, and is one issue at its first-declared member. A datatype or a property
// whose List nests past the parser's bound through the datatypes it names is
// refused as one the source writes out is.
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

// resolveDataType resolves dt's constraint once, after that of each datatype
// the chain from dt names, and nests no call per link. A chain that returns to
// one of its datatypes is a cycle: each datatype on it fails, and a datatype
// that fails keeps its declared constraint.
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

// reportDataTypeCycle reports cycle, the datatypes in the order each names the
// next, once, at its first-declared member: one cycle is one mistake, and an
// issue per member would let a long cycle meet the issue limit. The message
// names the cycle from that member, and each member's reference to the next is
// related information, as each extends reference of an inheritance cycle is.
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

// namedDataType returns the local datatype that dt's constraint names under
// its List levels, as [completer.resolveReference] finds it.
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

// listWithinBound reports whether the List levels of con, a resolved
// constraint, stay within [parse.MaxNesting] through the datatypes it names,
// and reports one past it at span. A datatype con names passed here or was
// reported too deep where it is declared: con is then refused with no issue of
// its own, and the count ends within twice the bound.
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

// resolveConstraint resolves every datatype reference in con, at any List
// depth, and reports an unknown name at span, the reference's.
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

// resolveReference resolves one datatype name to an alias carrying the
// datatype's resolved constraint. An unknown name is E_UNKNOWN_TYPE at the
// reference, and a declared-but-failed import and an invalid name defer. A
// local datatype that failed was reported by its own resolution; the reference
// carries the constraint it declares, so a later phase still judges its shape
// (a List datatype is refused on an edge whether or not its element resolved).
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

// aliasResolution classifies an import qualifier against the resolution map —
// the single source of truth for alias state during completion. It is the one
// interpreter of that map's three-state sentinel for a reference, so the
// deferral and resolution sites cannot disagree about an alias the way a Schema.ImportByAlias
// reader and a resolvedImports reader once could (the divergence that let a
// completion-rejected alias resolve silently on one path while re-blaming
// E_UNKNOWN_TYPE on another).
type aliasResolution int

const (
	// aliasAbsent: the qualifier names no declared import — a genuine unknown
	// reference (a user typo).
	aliasAbsent aliasResolution = iota
	// aliasDeferred: the import is declared but unresolved (failed load or
	// rejected declaration); its root cause already carries a diagnostic.
	aliasDeferred
	// aliasResolved: the import is declared and resolved to a SourceID.
	aliasResolved
)

// classifyQualifier interprets the resolution map for one qualifier.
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

// referenceDeferred reports whether a type reference's failure to resolve stays
// silent, its root cause being already reported: a local name that is
// invalid, or a qualifier that names a declared-but-failed import. An
// undeclared qualifier is unknown. A caller asks only once the reference has
// failed to resolve, so an invalid name's refused declaration is the type.
func (c *completer) referenceDeferred(ref TypeRef) bool {
	if ref.Qualifier() == "" {
		return c.invalidNames[ref.Name()]
	}
	state, _ := c.classifyQualifier(ref.Qualifier())
	return state == aliasDeferred
}

// constraintKindUnknown reports whether a constraint's kind is not known: it is
// nil, or it bottoms out in an alias that did not resolve (an undeclared name,
// a deferred import, an invalid name). The cause of each is already reported,
// so a rule that judges a property by its kind, as the primary-key and
// annotation-target rules do, defers rather than stack a second issue on it. A
// List is known whatever its element resolves to, since no such rule reads the
// element. A constraint whose argument the parser refused keeps its kind.
//
// It couples to [completer.resolveAliasConstraints] leaving an unresolved
// terminal as an [AliasConstraint]: a placeholder there would turn this false.
func constraintKindUnknown(constraint Constraint) bool {
	if constraint == nil {
		return true
	}
	terminal, isAlias := ResolveAlias(constraint).(AliasConstraint)
	return isAlias && !terminal.isResolved()
}

// referenceParts splits a datatype reference as the DSL writes one, Name or
// alias.Name, into its import qualifier and its datatype name. ok is false for
// any other text, which is returned whole as the name, so it names no datatype.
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

// isDataTypeName reports whether s is a name the DSL declares a datatype by:
// an uppercase letter, then letters, digits and underscores, and no built-in
// type name.
func isDataTypeName(s string) bool {
	return parse.IsIdentifier(s) && s[0] <= 'Z' && !parse.IsDatatypeKeyword(s)
}

// validateRelationProperties validates edge properties on all relations.
// Specifically checks that relation properties do not use Vector or List
// types (per spec). Findings are per-property diagnostics; the constraint
// objects themselves are unchanged by the check.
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

// isVectorConstraint checks if a constraint is or resolves to a Vector type.
// Unwraps alias constraints to check the underlying type.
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

// isListConstraint checks if a constraint is or resolves to a List type.
// Unwraps alias constraints to check the underlying type.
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

// isPrimaryKeyAllowed returns true if the constraint's underlying type is
// permitted as a primary key. Only String, UUID, Date, and Timestamp are
// allowed. Aliases are unwrapped to check the resolved type.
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

// validatePropertyNames refuses an own property named self, at its declaration:
// self is bound to the instance in every invariant, at load and at evaluation
// alike, so neither the bare name nor $self reaches the property. Own properties only — an
// inherited one was refused where it was declared. The grammar admits the
// spelling; this is a binding rule, not a lexical one. A relation is read by its
// UPPER_SNAKE name, which is never self.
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

// validatePrimaryKeys enforces that every concrete (non-abstract, non-part) type
// declares or inherits at least one primary key. A node needs identity to be added to
// a graph (see Graph.Add / E_GRAPH_MISSING_PK) or referenced by an association;
// enforcing it at load fails fast for every consumer (gogen, schema/cypher, neo4j, the
// LSP), not only graph construction. Abstract types (not instantiable) and part types
// (embedded, no independent identity — PK-less parts are a supported composition
// feature) are exempt. Errors are collected; the caller's final error gate aborts.
func (c *completer) validatePrimaryKeys() {
	for _, t := range c.schema.types {
		if t.IsAbstract() || t.IsPart() || t.HasPrimaryKey() {
			continue
		}
		// A type whose merged property set carries a declared `primary` flag
		// never draws absence-blame: an empty extracted key slice despite a
		// declared primary means key extraction rejected the declaration for
		// its type (E_INVALID_PRIMARY_KEY_TYPE), and stacking
		// E_NO_PRIMARY_KEY on top would re-report the same root cause.
		if hasDeclaredPrimary(t) {
			continue
		}
		// A type whose merged view is partial may hold its key in what it
		// cannot see; the cause is already reported.
		if c.chainIncomplete(t) {
			continue
		}
		c.errorf(t.Span(), diag.E_NO_PRIMARY_KEY,
			"concrete type %q has no primary key; declare a 'primary' property or inherit one from a parent type",
			c.typeRef(t))
	}
}

// hasDeclaredPrimary reports whether any merged property carries the
// primary flag, independent of whether key extraction accepted it into
// the type's primary keys.
//
// It short-circuits on the first primary rather than counting: the answer is a
// bool, and a type with a hundred merged properties should not walk them all to
// learn that its first one is a key. The @index redundancy rule, which once
// shared a counting helper with this, now reads the EXTRACTED keys
// ([Type.PrimaryKeys]) instead — a stricter question that this gate deliberately
// does not ask, since a primary rejected for its type is still a declared one.
func hasDeclaredPrimary(t Type) bool {
	for p := range t.AllProperties() {
		if p.IsPrimaryKey() {
			return true
		}
	}
	return false
}

// chainIncomplete reports whether t's merged view may lack a member it has:
// t or a type in its declared-inheritance closure is in an inheritance cycle
// with another type (whose inner references linearization does not follow; a
// type that extends only itself loses nothing by it), names an extends
// supertype that does not resolve here, or lost a member of its body to a
// syntax error. Each cause is already reported, so a verdict a missing member
// would decide — an absent key, an unknown member, an unsettled key shape —
// defers on it, as go/types defers on an operand of type Invalid.
//
// The walk follows local supertypes only: a resolved cross-schema supertype
// completed in its own schema, where it lost nothing, so it is a leaf. Every
// type reached is memoized, so a chain is walked once across all queries. Like
// linearization, the walk does not follow a reference inside a cycle group
// ([completer.cycleEdge]), so it terminates.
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

// errorf reports an error at the given span. A message names a type as
// [completer.typeRef] does, so a type of another schema reads as the source
// writes it; TestCompleterMessages_NameATypeByTypeRef refuses a call that
// passes a Type's Name directly.
func (c *completer) errorf(span location.Span, code diag.Code, format string, args ...any) {
	c.collector.Collect(diag.NewIssue(diag.Error, code, fmt.Sprintf(format, args...)).WithSpan(span).Build())
}

// errorfRelated is [completer.errorf] for a diagnostic that points at other
// declarations as well as its own.
func (c *completer) errorfRelated(
	span location.Span, code diag.Code, related []diag.RelatedInfo, format string, args ...any,
) {
	c.collector.Collect(diag.NewIssue(diag.Error, code, fmt.Sprintf(format, args...)).
		WithSpan(span).WithRelated(related...).Build())
}
