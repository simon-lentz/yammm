package graph

import (
	"cmp"
	"slices"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/typeorder"
	"github.com/simon-lentz/yammm/internal/value"
	"github.com/simon-lentz/yammm/schema"
)

func init() {
	snapparts.Hook = func(s schema.Schema, parts snapparts.Parts) any {
		return rebuildSnapshot(s, parts)
	}
}

// rebuildSnapshot builds a Snapshot from a document the reader held to the package doc's "Structural facts",
// so every reference resolves. Property values take the form their constraint stores, and keys stay as
// written.
func rebuildSnapshot(s schema.Schema, parts snapparts.Parts) Snapshot {
	canon := newCanonicalizer(s)

	perType := make(map[schema.TypeID]int)
	for _, ip := range parts.Instances {
		perType[ip.TypeID]++
	}
	instances := make(map[schema.TypeID][]Instance, len(perType))
	instanceIndex := make(map[schema.TypeID]map[string]Instance, len(perType))
	types := slices.Clone(parts.Types)
	for typeID, n := range perType {
		instances[typeID] = make([]Instance, 0, n)
		instanceIndex[typeID] = make(map[string]Instance, n)
		types = append(types, typeID)
	}
	name := tagForms(s)

	for _, ip := range parts.Instances {
		typeID := ip.TypeID
		idx := instanceIndex[typeID]
		inst := rebuildInstance(name, canon.instance(ip))
		keyStr := inst.PrimaryKey().String()
		instances[typeID] = append(instances[typeID], inst)
		idx[keyStr] = inst
	}

	edges := make([]Edge, 0, len(parts.Edges))
	for _, ep := range parts.Edges {
		ep.Properties = canon.edgeProperties(ep.SourceType, ep.Relation, ep.Properties)
		source := lookupInstance(instanceIndex, ep.SourceType, ep.SourceKey.String())
		target := lookupInstance(instanceIndex, associationTarget(s, ep.SourceType, ep.Relation), ep.TargetKey.String())
		edges = append(edges, newEdge(ep.Relation, source, target, ep.Properties))
	}

	// Each conflicts with the root at its own type and key, as [Graph.Add] records it.
	duplicates := make([]Duplicate, 0, len(parts.Duplicates))
	for _, ip := range parts.Duplicates {
		dupInst := rebuildInstance(name, canon.instance(ip))
		conflict := lookupInstance(instanceIndex, dupInst.typeID, dupInst.primaryKey.String())
		duplicates = append(duplicates, newDuplicate(dupInst, conflict))
	}

	unresolvedEdges := make([]UnresolvedEdge, 0, len(parts.Unresolved))
	for _, up := range parts.Unresolved {
		up.Properties = canon.edgeProperties(up.SourceType, up.Relation, up.Properties)
		source := lookupInstance(instanceIndex, up.SourceType, up.SourceKey.String())

		// Key.String() renders an empty key as "[]", and a record that names no target holds "".
		targetKey := ""
		if up.TargetKey.Len() > 0 {
			targetKey = up.TargetKey.String()
		}

		unresolvedEdges = append(unresolvedEdges,
			newUnresolvedEdge(source, up.Relation, associationTarget(s, up.SourceType, up.Relation), targetKey,
				requiredUnder(s, up.SourceType, up.Relation), unresolvedReason(up.Reason), up.Properties))
	}

	var claim *Attestation
	if a := parts.Attestation; a != nil {
		claim = &Attestation{Values: a.Values, Associations: a.Associations}
	}
	return newSnapshot(s, canon, types, instances, instanceIndex, edges, duplicates, unresolvedEdges, claim)
}

// rebuildInstance creates an Instance and its composed children, none of them validated.
func rebuildInstance(name func(schema.TypeID) string, ip snapparts.Instance) Instance {
	inst := newInstance(name(ip.TypeID), ip.TypeID, ip.PrimaryKey, ip.Properties, ip.Provenance, false)

	for relName, children := range ip.Composed {
		for _, childParts := range children {
			child := rebuildInstance(name, childParts)
			inst.addComposed(relName, child)
		}
	}

	return inst
}

// tagForms returns [schema.TagForm] under s, rendered once per identity, since a snapshot holds few types.
func tagForms(s schema.Schema) func(schema.TypeID) string {
	names := make(map[schema.TypeID]string)
	return func(id schema.TypeID) string {
		n, ok := names[id]
		if !ok {
			n = schema.TagForm(s, id)
			names[id] = n
		}
		return n
	}
}

func lookupInstance(index map[schema.TypeID]map[string]Instance, id schema.TypeID, keyStr string) Instance {
	typeIdx := index[id]
	if typeIdx == nil {
		return Instance{}
	}
	return typeIdx[keyStr]
}

// compareEdges orders edges by the tuple [Snapshot.Edges] sorts by.
func compareEdges(o typeorder.Order, a, b Edge) int {
	if c := o.Compare(a.source.typeID, b.source.typeID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.source.primaryKey.String(), b.source.primaryKey.String()); c != 0 {
		return c
	}
	if c := cmp.Compare(a.relation, b.relation); c != 0 {
		return c
	}
	if c := o.Compare(a.target.typeID, b.target.typeID); c != 0 {
		return c
	}
	return cmp.Compare(a.target.primaryKey.String(), b.target.primaryKey.String())
}

// compareProps orders two property sets as [value.OrderStored] does. A graph holds only values it ranks, so
// an error is a defect.
func compareProps(a, b immutable.Properties) int {
	c, err := value.OrderStored(a, b)
	if err != nil {
		panic("graph: a property value the total order cannot rank: " + err.Error())
	}
	return c
}

// compareUnresolved orders unresolved records by the tuple [Snapshot.Unresolved] sorts by. A source's
// "absent" or "empty" record under an association carries the empty key.
func compareUnresolved(o typeorder.Order, a, b UnresolvedEdge) int {
	if c := o.Compare(a.source.TypeID(), b.source.TypeID()); c != 0 {
		return c
	}
	if c := cmp.Compare(a.source.PrimaryKey().String(), b.source.PrimaryKey().String()); c != 0 {
		return c
	}
	if c := cmp.Compare(a.relation, b.relation); c != 0 {
		return c
	}
	if c := o.Compare(a.targetType, b.targetType); c != 0 {
		return c
	}
	return cmp.Compare(a.targetKey, b.targetKey)
}

// compareDuplicates orders duplicate records by the tuple [Snapshot.Duplicates] sorts by.
func compareDuplicates(o typeorder.Order, a, b Duplicate) int {
	if c := o.Compare(a.instance.TypeID(), b.instance.TypeID()); c != 0 {
		return c
	}
	if c := cmp.Compare(a.instance.PrimaryKey().String(), b.instance.PrimaryKey().String()); c != 0 {
		return c
	}
	if c := compareProps(a.instance.Properties(), b.instance.Properties()); c != 0 {
		return c
	}
	return compareProvenance(a.instance.Provenance(), b.instance.Provenance())
}

// compareProvenance orders by source name, then path, then span, and the zero provenance first. A document
// writes no span, so a load derives the order Marshal wrote.
func compareProvenance(a, b instance.Provenance) int {
	if a.IsZero() != b.IsZero() {
		if a.IsZero() {
			return -1
		}
		return 1
	}
	return cmp.Or(
		cmp.Compare(a.SourceName(), b.SourceName()),
		cmp.Compare(a.Path(), b.Path()),
		a.Span().Compare(b.Span()),
	)
}

// associationTarget returns the declared target of relation, an association of source under s.
func associationTarget(s schema.Schema, source schema.TypeID, relation string) schema.TypeID {
	t, _ := s.TypeByID(source)
	rel, _ := t.Relation(relation)
	return rel.TargetID()
}

// requiredUnder reports whether relation, an association of source under s, is required.
func requiredUnder(s schema.Schema, source schema.TypeID, relation string) bool {
	t, _ := s.TypeByID(source)
	rel, _ := t.Relation(relation)
	return !rel.IsOptional()
}
