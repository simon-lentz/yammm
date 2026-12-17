package schema

import (
	"github.com/simon-lentz/yammm/location"
)

var (
	TestNewStringConstraint    = newStringConstraint
	TestNewIntegerConstraint   = newIntegerConstraint
	TestNewBooleanConstraint   = newBooleanConstraint
	TestNewTimestampConstraint = newTimestampConstraint
)

var (
	TestCompleteModel = completeModel
	TestNewParser     = newParser
)

type (
	TestModel         = model
	TestTypeDecl      = typeDecl
	TestPropertyDecl  = propertyDecl
	TestRelationDecl  = relationDecl
	TestInvariantDecl = invariantDecl
	TestASTTypeRef    = astTypeRef
)

// NewTypeID builds an identity that no schema has to declare.
func NewTypeID(schemaPath location.SourceID, name string) TypeID {
	return TypeID{schemaPath: schemaPath, name: name}
}
