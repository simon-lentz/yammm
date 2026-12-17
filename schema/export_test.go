package schema

import (
	"github.com/simon-lentz/yammm/location"
)

var TestNewParser = newParser

// NewTypeID builds an identity that no schema has to declare.
func NewTypeID(schemaPath location.SourceID, name string) TypeID {
	return TypeID{schemaPath: schemaPath, name: name}
}
