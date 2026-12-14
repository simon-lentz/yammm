package neo4j

import (
	"fmt"
	"strings"

	"github.com/simon-lentz/yammm/internal/mapping"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// IndexDiff classifies desired against actual indexes. A database is in sync with the schema's indexes when
// Drift, Create, Drop and Unverified are all empty.
type IndexDiff struct {
	// Match contains indexes that exist in both schema and database with identical semantic definitions.
	Match []IndexMatch

	// Drift contains the desired indexes a CREATE alone cannot realise, in the desired list's order. The
	// package doc's Index Diffing section lists what makes a declaration drift.
	Drift []IndexDrift

	// Create contains the desired indexes that nothing realises once the plan's drops run, and that nothing
	// blocks. An index served by the backing index of a constraint the plan drops is one.
	Create []cypher.Index

	// Drop contains the schema-owned indexes that [RemoteIndex.Declarable] accepts and the schema does not
	// declare. An index a drift on either side names among its Blockers is not also a Drop.
	Drop []RemoteIndex

	// Unverified contains the desired indexes that are present but not confirmed in sync: the database did
	// not report a vector setting, or the index is still populating.
	Unverified []IndexUnverified

	// Excluded counts the remote indexes the plan leaves alone: each is on a label the schema does not own,
	// or [RemoteIndex.Declarable] refuses it. [ConstraintDiff.Excluded] says how to report the count.
	Excluded int
}

// IndexUnverified pairs a desired index with a present index not confirmed in sync.
type IndexUnverified struct {
	Desired cypher.Index
	Actual  RemoteIndex
	Reason  string
}

// IndexMatch pairs a desired index with its matching actual index.
type IndexMatch struct {
	Desired cypher.Index
	Actual  RemoteIndex
}

// IndexDrift pairs a desired index with every database object standing in its way.
type IndexDrift struct {
	Desired cypher.Index

	// Blockers holds every database object to drop before Desired can be created, at least one. A blocker can
	// be unowned or undeclarable.
	Blockers Blockers

	// Reason has one clause per blocker, the realisation's first where the drift pairs one.
	Reason string
}

// indexSide is the index half of a plan while [diff] settles it. actual is sorted, orphans are the owned,
// declarable rows no declaration took, and unmatched the declarations pairing left without a row.
type indexSide struct {
	actual    []RemoteIndex
	plans     []indexPlan
	unmatched []int
	orphans   []scoped[RemoteIndex]
	claimed   []string
}

// pairIndexes pairs desired indexes with the owned remote indexes [RemoteIndex.Declarable] accepts.
func pairIndexes(desired []cypher.Index, actual []RemoteIndex, owned owner) indexSide {
	side := indexSide{actual: actual}
	var ownedRemotes []scoped[RemoteIndex]
	for at, ri := range actual {
		if label, isOwned := owned.Lookup(ri.EntityType, ri.LabelsOrTypes); isOwned && ri.Declarable() {
			ownedRemotes = append(ownedRemotes, scoped[RemoteIndex]{obj: ri, label: label, at: at})
		}
	}

	positions := make([]int, len(desired))
	for i := range positions {
		positions[i] = i
	}
	pairs, unmatched, orphans := pairObjects(positions, ownedRemotes, identityFuncs[int, scoped[RemoteIndex]]{
		desiredName: func(i int) string { return desired[i].Name },
		actualName:  func(o scoped[RemoteIndex]) string { return o.obj.Name },
		desiredKey:  func(i int) string { return desiredIndexKey(desired[i]) },
		actualKey:   remoteIndexKey,
	})
	side.unmatched, side.orphans = unmatched, orphans

	side.plans = make([]indexPlan, len(desired))
	for i, d := range desired {
		side.plans[i] = indexPlan{desired: d, state: planCreate}
	}
	for _, p := range pairs {
		d, ri := desired[p.Desired], p.Actual.obj
		side.claimed = append(side.claimed, ri.Name)
		cp := &side.plans[p.Desired]
		cp.realisation, cp.at, cp.realised, cp.state = &ri, p.Actual.at, indexTarget(ri), planMatch

		// The database holds the name and each create carries IF NOT EXISTS, so a create alone would do
		// nothing.
		if p.byName {
			cp.state = planDrift
			cp.ownCause = fmt.Sprintf("index %q exists with a different definition: schema %s, database %s",
				ri.Name, describeShape(d.Properties, d.Kind.String()),
				describeShape(ri.Properties, ri.Type))
			continue
		}

		// A reported setting that disagrees is definite, so it outranks a setting or state that is not known
		// yet.
		if reason, drifted := vectorDrift(d, ri); drifted {
			cp.state, cp.ownCause = planDrift, reason
			continue
		}
		if classifyIndexState(cp, ri) {
			continue
		}
		if reason, unverifiable := vectorConfigUnreadable(d, ri); unverifiable {
			cp.state, cp.unverifiedReason = planUnverified, reason
		}
	}
	return side
}

// serveFromBackingIndexes realises each unmatched declaration by a constraint's backing index that serves its
// definition. The server accepts the declaration's create beside such an index as a no-op.
func (side indexSide) serveFromBackingIndexes(f indexBlockerFinder) {
	for _, i := range side.unmatched {
		cp := &side.plans[i]
		if at, served := f.backingFor(desiredIndexKey(cp.desired)); served {
			ri := side.actual[at]
			cp.realisation, cp.at, cp.realised, cp.served, cp.state = &ri, at, indexTarget(ri), true, planMatch
			classifyIndexState(cp, ri)
		}
	}
}

// result files every settled plan and counts each remote row that no bucket and no removed target holds. An
// orphan a drift names is no Drop.
func (side indexSide) result(blocking, removed map[string]struct{}) IndexDiff {
	var r IndexDiff
	accounted := make([]bool, len(side.actual))
	for _, cp := range side.plans {
		switch cp.state {
		case planMatch:
			r.Match = append(r.Match, IndexMatch{Desired: cp.desired, Actual: *cp.realisation})
			accounted[cp.at] = true
		case planUnverified:
			r.Unverified = append(r.Unverified, IndexUnverified{Desired: cp.desired, Actual: *cp.realisation, Reason: cp.unverifiedReason})
			accounted[cp.at] = true
		case planCreate:
			r.Create = append(r.Create, cp.desired)
		case planDrift:
			drift := IndexDrift{Desired: cp.desired}
			clauses := make([]string, 0, len(cp.blockers))
			for _, b := range cp.blockers {
				b.addTo(&drift.Blockers)
				clauses = append(clauses, b.why)
			}
			drift.Reason = strings.Join(clauses, "; ")
			r.Drift = append(r.Drift, drift)
		}
	}
	for _, o := range side.orphans {
		if _, isBlocker := blocking[indexTarget(o.obj)]; !isBlocker {
			r.Drop = append(r.Drop, o.obj)
			accounted[o.at] = true
		}
	}
	for at, ri := range side.actual {
		if _, gone := removed[indexTarget(ri)]; !accounted[at] && !gone {
			r.Excluded++
		}
	}
	return r
}

type indexPlan = plan[cypher.Index, RemoteIndex]

// classifyIndexState files a plan whose realisation does not serve queries, and reports whether it did.
func classifyIndexState(cp *indexPlan, ri RemoteIndex) bool {
	reason, actionable := indexStateProblem(ri)
	switch {
	case reason == "":
		return false
	case actionable:
		cp.state, cp.ownCause = planDrift, reason
	default:
		cp.state, cp.unverifiedReason = planUnverified, reason
	}
	return true
}

// indexStateProblem reports why a remote index does not serve queries, or "". The problem is actionable
// unless the index is POPULATING, which resolves on its own.
func indexStateProblem(ri RemoteIndex) (reason string, actionable bool) {
	if ri.IsOnline() {
		return "", false
	}
	if strings.EqualFold(ri.State, "POPULATING") {
		return "index is still populating; it does not serve queries yet", false
	}
	return fmt.Sprintf("index %q is in state %s and does not serve queries; drop and recreate it",
		ri.Name, ri.State), true
}

func describeShape(props []string, remoteType string) string {
	return remoteType + "(" + strings.Join(props, ", ") + ")"
}

func desiredIndexKey(d cypher.Index) string {
	return mapping.IndexKey(d.Label, d.Kind.String(), d.Properties)
}

func remoteIndexKey(o scoped[RemoteIndex]) string {
	return mapping.IndexKey(o.label, strings.ToUpper(o.obj.Type), o.obj.Properties)
}

// DeclarableIndexType reports whether a remote index type names a kind the DSL can declare: RANGE, VECTOR or
// FULLTEXT, in any case. An empty type is not declarable.
func DeclarableIndexType(remoteType string) bool {
	for _, t := range mapping.IndexTypes() {
		if strings.EqualFold(remoteType, t) {
			return true
		}
	}
	return false
}

// Declarable reports whether a schema could have declared the remote index, so [Diff] can pair or drop it
// when the schema owns its label. The index must be a NODE index of a kind [DeclarableIndexType] accepts,
// name at most one label and back no constraint. An index it refuses can still block a create.
func (ri RemoteIndex) Declarable() bool {
	if ri.OwningConstraint != "" {
		return false
	}
	if len(ri.LabelsOrTypes) > 1 {
		return false
	}
	if !strings.EqualFold(ri.EntityType, "NODE") {
		return false
	}
	return DeclarableIndexType(ri.Type)
}

// vectorConfigUnreadable names the vector settings the database did not report, if any. A caller runs
// [vectorDrift] first, since a reported setting that disagrees outranks one that is missing.
func vectorConfigUnreadable(d cypher.Index, ri RemoteIndex) (string, bool) {
	if d.Kind != cypher.IndexVector {
		return "", false
	}
	_, dimOK := ri.VectorDimensions()
	_, simOK := ri.VectorSimilarity()
	switch {
	case dimOK && simOK:
		return "", false
	case dimOK:
		return "database reported no vector similarity function; it was not compared", true
	case simOK:
		return "database reported no vector dimension; it was not compared", true
	default:
		return "database reported no vector configuration; dimension and similarity not compared", true
	}
}

// vectorDrift reports whether a matched VECTOR index differs in a setting the database reported.
func vectorDrift(d cypher.Index, ri RemoteIndex) (string, bool) {
	if d.Kind != cypher.IndexVector {
		return "", false
	}
	if remoteDim, ok := ri.VectorDimensions(); ok && d.VectorDimensions != remoteDim {
		return fmt.Sprintf("vector dimension mismatch: schema %d, database %d",
			d.VectorDimensions, remoteDim), true
	}
	// Neo4j reports the similarity function in upper case.
	if remoteSim, ok := ri.VectorSimilarity(); ok && !strings.EqualFold(d.VectorSimilarity, remoteSim) {
		return fmt.Sprintf("vector similarity mismatch: schema %s, database %s",
			d.VectorSimilarity, remoteSim), true
	}
	return "", false
}

// firstLabel returns a single-label row's label, or "" for a hand-built record with none.
func firstLabel(labels []string) string {
	if len(labels) == 0 {
		return ""
	}
	return labels[0] //nolint:gosec // the length is checked above
}

// describeLabels renders every label or relationship type of a remote object, joined as Neo4j's own syntax
// joins them.
func describeLabels(entityType string, labelsOrTypes []string) string {
	if strings.EqualFold(entityType, "RELATIONSHIP") {
		if len(labelsOrTypes) == 0 {
			return "no relationship type"
		}
		return "relationship type " + strings.Join(labelsOrTypes, "|")
	}
	if len(labelsOrTypes) == 0 {
		return "no label"
	}
	return strings.Join(labelsOrTypes, "|")
}

// indexBlockerFinder indexes every remote object that can block a desired index's create. An object blocks by
// its name, which is global across labels and kinds, or as a plain index that serves the same definition.
type indexBlockerFinder struct {
	actual       []RemoteIndex
	byName       map[string]int
	byDefinition map[string][]int
	// constraintByName reaches a NOT NULL or TYPE constraint, which has no backing index row.
	constraintByName map[string]RemoteConstraint
	claimed          map[string]struct{}
}

func newIndexBlockerFinder(actual []RemoteIndex, constraints []RemoteConstraint, claimed map[string]struct{}) indexBlockerFinder {
	f := indexBlockerFinder{
		actual:           actual,
		byName:           make(map[string]int, len(actual)),
		byDefinition:     make(map[string][]int),
		constraintByName: make(map[string]RemoteConstraint, len(constraints)),
		claimed:          claimed,
	}
	for i, ri := range actual {
		f.byName[ri.Name] = i
		// The server creates a declaration beside a relationship index or a multi-label one over its
		// properties.
		if !strings.EqualFold(ri.EntityType, "NODE") {
			continue
		}
		if len(ri.LabelsOrTypes) > 1 {
			continue
		}
		def := mapping.IndexKey(firstLabel(ri.LabelsOrTypes), strings.ToUpper(ri.Type), ri.Properties)
		f.byDefinition[def] = append(f.byDefinition[def], i)
	}
	for _, rc := range constraints {
		f.constraintByName[rc.Name] = rc
	}
	return f
}

func (f indexBlockerFinder) backingFor(key string) (int, bool) {
	for _, at := range f.byDefinition[key] {
		if f.actual[at].OwningConstraint != "" {
			return at, true
		}
	}
	return 0, false
}

// blockers returns every remote object that keeps d's create from taking effect. A backing index that serves
// d's definition is no blocker.
func (f indexBlockerFinder) blockers(d cypher.Index) []blocker {
	var out []blocker
	if at, held := f.byName[d.Name]; held {
		out = append(out, blocker{index: &f.actual[at], target: indexTarget(f.actual[at]), why: describeIndexBlocker(d, f.actual[at], f.claimed)})
	}
	for _, at := range f.byDefinition[desiredIndexKey(d)] {
		if ri := &f.actual[at]; ri.OwningConstraint == "" {
			out = append(out, blocker{index: ri, target: indexTarget(*ri), why: describeIndexBlocker(d, *ri, f.claimed)})
		}
	}
	if rc, held := f.constraintByName[d.Name]; held {
		out = append(out, blocker{
			constraint: &rc,
			target:     constraintTarget(rc),
			why: fmt.Sprintf("name %q is already held by a %s constraint on %s; index and constraint names share one namespace, so drop or rename it before this index can be created",
				rc.Name, rc.Type, describeLabels(rc.EntityType, rc.LabelsOrTypes)),
		})
	}
	return out
}

// describeIndexBlocker says why blocker keeps d's create from taking effect and what to drop. A name in
// claimed is another declaration's realisation, whose own drift creates it again under its own name.
func describeIndexBlocker(d cypher.Index, blocker RemoteIndex, claimed map[string]struct{}) string {
	if blocker.Name == d.Name {
		if blocker.OwningConstraint != "" {
			return fmt.Sprintf("index name %q is held by the index backing constraint %q; drop that constraint or rename, or this index can never be created",
				blocker.Name, blocker.OwningConstraint)
		}
		if _, isOurs := claimed[blocker.Name]; isOurs {
			return fmt.Sprintf("index name %q is already held by a %s index on %s that realises another declaration in this schema; drop it, and that declaration is created again under its own name",
				blocker.Name, blocker.Type, describeLabels(blocker.EntityType, blocker.LabelsOrTypes))
		}
		return fmt.Sprintf("index name %q is already held by a %s index on %s; drop it before this index can be created",
			blocker.Name, blocker.Type, describeLabels(blocker.EntityType, blocker.LabelsOrTypes))
	}
	return fmt.Sprintf("this definition is already served by index %q; drop it before this index can be created", blocker.Name)
}
