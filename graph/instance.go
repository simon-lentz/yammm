package graph

import (
	"iter"
	"maps"
	"slices"

	"github.com/simon-lentz/yammm/instance"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/schema"
)

// Instance is a node of the graph: a root, or a composed child ([Instance.Composed]).
type Instance struct{ *instanceState }

// IsZero reports whether the handle names no record.
func (i Instance) IsZero() bool { return i.instanceState == nil }

// instanceState is the record an [Instance] names.
type instanceState struct {
	typeName string

	typeID schema.TypeID

	primaryKey immutable.Key

	properties immutable.Properties

	composed map[string][]Instance

	provenance instance.Provenance

	// False for an instance read from a document, which carries a claim and not a proof.
	validated bool
}

// TypeName returns the instance's type as [schema.TagForm] renders it under the bound schema. It is for
// display: use [Instance.TypeID] to compare.
func (i Instance) TypeName() string {
	if i.IsZero() {
		return ""
	}
	return i.typeName
}

// TypeID returns the identity of the instance's type.
func (i Instance) TypeID() schema.TypeID {
	if i.IsZero() {
		return schema.TypeID{}
	}
	return i.typeID
}

// PrimaryKey returns the instance's primary key, whose [immutable.Key.String] is its address.
func (i Instance) PrimaryKey() immutable.Key {
	if i.IsZero() {
		return immutable.Key{}
	}
	return i.primaryKey
}

// Property returns the value of the named property, and false when the instance holds none. The name is the
// declared one, case included.
func (i Instance) Property(name string) (immutable.Value, bool) {
	if i.IsZero() {
		return immutable.Value{}, false
	}
	return i.properties.Get(name)
}

// Properties returns the instance's property values in the form the validator stores. A value a document
// holds that its kind cannot render in that form is as read.
func (i Instance) Properties() immutable.Properties {
	if i.IsZero() {
		return immutable.Properties{}
	}
	return i.properties
}

// Provenance returns where the instance came from. It is zero when its source carried none.
func (i Instance) Provenance() instance.Provenance {
	if i.IsZero() {
		return instance.Provenance{}
	}
	return i.provenance
}

// Validated reports whether the instance came through a validator in this process. One read from a document
// reports false, and [Snapshot.Attestation] carries the writer's claim for it.
func (i Instance) Validated() bool {
	if i.IsZero() {
		return false
	}
	return i.validated
}

// Composed returns an iterator over the children composed under the relation whose DSL name is relationName, in
// the order they were added.
func (i Instance) Composed(relationName string) iter.Seq[Instance] {
	// One return lets the compiler resolve the closure at the call, so a range over it keeps its variables
	// off the heap.
	var children []Instance
	if !i.IsZero() {
		children = i.composed[relationName]
	}
	return slices.Values(children)
}

// ComposedCount returns the number of children composed under the relation whose DSL name is relationName.
func (i Instance) ComposedCount(relationName string) int {
	if i.IsZero() || i.composed == nil {
		return 0
	}
	return len(i.composed[relationName])
}

// ComposedRelations returns the sorted names of the relations that hold composed children.
func (i Instance) ComposedRelations() []string {
	if i.IsZero() || len(i.composed) == 0 {
		return nil
	}
	// Sized first: slices.Sorted grows its slice from empty, several allocations per instance.
	names := slices.AppendSeq(make([]string, 0, len(i.composed)), maps.Keys(i.composed))
	slices.Sort(names)
	return names
}

func newInstance(
	typeName string,
	typeID schema.TypeID,
	primaryKey immutable.Key,
	properties immutable.Properties,
	provenance instance.Provenance,
	validated bool,
) Instance {
	return Instance{&instanceState{
		typeName:   typeName,
		typeID:     typeID,
		primaryKey: primaryKey,
		properties: properties,
		provenance: provenance,
		validated:  validated,
	}}
}

func (i Instance) addComposed(relationName string, child Instance) {
	if i.composed == nil {
		i.composed = make(map[string][]Instance)
	}
	i.composed[relationName] = append(i.composed[relationName], child)
}

// cloneInstance copies orig and its composed children, and records each original and its clone in cloneMap.
// The clone shares the key, properties and provenance, which are immutable.
func cloneInstance(orig Instance, cloneMap map[Instance]Instance) Instance {
	clone := &instanceState{
		typeName:   orig.typeName,
		typeID:     orig.typeID,
		primaryKey: orig.primaryKey,
		properties: orig.properties,
		provenance: orig.provenance,
		validated:  orig.validated,
	}

	cloneMap[orig] = Instance{clone}

	if orig.composed != nil {
		clone.composed = make(map[string][]Instance, len(orig.composed))
		for relationName, children := range orig.composed {
			clonedChildren := make([]Instance, len(children))
			for i, child := range children {
				clonedChildren[i] = cloneInstance(child, cloneMap)
			}
			clone.composed[relationName] = clonedChildren
		}
	}

	return Instance{clone}
}
