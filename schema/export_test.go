package schema

import (
	"github.com/simon-lentz/yammm/location"
)

var (
	TestNewStringConstraint     = newStringConstraint
	TestStringLenBetween        = stringLenBetween
	TestNewIntegerConstraint    = newIntegerConstraint
	TestIntegerBetween          = integerBetween
	TestNewBooleanConstraint    = newBooleanConstraint
	TestNewTimestampConstraint  = newTimestampConstraint
	TestNewDateConstraint       = newDateConstraint
	TestNewAliasConstraint      = newAliasConstraint
	TestParsedEnumConstraint    = func(values []string) EnumConstraint { return parsedEnumConstraint(values, 0) }
	TestParsedPatternConstraint = parsedPatternConstraint
)

var (
	TestConstraintEqual      = func(a, b Constraint) bool { return a.equal(b) }
	TestConstraintIsResolved = func(c Constraint) bool { return c.isResolved() }
)

var (
	TestCompleteModel = completeModel
	TestNewParser     = newParser
)

type (
	TestModel         = model
	TestImportDecl    = importDecl
	TestTypeDecl      = typeDecl
	TestDataTypeDecl  = dataTypeDecl
	TestPropertyDecl  = propertyDecl
	TestRelationDecl  = relationDecl
	TestInvariantDecl = invariantDecl
	TestASTTypeRef    = astTypeRef
)

type TestResolvedImportMap = resolvedImportMap

// TestResolvedImport builds a resolved entry for a [TestResolvedImportMap]. It is a var so that its Test
// prefix is not mistaken for a test function's.
var TestResolvedImport = func(sourceID location.SourceID) importResolution {
	return importResolution{sourceID: sourceID}
}

// NewTypeID builds an identity that no schema has to declare.
func NewTypeID(schemaPath location.SourceID, name string) TypeID {
	return TypeID{schemaPath: schemaPath, name: name}
}
