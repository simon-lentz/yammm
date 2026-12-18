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

// markCycles reports each strongly connected group of local extends references once, as E_INHERIT_CYCLE, and
// records each member's group. A cycle stays within one schema, since an import never reaches back to its
// importer.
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

// aCycleHolds reports whether a cycle group above t holds both definitions. An edit of the cycle can decide
// the pair, so t leaves the report to the group's E_INHERIT_CYCLE.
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

// cycleEdge reports whether t's extends reference to super lies inside a cycle group. Linearization does not
// follow such a reference, so the graph it walks is acyclic.
func (c *completer) cycleEdge(t, super Type) bool {
	g := c.cycleGroup[t]
	return g != 0 && c.cycleGroup[super] == g
}

// localSupertypes returns the local types t extends, in clause order.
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

// reportInheritCycle reports one group at its first-declared type. The message names the shortest cycle
// through that type, and each extends reference inside the group is related information.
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

// completeTypes linearizes inheritance and merges the members of every type. A type with a finding is
// completed too, so each later phase reads a merged view.
func (c *completer) completeTypes() {
	completed := make(map[string]bool)

	schemaName := c.schema.Name()
	for _, t := range c.schema.types {
		t.setSchemaName(schemaName)
	}

	var completeType func(t Type)
	completeType = func(t Type) {
		if completed[t.Name()] {
			return
		}

		completed[t.Name()] = true

		// The walk never reaches t again: the loader refuses mutual import, and cycleEdge stops a local
		// cycle.
		supers := make([]TypeID, 0)
		seenSupers := make(map[TypeID]bool)

		// Depth-first, left to right, keeping the first.
		var linearize func(ref TypeRef) //nolint:staticcheck // recursive closure requires separate declaration
		linearize = func(ref TypeRef) {
			resolved := c.resolveTypeRef(ref)
			if resolved.IsZero() {
				// The refused name or the failed import is already reported.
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

			// A supertype can be declared after its subtype, so it completes before its ancestors are read.
			if ref.Qualifier() == "" {
				if st, exists := c.typeIndex[ref.Name()]; exists {
					completeType(st)
					// aCycleHolds reads the lineage of every member.
					if g := c.cycleGroup[st]; g != 0 {
						for _, m := range c.cycleMembers[g] {
							completeType(m)
						}
					}
				}
			}

			for superID := range resolved.SuperTypes() {
				if !seenSupers[superID] {
					seenSupers[superID] = true
					supers = append(supers, superID)
				}
			}

			supers = append(supers, id)
		}

		for ref := range t.Inherits() {
			linearize(ref)
		}

		t.setSuperTypes(supers)

		// Annotations settle before setAllProperties, which indexes the records it is given by name.
		direct := c.directSuperTypes(t)
		allProps := c.mergeProperties(t, supers, direct)
		c.resolveInheritedAnnotations(t, direct, allProps)
		t.setAllProperties(allProps)

		// mergeProperties puts t's own properties first.
		ownPropCount := len(t.properties)
		pks := make([]Property, 0)
		for i, p := range allProps {
			if p.IsPrimaryKey() {
				// The cause of an unknown kind is already reported, and the property is a key all the same.
				if constraintKindUnknown(p.Constraint()) {
					pks = append(pks, p)
					continue
				}
				if !isPrimaryKeyAllowed(p.Constraint()) {
					// An inherited primary was reported where it is declared.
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

		allAssocs := c.mergeRelations(t, slices.Collect(t.Associations()), supers, RelationAssociation)
		t.setAllAssociations(allAssocs)

		allComps := c.mergeRelations(t, slices.Collect(t.Compositions()), supers, RelationComposition)
		t.setAllCompositions(allComps)

		allInvs := c.mergeInvariants(t)
		t.setAllInvariants(allInvs)

		allAnns := c.mergeAnnotations(t, supers)
		t.setAllAnnotations(allAnns)
	}

	for _, t := range c.schema.types {
		completeType(t)
	}

	// Each list is set once: a rebuild per subtype costs the cube of a chain's depth. An imported supertype
	// is sealed.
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

func (c *completer) resolveTypeRef(ref TypeRef) Type {
	if ref.Qualifier() == "" {
		return c.typeIndex[ref.Name()]
	}

	importedSchema, ok := c.resolveImportedSchema(ref.Qualifier())
	if !ok {
		return Type{}
	}

	t, _ := importedSchema.Type(ref.Name())
	return t
}

// resolveImportedSchema returns the schema a non-empty qualifier names, or false when the qualifier is absent
// or deferred.
func (c *completer) resolveImportedSchema(qualifier string) (Schema, bool) {
	state, sourceID := c.classifyQualifier(qualifier)
	if state != aliasResolved {
		return Schema{}, false
	}
	s, ok := c.loaded[sourceID]
	return s, ok
}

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

// annotationSource pairs an inherited annotation with the direct supertype whose merged view supplied it.
type annotationSource struct {
	from Type
	ann  Annotation
}

// mergeProperties returns t's own properties, then each inherited name at the place of its first declaration
// in linearization order. SPEC's property conflict rules decide which declaration holds the place.
func (c *completer) mergeProperties(t Type, supers []TypeID, direct []Type) []Property {
	result := slices.Collect(t.Properties())
	at := make(map[string]int, len(result))
	for i, p := range result {
		at[p.Name()] = i
	}
	ownCount := len(result)

	// The ancestors are transitively closed, so this reads each inherited declaration once.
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
				// t judged every pair it reaches, so a subtype judges none of them again.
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

func (c *completer) scopeRef(p Property) string {
	return c.typeIDRef(p.DeclaringScope().TypeID())
}

// holdsProperty reports whether m, an ancestor of m, or m's record of a conflict holds p or its equal.
func (c *completer) holdsProperty(m Type, p Property) bool {
	declares := func(s Type) bool {
		return slices.ContainsFunc(s.properties, func(q Property) bool { return q.Name() == p.Name() && (q == p || q.equal(p)) })
	}
	return declares(m) || slices.ContainsFunc(m.superTypes, func(id TypeID) bool { return declares(c.resolveTypeID(id)) }) ||
		holdsEqual(c.failedProperties[propertyKey{m, p.Name()}], p, Property.equal)
}

type propertyKey struct {
	t    Type
	name string
}

// inheritedConflict returns two inherited declarations that are apart ([completer.propertiesApart]), if any
// are. It prefers the minimal one of those fully known.
func (c *completer) inheritedConflict(decls []Property) (Property, Property, bool) {
	decided := slices.DeleteFunc(slices.Clone(decls), func(p Property) bool { return typeUnknown(p) || argumentRefused(p) })
	if len(decided) > 0 {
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

// propertiesApart reports whether neither declaration can narrow the other, whatever the unknown parts
// resolve to.
func (c *completer) propertiesApart(a, b Property) bool {
	return c.propertyVerdict(a, b) == fails && c.propertyVerdict(b, a) == fails
}

// propertyVerdict judges whether a narrows b. The verdict is undecided when a part that decides it is unknown
// or was refused by the parser.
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

// firstNewPair returns the first two of defs that are apart and that no direct supertype already failed on. A
// conflict forms where such a pair first meets.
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

// holdsEqual reports whether defs holds x or its equal. Identity is tested apart, since a relation whose
// target did not resolve is not equal to itself.
func holdsEqual[T comparable](defs []T, x T, equal func(T, T) bool) bool {
	return slices.ContainsFunc(defs, func(d T) bool { return d == x || equal(d, x) })
}

// argumentRefused reports whether p's constraint lost an argument the parser refused.
func argumentRefused(p Property) bool { return refused(p.Constraint()) }

// couldNarrow reports whether a could narrow b if the arguments the parser refused were restored.
func couldNarrow(a, b Property) bool {
	return (argumentRefused(a) || argumentRefused(b)) &&
		a.IsPrimaryKey() == b.IsPrimaryKey() && (b.IsOptional() || !a.IsOptional()) &&
		sameShape(a.Constraint(), b.Constraint()) && !argumentsRuleOut(b.Constraint(), a.Constraint())
}

// couldEqual reports whether two relations of one field and kind could be equal if every unknown part were
// known.
func couldEqual(a, b Relation) bool {
	if a.Name() != b.Name() || a.IsOptional() != b.IsOptional() || a.IsMany() != b.IsMany() {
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

// couldMatch reports whether two edge properties of one name could be equal if every unknown part were known.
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

// sameShape reports whether two constraints have one kind once aliases are resolved, and Lists elements of
// one shape.
func sameShape(a, b Constraint) bool {
	a, b = ResolveAlias(a), ResolveAlias(b)
	if a.Kind() != b.Kind() {
		return false
	}
	la, aList := a.(ListConstraint)
	lb, bList := b.(ListConstraint)
	if aList && bList {
		return sameShape(la.Element(), lb.Element())
	}
	return true
}

func narrows(a, b Property) bool {
	return a.equal(b) || a.canNarrowFrom(b)
}

// minimal returns a declaration that no other narrows strictly, and the one that narrows every other when one
// does.
func minimal(decls []Property) Property {
	cand := decls[0]
	for _, d := range decls[1:] {
		if narrows(d, cand) && !narrows(cand, d) {
			cand = d
		}
	}
	return cand
}

// resolveInheritedAnnotations settles the annotations of every merged property: a type's own declaration
// decides, else the union over its direct supertypes. The linearized list would readmit an annotation a
// direct supertype dropped.
func (c *completer) resolveInheritedAnnotations(t Type, supers []Type, result []Property) {
	if len(supers) == 0 {
		return // Nothing to inherit; own annotations stand as declared.
	}

	ownProps := make(map[string]bool, len(t.properties))
	for _, p := range t.properties {
		ownProps[p.Name()] = true
	}

	// Keyed by property and annotation.
	reported := make(map[string]bool)

	// suppressed holds the annotations this type drops, per property, so that a subtype can tell a drop from
	// an absence.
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
			// A refused re-declaration suppresses nothing, or each subtype would report a second error for
			// it.
			if c.conflictedProperties[p] {
				continue
			}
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

// directSuperTypes returns the direct supertypes that no other direct supertype descends from, in clause
// order. In "extends Drop, Base" where Drop extends Base, Base is an ancestor of Drop and not its rival.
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

// inheritedAnnotations returns the union of the annotations that supers hold for a property, and the names
// any of them dropped. One that keeps an annotation another drops, or gives it other arguments, is a
// disagreement.
func (c *completer) inheritedAnnotations(t Type, supers []Type, name string, reported map[string]bool) ([]Annotation, map[string]bool) {
	var merged []Annotation
	var byName map[string]annotationSource
	var suppressed map[string]bool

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
				// One annotation reached t by two routes.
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

// suppressingSuper returns the direct supertype that dropped annotation ann from property name, or the zero
// Type.
func suppressingSuper(supers []Type, name, ann string) Type {
	for _, s := range supers {
		if s.suppressedAnnotations(name)[ann] {
			return s
		}
	}
	return Type{}
}

// reportAnnotationDisagreement reports a disagreement once per property and annotation. It leaves
// diagnosedAnnotations alone: the annotation is valid, and re-stating it is the fix.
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

// shadowedAnnotation is an annotation that own dropped and the direct supertype it came through.
type shadowedAnnotation struct {
	own  Property
	from Type
	ann  Annotation
}

type shadowGroupKey struct {
	own  Property
	from Type
}

// recordShadowedAnnotations queues a warning for each annotation own drops, per direct supertype, and returns
// the names it drops for its subtypes. Dropping one that a supertype already dropped settles a disagreement
// and draws none.
func (c *completer) recordShadowedAnnotations(own Property, supers []Type) map[string]bool {
	var have map[string]bool
	if len(own.annotations) > 0 {
		have = make(map[string]bool, len(own.annotations))
		for _, a := range own.annotations {
			have[a.name] = true
		}
	}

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

// flushShadowedAnnotations emits the queued warnings, one per own declaration and supertype. It runs after
// annotation validation, since the advice to re-state an annotation is wrong for one the load refused.
func (c *completer) flushShadowedAnnotations() {
	type group struct {
		own  Property
		from Type
		anns []Annotation
	}
	var groups []*group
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
		// Two supertypes can drop one annotation name, so the message names the supertype.
		msg := fmt.Sprintf(
			"re-declaration of property %q drops annotation(s) %s inherited from %s; re-state them on this declaration to keep them",
			g.own.Name(), strings.Join(display, ", "), c.typeRef(g.from),
		)
		c.collector.Collect(diag.NewIssue(diag.Warning, diag.W_ANNOTATION_SHADOWED, msg).
			WithSpan(g.own.Span()).WithRelated(related...).Build())
	}
}

// mergeInvariants merges t's own invariants with its direct supertypes' merged views; an own one replaces an
// inherited one of its name. Definitions are unified, not compared, since one can hold a literal with no
// value.
func (c *completer) mergeInvariants(t Type) []Invariant {
	result := slices.Collect(t.Invariants())
	own := make(map[string]bool, len(result))
	for _, inv := range result {
		own[inv.Name()] = true
	}

	inherited := make(map[string]Invariant)
	merged := make(map[string]Invariant)
	at := make(map[string]int)
	differs := make(map[string]bool)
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
			if inv == kept {
				continue
			}
			if one, ok := c.unifyInvariants(merged[name], inv); ok {
				merged[name] = one
				continue
			}
			if !differs[name] {
				differs[name] = true
				conflicted = append(conflicted, name)
			}
		}
	}
	// A subtype inherits the unified definition, so a later merge is held to it.
	for name, one := range merged {
		result[at[name]] = one
	}

	// A view keeps one definition of a judged pair, so a subtype holds the record too: a pair can repeat, or
	// first form, where the views agree.
	for _, s := range direct {
		for _, name := range c.failedInvariantNames[s] {
			if own[name] {
				continue
			}
			_, seen := c.failedInvariants[invariantKey{t, name}]
			c.recordFailedInvariants(t, name, c.failedInvariants[invariantKey{s, name}])
			if len(direct) > 1 && !seen && !differs[name] {
				conflicted = append(conflicted, name)
			}
		}
	}

	held := c.heldInvariants(direct, conflicted)
	for _, name := range conflicted {
		for _, defs := range held[name] {
			// A record holds at least two, and is merged above.
			if len(defs) == 1 {
				c.recordFailedInvariants(t, name, defs)
			}
		}
		a, b, forms := c.newInvariantConflict(t, name, held[name])
		if !forms {
			continue
		}
		kept := inherited[name]
		related := []diag.RelatedInfo{{Span: kept.Span(), Message: "kept definition declared here"}}
		for _, d := range c.failedInvariants[invariantKey{t, name}] {
			if _, same := c.unifyInvariants(merged[name], d); !same {
				related = append(related, diag.RelatedInfo{Span: d.Span(), Message: "conflicting definition declared here"})
			}
		}
		c.errorfRelated(t.Span(), diag.E_INVARIANT_CONFLICT, related,
			"type %q inherits definitions of invariant %q with different expressions, %q and %q; expressions are compared structurally",
			c.typeRef(t), name, a.Expression(), b.Expression())
	}

	return result
}

// heldInvariants returns, per name, the distinct lists of definitions that supers answer for. A supertype
// answers for those its conflict record holds, or else for the one in its view.
func (c *completer) heldInvariants(supers []Type, names []string) map[string][][]Invariant {
	if len(names) == 0 {
		return nil
	}
	held := make(map[string][][]Invariant, len(names))
	for _, name := range names {
		held[name] = nil
	}
	add := func(name string, defs []Invariant) {
		lists, wanted := held[name]
		if wanted && !slices.ContainsFunc(lists, func(l []Invariant) bool { return slices.Equal(l, defs) }) {
			held[name] = append(lists, defs)
		}
	}
	for _, s := range supers {
		for _, name := range c.failedInvariantNames[s] {
			add(name, c.failedInvariants[invariantKey{s, name}])
		}
		for inv := range s.AllInvariants() {
			if _, judged := c.failedInvariants[invariantKey{s, inv.Name()}]; !judged {
				add(inv.Name(), []Invariant{inv})
			}
		}
	}
	return held
}

// recordFailedInvariants adds defs to t's record for name. A first record shares a supertype's list, clipped
// so that an append copies it.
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

type invariantKey struct {
	t    Type
	name string
}

// newInvariantConflict returns the first two definitions that do not unify and that no direct supertype or
// cycle group above t answers for. held is what [completer.heldInvariants] gives for name.
func (c *completer) newInvariantConflict(t Type, name string, held [][]Invariant) (Invariant, Invariant, bool) {
	unifies := func(a, b Invariant) bool {
		_, ok := c.unifyInvariants(a, b)
		return ok
	}
	// An edit of the cycle can drop the replacing declaration, so the lineage's definitions count.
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
	// One supertype judged every pair it holds, so each side of a new pair is a definition the other lacks.
	for i, left := range held {
		for _, right := range held[i+1:] {
			fresh := slices.DeleteFunc(slices.Clone(right), func(b Invariant) bool { return holdsEqual(left, b, unifies) })
			for _, a := range left {
				if len(fresh) == 0 || holdsEqual(right, a, unifies) {
					continue
				}
				for _, b := range fresh {
					if !above(a, b) {
						return a, b, true
					}
				}
			}
		}
	}
	return Invariant{}, Invariant{}, false
}

// sameExpression reports whether two expressions have one encoding under the structural hash.
func sameExpression(a, b expr.Expression) bool {
	var ba, bb bytes.Buffer
	hashExpression(&ba, a)
	hashExpression(&bb, b)
	return bytes.Equal(ba.Bytes(), bb.Bytes())
}

// expressionForm returns inv's expression in the encoding [sameExpression] compares, encoded once per
// definition.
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

// unifyInvariants returns the one definition a and b can both be, if there is one. A literal with no value
// can become any literal of the kind the source wrote.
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

// literalKindOf returns the kind of literal that writes a value of v's Go type, or zero.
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

// mergeAnnotations returns t's own type-level annotations, then each inherited one whose name and arguments
// are new. An own duplicate stays, for validateTypeAnnotations to report.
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

// typeUnknown reports whether p's type did not resolve, a cause already reported.
func typeUnknown(p Property) bool { return !p.Constraint().isResolved() }

// relationUnknown reports whether r's target or an edge property's type is unknown.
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

// relationUndecided reports whether a part of r that can decide a collision is unknown or was refused.
func (c *completer) relationUndecided(r Relation) bool {
	return relationUnknown(r) || relationRefused(r)
}

// mergeRelations merges t's own relations with the inherited ones of one kind, keeping the first per field. A
// collision is reported at the type where it forms, as [firstNewPair] finds it.
func (c *completer) mergeRelations(t Type, own []Relation, supers []TypeID, kind RelationKind) []Relation {
	result := own
	kept := make(map[string]Relation)
	// defs holds each field's definitions in arrival order, own first, and fields the order the fields
	// arrived.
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

type relationKey struct {
	t     Type
	kind  RelationKind
	field string
}

// relationClashes groups the definitions that differ from the first by [Relation.equal]: one group is one
// collision, since one edit to the surviving definition clears it.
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

// reportClash reports one collision on t. survives says whether the merge kept cl.survivor.
func (c *completer) reportClash(t Type, cl *relationClash, survives bool) {
	members := append([]Relation{cl.survivor}, cl.rivals...)
	labels := make([]string, len(members))
	labels[0] = "definition declared here"
	if survives {
		labels[0] = "surviving definition declared here"
	}
	for i := range cl.rivals {
		labels[i+1] = "conflicting definition declared here"
	}
	// The message names the survivor and the first rival. convertRelations keeps one own relation per field, so
	// at most one of the two is t's own.
	own := slices.IndexFunc(members[:2], func(r Relation) bool { return r.OwnerID() == t.ID() })
	if own < 0 {
		c.errorfRelated(t.Span(), diag.E_RELATION_COLLISION, relatedOf(members, labels),
			"type %q inherits conflicting definitions of relation %q from %s and %s",
			c.typeRef(t), cl.survivor.Name(), c.typeIDRef(cl.survivor.OwnerID()), c.typeIDRef(cl.rivals[0].OwnerID()))
		return
	}
	if own == 1 {
		members[0], members[1] = members[1], members[0]
		labels[0], labels[1] = labels[1], labels[0]
	}
	labels[0] = "the type's own definition"
	c.errorfRelated(t.Span(), diag.E_RELATION_COLLISION, relatedOf(members, labels),
		"type %q declares relation %q, which conflicts with its definition from %s",
		c.typeRef(t), members[0].Name(), c.typeIDRef(members[1].OwnerID()))
}

func relatedOf(members []Relation, labels []string) []diag.RelatedInfo {
	related := make([]diag.RelatedInfo, len(members))
	for i, r := range members {
		related[i] = diag.RelatedInfo{Span: r.Span(), Message: labels[i]}
	}
	return related
}

// undecidedClashes judges definitions with unknown parts pair by pair: two that could be equal draw nothing.
// It orders by declaration, so the count does not depend on the extends clause.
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
	// Could-equal is not transitive, so declaration order fixes an undecided rival's group.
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
	// Every definition could equal ref, and two of the others can still differ.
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

func relationRefused(r Relation) bool {
	for p := range r.Properties() {
		if argumentRefused(p) {
			return true
		}
	}
	return false
}

// relationClash is one collision: a definition and the group of rivals that differ from it.
type relationClash struct {
	survivor Relation
	rivals   []Relation
}

func appendUniqueRelation(rivals []Relation, r Relation) []Relation {
	if slices.Contains(rivals, r) {
		return rivals
	}
	return append(rivals, r)
}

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
