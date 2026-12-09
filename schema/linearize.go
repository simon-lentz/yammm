package schema

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/internal/typekind"
	"github.com/simon-lentz/yammm/location"
)

// markCycles reports each group of local types that extend one another, once,
// as E_INHERIT_CYCLE, and records each member's group for
// [completer.cycleEdge]. A group is a strongly connected component of the
// extends references, so its one issue does not depend on declaration order or
// on how many references close it. A cycle stays within one schema, since an
// import never reaches back to its importer.
func (c *completer) markCycles() {
	types := c.schema.types
	order := make(map[Type]int, len(types))
	for i, t := range types {
		order[t] = i
	}
	c.cycleGroup = make(map[Type]int)
	c.cycleMembers = [][]Type{nil}
	for i, group := range stronglyConnected(types, c.localSupertypes) {
		for _, t := range group {
			c.cycleGroup[t] = i + 1
		}
		c.cycleMembers = append(c.cycleMembers, slices.Clone(group))
		c.reportInheritCycle(group, order)
	}
}

// aCycleHolds reports whether a cycle group t reaches from outside holds two
// definitions: a member's lineage declares each, or one equal to it. An edit of
// the cycle can then make a member meet both, which t would carry, or drop the
// supertype that brings one to t, so t withholds its verdict on the pair; the
// group's E_INHERIT_CYCLE is the report. The rule withholds every pair an edit
// can decide, and for invariants, whose own declaration replaces an inherited
// one, some pairs that every edit leaves.
func (c *completer) aCycleHolds(t Type, holdsA, holdsB func(Type) bool) bool {
	if len(c.cycleMembers) < 2 {
		return false
	}
	own := c.cycleGroup[t]
	var judged map[int]bool
	for id := range t.SuperTypes() {
		g := c.cycleGroup[c.resolveTypeID(id)]
		if g == 0 || g == own || judged[g] {
			continue
		}
		if judged == nil {
			judged = make(map[int]bool)
		}
		judged[g] = true
		a, b := false, false
		for _, m := range c.cycleMembers[g] {
			a, b = a || holdsA(m), b || holdsB(m)
		}
		if a && b {
			return true
		}
	}
	return false
}

// cycleEdge reports whether t's extends reference to super lies inside a cycle
// group. Linearization does not follow such a reference, as it does not follow
// one that does not resolve: E_INHERIT_CYCLE is its report, so the graph it
// walks is acyclic and every type it completes holds only members that no edit
// of the cycle can take away. [completer.chainIncomplete] marks the types whose
// view is partial for it.
func (c *completer) cycleEdge(t, super Type) bool {
	g := c.cycleGroup[t]
	return g != 0 && c.cycleGroup[super] == g
}

// localSupertypes returns the local types t's extends clause names, in its
// order.
func (c *completer) localSupertypes(t Type) []Type {
	var supers []Type
	for ref := range t.Inherits() {
		if ref.Qualifier() != "" {
			continue
		}
		if s, ok := c.typeIndex[ref.Name()]; ok {
			supers = append(supers, s)
		}
	}
	return supers
}

// reportInheritCycle reports one group at its first-declared type. The message
// names the shortest cycle through that type, and each extends reference inside
// the group is related information, so the author sees every reference that
// one edit can remove.
func (c *completer) reportInheritCycle(group []Type, order map[Type]int) {
	slices.SortFunc(group, func(a, b Type) int { return order[a] - order[b] })
	in := make(map[Type]bool, len(group))
	for _, t := range group {
		in[t] = true
	}
	anchor := group[0]
	names := shortestCycle(anchor, group, c.localSupertypes, Type.Name)

	var related []diag.RelatedInfo
	for _, t := range group {
		for ref := range t.Inherits() {
			if s, ok := c.typeIndex[ref.Name()]; ok && ref.Qualifier() == "" && in[s] {
				related = append(related, diag.RelatedInfo{
					Span:    ref.Span(),
					Message: fmt.Sprintf("%s extends %s", t.Name(), s.Name()),
				})
			}
		}
	}
	c.errorfRelated(anchor.Span(), diag.E_INHERIT_CYCLE, related,
		"inheritance cycle detected: %s", strings.Join(names, " -> "))
}

// completeTypes linearizes inheritance and merges members for each type.
// Per-type findings (unknown supertypes, rejected primary-key types,
// inheritance conflicts) are collected; every type is completed so each
// carries its merged member view for the downstream phases.
func (c *completer) completeTypes() {
	completed := make(map[string]bool)

	// Set schema name on each type for cross-schema display.
	schemaName := c.schema.Name()
	for _, t := range c.schema.types {
		t.setSchemaName(schemaName)
	}

	var completeType func(t Type)
	completeType = func(t Type) {
		if completed[t.Name()] {
			return
		}

		// Mark early to handle re-entry during recursion
		completed[t.Name()] = true

		// Complete supertypes first
		// The walk never reaches t again: a cross-schema inheritance cycle
		// would need mutual import, which the loader refuses (E_IMPORT_CYCLE),
		// and a local one is not followed (cycleEdge).
		supers := make([]TypeID, 0)
		seenSupers := make(map[TypeID]bool)

		// DFS traversal of inheritance, left-to-right, keep-first
		var linearize func(ref TypeRef) //nolint:staticcheck // recursive closure requires separate declaration
		linearize = func(ref TypeRef) {
			resolved := c.resolveTypeRef(ref)
			if resolved.IsZero() {
				// Defer an invalid local name, and a qualified ref when its
				// qualifier names an import the loader saw but could not resolve:
				// the refused declaration or the import failure already carries the
				// root-cause diagnostic, and blaming every reference to it would
				// bury it in noise. With a resolved
				// import, a qualified supertype that still does not resolve is a genuine error (an undefined alias, or a type absent
				// from the imported schema), as [completer.resolveRelationTarget] judges one;
				// silently dropping it would strip the child of every inherited
				// member with no diagnostic.
				if c.referenceDeferred(ref) {
					return
				}
				c.errorf(ref.Span(), diag.E_UNKNOWN_TYPE,
					"unknown type %q in extends clause of type %q", ref.String(), c.typeRef(t))
				return
			}
			if !typekind.Extends(t.kind(), resolved.kind()) {
				c.errorf(ref.Span(), diag.E_INVALID_SUPERTYPE,
					"%s %q extends %s %q: a supertype is abstract or of the subtype's own kind",
					typeKindName(t), c.typeRef(t), typeKindName(resolved), ref.String())
			}
			if c.cycleEdge(t, resolved) {
				return
			}

			id := resolved.ID()
			if seenSupers[id] {
				return // Keep-first deduplication
			}
			seenSupers[id] = true

			// Complete local supertypes FIRST (before reading their ancestors).
			// This ensures SuperTypes() is populated even when derived types
			// are declared before their base types in the source file.
			if ref.Qualifier() == "" {
				if st, exists := c.typeIndex[ref.Name()]; exists {
					completeType(st)
				}
			}

			// Now read supertype's ancestors (guaranteed to be populated)
			for superID := range resolved.SuperTypes() {
				if !seenSupers[superID] {
					seenSupers[superID] = true
					supers = append(supers, superID)
				}
			}

			supers = append(supers, id)
		}

		// Process declared inherits
		for ref := range t.Inherits() {
			linearize(ref)
		}

		t.setSuperTypes(supers)

		// Merge properties from ancestors, then settle their annotations.
		// The order is load-bearing: resolveInheritedAnnotations replaces
		// entries of allProps with annotation-merged clones, and
		// setAllProperties snapshots those records into the by-name index, so
		// indexing first would leave Type.Property returning the structural
		// survivor with one ancestor's annotations instead of the union.
		direct := c.directSuperTypes(t)
		allProps := c.mergeProperties(t, supers, direct)
		c.resolveInheritedAnnotations(t, direct, allProps)
		t.setAllProperties(allProps)

		// Extract primary keys. mergeProperties emits t's own properties first
		// (unmodified) and inherited ones after, so allProps[:ownPropCount] are
		// exactly t's own — an O(1), record-exact "declared on t?" test for the
		// rejection branch below, without a clone or a per-type set.
		ownPropCount := len(t.properties)
		pks := make([]Property, 0)
		for i, p := range allProps {
			if p.IsPrimaryKey() {
				// A primary whose kind is not known is a key all the same, and
				// the cause of its type's failure is already reported.
				if constraintKindUnknown(p.Constraint()) {
					pks = append(pks, p)
					continue
				}
				if !isPrimaryKeyAllowed(p.Constraint()) {
					// Report only at the declaring type. An inherited rejected
					// primary was already reported when its ancestor completed
					// (supertypes complete before their subtypes); re-checking the
					// same inherited Property at every descendant would duplicate
					// the identical diagnostic at the identical span. i < ownPropCount
					// holds exactly for t's own properties (see above).
					if i < ownPropCount {
						c.errorf(p.Span(), diag.E_INVALID_PRIMARY_KEY_TYPE,
							"property %q: %s cannot be used as a primary key (allowed: String, UUID, Date, Timestamp)",
							p.Name(), ResolveAlias(p.Constraint()).Kind())
					}
					continue
				}
				pks = append(pks, p)
			}
		}
		t.setPrimaryKeys(pks)

		// Merge associations from ancestors
		allAssocs := c.mergeRelations(t, slices.Collect(t.Associations()), supers, RelationAssociation)
		t.setAllAssociations(allAssocs)

		// Merge compositions from ancestors
		allComps := c.mergeRelations(t, slices.Collect(t.Compositions()), supers, RelationComposition)
		t.setAllCompositions(allComps)

		// Merge invariants from ancestors
		allInvs := c.mergeInvariants(t)
		t.setAllInvariants(allInvs)

		// Merge type-level annotations from ancestors
		allAnns := c.mergeAnnotations(t, supers)
		t.setAllAnnotations(allAnns)
	}

	for _, t := range c.schema.types {
		completeType(t)
	}

	// Each local supertype's list is set once: a rebuild per subtype costs the
	// cube of a chain's depth. An imported supertype is sealed and takes none.
	subs := make(map[string][]TypeID)
	var order []string
	for _, t := range c.schema.types {
		for superID := range t.SuperTypes() {
			if superID.SchemaPath() != c.sourceID {
				continue
			}
			if _, ok := subs[superID.Name()]; !ok {
				order = append(order, superID.Name())
			}
			subs[superID.Name()] = append(subs[superID.Name()], t.ID())
		}
	}
	for _, name := range order {
		c.typeIndex[name].setSubTypes(subs[name])
	}
}

// resolveTypeRef resolves a TypeRef to a Type.
func (c *completer) resolveTypeRef(ref TypeRef) Type {
	if ref.Name() == "" {
		return Type{}
	}

	if ref.Qualifier() == "" {
		// Local type
		return c.typeIndex[ref.Name()]
	}

	// Qualified type
	importedSchema, ok := c.resolveImportedSchema(ref.Qualifier())
	if !ok {
		return Type{}
	}

	t, _ := importedSchema.Type(ref.Name())
	return t
}

// resolveImportedSchema resolves a non-empty import qualifier to the imported
// schema through the resolution map — read by [completer.classifyQualifier], as
// every qualifier-resolving site reads it — returning false when the qualifier
// is absent or deferred. It is the completion-time counterpart to the runtime [Schema.ResolveType] /
// [Schema.ResolveDataType], which read the wired Import objects instead; routing
// completion through classifyQualifier keeps a qualifier's deferred/resolved
// state read in one place during a load, not two.
func (c *completer) resolveImportedSchema(qualifier string) (Schema, bool) {
	state, sourceID := c.classifyQualifier(qualifier)
	if state != aliasResolved {
		return Schema{}, false
	}
	s, ok := c.loaded[sourceID]
	return s, ok
}

// resolveTypeID resolves a TypeID to a Type.
func (c *completer) resolveTypeID(id TypeID) Type {
	if id.SchemaPath() == c.sourceID {
		return c.typeIndex[id.Name()]
	}

	importedSchema, ok := c.loaded[id.SchemaPath()]
	if !ok {
		return Type{}
	}

	t, _ := importedSchema.Type(id.Name())
	return t
}

// annotationSource pairs an inherited annotation with the direct supertype whose
// merged view supplied it, so a conflict diagnostic can name where each side
// reached the type from rather than reading a declaring scope off a merged
// clone, which can name the same ancestor twice.
type annotationSource struct {
	from Type
	ann  Annotation
}

// mergeProperties merges a type's own properties with those it inherits, one
// rule per property name over every declaration of that name on its linearized
// ancestors:
//
//   - The type's own declaration must narrow (equal, or Property.canNarrowFrom)
//     every inherited declaration of its name, and it is the property.
//   - With no own declaration, the property is the inherited declaration that
//     narrows every other. With none, the load fails.
//
// The verdict does not depend on the order of an extends clause. A failure
// draws one E_PROPERTY_CONFLICT per type and property, at the type where it
// forms: a type that does not declare the name draws one only when two of its
// declarations that are apart meet there first, a pair no direct supertype
// already failed on ([firstNewPair]). An own declaration no verdict decides
// still fails where two such new inherited declarations have disjoint shapes
// ([shapesDisjoint]), since no type narrows both. A pair is judged only when
// its verdict holds whatever the parts not known resolve to
// ([completer.propertyVerdict]): a declaration of unknown type, or one whose
// argument the parser refused, withholds only the verdicts it decides.
//
// Declarations that narrow each other are equal, and the merged view holds the
// one the first of direct supertypes holds, so a re-declaration stands in place
// of the declaration it re-declares. The result holds own properties in
// declaration order, then each inherited name at the place of its first
// declaration in linearization order; key order, generated field order and
// documentation order read it. Where no declaration is the property, the place
// holds the first of unknown type, so the rules that read the merged view defer
// to its reported cause, or else the first. A refused argument fails the load
// and leaves the kind each rule reads, so it moves no place. The rule decides
// STRUCTURE only:
// [completer.resolveInheritedAnnotations] settles annotations.
func (c *completer) mergeProperties(t Type, supers []TypeID, direct []Type) []Property {
	result := slices.Collect(t.Properties())
	at := make(map[string]int, len(result))
	for i, p := range result {
		at[p.Name()] = i
	}
	ownCount := len(result)

	// The linearized ancestors are transitively closed, so reading each one's
	// own declarations reads every inherited declaration once.
	inherited := make(map[string][]Property)
	for _, superRef := range supers {
		for p := range c.resolveTypeID(superRef).Properties() {
			inherited[p.Name()] = append(inherited[p.Name()], p)
			if _, ok := at[p.Name()]; !ok {
				at[p.Name()] = len(result)
				result = append(result, p)
			}
		}
	}

	picked := make(map[string]Property)
	for i, p := range result {
		decls := inherited[p.Name()]
		if len(decls) == 0 {
			continue
		}
		key := propertyKey{t, p.Name()}
		above := func(a, b Property) bool {
			return c.aSuperCarries(t, func(s Type) bool {
				prior := c.failedProperties[propertyKey{s, p.Name()}]
				return holdsEqual(prior, a, Property.equal) && holdsEqual(prior, b, Property.equal)
			}) || c.aCycleHolds(t, func(m Type) bool { return c.holdsProperty(m, a) }, func(m Type) bool { return c.holdsProperty(m, b) })
		}
		if i < ownCount {
			var wider []Property
			unknown, open := false, false
			for _, d := range decls {
				switch c.propertyVerdict(p, d) {
				case fails:
					wider = append(wider, d)
				case undecided:
					open = true
					unknown = unknown || typeUnknown(p) || typeUnknown(d)
				case holds:
				}
			}
			if len(wider) > 0 || unknown {
				c.conflictedProperties[p] = true
			}
			if len(wider) > 0 || open {
				// The type judged every pair it reaches, so a subtype does
				// not judge one of them again.
				c.failedProperties[key] = append(slices.Clone(decls), p)
			}
			if len(wider) == 0 {
				disjoint := func(a, b Property) bool { return shapesDisjoint(a.Constraint(), b.Constraint()) }
				if d1, d2, ok := firstNewPair(decls, disjoint, above); ok && open {
					c.conflictedProperties[p] = true
					c.errorfRelated(t.Span(), diag.E_PROPERTY_CONFLICT, []diag.RelatedInfo{
						{Span: p.Span(), Message: "the type's own definition"},
						{Span: d1.Span(), Message: "inherited definition it cannot narrow with the other"},
						{Span: d2.Span(), Message: "inherited definition it cannot narrow with the other"},
					}, "type %q declares property %q, which cannot narrow both its definitions from %s and %s",
						c.typeRef(t), p.Name(), c.scopeRef(d1), c.scopeRef(d2))
				}
				continue
			}
			related := []diag.RelatedInfo{{Span: p.Span(), Message: "the type's own definition"}}
			for _, d := range wider {
				related = append(related, diag.RelatedInfo{Span: d.Span(), Message: "inherited definition it does not narrow"})
			}
			c.errorfRelated(t.Span(), diag.E_PROPERTY_CONFLICT, related,
				"type %q declares property %q, which does not narrow its definition from %s",
				c.typeRef(t), p.Name(), c.scopeRef(wider[0]))
			continue
		}
		if d := minimal(decls); !slices.ContainsFunc(decls, func(e Property) bool { return !narrows(d, e) }) {
			result[i] = d
			picked[p.Name()] = d
			continue
		}
		d, apart, ok := c.inheritedConflict(decls)
		if u := slices.IndexFunc(decls, typeUnknown); u >= 0 {
			result[i] = decls[u]
		}
		if !ok {
			continue
		}
		c.failedProperties[key] = decls
		if above(d, apart) {
			if d, apart, ok = firstNewPair(decls, c.propertiesApart, above); !ok {
				continue
			}
		}
		related := make([]diag.RelatedInfo, len(decls))
		for j, e := range decls {
			related[j] = diag.RelatedInfo{Span: e.Span(), Message: "definition declared here"}
		}
		c.errorfRelated(t.Span(), diag.E_PROPERTY_CONFLICT, related,
			"type %q inherits definitions of property %q from %s and %s, and neither narrows the other",
			c.typeRef(t), p.Name(), c.scopeRef(d), c.scopeRef(apart))
	}

	for _, s := range direct {
		for q := range s.AllProperties() {
			if d, ok := picked[q.Name()]; ok && narrows(q, d) && narrows(d, q) {
				result[at[q.Name()]] = q
				delete(picked, q.Name())
			}
		}
	}
	return result
}

// scopeRef names the type that declares p, an inherited property of a type,
// as [completer.typeIDRef] names it.
func (c *completer) scopeRef(p Property) string {
	return c.typeIDRef(p.DeclaringScope().TypeID())
}

// holdsProperty reports whether m or one of its linearized ancestors declares
// p or a declaration equal to it, or m's record of a conflict holds one.
func (c *completer) holdsProperty(m Type, p Property) bool {
	declares := func(s Type) bool {
		return slices.ContainsFunc(s.properties, func(q Property) bool { return q.Name() == p.Name() && (q == p || q.equal(p)) })
	}
	return declares(m) || slices.ContainsFunc(m.superTypes, func(id TypeID) bool { return declares(c.resolveTypeID(id)) }) ||
		holdsEqual(c.failedProperties[propertyKey{m, p.Name()}], p, Property.equal)
}

// propertyKey names one property of one type.
type propertyKey struct {
	t    Type
	name string
}

// inheritedConflict returns two inherited declarations of one property of
// which neither can narrow the other, whatever the parts not known resolve to
// ([completer.propertiesApart]), when two such exist: the minimal of the
// declarations that hold no unknown type and no refused argument and the first
// it is apart from, or else the first two apart in decls order. With no such
// pair some declaration could narrow every other: a verdict that fails one way
// alone makes the other declaration strictly narrower, so it cannot cycle.
func (c *completer) inheritedConflict(decls []Property) (Property, Property, bool) {
	decided := slices.DeleteFunc(slices.Clone(decls), func(p Property) bool { return typeUnknown(p) || argumentRefused(p) })
	if len(decided) > 0 {
		// d is minimal among decided, so when every declaration is decided and
		// none narrows every other, some declaration is apart from d, and the
		// search below runs only beside an undecided one.
		d := minimal(decided)
		if e := slices.IndexFunc(decls, func(e Property) bool { return c.propertiesApart(d, e) }); e >= 0 {
			return d, decls[e], true
		}
	}
	for i, x := range decls {
		if j := slices.IndexFunc(decls[i+1:], func(y Property) bool { return c.propertiesApart(x, y) }); j >= 0 {
			return x, decls[i+1+j], true
		}
	}
	return Property{}, Property{}, false
}

// propertiesApart reports whether neither of two declarations of one property
// can narrow the other, whatever the parts not known resolve to.
func (c *completer) propertiesApart(a, b Property) bool {
	return c.propertyVerdict(a, b) == fails && c.propertyVerdict(b, a) == fails
}

// propertyVerdict judges whether a narrows b, two declarations of one property
// name. It fails when a part both hold known rules it out: another key status,
// a required declaration made optional, constraints whose shape rules it out
// ([shapeRulesOut]), or, when every part is known, constraints that do not
// narrow. It is undecided when a part that decides it is not known, or when an
// argument the parser refused could decide it ([couldNarrow]).
func (c *completer) propertyVerdict(a, b Property) verdict {
	switch {
	case narrows(a, b):
		return holds
	case couldNarrow(a, b):
		return undecided
	case a.IsPrimaryKey() != b.IsPrimaryKey(), !b.IsOptional() && a.IsOptional():
		return fails
	case (typeUnknown(a) || typeUnknown(b)) && !shapeRulesOut(b.Constraint(), a.Constraint()):
		return undecided
	}
	return fails
}

// firstNewPair returns the first two of defs, in their order, that are apart
// and that no direct supertype already failed on: a conflict forms where such a
// pair first meets.
func firstNewPair[T any](defs []T, apart, above func(a, b T) bool) (T, T, bool) {
	for i, a := range defs {
		for _, b := range defs[i+1:] {
			if apart(a, b) && !above(a, b) {
				return a, b, true
			}
		}
	}
	var zero T
	return zero, zero, false
}

// holdsEqual reports whether defs holds x or a definition equal to it. Identity
// is tested apart, since a relation whose target did not resolve is equal to
// no relation, itself included.
func holdsEqual[T comparable](defs []T, x T, equal func(T, T) bool) bool {
	return slices.ContainsFunc(defs, func(d T) bool { return d == x || equal(d, x) })
}

// argumentRefused reports whether p's constraint lost an argument the parser
// refused ([refused]).
func argumentRefused(p Property) bool { return refused(p.Constraint()) }

// couldNarrow reports whether a could narrow b once the arguments the parser
// refused are restored: one of them lost an argument, they agree in every part
// no argument decides, and no argument both kept rules it out
// ([argumentsRuleOut]).
// Its verdict is withheld, since the source's arguments are unknown;
// [mergeProperties] reports the conflicts no argument could resolve.
func couldNarrow(a, b Property) bool {
	return (argumentRefused(a) || argumentRefused(b)) &&
		a.IsPrimaryKey() == b.IsPrimaryKey() && (b.IsOptional() || !a.IsOptional()) &&
		sameShape(a.Constraint(), b.Constraint()) && !argumentsRuleOut(b.Constraint(), a.Constraint())
}

// couldEqual reports whether two relations of one field could be equal once
// every part not known is: their targets, unless both resolved, and edge
// properties that one of each pair could narrow to the other once an argument
// the parser refused is restored, or whose types could be equal once they
// resolve.
func couldEqual(a, b Relation) bool {
	if a.Name() != b.Name() || a.Kind() != b.Kind() || a.IsOptional() != b.IsOptional() || a.IsMany() != b.IsMany() {
		return false
	}
	if !a.TargetID().IsZero() && !b.TargetID().IsZero() && a.TargetID() != b.TargetID() {
		return false
	}
	own := map[string]Property{}
	for p := range a.Properties() {
		own[p.Name()] = p
	}
	n := 0
	for q := range b.Properties() {
		n++
		p, ok := own[q.Name()]
		if !ok || (!p.equal(q) && !couldMatch(p, q)) {
			return false
		}
	}
	return n == len(own)
}

// couldMatch reports whether two edge properties of one name could be equal
// once their parts not known are: one lost an argument the parser refused, the
// two have one shape, and no argument both kept differs ([argumentsDiffer]), or one
// is of unknown type and neither shape rules out the other ([shapeRulesOut]).
func couldMatch(p, q Property) bool {
	if p.IsOptional() != q.IsOptional() {
		return false
	}
	if (argumentRefused(p) || argumentRefused(q)) && sameShape(p.Constraint(), q.Constraint()) &&
		!argumentsDiffer(p.Constraint(), q.Constraint()) {
		return true
	}
	return (typeUnknown(p) || typeUnknown(q)) &&
		!shapeRulesOut(p.Constraint(), q.Constraint()) && !shapeRulesOut(q.Constraint(), p.Constraint())
}

// sameShape reports whether two constraints have one kind once aliases are
// resolved, and, for two Lists, elements of one shape.
func sameShape(a, b Constraint) bool {
	a, b = ResolveAlias(a), ResolveAlias(b)
	if a == nil || b == nil || a.Kind() != b.Kind() {
		return false
	}
	la, aList := a.(ListConstraint)
	lb, bList := b.(ListConstraint)
	if aList && bList {
		return sameShape(la.Element(), lb.Element())
	}
	return true
}

// narrows reports whether declaration a narrows declaration b: the two are
// equal, or every value a accepts b accepts.
func narrows(a, b Property) bool {
	return a.equal(b) || a.canNarrowFrom(b)
}

// minimal returns a declaration of decls that no other narrows strictly, and
// the first that narrows every other when one does; narrowing is a preorder,
// so a candidate that moves only to a strictly narrower one ends there.
func minimal(decls []Property) Property {
	cand := decls[0]
	for _, d := range decls[1:] {
		if narrows(d, cand) && !narrows(cand, d) {
			cand = d
		}
	}
	return cand
}

// resolveInheritedAnnotations settles the annotation set of every merged
// property, once mergeProperties has decided which Property survives under each
// name. The rule is one line:
//
//	effective(T, n) = T's own declaration's annotations, when T declares n
//	                = union over T's DIRECT supertypes S of effective(S, n)
//
// It reads each direct supertype's already-merged view through [Type.Property]
// (setAllProperties keys that index by the merged set), and supertypes complete
// before their subtypes, so every view it reads is final.
//
// Reading direct supertypes rather than the linearized ancestor list is what
// makes inheritance transitive in the ordinary sense. A direct supertype's view
// already encodes ITS decisions about the property — including a deliberate
// re-declaration that dropped an inherited annotation — so a grandparent's
// annotation cannot reappear past a parent that shadowed it, while a union
// across incomparable mixins still keeps every marker regardless of extends
// order. The linearized list is transitively closed, so consulting it here would
// re-admit that grandparent as though it were an independent sibling.
//
// Iteration is over result — a slice, in merged order — so every diagnostic this
// emits is deterministically ordered.
func (c *completer) resolveInheritedAnnotations(t Type, supers []Type, result []Property) {
	if len(supers) == 0 {
		return // Nothing to inherit; own annotations stand as declared.
	}

	ownProps := make(map[string]bool, len(t.properties))
	for _, p := range t.properties {
		ownProps[p.Name()] = true
	}

	// One inherited-annotation conflict is one diagnostic, keyed by
	// (property, annotation).
	reported := make(map[string]bool)

	// Annotation names this type's inheritance DROPPED, per property. Carried
	// forward to subtypes so a drop stays a decision rather than decaying into a
	// plain absence — see [completer.inheritedAnnotations].
	var suppressed map[string]map[string]bool
	suppress := func(prop string, names map[string]bool) {
		if len(names) == 0 {
			return
		}
		if suppressed == nil {
			suppressed = make(map[string]map[string]bool)
		}
		suppressed[prop] = names
	}

	for i, p := range result {
		name := p.Name()
		if ownProps[name] {
			// A re-declaration the load REJECTED decides nothing. Letting it
			// record a suppression would carry its opinion to every subtype,
			// where an arm that still carries the annotation reads as
			// disagreeing with it — a second error derived from a declaration
			// that is already an error, pointing the user at a subtype when the
			// only real fix is at the rejected declaration. The same set
			// suppresses its shadow warning in
			// [completer.flushShadowedAnnotations], for the same reason.
			if c.conflictedProperties[p] {
				continue
			}
			// An own declaration's annotation set is authoritative; what it drops
			// relative to its direct supertypes is what gets warned about — after
			// validation, see [completer.recordShadowedAnnotations] — and is
			// suppressed for every subtype.
			suppress(name, c.recordShadowedAnnotations(p, supers))
			continue
		}

		merged, supp := c.inheritedAnnotations(t, supers, name, reported)
		suppress(name, supp)
		if !slices.Equal(p.annotations, merged) {
			result[i] = p.cloneWithAnnotations(merged)
		}
	}

	t.setSuppressedAnnotations(suppressed)
}

// directSuperTypes resolves t's declared extends clause to the MAXIMAL direct
// supertypes, in declaration order: those no other resolved supertype descends
// from. A ref that does not resolve is skipped — the failure carries its own
// diagnostic — and a type named twice is visited once.
//
// Maximality matters because an extends clause may be redundant: `extends Drop,
// Base` where `Drop extends Base` is legal, and there Base is not a peer of Drop
// but its ancestor. Drop's merged view already reflects Base with Drop's
// decisions applied, so keeping Base would make the annotation resolver treat a
// resolved chain as two rivals — a spurious disagreement. The reduction is over
// the declared supertypes only, against the union of their transitively-closed
// [Type.SuperTypes], so a long clause stays linear in those sets; it is NOT the
// closure-wide maximal scan that made an earlier design superlinear.
func (c *completer) directSuperTypes(t Type) []Type {
	var resolved []Type
	var seen map[TypeID]bool
	for ref := range t.Inherits() {
		s := c.resolveTypeRef(ref)
		if s.IsZero() || c.cycleEdge(t, s) {
			continue
		}
		if seen == nil {
			seen = make(map[TypeID]bool)
		}
		if seen[s.ID()] {
			continue
		}
		seen[s.ID()] = true
		resolved = append(resolved, s)
	}
	if len(resolved) < 2 {
		return resolved
	}

	ancestors := make(map[TypeID]bool)
	for _, s := range resolved {
		for _, st := range s.superTypes {
			ancestors[st] = true
		}
	}
	var out []Type
	for _, cand := range resolved {
		if !ancestors[cand.ID()] {
			out = append(out, cand)
		}
	}
	return out
}

// inheritedAnnotations returns the annotations an inherited property carries in
// t's merged view: the union across t's direct supertypes' merged views, in
// direct-supertype declaration order, first occurrence of each name winning.
//
// Within ONE supertype a repeated annotation name is skipped rather than treated
// as a rival: that is a load error reported against the declaration itself
// (validatePropertyAnnotations), and comparing an annotation with its own
// duplicate here would add a second, self-contradictory "inherits conflicting @x
// … from S and S".
//
// Two supertypes DISAGREE about an annotation in two ways, both reported as
// E_INVALID_ANNOTATION and both resolved by re-stating the annotation on the
// subtype:
//
//   - Same name, different arguments — only differing @vector similarity
//     keywords in practice, since Property.equal excludes annotations and so
//     lets two structurally equal ancestors disagree about them.
//   - One supertype carries the annotation while another SUPPRESSED it: some
//     type on that arm re-declared the property without it, and honouring
//     either arm silently overrides the other's decision.
//
// The second is why a "drop" has to be tracked separately from an absence.
// Never having declared an annotation is not an opinion — that is the ordinary
// mixin case, where one ancestor contributes the marker, the other simply has
// nothing to say, and the union is what stops extends order from deciding.
// Dropping one IS an opinion, and two opinions in conflict have no correct
// merge, so the loader refuses to pick.
//
// Both sides of a conflict are named by the CONTRIBUTING supertype, not by the
// annotation's declaring scope: the conflict is about how the two reach t, and a
// scope read off a merged clone can name the same ancestor twice. Related spans
// point at each annotation's own declaration.
//
// reported holds the (property, annotation) pairs already blamed for this type,
// so one conflict draws one diagnostic no matter how many supertypes carry the
// property forward. It returns the merged set and the names t must itself
// suppress for its own subtypes: the union of every arm's suppressions, not
// filtered by what another arm carries. A name that one arm suppresses and
// another carries is a disagreement, which this same pass reports and which
// fails the load, so no sealed schema is ever observed with such a name in the
// map. If that rule is ever relaxed so the carrying arm wins, this union must
// be filtered here or the annotation would silently read as dropped for the
// whole subtree.
func (c *completer) inheritedAnnotations(t Type, supers []Type, name string, reported map[string]bool) ([]Annotation, map[string]bool) {
	var merged []Annotation
	var byName map[string]annotationSource
	var suppressed map[string]bool

	// A suppression on any arm is a decision the whole subtree inherits.
	for _, s := range supers {
		for ann := range s.suppressedAnnotations(name) {
			if suppressed == nil {
				suppressed = make(map[string]bool)
			}
			suppressed[ann] = true
		}
	}

	for _, s := range supers {
		sp, ok := s.Property(name)
		if !ok || len(sp.annotations) == 0 {
			continue
		}
		var seenHere map[string]bool
		for _, a := range sp.annotations {
			if seenHere[a.name] {
				continue // A duplicate on one declaration; its own diagnostic owns it.
			}
			if seenHere == nil {
				seenHere = make(map[string]bool, len(sp.annotations))
			}
			seenHere[a.name] = true

			if dropper := suppressingSuper(supers, name, a.name); !dropper.IsZero() {
				c.reportAnnotationDisagreement(t, name, a, reported,
					fmt.Sprintf("type %q inherits @%s for property %q from %s, but %s drops it; re-state or omit it on %s to decide",
						c.typeRef(t), a.name, name, c.typeRef(s), c.typeRef(dropper), c.typeRef(t)),
					dropper.Span(), "dropped by this type's re-declaration")
				continue
			}

			prior, dup := byName[a.name]
			switch {
			case !dup:
				if byName == nil {
					byName = make(map[string]annotationSource)
				}
				byName[a.name] = annotationSource{from: s, ann: a}
				merged = append(merged, a)
			case prior.ann.identity() == a.identity():
				// The same annotation reaching t by two routes; idempotent.
			default:
				c.reportAnnotationDisagreement(t, name, a, reported,
					fmt.Sprintf("type %q inherits conflicting @%s annotations for property %q from %s and %s",
						c.typeRef(t), a.name, name, c.typeRef(prior.from), c.typeRef(s)),
					prior.ann.Span(), "conflicting annotation declared here")
			}
		}
	}
	return merged, suppressed
}

// suppressingSuper returns the direct supertype that suppressed annotation ann
// on property name — the arm whose decision to drop it contradicts the decision
// of the arm that keeps it. No type both keeps and suppresses one name, so the
// arm found is never the one that keeps it.
func suppressingSuper(supers []Type, name, ann string) Type {
	for _, s := range supers {
		if s.suppressedAnnotations(name)[ann] {
			return s
		}
	}
	return Type{}
}

// reportAnnotationDisagreement reports one inherited-annotation disagreement,
// deduplicated per (property, annotation), with a related span at the other
// side.
//
// It does NOT mark the annotation in diagnosedAnnotations. That set exists to
// stop the shadow warning from advising re-statement of an annotation rejected
// AT ITS DECLARATION; a disagreement is the opposite — the annotation is
// perfectly valid, and re-stating it is the RESOLUTION the message recommends.
// Marking it would also be completer-wide, silencing a legitimate shadow warning
// for the same Annotation at an unrelated type. The disagreeing type re-declares
// nothing (a re-declaration would resolve the disagreement), so it queues no
// shadow warning of its own for the mark to suppress.
func (c *completer) reportAnnotationDisagreement(
	t Type, prop string, a Annotation, reported map[string]bool,
	msg string, otherSpan location.Span, otherLabel string,
) {
	key := prop + "\x00" + a.name
	if reported[key] {
		return
	}
	reported[key] = true
	c.errorfRelated(t.Span(), diag.E_INVALID_ANNOTATION, []diag.RelatedInfo{
		{Span: a.Span(), Message: "annotation declared here"},
		{Span: otherSpan, Message: otherLabel},
	}, "%s", msg)
}

// shadowedAnnotation records one annotation that a type's own property
// declaration dropped, together with the direct supertype it came through.
// Queued during linearization and emitted after annotation validation — see
// [completer.flushShadowedAnnotations].
type shadowedAnnotation struct {
	own  Property
	from Type
	ann  Annotation
}

// shadowGroupKey groups queued shadow entries by (own declaration, contributing
// supertype) for [completer.flushShadowedAnnotations].
type shadowGroupKey struct {
	own  Property
	from Type
}

// recordShadowedAnnotations queues a W_ANNOTATION_SHADOWED for every annotation
// an own declaration drops, one entry per (direct supertype, annotation).
//
// Per supertype, not per annotation name: two incomparable mixins that both
// annotate the property are two independent declarations the re-declaration
// dropped, and the user needs to be pointed at both — even when they happen to
// use the SAME annotation name. Deduplication is by declared Annotation
// identity, so one annotation reaching t through both arms of a diamond is one
// entry, while two mixins declaring their own @index are two.
//
// Comparison against the own set is name-level: re-stating an annotation of the
// same name (any args) suppresses the warning for it.
//
// An annotation that any direct supertype SUPPRESSED is CONTESTED, and a
// re-declaration dropping a contested annotation is resolving a disagreement,
// not making a silent slip — that is precisely what the disagreement diagnostic
// told the user to do. The warning exists for the accidental drop of a
// uniformly-inherited annotation, so a contested one draws no warning.
//
// It DOES still draw a suppression entry when this declaration does not
// re-state it: the child's decision is now authoritative and has to bind its
// own subtypes, or they would re-derive the annotation from the carrying arm
// and re-raise the disagreement the child just settled.
//
// It returns the annotation names this declaration suppresses for its own
// subtypes: the uncontested annotations it dropped, plus its supertypes' still-
// live suppressions, minus anything it re-states. A re-declaration that re-states
// an annotation revives it for the whole subtree.
func (c *completer) recordShadowedAnnotations(own Property, supers []Type) map[string]bool {
	var have map[string]bool
	if len(own.annotations) > 0 {
		have = make(map[string]bool, len(own.annotations))
		for _, a := range own.annotations {
			have[a.name] = true
		}
	}

	// Annotation names some direct supertype dropped: contested, so this
	// declaration settles them silently rather than warning.
	var contested map[string]bool
	for _, s := range supers {
		for ann := range s.suppressedAnnotations(own.Name()) {
			if contested == nil {
				contested = make(map[string]bool)
			}
			contested[ann] = true
		}
	}

	var suppressed map[string]bool
	suppress := func(ann string) {
		if suppressed == nil {
			suppressed = make(map[string]bool)
		}
		suppressed[ann] = true
	}
	for ann := range contested {
		if !have[ann] {
			suppress(ann)
		}
	}

	var seen map[Annotation]bool
	for _, s := range supers {
		sp, ok := s.Property(own.Name())
		if !ok {
			continue
		}
		for _, a := range sp.annotations {
			if have[a.name] || contested[a.name] {
				continue // Re-stated, or a resolved disagreement: no warning, no drop.
			}
			suppress(a.name)
			if seen[a] {
				continue
			}
			if seen == nil {
				seen = make(map[Annotation]bool)
			}
			seen[a] = true
			c.pendingShadowed = append(c.pendingShadowed,
				shadowedAnnotation{own: own, from: s, ann: a})
		}
	}
	return suppressed
}

// flushShadowedAnnotations emits the queued W_ANNOTATION_SHADOWED warnings, one
// per (own declaration, contributing supertype), naming every annotation that
// supertype contributed and dropping a related span on each.
//
// It runs after annotation validation rather than inside linearization because
// the warning's advice — "re-state them on this declaration to keep them" — is
// actively wrong for an annotation the same load rejects: following it produces
// a second copy of the same error. Linearization cannot know that; only [completer.validateAnnotations]
// establishes which annotations are well-formed, known, correctly placed, and
// eligible for their target. Any annotation that drew a diagnostic of its own is
// therefore skipped here — as is any re-declaration the merge refused, whether
// or not E_PROPERTY_CONFLICT reports the refusal, since a rejected declaration cannot usefully be told to re-state
// anything.
//
// Re-statement is matched by NAME, so the advice stays followable even when two
// supertypes contributed the same annotation name with different arguments:
// re-stating either spelling settles it.
//
// Annotations inherited from another schema are always emitted: that schema
// completed cleanly or the load already failed, so its annotations are valid.
//
// The queue is appended in type-completion order and then merged-property order,
// so the emitted warnings are deterministically ordered.
func (c *completer) flushShadowedAnnotations() {
	type group struct {
		own  Property
		from Type
		anns []Annotation
	}
	var groups []*group
	// A typed key rather than [2]any: the pair is (own property, contributing
	// supertype), both comparable handles, so boxing them into interfaces buys
	// nothing and only risks an accidental type-mismatched lookup.
	index := make(map[shadowGroupKey]*group)

	for _, s := range c.pendingShadowed {
		if c.diagnosedAnnotations[s.ann] {
			continue // The annotation is not usable; advising its re-statement would mislead.
		}
		if c.conflictedProperties[s.own] {
			continue // The merge refused the re-declaration; nothing to advise.
		}
		key := shadowGroupKey{own: s.own, from: s.from}
		g, ok := index[key]
		if !ok {
			g = &group{own: s.own, from: s.from}
			index[key] = g
			groups = append(groups, g)
		}
		g.anns = append(g.anns, s.ann)
	}

	for _, g := range groups {
		display := make([]string, len(g.anns))
		related := make([]diag.RelatedInfo, len(g.anns))
		for i, a := range g.anns {
			display[i] = "@" + a.name
			related[i] = diag.RelatedInfo{
				Span:    a.Span(),
				Message: "inherited annotation declared here",
			}
		}
		// The contributing supertype is named because two incomparable mixins
		// dropping the SAME annotation name otherwise produce two byte-identical
		// warnings at one span, which reads as a duplicate rather than as two
		// declarations the re-declaration shadowed.
		msg := fmt.Sprintf(
			"re-declaration of property %q drops annotation(s) %s inherited from %s; re-state them on this declaration to keep them",
			g.own.Name(), strings.Join(display, ", "), c.typeRef(g.from),
		)
		c.collector.Collect(diag.NewIssue(diag.Warning, diag.W_ANNOTATION_SHADOWED, msg).
			WithSpan(g.own.Span()).WithRelated(related...).Build())
	}
}

// mergeInvariants merges own invariants with those each direct supertype has
// already merged. An invariant's message is its identity: a subtype's
// declaration overrides an inherited one of the same name, one definition
// reached through two ancestors merges, and two inherited definitions of one
// name that differ are a conflict, reported where it forms
// ([completer.newInvariantConflict]).
//
// It reads the DIRECT supertypes' already-merged views, the rule
// [completer.resolveInheritedAnnotations] documents at length: a direct
// supertype's view already encodes ITS override, so a grandparent's invariant
// cannot reappear past a parent that replaced it. The linearized list would
// admit the grandparent as a peer. Properties judge that list, since an override
// must narrow what it overrides, and take their record from the direct
// supertypes; no such relation orders invariant expressions.
//
// A definition holding a literal with no value differs from another only when
// no value would make the two one, so the definitions of a name are unified,
// not compared with the first alone: a later definition conflicts when it
// cannot be made one with every definition merged before it.
func (c *completer) mergeInvariants(t Type) []Invariant {
	result := slices.Collect(t.Invariants())
	own := make(map[string]bool, len(result))
	for _, inv := range result {
		own[inv.Name()] = true
	}

	// One conflict is one diagnostic naming every rival, as mergeRelations
	// reports a relation clash: the walk collects, then reports once per name.
	inherited := make(map[string]Invariant)
	merged := make(map[string]Invariant)
	at := make(map[string]int)
	rivals := make(map[string][]Invariant)
	var conflicted []string
	direct := c.directSuperTypes(t)
	for _, superType := range direct {
		for inv := range superType.AllInvariants() {
			name := inv.Name()
			if own[name] {
				continue
			}
			kept, seen := inherited[name]
			if !seen {
				inherited[name] = inv
				merged[name] = inv
				at[name] = len(result)
				result = append(result, inv)
				continue
			}
			if inv == kept || slices.Contains(rivals[name], inv) {
				continue
			}
			if one, ok := c.unifyInvariants(merged[name], inv); ok {
				merged[name] = one
				continue
			}
			if rivals[name] == nil {
				conflicted = append(conflicted, name)
			}
			rivals[name] = append(rivals[name], inv)
		}
	}
	// A unification that gave a literal with no value the value another
	// definition writes is what a subtype inherits, so a later merge is held
	// to it too.
	for name, one := range merged {
		result[at[name]] = one
	}

	// A pair a supertype judged stays judged below it, though its merged view
	// keeps one definition of the pair: a type that meets the other again
	// through another supertype does not report the pair twice.
	for _, s := range direct {
		for _, name := range c.failedInvariantNames[s] {
			if !own[name] {
				c.recordFailedInvariants(t, name, c.failedInvariants[invariantKey{s, name}])
			}
		}
	}

	for _, name := range conflicted {
		defs := definitionsOf(direct, name)
		c.recordFailedInvariants(t, name, defs)
		a, b, forms := c.newInvariantConflict(t, name, defs)
		if !forms {
			continue
		}
		kept := inherited[name]
		related := []diag.RelatedInfo{{Span: kept.Span(), Message: "kept definition declared here"}}
		for _, rival := range rivals[name] {
			related = append(related, diag.RelatedInfo{Span: rival.Span(), Message: "conflicting definition declared here"})
		}
		c.errorfRelated(t.Span(), diag.E_INVARIANT_CONFLICT, related,
			"type %q inherits definitions of invariant %q with different expressions, %q and %q; expressions are compared structurally",
			c.typeRef(t), name, a.Expression(), b.Expression())
	}

	return result
}

// definitionsOf returns each distinct definition of the invariant name that
// supers carry, in the order the merge meets them.
func definitionsOf(supers []Type, name string) []Invariant {
	var defs []Invariant
	for _, s := range supers {
		for inv := range s.AllInvariants() {
			if inv.Name() == name && !slices.Contains(defs, inv) {
				defs = append(defs, inv)
			}
		}
	}
	return defs
}

// recordFailedInvariants adds defs to t's record for name. A first record is a
// supertype's own list, shared with its length as capacity, so a later append
// copies it and the supertype's record never changes.
func (c *completer) recordFailedInvariants(t Type, name string, defs []Invariant) {
	key := invariantKey{t, name}
	prior, ok := c.failedInvariants[key]
	if !ok {
		c.failedInvariants[key] = slices.Clip(defs)
		c.failedInvariantNames[t] = append(c.failedInvariantNames[t], name)
		return
	}
	for _, d := range defs {
		if !slices.Contains(prior, d) {
			prior = append(prior, d)
		}
	}
	c.failedInvariants[key] = prior
}

// invariantKey names one invariant message of one type.
type invariantKey struct {
	t    Type
	name string
}

// newInvariantConflict returns the first two of defs that do not unify and that
// no direct supertype of t already failed on, a definition that unifies with
// one it judged counting as that one, and that no cycle group above t holds
// ([completer.aCycleHolds]): the conflict on t's invariant name forms at
// t when such a pair exists. Unification judges each position alone, so
// definitions that fail to unify hold such a pair or one judged above.
func (c *completer) newInvariantConflict(t Type, name string, defs []Invariant) (Invariant, Invariant, bool) {
	unifies := func(a, b Invariant) bool {
		_, ok := c.unifyInvariants(a, b)
		return ok
	}
	apart := func(a, b Invariant) bool { return !unifies(a, b) }
	// A member holds a definition its lineage declares, though its own may
	// replace it: an edit can drop the declaring supertype from t's clause.
	holds := func(m Type, x Invariant) bool {
		declares := func(s Type) bool {
			return slices.ContainsFunc(s.invariants, func(y Invariant) bool { return y.Name() == name && (y == x || unifies(y, x)) })
		}
		return declares(m) || slices.ContainsFunc(m.superTypes, func(id TypeID) bool { return declares(c.resolveTypeID(id)) }) ||
			holdsEqual(c.failedInvariants[invariantKey{m, name}], x, unifies)
	}
	above := func(a, b Invariant) bool {
		return c.aSuperCarries(t, func(s Type) bool {
			prior := c.failedInvariants[invariantKey{s, name}]
			return holdsEqual(prior, a, unifies) && holdsEqual(prior, b, unifies)
		}) || c.aCycleHolds(t, func(m Type) bool { return holds(m, a) }, func(m Type) bool { return holds(m, b) })
	}
	return firstNewPair(defs, apart, above)
}

// sameExpression reports whether two expressions serialize to the same bytes
// under the structural hash's encoding, which is the one canonical form the
// package already defines for an expression.
func sameExpression(a, b expr.Expression) bool {
	var ba, bb bytes.Buffer
	hashExpression(&ba, a)
	hashExpression(&bb, b)
	return bytes.Equal(ba.Bytes(), bb.Bytes())
}

// expressionForm returns inv's expression in the encoding [sameExpression]
// compares, encoded once per definition: a conflict judged along a chain
// compares one definition with every definition its supertypes judged.
func (c *completer) expressionForm(inv Invariant) string {
	if form, ok := c.expressionForms[inv]; ok {
		return form
	}
	var b bytes.Buffer
	hashExpression(&b, inv.expr)
	if c.expressionForms == nil {
		c.expressionForms = make(map[Invariant]string)
	}
	c.expressionForms[inv] = b.String()
	return c.expressionForms[inv]
}

// unifyInvariants returns the one definition a and b both are once each
// literal with no value in either is given a value, and whether there is one.
// A literal with no value is one with a literal of the kind the source wrote,
// which it then becomes, or with another such literal of that kind. With no
// such literal in either, a and b are one when their expressions are the same,
// and the result is a.
func (c *completer) unifyInvariants(a, b Invariant) (Invariant, bool) {
	if len(c.noValue) == 0 {
		return a, a == b || c.expressionForm(a) == c.expressionForm(b)
	}
	e, ok := unifyNode(a.expr, b.expr, c.noValue)
	if !ok {
		return Invariant{}, false
	}
	return newInvariant(a.Name(), a.text, e, a.Span(), a.Documentation()), true
}

func unifyNode(a, b expr.Expression, noValue map[*expr.Literal]parse.LiteralKind) (expr.Expression, bool) {
	litA, isLitA := a.(*expr.Literal)
	litB, isLitB := b.(*expr.Literal)
	if isLitA && isLitB {
		kindA, noValueA := noValue[litA]
		kindB, noValueB := noValue[litB]
		switch {
		case noValueA && noValueB:
			return a, kindA == kindB
		case noValueA:
			return b, literalKindOf(litB.Val) == kindA
		case noValueB:
			return a, literalKindOf(litA.Val) == kindB
		}
		if argsA, isList := litA.Val.([]expr.Expression); isList {
			argsB, isList := litB.Val.([]expr.Expression)
			if !isList || len(argsA) != len(argsB) {
				return nil, false
			}
			args := make([]expr.Expression, len(argsA))
			for i := range argsA {
				arg, ok := unifyNode(argsA[i], argsB[i], noValue)
				if !ok {
					return nil, false
				}
				args[i] = arg
			}
			return expr.NewLiteral(args), true
		}
		return a, sameExpression(litA, litB)
	}
	sexprA, isSExprA := a.(expr.SExpr)
	sexprB, isSExprB := b.(expr.SExpr)
	if isSExprA && isSExprB {
		if len(sexprA) != len(sexprB) {
			return nil, false
		}
		out := make(expr.SExpr, len(sexprA))
		for i := range sexprA {
			node, ok := unifyNode(sexprA[i], sexprB[i], noValue)
			if !ok {
				return nil, false
			}
			out[i] = node
		}
		return out, true
	}
	return a, sameExpression(a, b)
}

// literalKindOf is the kind of literal token that writes a value of v's Go
// type, or zero for a value no string, integer, float or regex literal writes.
func literalKindOf(v any) parse.LiteralKind {
	switch v.(type) {
	case string:
		return parse.StringLiteral
	case int64:
		return parse.IntegerLiteral
	case float64:
		return parse.FloatLiteral
	case *regexp.Regexp:
		return parse.RegexLiteral
	}
	return 0
}

// mergeAnnotations merges own type-level annotations with inherited ones.
// Own annotations come first, then inherited (left-to-right supertype order),
// deduplicated keep-first by exact identity: name plus the ordered argument
// texts. Two type-level annotations differing only in argument list (two
// distinct @@index composites) therefore both survive.
//
// It deduplicates inherited-against-existing ONLY: an own-vs-own duplicate is
// deliberately left in place — exactly as mergeInvariants leaves own duplicates
// — so the merged view the generators and the write path read reflects what the
// type body actually declares. validateTypeAnnotations reports the duplicate independently, off the
// raw own slice, so the two never interact.
func (c *completer) mergeAnnotations(t Type, supers []TypeID) []Annotation {
	result := slices.Collect(t.Annotations())
	seen := make(map[string]bool)
	for _, a := range result {
		seen[a.identity()] = true
	}

	for _, superRef := range supers {
		superType := c.resolveTypeID(superRef)

		for a := range superType.AllAnnotations() {
			id := a.identity()
			if seen[id] {
				continue
			}
			seen[id] = true
			result = append(result, a)
		}
	}

	return result
}

// typeUnknown reports whether p's type is not known: the schema parser could
// not build it, or it reads a name that did not resolve to a constraint, itself
// or in a List element. The cause of each is already reported.
func typeUnknown(p Property) bool {
	constraint := p.Constraint()
	return constraint == nil || !constraint.isResolved()
}

// relationUnknown reports whether r's target did not resolve or r holds an edge
// property of unknown type. The cause of each is already reported.
func relationUnknown(r Relation) bool {
	if r.TargetID().IsZero() {
		return true
	}
	for p := range r.Properties() {
		if typeUnknown(p) {
			return true
		}
	}
	return false
}

// relationUndecided reports whether a part of r that a collision could turn on
// is not known: its target or an edge property's type, or an edge argument the
// parser refused.
func (c *completer) relationUndecided(r Relation) bool {
	return relationUnknown(r) || relationRefused(r)
}

// mergeRelations merges own relations with inherited relations of one kind,
// keep-first under each field name: a type's own relation, which is one per
// field ([completer.convertRelations]), then the first to arrive in
// linearization order. Definitions of one field that differ draw
// E_RELATION_COLLISION ([completer.relationClashes]), at the type where they
// form: a type that does not declare the field draws nothing unless two of its
// definitions that could not be equal meet there first, a pair no direct
// supertype already failed on. Where one forms, the type judges the whole field,
// so the count does not depend on the order of the extends clause.
func (c *completer) mergeRelations(t Type, own []Relation, supers []TypeID, kind RelationKind) []Relation {
	result := own
	kept := make(map[string]Relation)
	// defs holds each field's definitions in arrival order, own first, and
	// fields the order the fields first arrived in.
	defs := make(map[string][]Relation)
	var fields []string
	add := func(r Relation) {
		f := r.FieldName()
		if _, ok := defs[f]; !ok {
			fields = append(fields, f)
			kept[f] = r
		}
		defs[f] = appendUniqueRelation(defs[f], r)
	}
	for _, r := range own {
		add(r)
	}
	for _, superRef := range supers {
		superType := c.resolveTypeID(superRef)
		inherited := superType.allAssociations
		if kind == RelationComposition {
			inherited = superType.allCompositions
		}
		for _, r := range inherited {
			if _, ok := defs[r.FieldName()]; !ok {
				result = append(result, r)
			}
			add(r)
		}
	}

	for _, f := range fields {
		clashes := c.relationClashes(defs[f])
		if len(clashes) == 0 {
			continue
		}
		key := relationKey{t, kind, f}
		c.failedRelations[key] = defs[f]
		apart := func(a, b Relation) bool { return !a.equal(b) && !couldEqual(a, b) }
		holds := func(m Type, r Relation) bool {
			view := m.allAssociations
			if kind == RelationComposition {
				view = m.allCompositions
			}
			return holdsEqual(view, r, Relation.equal) || holdsEqual(c.failedRelations[relationKey{m, kind, f}], r, Relation.equal)
		}
		above := func(a, b Relation) bool {
			return c.aSuperCarries(t, func(s Type) bool {
				prior := c.failedRelations[relationKey{s, kind, f}]
				return holdsEqual(prior, a, Relation.equal) && holdsEqual(prior, b, Relation.equal)
			}) || c.aCycleHolds(t, func(m Type) bool { return holds(m, a) }, func(m Type) bool { return holds(m, b) })
		}
		if _, _, forms := firstNewPair(defs[f], apart, above); !forms && !slices.Contains(own, kept[f]) {
			continue
		}
		for _, cl := range clashes {
			c.reportClash(t, cl, cl.survivor == kept[f])
		}
	}
	return result
}

// relationKey names the relations of one kind and field of one type.
type relationKey struct {
	t     Type
	kind  RelationKind
	field string
}

// relationClashes judges the definitions of one field, in arrival order. One
// collision is one diagnostic: ancestors that merely carry a relation forward
// re-present the same Relation, and rivals that are structurally identical are
// one collision, since one edit to the surviving definition clears them.
//
// When every definition is known in each part a collision could turn on, the
// first is the survivor and each other is judged against it; rivals group by
// [Relation.equal], a true equivalence, so a group's first rival decides it.
// Otherwise they are judged pair by pair ([completer.undecidedClashes]).
func (c *completer) relationClashes(defs []Relation) []*relationClash {
	if slices.ContainsFunc(defs, c.relationUndecided) {
		return c.undecidedClashes(defs)
	}
	var clashes []*relationClash
	for _, r := range defs[1:] {
		if r.equal(defs[0]) {
			continue
		}
		if k := slices.IndexFunc(clashes, func(cl *relationClash) bool { return cl.rivals[0].equal(r) }); k >= 0 {
			clashes[k].rivals = append(clashes[k].rivals, r)
			continue
		}
		clashes = append(clashes, &relationClash{survivor: defs[0], rivals: []Relation{r}})
	}
	return clashes
}

// reportClash reports one collision on t. survives says whether cl.survivor is
// the definition the merge kept.
func (c *completer) reportClash(t Type, cl *relationClash, survives bool) {
	related := make([]diag.RelatedInfo, 0, len(cl.rivals)+1)
	label := "definition declared here"
	if survives {
		label = "surviving definition declared here"
	}
	related = append(related, diag.RelatedInfo{Span: cl.survivor.Span(), Message: label})
	for _, rival := range cl.rivals {
		related = append(related, diag.RelatedInfo{
			Span:    rival.Span(),
			Message: "conflicting definition declared here",
		})
	}
	c.errorfRelated(t.Span(), diag.E_RELATION_COLLISION, related,
		"type %q inherits conflicting definitions of relation %q from %s and %s",
		c.typeRef(t), cl.survivor.Name(), c.typeIDRef(cl.survivor.OwnerID()), c.typeIDRef(cl.rivals[0].OwnerID()))
}

// undecidedClashes judges the definitions of one field, one of which has a part
// a collision could turn on that is not known ([completer.relationUndecided]),
// pair by pair: two that could be equal once every such part is known draw
// nothing ([couldEqual]). Each collision is against the first
// definition that holds no such part, or, when each holds one, the first
// declared. Rivals that hold none group by [Relation.equal]; a rival that holds
// one joins each group it could equal, or else groups with its like in
// declaration order, so the number of collisions does not depend on the order
// of the extends clause.
func (c *completer) undecidedClashes(defs []Relation) []*relationClash {
	alike := func(a, b Relation) bool { return a.equal(b) || couldEqual(a, b) }
	byDeclaration := func(a, b Relation) int { return a.Span().Compare(b.Span()) }
	var ref Relation
	if i := slices.IndexFunc(defs, func(r Relation) bool { return !c.relationUndecided(r) }); i >= 0 {
		ref = defs[i]
	} else {
		ref = slices.MinFunc(defs, byDeclaration)
	}
	var clashes []*relationClash
	var undecidedRivals []Relation
	for _, r := range defs {
		switch {
		case alike(ref, r):
		case c.relationUndecided(r):
			undecidedRivals = append(undecidedRivals, r)
		default:
			if k := slices.IndexFunc(clashes, func(cl *relationClash) bool { return cl.rivals[0].equal(r) }); k >= 0 {
				clashes[k].rivals = append(clashes[k].rivals, r)
				continue
			}
			clashes = append(clashes, &relationClash{survivor: ref, rivals: []Relation{r}})
		}
	}
	// could-equal is not transitive, so an undecided rival's place is fixed by
	// what it could equal and by declaration order, never by arrival order.
	slices.SortFunc(undecidedRivals, byDeclaration)
	known := len(clashes)
	for _, r := range undecidedRivals {
		joined := false
		for _, cl := range clashes[:known] {
			if alike(cl.rivals[0], r) {
				cl.rivals = append(cl.rivals, r)
				joined = true
			}
		}
		if joined {
			continue
		}
		if k := slices.IndexFunc(clashes[known:], func(cl *relationClash) bool { return alike(cl.rivals[0], r) }); k >= 0 {
			clashes[known+k].rivals = append(clashes[known+k].rivals, r)
			continue
		}
		clashes = append(clashes, &relationClash{survivor: ref, rivals: []Relation{r}})
	}
	if len(clashes) > 0 {
		return clashes
	}
	// Every definition could equal ref, which holds an undecided part too; two
	// of the others may still differ where every part is known.
	declared := slices.SortedFunc(slices.Values(defs), byDeclaration)
	for i, a := range declared {
		for _, b := range declared[i+1:] {
			if !alike(a, b) {
				return []*relationClash{{survivor: a, rivals: []Relation{b}}}
			}
		}
	}
	return nil
}

// relationRefused reports whether an edge property of r lost an argument the
// parser refused.
func relationRefused(r Relation) bool {
	for p := range r.Properties() {
		if argumentRefused(p) {
			return true
		}
	}
	return false
}

// relationClash is one collision: the definition its rivals are judged
// against, and the rivals that differ from it. The rivals are one group,
// structurally identical or able to equal the group's first once their unknown
// parts are known, so one edit clears them together; each is unique by
// declaration, since the linearized closure re-presents a rival once per
// carrying ancestor.
type relationClash struct {
	survivor Relation
	rivals   []Relation
}

// appendUniqueRelation appends r to rivals unless the same declaration is
// already recorded.
func appendUniqueRelation(rivals []Relation, r Relation) []Relation {
	if slices.Contains(rivals, r) {
		return rivals
	}
	return append(rivals, r)
}

// typeKindName names t's kind as a message writes it.
func typeKindName(t Type) string {
	switch {
	case t.IsAbstract():
		return "abstract type"
	case t.IsPart():
		return "part type"
	default:
		return "concrete type"
	}
}
