package graph

import (
	"fmt"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/schema"
)

// Duplicate records a root the graph refused because it already holds a root of that type at that primary
// key. [Snapshot.Duplicates] yields them.
type Duplicate struct{ *duplicateState }

// IsZero reports whether the handle names no record.
func (d Duplicate) IsZero() bool { return d.duplicateState == nil }

// duplicateState is the record a [Duplicate] names.
type duplicateState struct {
	instance Instance
	conflict Instance
}

// Instance returns the refused instance without its composed children.
func (d Duplicate) Instance() Instance {
	if d.IsZero() {
		return Instance{}
	}
	return d.instance
}

// Conflict returns the root the graph holds at the refused instance's type and key.
func (d Duplicate) Conflict() Instance {
	if d.IsZero() {
		return Instance{}
	}
	return d.conflict
}

// UnresolvedEdge records an association the graph could not resolve: one whose target it holds no root for,
// or a required one the data left absent or empty. [Snapshot.Unresolved] yields them, and [Graph.Check]
// reports each required one.
type UnresolvedEdge struct{ *unresolvedEdgeState }

// IsZero reports whether the handle names no record.
func (u UnresolvedEdge) IsZero() bool { return u.unresolvedEdgeState == nil }

// unresolvedEdgeState is the record an [UnresolvedEdge] names.
type unresolvedEdgeState struct {
	source     Instance
	relation   string
	targetType schema.TypeID
	targetKey  string
	required   bool
	reason     UnresolvedReason
	// Empty for the absent and empty reasons, which name no target.
	properties immutable.Properties
}

// Source returns the instance that declares the association.
func (u UnresolvedEdge) Source() Instance {
	if u.IsZero() {
		return Instance{}
	}
	return u.source
}

// Relation returns the relation's name as the schema declares it, such as "OWNER".
func (u UnresolvedEdge) Relation() string {
	if u.IsZero() {
		return ""
	}
	return u.relation
}

// TargetType returns the association's declared target type.
func (u UnresolvedEdge) TargetType() schema.TypeID {
	if u.IsZero() {
		return schema.TypeID{}
	}
	return u.targetType
}

// TargetKey returns the target's key in [FormatKey] form, and "" for [ReasonAbsent] and [ReasonEmpty].
func (u UnresolvedEdge) TargetKey() string {
	if u.IsZero() {
		return ""
	}
	return u.targetKey
}

// Required reports whether the snapshot's schema declares the association required.
func (u UnresolvedEdge) Required() bool {
	if u.IsZero() {
		return false
	}
	return u.required
}

// Reason says why the association is unresolved. It is zero for a zero receiver.
func (u UnresolvedEdge) Reason() UnresolvedReason {
	if u.IsZero() {
		return 0
	}
	return u.reason
}

// UnresolvedReason says why an association is unresolved. The zero value names no reason.
type UnresolvedReason uint8

const (
	// ReasonTargetMissing: the graph holds no root at the target's key.
	ReasonTargetMissing UnresolvedReason = iota + 1
	// ReasonAbsent: the instance data leaves the association field out or holds no value there, such as null.
	ReasonAbsent
	// ReasonEmpty: the association array is present but empty.
	ReasonEmpty
)

// String returns the reason's text in a .ys document: "target_missing", "absent" or "empty".
func (r UnresolvedReason) String() string {
	switch r {
	case ReasonTargetMissing:
		return "target_missing"
	case ReasonAbsent:
		return "absent"
	case ReasonEmpty:
		return "empty"
	default:
		return fmt.Sprintf("UnresolvedReason(%d)", uint8(r))
	}
}

// unresolvedReason reads a reason from its text in a .ys document, and returns zero for any other text.
func unresolvedReason(text string) UnresolvedReason {
	for r := ReasonTargetMissing; r <= ReasonEmpty; r++ {
		if r.String() == text {
			return r
		}
	}
	return 0
}

// Property returns the value of the named edge property, and false when the record holds none.
func (u UnresolvedEdge) Property(name string) (immutable.Value, bool) {
	if u.IsZero() {
		return immutable.Value{}, false
	}
	return u.properties.Get(name)
}

// Properties returns the edge properties the data gave the unresolved association.
// [immutable.Properties.Clone] answers nil when there are none.
func (u UnresolvedEdge) Properties() immutable.Properties {
	if u.IsZero() {
		return immutable.Properties{}
	}
	return u.properties
}

func newDuplicate(instance, conflict Instance) Duplicate {
	return Duplicate{&duplicateState{
		instance: instance,
		conflict: conflict,
	}}
}

func newUnresolvedEdge(source Instance, relation string, targetType schema.TypeID, targetKey string, required bool, reason UnresolvedReason, properties immutable.Properties) UnresolvedEdge {
	return UnresolvedEdge{&unresolvedEdgeState{
		source:     source,
		relation:   relation,
		targetType: targetType,
		targetKey:  targetKey,
		required:   required,
		reason:     reason,
		properties: properties,
	}}
}
