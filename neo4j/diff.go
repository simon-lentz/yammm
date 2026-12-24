package neo4j

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// ConstraintDiff classifies desired against actual constraints. A database is in sync with the schema's
// constraints when Drift, Create and Drop are all empty.
type ConstraintDiff struct {
	// Match contains constraints that exist in both schema and database with identical semantic definitions.
	Match []ConstraintMatch

	// Drift contains the desired constraints a CREATE alone cannot realise, in the desired list's order. The
	// package doc's Applying a Plan section states each create's data precondition.
	Drift []ConstraintDrift

	// Create contains the desired constraints that nothing realises and nothing blocks.
	Create []cypher.Constraint

	// Drop contains the schema-owned constraints that hold what the schema does not declare: a uniqueness
	// constraint, a NODE KEY, or a constraint that states one rule of its own. A constraint that a drift of any
	// part of the plan names among its Blockers is not also a Drop.
	Drop []RemoteConstraint

	// Excluded contains the remote constraints the plan leaves alone, in name order: each is on a label or
	// relationship type the schema does not own, or of a kind no schema can declare on this edition. The rules
	// of a graph type are in [GraphTypeDiff] alone. A shared database normally has some, so a caller that
	// reports "in sync" should report their number too.
	Excluded []RemoteConstraint
}

// ConstraintMatch pairs a desired constraint with its matching actual constraint.
type ConstraintMatch struct {
	Desired cypher.Constraint
	Actual  RemoteConstraint
}

// ConstraintDrift pairs a desired constraint with every database object standing in its way.
type ConstraintDrift struct {
	Desired cypher.Constraint

	// Blockers holds every database object to drop before Desired can be created, at least one. A blocker can
	// be unowned or undeclarable.
	Blockers Blockers

	// Reason has one clause per blocker, the realisation's first where the drift pairs one.
	Reason string
}

// Blockers lists the database objects that one drift's create needs dropped, each drop target once: a
// constraint and its backing index appear once. An index that has an OwningConstraint is dropped with that
// constraint. Only an [ElementDrift] names Elements.
type Blockers struct {
	Constraints []RemoteConstraint
	Indexes     []RemoteIndex
	Elements    []RemoteElement
}

func (b Blockers) empty() bool {
	return len(b.Constraints) == 0 && len(b.Indexes) == 0 && len(b.Elements) == 0
}

// Plan takes a database's graph type, constraints and indexes to what a schema declares. Apply it whole, with
// [Plan.Transactions].
type Plan struct {
	GraphType   GraphTypeDiff
	Constraints ConstraintDiff
	Indexes     IndexDiff
}

// Diff plans the changes that bring a database's graph type, constraints and indexes, as [ShowConstraints] and
// [ShowIndexes] report them, to what s declares under c. s describes the whole database; the package doc's
// Diff Scope states what a plan drops and what Diff refuses. It takes [WithWarnings] alone, and panics on a
// zero s.
func Diff(c cypher.Config, s schema.Schema, constraints []RemoteConstraint, indexes []RemoteIndex, opts ...Option) (Plan, error) {
	if s.IsZero() {
		panic("neo4j.Diff: zero Schema")
	}
	cfg := newConfig(opts)
	if err := cfg.refuse("Diff", optWarnings); err != nil {
		return Plan{}, err
	}
	if err := checkConfig("Diff", c); err != nil {
		return Plan{}, err
	}
	collector := diagnostic.NewCollector(diagnostic.NoLimit)
	checkRemote(collector, constraints, indexes)
	elements, err := c.GraphType(s, cypher.WithWarnings(cfg.warnings))
	var desired []cypher.Constraint
	if err == nil {
		desired, err = c.Constraints(s)
	}
	var desiredIndexes []cypher.Index
	if err == nil {
		desiredIndexes, err = c.Indexes(s)
	}
	// Past checkConfig, a generator's one error is its diagnostics.
	if re, ok := errors.AsType[*diagnostic.ResultError](err); ok {
		collector.Merge(re.Result)
	}
	if err := collector.Err(); err != nil {
		return Plan{}, err
	}
	return diff(c, elements, desired, desiredIndexes, constraints, indexes, c.Ownership(s)), nil
}

// checkRemote reports each remote row a plan cannot be made from, one [E_NEO4J_INVALID_REMOTE_OBJECT] per
// break.
func checkRemote(collector *diagnostic.Collector, constraints []RemoteConstraint, indexes []RemoteIndex) {
	checkNames(collector, "constraint", "constraints", constraints, func(rc RemoteConstraint) string { return rc.Name })
	checkNames(collector, "index", "indexes", indexes, func(ri RemoteIndex) string { return ri.Name })
	for i, rc := range constraints {
		if rc.Type == "" {
			collector.Collect(remoteIssue(fmt.Sprintf("remote constraint %d reports no type", i)))
		}
		if why := entityTypeBreak(rc.EntityType); why != "" {
			collector.Collect(remoteIssue(fmt.Sprintf("remote constraint %d %s", i, why)))
		}
		if len(rc.LabelsOrTypes) == 0 {
			collector.Collect(remoteIssue(fmt.Sprintf("remote constraint %d reports no label or relationship type", i)))
		}
		if column := rc.missingColumn(); column != "" {
			collector.Collect(remoteIssue(fmt.Sprintf("remote constraint %d reports no %s", i, column)))
		}
	}
	for i, ri := range indexes {
		if ri.Type == "" {
			collector.Collect(remoteIssue(fmt.Sprintf("remote index %d reports no type", i)))
		}
		if why := entityTypeBreak(ri.EntityType); why != "" {
			collector.Collect(remoteIssue(fmt.Sprintf("remote index %d %s", i, why)))
		}
	}
}

// entityTypeBreak says why a row reporting entityType names no namespace, or returns "".
func entityTypeBreak(entityType string) string {
	switch {
	case entityType == "":
		return "reports no entity type"
	case strings.EqualFold(entityType, "NODE"), strings.EqualFold(entityType, "RELATIONSHIP"):
		return ""
	default:
		return fmt.Sprintf("reports the entity type %q, which is neither NODE nor RELATIONSHIP", entityType)
	}
}

// checkNames reports each row with no name and each name two or more rows share.
func checkNames[R any](collector *diagnostic.Collector, kind, kinds string, rows []R, name func(R) string) {
	positions := make(map[string][]int, len(rows))
	for i, r := range rows {
		n := name(r)
		if n == "" {
			collector.Collect(remoteIssue(fmt.Sprintf("remote %s %d has no name", kind, i)))
			continue
		}
		positions[n] = append(positions[n], i)
	}
	for _, n := range slices.Sorted(maps.Keys(positions)) {
		at := positions[n]
		if len(at) < 2 {
			continue
		}
		listed := make([]string, len(at))
		for i, p := range at {
			listed[i] = strconv.Itoa(p)
		}
		last := len(listed) - 1
		collector.Collect(remoteIssue(fmt.Sprintf("remote %s %s and %s share the name %q",
			kinds, strings.Join(listed[:last], ", "), listed[last], n)))
	}
}

func remoteIssue(message string) diagnostic.Issue {
	return diagnostic.NewIssue(diagnostic.Error, E_NEO4J_INVALID_REMOTE_OBJECT, message).Build()
}

// diff settles the constraints and the indexes in one fixed point, since either side's drop can remove what the
// other side matched.
func diff(
	c cypher.Config,
	desiredElements []cypher.Element,
	desiredConstraints []cypher.Constraint,
	desiredIndexes []cypher.Index,
	actualConstraints []RemoteConstraint,
	actualIndexes []RemoteIndex,
	owned *cypher.Ownership,
) Plan {
	// The plan must not depend on the order of the rows.
	actualConstraints = slices.SortedFunc(slices.Values(actualConstraints), func(x, y RemoteConstraint) int { return cmp.Compare(x.Name, y.Name) })
	actualIndexes = slices.SortedFunc(slices.Values(actualIndexes), func(x, y RemoteIndex) int { return cmp.Compare(x.Name, y.Name) })

	graphType := diffElements(c, desiredElements, actualConstraints, owned)
	// The rules of a graph type are its elements', and the server drops none by its name.
	actualConstraints = slices.DeleteFunc(actualConstraints, RemoteConstraint.isDependent)

	cs := pairConstraints(c, desiredConstraints, actualConstraints, actualIndexes, owned)
	desiredIndexes, served := cs.served(desiredIndexes)
	is := pairIndexes(desiredIndexes, actualIndexes, owned)
	claimed := make(map[string]struct{})
	for _, name := range append(cs.claimed, is.claimed...) {
		claimed[name] = struct{}{}
	}
	cf := newConstraintBlockerFinder(actualConstraints, actualIndexes, claimed)
	xf := newIndexBlockerFinder(actualIndexes, actualConstraints, claimed)
	is.serveFromBackingIndexes(xf)

	st := newSettlement()
	for _, d := range graphType.Drift {
		for _, rc := range d.Blockers.Constraints {
			st.blocking[constraintTarget(rc)] = struct{}{}
		}
	}
	enqueue(st, cs.plans, settleRules[cypher.Constraint, RemoteConstraint]{
		find: cf.blockers,
		moved: func(rc RemoteConstraint) string {
			return describeConstraint(rc) + " realises this declaration and the plan drops it; this constraint is created again under its own name"
		},
		own: func(rc *RemoteConstraint) blocker { return blocker{constraint: rc} },
	})
	enqueue(st, is.plans, settleRules[cypher.Index, RemoteIndex]{
		find: xf.blockers,
		moved: func(ri RemoteIndex) string {
			return fmt.Sprintf("index %q realises this declaration and the plan drops it; this index is created again under its own name", ri.Name)
		},
		own: func(ri *RemoteIndex) blocker { return blocker{index: ri} },
	})
	// A declaration can be served by the backing index of a constraint the plan drops.
	for _, o := range cs.orphans {
		st.remove(constraintTarget(o.obj))
	}
	st.run()

	// A backing index leaves Excluded with its constraint. No other row shares an index Drop's target.
	removed := maps.Clone(st.blocking)
	for _, o := range cs.orphans {
		removed[constraintTarget(o.obj)] = struct{}{}
	}
	plan := Plan{GraphType: graphType, Constraints: cs.result(st.blocking, removed), Indexes: is.result(st.blocking, removed)}
	plan.Indexes.Served = served
	return plan
}

// constraintSide is the constraint part of a plan while [diff] settles it. actual is sorted, and orphans are
// the owned rows that no declaration took: keys, and constraints that state one rule of their own.
type constraintSide struct {
	actual  []RemoteConstraint
	plans   []constraintPlan
	orphans []scoped[RemoteConstraint]
	claimed []string
	// backing maps a remote constraint's name to its backing index.
	backing map[string]RemoteIndex
}

// pairConstraints pairs desired constraints with the owned keys, a NODE KEY too, since a declared key's element
// requires its properties. A pair whose backing index does not serve queries and will not on its own drifts,
// since only the constraint's drop removes that index.
func pairConstraints(c cypher.Config, desired []cypher.Constraint, actual []RemoteConstraint, indexes []RemoteIndex, owned *cypher.Ownership) constraintSide {
	side := constraintSide{actual: actual, backing: make(map[string]RemoteIndex)}
	for _, ri := range indexes {
		if ri.OwningConstraint != "" {
			side.backing[ri.OwningConstraint] = ri
		}
	}
	var keys, singles []scoped[RemoteConstraint]
	for at, rc := range actual {
		label, isOwned := owned.Lookup(rc.EntityType, rc.LabelsOrTypes)
		switch {
		case !isOwned:
		case rc.isNodeKey():
			keys = append(keys, scoped[RemoteConstraint]{obj: rc, label: label, at: at})
		case rc.isSingleRule():
			singles = append(singles, scoped[RemoteConstraint]{obj: rc, label: label, at: at})
		}
	}

	positions := make([]int, len(desired))
	for i := range positions {
		positions[i] = i
	}
	pairs, _, unpaired := pairObjects(positions, keys, identityFuncs[int, scoped[RemoteConstraint]]{
		desiredName: func(i int) string { return desired[i].Name },
		actualName:  func(o scoped[RemoteConstraint]) string { return o.obj.Name },
		desiredKey: func(i int) string {
			return constraintDefinitionKey(desired[i].Label, slices.Sorted(slices.Values(desired[i].Properties)))
		},
		actualKey: func(o scoped[RemoteConstraint]) string {
			return constraintDefinitionKey(o.label, slices.Sorted(slices.Values(o.obj.Properties)))
		},
		desiredExact: func(i int) string { return constraintDefinitionKey(desired[i].Label, desired[i].Properties) },
		actualExact:  func(o scoped[RemoteConstraint]) string { return constraintDefinitionKey(o.label, o.obj.Properties) },
	})
	side.orphans = slices.Concat(singles, unpaired)
	if c.Edition == cypher.Community {
		// The plan leaves alone what only an Enterprise server can hold.
		side.orphans = slices.DeleteFunc(side.orphans, func(o scoped[RemoteConstraint]) bool { return !strings.EqualFold(o.obj.Type, nodePropertyUniqueness) })
	}
	slices.SortFunc(side.orphans, func(x, y scoped[RemoteConstraint]) int { return cmp.Compare(x.at, y.at) })

	side.plans = make([]constraintPlan, len(desired))
	for i, d := range desired {
		side.plans[i] = constraintPlan{desired: d, state: planCreate}
	}
	for _, p := range pairs {
		d, rc := desired[p.Desired], p.Actual.obj
		side.claimed = append(side.claimed, rc.Name)
		cp := &side.plans[p.Desired]
		cp.realisation, cp.at, cp.realised, cp.state = &rc, p.Actual.at, constraintTarget(rc), planMatch
		// The database holds the name and each create carries IF NOT EXISTS, so a create alone would do nothing.
		if p.byName {
			cp.state = planDrift
			cp.ownCause = fmt.Sprintf("constraint %q exists with a different definition: schema %s, database %s",
				rc.Name, describeShape(d.Properties, nodePropertyUniqueness), describeShape(rc.Properties, rc.Type))
		}
		if ri, has := side.backing[rc.Name]; has && cp.state == planMatch {
			if _, actionable := indexStateProblem(ri); actionable {
				cp.state = planDrift
				cp.ownCause = fmt.Sprintf("its backing index %q is in state %s and does not serve queries; drop the constraint, and it is created again", ri.Name, ri.State)
			}
		}
	}
	return side
}

// result files every settled plan, and excludes each remote row that no bucket and no removed target holds. An
// orphan a drift names is no Drop.
func (side constraintSide) result(blocking, removed map[string]struct{}) ConstraintDiff {
	var r ConstraintDiff
	accounted := make([]bool, len(side.actual))
	for _, cp := range side.plans {
		switch cp.state {
		case planMatch:
			r.Match = append(r.Match, ConstraintMatch{Desired: cp.desired, Actual: *cp.realisation})
			accounted[cp.at] = true
		case planCreate:
			r.Create = append(r.Create, cp.desired)
		case planDrift:
			r.Drift = append(r.Drift, constraintDrift(cp))
		}
	}
	for _, o := range side.orphans {
		if _, isBlocker := blocking[constraintTarget(o.obj)]; !isBlocker {
			r.Drop = append(r.Drop, o.obj)
			accounted[o.at] = true
		}
	}
	for at, rc := range side.actual {
		if _, gone := removed[constraintTarget(rc)]; !accounted[at] && !gone {
			r.Excluded = append(r.Excluded, rc)
		}
	}
	return r
}

type constraintPlan = plan[cypher.Constraint, RemoteConstraint]

func constraintDrift(cp constraintPlan) ConstraintDrift {
	drift := ConstraintDrift{Desired: cp.desired}
	var clauses []string
	for _, b := range cp.blockers {
		b.addTo(&drift.Blockers)
		clauses = append(clauses, b.why)
	}
	drift.Reason = strings.Join(clauses, "; ")
	return drift
}

// constraintBlockerFinder indexes every remote object that can block a desired constraint's create, by the
// name or the definition it blocks.
type constraintBlockerFinder struct {
	byName      map[string]RemoteConstraint
	indexByName map[string]RemoteIndex
	rangeByDef  map[string][]RemoteIndex
	// claimed holds the names pairing gave a declaration.
	claimed map[string]struct{}
}

func newConstraintBlockerFinder(actual []RemoteConstraint, indexes []RemoteIndex, claimed map[string]struct{}) constraintBlockerFinder {
	f := constraintBlockerFinder{
		byName:      make(map[string]RemoteConstraint, len(actual)),
		indexByName: make(map[string]RemoteIndex, len(indexes)),
		rangeByDef:  make(map[string][]RemoteIndex),
		claimed:     claimed,
	}
	// Names are global, so a constraint that is unowned or undeclarable still holds its name against every
	// create.
	for _, rc := range actual {
		f.byName[rc.Name] = rc
	}
	for _, ri := range indexes {
		f.indexByName[ri.Name] = ri
		// Only a plain RANGE node index blocks a uniqueness constraint. The server accepts TEXT, POINT,
		// FULLTEXT, VECTOR and any relationship index beside it.
		if ri.OwningConstraint != "" || len(ri.LabelsOrTypes) != 1 || !strings.EqualFold(ri.EntityType, "NODE") {
			continue
		}
		if !strings.EqualFold(ri.Type, "RANGE") {
			continue
		}
		def := constraintDefinitionKey(ri.LabelsOrTypes[0], ri.Properties)
		f.rangeByDef[def] = append(f.rangeByDef[def], ri)
	}
	return f
}

// blockers returns every remote object other than d's realisation that keeps d's create from taking effect.
func (f constraintBlockerFinder) blockers(d cypher.Constraint) []blocker {
	var out []blocker
	if rc, held := f.byName[d.Name]; held {
		out = append(out, blocker{constraint: &rc, target: constraintTarget(rc), why: constraintNameHeld(rc, "constraint", f.claimed)})
	}
	if ri, held := f.indexByName[d.Name]; held {
		out = append(out, blocker{index: &ri, target: indexTarget(ri), why: indexNameHeld(ri, "constraint", f.claimed)})
	}
	for _, ri := range f.rangeByDef[constraintDefinitionKey(d.Label, d.Properties)] {
		out = append(out, blocker{index: &ri, target: indexTarget(ri), why: fmt.Sprintf("a %s index %q already serves %s; the server refuses a constraint whose backing index an equivalent index provides, so drop that index before this constraint can be created",
			ri.Type, ri.Name, describeLabels(ri.EntityType, ri.LabelsOrTypes))})
	}
	return out
}

// served splits off each RANGE declaration over the same label and properties, in the same order, as a declared
// constraint that [constraintSide.realisesInOrder] accepts.
func (side constraintSide) served(indexes []cypher.Index) ([]cypher.Index, []IndexServed) {
	backing := make(map[string]cypher.Constraint)
	for _, cp := range side.plans {
		if c := cp.desired; side.realisesInOrder(cp) {
			backing[constraintDefinitionKey(c.Label, c.Properties)] = c
		}
	}
	var rest []cypher.Index
	var served []IndexServed
	for _, idx := range indexes {
		if c, ok := backing[constraintDefinitionKey(idx.Label, idx.Properties)]; ok && idx.Kind == cypher.IndexRange {
			served = append(served, IndexServed{Desired: idx, Constraint: c})
			continue
		}
		rest = append(rest, idx)
	}
	return rest, served
}

// realisesInOrder reports whether pairing leaves cp to be created, or pairs it in the declared order with an
// online or unlisted backing index. Any other declaration goes to the index side.
func (side constraintSide) realisesInOrder(cp constraintPlan) bool {
	if cp.state != planMatch {
		return true
	}
	if !slices.Equal(cp.realisation.Properties, cp.desired.Properties) {
		return false
	}
	ri, has := side.backing[cp.realisation.Name]
	return !has || ri.IsOnline()
}

// constraintNameHeld and indexNameHeld say that a remote object holds the name a declaration of kind creating
// needs. A holder whose drop target realises another declaration is dropped, and that declaration is created
// again under its own name.
func constraintNameHeld(rc RemoteConstraint, creating string, claimed map[string]struct{}) string {
	_, ours := claimed[rc.Name]
	return nameHeld(rc.Name, "constraint", fmt.Sprintf("a %s constraint on %s", rc.Type, describeLabels(rc.EntityType, rc.LabelsOrTypes)), "drop it", creating, ours)
}

func indexNameHeld(ri RemoteIndex, creating string, claimed map[string]struct{}) string {
	if ri.OwningConstraint != "" {
		_, ours := claimed[ri.OwningConstraint]
		return nameHeld(ri.Name, "index", fmt.Sprintf("the index backing constraint %q", ri.OwningConstraint), "drop that constraint", creating, ours)
	}
	_, ours := claimed[ri.Name]
	return nameHeld(ri.Name, "index", fmt.Sprintf("a %s index on %s", ri.Type, describeLabels(ri.EntityType, ri.LabelsOrTypes)), "drop it", creating, ours)
}

func nameHeld(name, holding, holder, drop, creating string, ours bool) string {
	if holding != creating {
		holder += ", and index and constraint names share one namespace"
	}
	if ours {
		return fmt.Sprintf("name %q is already held by %s; it realises another declaration in this schema, so %s, and that declaration is created again under its own name", name, holder, drop)
	}
	return fmt.Sprintf("name %q is already held by %s; %s before this %s can be created", name, holder, drop, creating)
}

// definitionKey encodes an object's definition, its properties in order. Quoting keeps every segment apart,
// since Neo4j accepts any property name in backticks.
func definitionKey(labelOrType, kind string, properties []string) string {
	return fmt.Sprintf("%q", append([]string{labelOrType, kind}, properties...))
}

func describeConstraint(rc RemoteConstraint) string {
	return fmt.Sprintf("a %s constraint %q", rc.Type, rc.Name)
}

// constraintDefinitionKey identifies what a key constrains, its properties unsorted. The server refuses a
// uniqueness constraint beside a RANGE index, or beside a NODE KEY, only in the same property order.
func constraintDefinitionKey(label string, properties []string) string {
	return fmt.Sprintf("%q", append([]string{label}, properties...))
}
