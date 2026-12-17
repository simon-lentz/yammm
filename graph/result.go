package graph

import (
	"cmp"
	"iter"
	"slices"

	"github.com/simon-lentz/yammm/internal/typeorder"
	"github.com/simon-lentz/yammm/schema"
)

// Attestation is the writing library's claim about a snapshot. [Graph.Snapshot] computes it, and a loaded
// snapshot carries its header's verbatim. Nothing protects it, since anyone can recompute a document's
// integrity hash.
type Attestation struct {
	// Values reports that the snapshot holds a root and that a validator judged every root and composed
	// child. A refused duplicate is outside it, and a root a merge grew counts whether or not [Graph.Check]
	// ran.
	Values bool

	// Associations reports that no unresolved record is of a required association.
	Associations bool
}

// Snapshot is an immutable copy of a graph, safe for concurrent use. Each collection accessor yields the
// order the package doc's "Ordering Guarantees" states.
type Snapshot struct{ *snapshotState }

// IsZero reports whether the handle names no record.
func (r Snapshot) IsZero() bool { return r.snapshotState == nil }

// snapshotState is the record a [Snapshot] names.
type snapshotState struct {
	schema schema.Schema

	// canon rewrites an address a caller looks up into the spelling instanceIndex holds.
	canon *canonicalizer

	types []schema.TypeID

	instances map[schema.TypeID][]Instance

	instanceIndex map[schema.TypeID]map[string]Instance

	edges []Edge

	// Maps each instance to its outgoing edges, by record identity.
	edgeIndex map[Instance][]Edge

	duplicates []Duplicate

	unresolved []UnresolvedEdge

	attestation *Attestation
}

// Schema returns the schema the snapshot is bound to: the graph's, or the one snapshot.Unmarshal was given.
func (r Snapshot) Schema() schema.Schema {
	if r.IsZero() {
		return schema.Schema{}
	}
	return r.schema
}

// Types returns every type with a root, and each type a document holds an empty instances group for. The
// slice is a copy.
func (r Snapshot) Types() []schema.TypeID {
	if r.IsZero() || len(r.types) == 0 {
		return nil
	}
	result := make([]schema.TypeID, len(r.types))
	copy(result, r.types)
	return result
}

// InstancesOf returns an iterator over the roots of the given type, in key order.
func (r Snapshot) InstancesOf(id schema.TypeID) iter.Seq[Instance] {
	// One return lets the compiler resolve the closure at the call, so a range over it keeps its variables
	// off the heap.
	var instances []Instance
	if !r.IsZero() {
		instances = r.instances[id]
	}
	return slices.Values(instances)
}

// Instances returns an iterator over every root, in [Snapshot.Types] order and then key order.
// [Instance.Composed] reaches the children beneath a root.
func (r Snapshot) Instances() iter.Seq[Instance] {
	return func(yield func(Instance) bool) {
		if r.IsZero() {
			return
		}
		for _, typeID := range r.types {
			for _, inst := range r.instances[typeID] {
				if !yield(inst) {
					return
				}
			}
		}
	}
}

// InstanceByKey returns the root of the given type at a [FormatKey] address, and false when there is none. It
// tries the address as spelled, then with each Timestamp, Date and UUID component in the text its kind
// stores. So one instant at two offsets is two addresses.
func (r Snapshot) InstanceByKey(id schema.TypeID, key string) (Instance, bool) {
	if r.IsZero() || r.instanceIndex == nil {
		return Instance{}, false
	}
	typeIndex := r.instanceIndex[id]
	if typeIndex == nil {
		return Instance{}, false
	}
	if inst, ok := typeIndex[key]; ok {
		return inst, true
	}
	inst, ok := typeIndex[r.canon.address(id, key)]
	return inst, ok
}

// Edges returns an iterator over the resolved associations, in sorted order.
func (r Snapshot) Edges() iter.Seq[Edge] {
	var edges []Edge
	if !r.IsZero() {
		edges = r.edges
	}
	return slices.Values(edges)
}

// EdgesFrom returns an iterator over inst's outgoing edges, in sorted order, from an index. It yields nothing
// for an instance of another snapshot or of a graph.
func (r Snapshot) EdgesFrom(inst Instance) iter.Seq[Edge] {
	var edges []Edge
	if !r.IsZero() {
		edges = r.edgeIndex[inst]
	}
	return slices.Values(edges)
}

// Attestation returns a copy of the snapshot's claim. It is nil when a loaded document makes none, which is
// not a claim that both fields are false.
func (r Snapshot) Attestation() *Attestation {
	if r.IsZero() || r.attestation == nil {
		return nil
	}
	att := *r.attestation
	return &att
}

// Duplicates returns an iterator over the records of refused roots, in sorted order.
func (r Snapshot) Duplicates() iter.Seq[Duplicate] {
	var duplicates []Duplicate
	if !r.IsZero() {
		duplicates = r.duplicates
	}
	return slices.Values(duplicates)
}

// Unresolved returns an iterator over the records of unresolved associations, in sorted order.
func (r Snapshot) Unresolved() iter.Seq[UnresolvedEdge] {
	var unresolved []UnresolvedEdge
	if !r.IsZero() {
		unresolved = r.unresolved
	}
	return slices.Values(unresolved)
}

// newSnapshot sorts each slice it is handed in place, so it must own them. It leaves composed children in the
// caller's order, since a keyless child's position is its identity.
func newSnapshot(
	s schema.Schema,
	canon *canonicalizer,
	types []schema.TypeID,
	instances map[schema.TypeID][]Instance,
	instanceIndex map[schema.TypeID]map[string]Instance,
	edges []Edge,
	duplicates []Duplicate,
	unresolved []UnresolvedEdge,
	attestation *Attestation,
) Snapshot {
	order := typeorder.New(s)
	// A repeated identity would yield every instance of its type twice.
	slices.SortFunc(types, order.Compare)
	types = slices.CompactFunc(types, func(a, b schema.TypeID) bool { return a == b })

	for _, insts := range instances {
		slices.SortFunc(insts, func(a, b Instance) int {
			return cmp.Compare(a.PrimaryKey().String(), b.PrimaryKey().String())
		})
	}
	slices.SortFunc(edges, func(a, b Edge) int { return compareEdges(order, a, b) })
	slices.SortFunc(duplicates, func(a, b Duplicate) int { return compareDuplicates(order, a, b) })
	slices.SortFunc(unresolved, func(a, b UnresolvedEdge) int { return compareUnresolved(order, a, b) })

	snap := &snapshotState{
		schema:        s,
		canon:         canon,
		types:         types,
		instances:     instances,
		instanceIndex: instanceIndex,
		edges:         edges,
		duplicates:    duplicates,
		unresolved:    unresolved,
		attestation:   attestation,
	}
	if len(edges) > 0 {
		snap.edgeIndex = make(map[Instance][]Edge)
		for _, e := range edges {
			snap.edgeIndex[e.source] = append(snap.edgeIndex[e.source], e)
		}
	}
	return Snapshot{snap}
}
