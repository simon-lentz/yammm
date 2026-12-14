package schema

import (
	"fmt"
	"iter"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/typekind"
)

// detectCollisions checks for naming collisions in all types.
func (c *completer) detectCollisions() {
	for _, t := range c.schema.types {
		c.detectTypeCollisions(t)
	}
}

// detectTypeCollisions checks for collisions within a single type. Findings
// are collected; there is no failure signal — the completer's final error
// gate decides whether a schema is produced.
func (c *completer) detectTypeCollisions(t Type) {
	c.checkPropertyCaseCollisions(t)
	c.checkEdgePropertyCaseCollisions(t)
	c.checkPropertyRelationCollisions(t)
	c.checkRelationCollisions(t)
}

// checkEdgePropertyCaseCollisions reports two edge properties on one of t's
// own associations whose names differ only by case, as
// checkPropertyCaseCollisions reports two node properties.
func (c *completer) checkEdgePropertyCaseCollisions(t Type) {
	for r := range t.Associations() {
		first := make(map[string]Property)
		for _, p := range r.properties {
			lower := strings.ToLower(p.Name())
			if prior, seen := first[lower]; seen {
				c.errorfRelated(p.Span(), diag.E_CASE_COLLISION,
					[]diag.RelatedInfo{{Span: prior.Span(), Message: "collides with this declaration"}},
					"edge property %q on relation %q in type %q collides with %q (case-insensitive)", p.Name(), r.Name(), c.typeRef(t), prior.Name())
				continue
			}
			first[lower] = p
		}
	}
}

// checkPropertyCaseCollisions detects case-insensitive property name collisions.
// checkPropertyCaseCollisions reports two merged properties whose names differ
// only by case. A collision an own declaration introduces is reported there;
// one two ancestors introduce together is reported once, on the type that
// combined them.
func (c *completer) checkPropertyCaseCollisions(t Type) {
	own := make(map[Property]bool)
	for p := range t.Properties() {
		own[p] = true
	}
	byLower := make(map[string][]Property)
	var order []string
	for p := range t.AllProperties() {
		lower := strings.ToLower(p.Name())
		if _, seen := byLower[lower]; !seen {
			order = append(order, lower)
		}
		byLower[lower] = append(byLower[lower], p)
	}
	for _, lower := range order {
		group := byLower[lower]
		if len(group) < 2 {
			continue
		}
		first := group[0]
		for _, p := range group[1:] {
			if p.Name() == first.Name() {
				continue // the same declaration reached through two ancestors
			}
			switch {
			case own[p.Origin()]:
				c.errorfRelated(p.Span(), diag.E_CASE_COLLISION,
					[]diag.RelatedInfo{{Span: first.Span(), Message: "collides with this declaration"}},
					"property %q in type %q collides with %q (case-insensitive)", p.Name(), c.typeRef(t), first.Name())
			case own[first.Origin()]:
				c.errorfRelated(first.Span(), diag.E_CASE_COLLISION,
					[]diag.RelatedInfo{{Span: p.Span(), Message: "collides with this declaration"}},
					"property %q in type %q collides with %q (case-insensitive)", first.Name(), c.typeRef(t), p.Name())
			case c.aSuperCarries(t, func(s Type) bool {
				_, a := s.Property(first.Name())
				_, b := s.Property(p.Name())
				return a && b
			}):
				// An ancestor already holds both, so the collision was reported there.
			default:
				c.errorfRelated(t.Span(), diag.E_CASE_COLLISION,
					[]diag.RelatedInfo{
						{Span: first.Span(), Message: "declared here"},
						{Span: p.Span(), Message: "and here"},
					},
					"type %q inherits properties %q and %q that collide (case-insensitive)", c.typeRef(t), first.Name(), p.Name())
			}
		}
	}
}

// checkPropertyRelationCollisions reports a property and a relation whose
// field name share one lower-case spelling. The own declaration is where the
// diagnostic anchors; two inherited members anchor once on the combining type.
func (c *completer) checkPropertyRelationCollisions(t Type) {
	ownProps := make(map[Property]bool)
	for p := range t.Properties() {
		ownProps[p] = true
	}
	ownRels := make(map[Relation]bool)
	for r := range t.Associations() {
		ownRels[r] = true
	}
	for r := range t.Compositions() {
		ownRels[r] = true
	}
	props := make(map[string]Property)
	for p := range t.AllProperties() {
		lower := strings.ToLower(p.Name())
		if _, seen := props[lower]; !seen {
			props[lower] = p
		}
	}
	check := func(r Relation) {
		prop, found := props[r.FieldName()]
		if !found {
			return
		}
		msg := "relation %q (field: %q) in type %q collides with property %q"
		switch {
		case ownRels[r]:
			c.errorfRelated(r.Span(), diag.E_PROPERTY_RELATION_COLLISION,
				[]diag.RelatedInfo{{Span: prop.Span(), Message: "property declared here"}},
				msg, r.Name(), r.FieldName(), c.typeRef(t), prop.Name())
		case ownProps[prop.Origin()]:
			c.errorfRelated(prop.Span(), diag.E_PROPERTY_RELATION_COLLISION,
				[]diag.RelatedInfo{{Span: r.Span(), Message: "relation declared here"}},
				msg, r.Name(), r.FieldName(), c.typeRef(t), prop.Name())
		case c.aSuperCarries(t, func(s Type) bool {
			_, a := s.Relation(r.Name())
			_, b := s.Property(prop.Name())
			return a && b
		}):
			// An ancestor already holds both, so the collision was reported there.
		default:
			c.errorfRelated(t.Span(), diag.E_PROPERTY_RELATION_COLLISION,
				[]diag.RelatedInfo{
					{Span: r.Span(), Message: "relation declared here"},
					{Span: prop.Span(), Message: "property declared here"},
				},
				msg, r.Name(), r.FieldName(), c.typeRef(t), prop.Name())
		}
	}
	for r := range t.AllAssociations() {
		check(r)
	}
	for r := range t.AllCompositions() {
		check(r)
	}
}

// checkRelationCollisions reports an association and a composition that reach
// the merged view under one name. Within one kind the merge already settled a
// shared name (keep-first, with E_RELATION_COLLISION when two definitions could
// not be equal whatever their unknown parts resolve to), and a type keeps one
// own relation per field, of either kind and spelling, a later one being
// E_DUPLICATE_RELATION. The only clash left to find is across the two kinds:
// inherited from different ancestors, or one own and one inherited.
func (c *completer) checkRelationCollisions(t Type) {
	ownAssocs := make(map[Relation]bool)
	for r := range t.Associations() {
		ownAssocs[r] = true
	}
	ownComps := make(map[Relation]bool)
	for r := range t.Compositions() {
		ownComps[r] = true
	}
	assocs := make(map[string]Relation, len(t.allAssociations))
	for r := range t.AllAssociations() {
		assocs[r.FieldName()] = r
	}
	for comp := range t.AllCompositions() {
		assoc, found := assocs[comp.FieldName()]
		if !found {
			continue
		}
		related := []diag.RelatedInfo{
			{Span: assoc.Span(), Message: "association declared here"},
			{Span: comp.Span(), Message: "composition declared here"},
		}
		anchor := t.Span()
		switch {
		case ownComps[comp]:
			anchor = comp.Span()
		case ownAssocs[assoc]:
			anchor = assoc.Span()
		case c.aSuperCarries(t, func(s Type) bool {
			return carriesField(s.AllAssociations(), comp.FieldName()) && carriesField(s.AllCompositions(), comp.FieldName())
		}):
			continue // an ancestor already holds both, so the collision was reported there
		}
		c.errorfRelated(anchor, diag.E_RELATION_COLLISION, related,
			"type %q carries an association and a composition both named %q",
			c.typeRef(t), comp.Name())
	}
}

// validateRelationTargets checks that all relation targets exist.
func (c *completer) validateRelationTargets() {
	for _, t := range c.schema.types {
		for r := range t.Compositions() {
			c.validateCompositionTarget(t, r)
		}
	}
	c.detectRequiredCompositionCycles()
	c.validateAssociationTargets()
}

// detectRequiredCompositionCycles refuses each group of types that require one
// another through compositions alone: every instance in it must hold a child of
// another kind in it, so none is finite. An optional link ends the chain, so a
// cycle that holds one stays legal. A group is a strongly connected component
// of the required links, so its one issue does not depend on declaration order.
// A cycle stays within one schema, since an import never reaches back to its
// importer.
func (c *completer) detectRequiredCompositionCycles() {
	types := c.schema.types
	order := make(map[Type]int, len(types))
	for i, t := range types {
		order[t] = i
	}
	links := make(map[Type][]Relation, len(types))
	for _, t := range types {
		for r := range t.AllCompositions() {
			if r.IsOptional() {
				continue
			}
			// A target the composition rule refuses (E_INVALID_COMPOSITION_TARGET)
			// holds no child, so it closes no cycle.
			target := c.resolveTypeID(r.TargetID())
			if !target.IsZero() && c.typeIndex[target.Name()] == target && typekind.Targets(typekind.Composition, target.kind()) {
				links[t] = append(links[t], r)
			}
		}
	}
	for _, group := range stronglyConnected(types, c.requiredParts(links)) {
		c.reportCompositionCycle(group, links, order)
	}
}

// stronglyConnected returns the strongly connected components of the graph
// over nodes that succ draws, by Tarjan's algorithm, keeping only those that
// hold a cycle: more than one node, or a node that is its own successor. A
// successor not in nodes is visited too.
func stronglyConnected[N comparable](nodes []N, succ func(N) []N) [][]N {
	index := make(map[N]int, len(nodes))
	low := make(map[N]int, len(nodes))
	onStack := make(map[N]bool, len(nodes))
	var stack []N
	var groups [][]N
	next := 0

	var visit func(n N)
	visit = func(n N) {
		index[n], low[n] = next, next
		next++
		stack = append(stack, n)
		onStack[n] = true
		for _, w := range succ(n) {
			if _, seen := index[w]; !seen {
				visit(w)
				low[n] = min(low[n], low[w])
			} else if onStack[w] {
				low[n] = min(low[n], index[w])
			}
		}
		if low[n] != index[n] {
			return
		}
		var group []N
		for {
			w := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			onStack[w] = false
			group = append(group, w)
			if w == n {
				break
			}
		}
		if len(group) > 1 || slices.Contains(succ(n), n) {
			groups = append(groups, group)
		}
	}
	for _, n := range nodes {
		if _, seen := index[n]; !seen {
			visit(n)
		}
	}
	return groups
}

// shortestCycle returns the shortest cycle from anchor back to it through the
// nodes of group, as the names of its nodes with anchor at both ends. The walk
// is breadth-first in the order succ gives, so the cycle is the same on every
// load. anchor must be on a cycle within group.
func shortestCycle[N comparable](anchor N, group []N, succ func(N) []N, name func(N) string) []string {
	in := make(map[N]bool, len(group))
	for _, n := range group {
		in[n] = true
	}
	parent := map[N]N{}
	var closing N
	closed := false
	queue := []N{anchor}
	for len(queue) > 0 && !closed {
		n := queue[0]
		queue = queue[1:]
		for _, w := range succ(n) {
			if w == anchor {
				closing, closed = n, true
				break
			}
			if _, seen := parent[w]; !seen && in[w] {
				parent[w] = n
				queue = append(queue, w)
			}
		}
	}
	names := []string{name(anchor)}
	for n := closing; n != anchor; n = parent[n] {
		names = append(names, name(n))
	}
	slices.Reverse(names[1:])
	return append(names, name(anchor))
}

// reportCompositionCycle reports one group at its first-declared type. The
// message names the shortest cycle through that type, and each required link
// inside the group is related information, so the author sees every link one
// optional multiplicity can break.
func (c *completer) reportCompositionCycle(group []Type, links map[Type][]Relation, order map[Type]int) {
	slices.SortFunc(group, func(a, b Type) int { return order[a] - order[b] })
	in := make(map[Type]bool, len(group))
	for _, t := range group {
		in[t] = true
	}
	anchor := group[0]
	names := shortestCycle(anchor, group, c.requiredParts(links), Type.Name)

	var related []diag.RelatedInfo
	for _, t := range group {
		for _, r := range links[t] {
			if w := c.resolveTypeID(r.TargetID()); in[w] {
				related = append(related, diag.RelatedInfo{
					Span:    r.Span(),
					Message: fmt.Sprintf("%s requires %s through %s", t.Name(), w.Name(), r.Name()),
				})
			}
		}
	}
	c.errorfRelated(anchor.Span(), diag.E_COMPOSITION_CYCLE, related,
		"composition cycle detected: %s; every composition on it is required, so no instance of %q is finite",
		strings.Join(names, " -> "), c.typeRef(anchor))
}

// requiredParts returns the successor function of the required composition
// links: the types a type requires, in the order of its links.
func (c *completer) requiredParts(links map[Type][]Relation) func(Type) []Type {
	return func(t Type) []Type {
		parts := make([]Type, 0, len(links[t]))
		for _, r := range links[t] {
			parts = append(parts, c.resolveTypeID(r.TargetID()))
		}
		return parts
	}
}

// validateAssociationTargets checks that part types don't declare associations
// and that associations target a concrete type (not a part or abstract type).
func (c *completer) validateAssociationTargets() {
	for _, t := range c.schema.types {
		// A part type carries no association, declared or inherited: an
		// inherited one is a member of the holder without being declared
		// there, so the merged view is what the rule reads.
		if !typekind.Holds(t.kind(), typekind.Association) {
			own := make(map[Relation]bool)
			for r := range t.Associations() {
				own[r] = true
				c.errorf(r.Span(), diag.E_INVALID_ASSOCIATION_TARGET,
					"part type %q cannot declare association %q", c.typeRef(t), r.Name())
			}
			for r := range t.AllAssociations() {
				if own[r] {
					continue
				}
				// Reported once, on the first part type in the chain that
				// inherits it. The whole linearized ancestry is read: an
				// abstract type between two part types is refused
				// (E_INVALID_SUPERTYPE), and must not hide the first.
				if c.aPartAncestorCarries(t, r) {
					continue
				}
				c.errorfRelated(t.Span(), diag.E_INVALID_ASSOCIATION_TARGET,
					[]diag.RelatedInfo{{Span: r.Span(), Message: "association declared here"}},
					"part type %q inherits association %q from %s; a part type cannot carry an association",
					c.typeRef(t), r.Name(), c.typeIDRef(r.OwnerID()))
			}
		}

		// Associations must target a concrete type. An edge resolves against the
		// declared target's exact TypeID, and neither a part (composition-only) nor
		// an abstract (non-instantiable) type ever has an instance under that
		// TypeID, so such an edge could never resolve in a graph.
		for r := range t.Associations() {
			target := c.resolveTypeID(r.TargetID())
			if target.IsZero() || typekind.Targets(typekind.Association, target.kind()) {
				continue
			}
			switch {
			case target.IsPart():
				c.errorf(r.Span(), diag.E_INVALID_ASSOCIATION_TARGET,
					"association %q in type %q cannot target part type %q",
					r.Name(), c.typeRef(t), c.typeRef(target))
			default:
				c.errorf(r.Span(), diag.E_INVALID_ASSOCIATION_TARGET,
					"association %q in type %q cannot target abstract type %q (associations must reference a concrete type)",
					r.Name(), c.typeRef(t), c.typeRef(target))
			}
		}
	}
}

// resolveRelationTargets binds every own relation to its target's identity.
// A target that does not exist is reported here once; a target
// behind an import the loader could not resolve, or one whose type declaration
// names an invalid name, is deferred, since the import failure, the duplicate
// or the lost declaration already carries the root cause.
func (c *completer) resolveRelationTargets() {
	for _, t := range c.schema.types {
		for r := range t.Associations() {
			c.resolveRelationTarget(r, "association")
		}
		for r := range t.Compositions() {
			c.resolveRelationTarget(r, "composition")
		}
	}
}

// resolveRelationTarget checks that r's target exists and, when it resolves,
// records the target's identity on r; kind names r in the message.
func (c *completer) resolveRelationTarget(r Relation, kind string) {
	target := c.resolveTypeRef(r.Target())
	if target.IsZero() {
		if c.referenceDeferred(r.Target()) {
			return
		}
		c.errorf(r.Target().Span(), diag.E_UNKNOWN_TYPE,
			"type %q referenced in %s %q does not exist",
			r.Target().String(), kind, r.Name())
		return
	}
	r.setTargetID(target.ID())
}

// validateCompositionTarget checks that a composition target is a concrete part type.
func (c *completer) validateCompositionTarget(t Type, r Relation) {
	// An unresolved target was reported or deferred when targets resolved.
	target := c.resolveTypeID(r.TargetID())
	if target.IsZero() {
		return
	}

	if !typekind.Targets(typekind.Composition, target.kind()) {
		c.errorf(r.Span(), diag.E_INVALID_COMPOSITION_TARGET,
			"composition %q in type %q must reference a part type, but %q is not a part",
			r.Name(), c.typeRef(t), c.typeRef(target))
	}
}

// aPartAncestorCarries reports whether a part type anywhere in t's linearized
// ancestry already carries an association of r's field, and so has already
// drawn the refusal. The field, not the record, is compared: the merge keeps
// the first of equal definitions in linearization order, so which record a type
// holds depends on its extends order.
func (c *completer) aPartAncestorCarries(t Type, r Relation) bool {
	for ref := range t.SuperTypes() {
		s := c.resolveTypeID(ref)
		if !s.IsZero() && s.IsPart() && carriesField(s.AllAssociations(), r.FieldName()) {
			return true
		}
	}
	return false
}

// carriesField reports whether rels holds a relation of the field name field.
func carriesField(rels iter.Seq[Relation], field string) bool {
	for r := range rels {
		if r.FieldName() == field {
			return true
		}
	}
	return false
}

// aSuperCarries reports whether some direct supertype of t satisfies has.
// A collision among inherited members that one ancestor already carries was
// reported on that ancestor, so the types below it do not repeat it.
func (c *completer) aSuperCarries(t Type, has func(Type) bool) bool {
	return slices.ContainsFunc(c.directSuperTypes(t), has)
}
