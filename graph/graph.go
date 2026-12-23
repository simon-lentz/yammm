package graph

import (
	"context"
	"fmt"
	"sync"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagnosticbuild"
	"github.com/simon-lentz/yammm/schema"
)

// Graph builds an in-memory graph from validated instances. It is safe for concurrent use: [Graph.Add] and
// [Graph.AddOrMerge] resolve references and find duplicates atomically.
type Graph struct {
	schema schema.Schema
	mu     sync.RWMutex

	// See [canonicalizer].
	canon *canonicalizer

	instances map[schema.TypeID]map[string]Instance

	edges []Edge

	// The unresolved records, filed by target type and key.
	pending map[pendingKey]map[*pendingEdge]struct{}

	duplicates []Duplicate

	// Indexes edges and pending records by source and association. It is nil until a merge first needs it.
	bySource map[recordSlot]*heldRecords

	// attestValues is the Values attestation: true for a new graph, and a loaded header's claim for a seeded
	// one.
	attestValues bool

	// merged holds each root a merge grew whose type has an invariant, for [Graph.Check] to judge.
	// judges holds the validator of each such root's type, and judge the one over the graph's own schema.
	merged map[Instance]struct{}
	judges map[schema.TypeID]judgeTarget
	judge  *instance.Validator
}

// pendingKey identifies a pending edge by its target.
type pendingKey struct {
	targetTypeID schema.TypeID
	targetKey    string
}

// pendingEdge is an unresolved association record.
type pendingEdge struct {
	source       Instance
	relation     string
	jsonField    string
	targetType   schema.TypeID
	targetKey    string
	properties   immutable.Properties
	isRequired   bool
	reasonDetail UnresolvedReason
}

// New returns an empty Graph over s. It panics on a zero schema.
func New(s schema.Schema) *Graph {
	if s.IsZero() {
		panic("graph.New: zero Schema")
	}

	return &Graph{
		schema:       s,
		canon:        newCanonicalizer(s),
		instances:    make(map[schema.TypeID]map[string]Instance),
		pending:      make(map[pendingKey]map[*pendingEdge]struct{}),
		attestValues: true,
	}
}

// Add adds a validated instance, resolves its associations and resolves the held records that name it. A
// refusal returns a *[diagnostic.ResultError] and installs nothing, but a duplicate is recorded for
// [Snapshot.Duplicates]; the package doc's Errors section lists the codes. Add panics on a zero inst, and on
// an inst whose [instance.ValidInstance.Type] is not the handle this graph's schema holds.
// Another load's validator, even one over the same text, builds such an inst.
func (g *Graph) Add(ctx context.Context, inst instance.ValidInstance) error {
	_, err := g.add(ctx, inst, "graph.Add", false)
	return err
}

// add is [Graph.Add], and with merge set [Graph.AddOrMerge]. name is the calling method's, for panics and
// messages.
func (g *Graph) add(ctx context.Context, inst instance.ValidInstance, name string, merge bool) (merged bool, err error) {
	if g == nil {
		panic(name + ": nil *Graph receiver")
	}

	if inst.IsZero() {
		panic(name + ": zero ValidInstance")
	}

	if ctx == nil {
		panic(name + ": nil context")
	}

	typ := inst.Type()
	typeID := typ.ID()

	// Another load's handle is a programmer error, not a fact of the data, so a cancelled context does not
	// hide it.
	if held, ok := g.schema.TypeByID(typeID); !ok || held != typ {
		panic(name + ": instance was validated under another schema load, or its type is outside this schema's import closure")
	}

	opCollector := diagnostic.NewCollector(diagnostic.NoLimit)

	if err := ctx.Err(); err != nil {
		opCollector.Collect(cancelled(name, err))
		return false, opCollector.Err()
	}

	// A validator refuses a part type at a root, so only a child read out of
	// [instance.ValidInstance.Composed] arrives here.
	if !typ.HasPrimaryKey() {
		issue := diagnostic.NewIssue(diagnostic.Error, E_GRAPH_MISSING_PK,
			fmt.Sprintf("type %s has no primary key; cannot add to graph", diagnostic.QuoteValue(g.tagForm(typeID)))).
			WithDetail(diagnostic.DetailKeyType, g.tagForm(typeID))
		opCollector.Collect(diagnosticbuild.Place(issue, inst.Provenance()).Build())
		return false, opCollector.Err()
	}

	if typ.Kind() == schema.TypePart {
		issue := diagnostic.NewIssue(diagnostic.Error, E_GRAPH_INVALID_COMPOSITION,
			fmt.Sprintf("part type %s cannot be added directly; add it in its parent's composition", diagnostic.QuoteValue(g.tagForm(typeID)))).
			WithDetail(diagnostic.DetailKeyType, g.tagForm(typeID))
		opCollector.Collect(diagnosticbuild.Place(issue, inst.Provenance()).Build())
		return false, opCollector.Err()
	}

	var staged []stagedEdge
	graphInst := g.build(typ, inst, &staged)

	typeName := graphInst.TypeName()
	pkString := graphInst.PrimaryKey().String()

	g.mu.Lock()
	defer g.mu.Unlock()

	typeInstances := g.instances[typeID]
	if typeInstances != nil {
		if existing, found := typeInstances[pkString]; found {
			if merge && len(graphInst.composed) == 0 {
				plan, refused := g.planMerge(typ, existing, inst.Provenance(), staged)
				if len(refused) > 0 {
					for _, issue := range refused {
						opCollector.Collect(issue)
					}
					return false, opCollector.Err()
				}
				g.commitMerge(existing, plan)
				if len(plan) > 0 {
					g.noteMerged(typ, existing)
				}
				return true, nil
			}
			// [Duplicate.Instance] carries no composed children.
			rejected := newInstance(typeName, typeID, graphInst.PrimaryKey(), graphInst.Properties(), inst.Provenance(), true)
			g.duplicates = append(g.duplicates, newDuplicate(rejected, existing))
			opCollector.Collect(diagnosticbuild.DuplicateRoot(typeName, pkString, inst.Provenance(), existing.Provenance()))
			return false, opCollector.Err()
		}
	} else {
		g.instances[typeID] = make(map[string]Instance)
	}

	g.instances[typeID][pkString] = graphInst

	for _, se := range staged {
		// An "absent" or "empty" record's key is the empty text, which addresses no instance.
		if targetInst := g.findInstance(se.targetType, se.targetKey); !targetInst.IsZero() {
			g.installEdge(newEdge(se.relation, graphInst, targetInst, se.properties))
			continue
		}
		g.installPendingEdge(&pendingEdge{
			source:       graphInst,
			relation:     se.relation,
			jsonField:    se.jsonField,
			targetType:   se.targetType,
			targetKey:    se.targetKey,
			properties:   se.properties,
			isRequired:   se.isRequired,
			reasonDetail: se.reason,
		})
	}

	g.resolvePending(typeID, pkString, graphInst)

	return false, nil
}

// Check reports each unresolved record of a required association, as E_UNRESOLVED_REQUIRED. It also
// judges the invariants of each root [Graph.AddOrMerge] grew in this graph, again at each call, and reports
// what a validator draws. A failing graph returns a *[diagnostic.ResultError], and a cancelled ctx a Fatal
// E_CONTEXT_CANCELLED.
func (g *Graph) Check(ctx context.Context) error {
	if g == nil {
		panic("graph.Check: nil *Graph receiver")
	}

	if ctx == nil {
		panic("graph.Check: nil context")
	}

	opCollector := diagnostic.NewCollector(diagnostic.NoLimit)

	if err := ctx.Err(); err != nil {
		opCollector.Collect(cancelled("graph.Check", err))
		return opCollector.Err()
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	if !g.judgeMerged(ctx, opCollector) {
		return opCollector.Err()
	}

	for _, set := range g.pending {
		for pend := range set {
			if !pend.isRequired {
				continue
			}
			targetType := g.tagForm(pend.targetType)
			var reason string
			switch pend.reasonDetail {
			case ReasonAbsent:
				reason = "association field is absent"
			case ReasonEmpty:
				reason = "association array is empty"
			default:
				reason = fmt.Sprintf("target %s[%s] not found", targetType, diagnostic.CutValue(pend.targetKey))
			}

			typeName, key := pend.source.TypeName(), pend.source.PrimaryKey().String()
			builder := diagnostic.NewIssue(diagnostic.Error, E_UNRESOLVED_REQUIRED,
				fmt.Sprintf("required association %q of %s[%s] is unresolved: %s", pend.relation, typeName, diagnostic.CutValue(key), reason)).
				WithDetail(diagnostic.DetailKeyType, typeName).
				WithDetail(diagnostic.DetailKeyPK, key).
				WithDetail(diagnostic.DetailKeyRelation, pend.relation).
				WithDetail(diagnostic.DetailKeyJSONField, pend.jsonField).
				WithDetail(diagnostic.DetailKeyReason, pend.reasonDetail.String())

			// The absent and empty reasons carry no target to name.
			if pend.reasonDetail == ReasonTargetMissing {
				builder = builder.WithDetail(diagnostic.DetailKeyTargetType, targetType).
					WithDetail(diagnostic.DetailKeyTargetPK, pend.targetKey)
			}

			opCollector.Collect(diagnosticbuild.Place(builder, pend.source.Provenance()).Build())
		}
	}

	return opCollector.Err()
}

func cancelled(call string, cause error) diagnostic.Issue {
	return diagnosticbuild.Cancelled(cause, call+" cancelled: "+cause.Error()).Build()
}

// Snapshot returns a copy of the graph that later changes do not reach. A nil g gives the zero Snapshot.
func (g *Graph) Snapshot() Snapshot {
	if g == nil {
		return Snapshot{}
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	// Every record of the snapshot names a clone, so a later change of the graph does not reach it.
	cloneMap := make(map[Instance]Instance)

	types := make([]schema.TypeID, 0, len(g.instances))
	for typeID := range g.instances {
		types = append(types, typeID)
	}

	instances := make(map[schema.TypeID][]Instance, len(g.instances))
	instanceIndex := make(map[schema.TypeID]map[string]Instance, len(g.instances))

	for typeID, typeInstances := range g.instances {
		insts := make([]Instance, 0, len(typeInstances))
		for _, inst := range typeInstances {
			cloned := cloneInstance(inst, cloneMap)
			insts = append(insts, cloned)
		}

		instances[typeID] = insts

		idx := make(map[string]Instance, len(insts))
		for _, inst := range insts {
			idx[inst.PrimaryKey().String()] = inst
		}
		instanceIndex[typeID] = idx
	}

	// Every record below names a root, which the walk above cloned.
	edges := make([]Edge, len(g.edges))
	for i, e := range g.edges {
		edges[i] = newEdge(e.relation, cloneMap[e.source], cloneMap[e.target], e.properties)
	}

	duplicates := make([]Duplicate, len(g.duplicates))
	for i, d := range g.duplicates {
		// A rejected instance is in no tree the walk above reached.
		duplicates[i] = newDuplicate(cloneInstance(d.instance, cloneMap), cloneMap[d.conflict])
	}

	totalPending := 0
	for _, set := range g.pending {
		totalPending += len(set)
	}
	unresolved := make([]UnresolvedEdge, 0, totalPending)
	for _, set := range g.pending {
		for pend := range set {
			unresolved = append(unresolved, newUnresolvedEdge(
				cloneMap[pend.source], pend.relation, pend.targetType, pend.targetKey,
				pend.isRequired, pend.reasonDetail, pend.properties,
			))
		}
	}

	// A seeded graph's instances report Validated() == false while the header's claim stands, so no instance
	// walk can compute Values.
	hasInstance := false
	for _, typeInstances := range g.instances {
		if len(typeInstances) > 0 {
			hasInstance = true
			break
		}
	}
	requiredUnresolved := false
	for _, set := range g.pending {
		for pend := range set {
			if pend.isRequired {
				requiredUnresolved = true
				break
			}
		}
		if requiredUnresolved {
			break
		}
	}
	// Only a loaded document can carry no claim.
	att := &Attestation{
		Values:       hasInstance && g.attestValues,
		Associations: !requiredUnresolved,
	}

	return newSnapshot(g.schema, g.canon, types, instances, instanceIndex, edges, duplicates, unresolved, att)
}

// tagForm renders id under the graph's schema.
func (g *Graph) tagForm(id schema.TypeID) string {
	return schema.TagForm(g.schema, id)
}

func (g *Graph) findInstance(typeID schema.TypeID, key string) Instance {
	if typeInstances := g.instances[typeID]; typeInstances != nil {
		return typeInstances[key]
	}
	return Instance{}
}
