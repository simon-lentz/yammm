package schema

import (
	"cmp"

	"github.com/simon-lentz/yammm/location"
)

// TypeID identifies a type by its schema's source, its schema's name and its own name. Within one load, two
// handles name one type if and only if their TypeIDs are equal. Two loads of one source give equal TypeIDs for
// different [Type] handles. Use == for equality.
type TypeID struct {
	sourceID   location.SourceID
	schemaName string
	name       string
}

// SourceID returns the source identity of the schema that declares the type: the canonical file path, or a
// synthetic identifier for a schema loaded from a string or under a synthetic root.
func (id TypeID) SourceID() location.SourceID {
	return id.sourceID
}

// SchemaName returns the name the declaring schema gives itself.
func (id TypeID) SchemaName() string {
	return id.schemaName
}

func (id TypeID) Name() string {
	return id.name
}

// String returns "schema#Name", or the bare name for an identity with no schema name. Two schemas of one name
// from different sources render alike, so compare identities with ==.
func (id TypeID) String() string {
	if id.schemaName == "" {
		return id.name
	}
	return id.schemaName + "#" + id.name
}

// Compare orders id and other by schema name, then type name, then source, and returns 0 if and only if
// id == other. A load refuses two schemas of one name, so over one import closure the order is the same on
// every host.
func (id TypeID) Compare(other TypeID) int {
	return cmp.Or(
		cmp.Compare(id.schemaName, other.schemaName),
		cmp.Compare(id.name, other.name),
		cmp.Compare(id.sourceID.String(), other.sourceID.String()),
	)
}

func (id TypeID) IsZero() bool {
	return id == TypeID{}
}
