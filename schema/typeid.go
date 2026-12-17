package schema

import (
	"github.com/simon-lentz/yammm/location"
)

// TypeID identifies a type by its schema's source and its name. Within one load, two handles name one type if
// and only if their TypeIDs are equal. Two loads of one source give equal TypeIDs for different [Type]
// handles. Use == for equality.
type TypeID struct {
	schemaPath location.SourceID
	name       string
}

// SchemaPath returns the source identity of the schema containing this type: the canonical file path, or a
// synthetic identifier for a schema loaded from a string or under a synthetic root.
func (id TypeID) SchemaPath() location.SourceID {
	return id.schemaPath
}

func (id TypeID) Name() string {
	return id.name
}

// String returns "schemaPath:typeName", or "typeName" for an empty schema path. For a disk-loaded schema it
// holds an absolute filesystem path. Use it for diagnostics and for a sort order on one host, never as a
// persisted identity or one compared across hosts.
func (id TypeID) String() string {
	if id.schemaPath.IsZero() {
		return id.name
	}
	return id.schemaPath.String() + ":" + id.name
}

func (id TypeID) IsZero() bool {
	return id.schemaPath.IsZero() && id.name == ""
}
