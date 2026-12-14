package schema

import (
	"github.com/simon-lentz/yammm/location"
)

var (
	TestNewSchema    = newSchema
	TestNewType      = newType
	TestNewRelation  = newRelation
	TestNewProperty  = newProperty
	TestNewDataType  = newDataType
	TestNewInvariant = newInvariant
	TestNewImport    = newImport
)

var (
	TestSealSchema   = Schema.seal
	TestSealType     = Type.seal
	TestSealRelation = Relation.seal
	TestSealDataType = DataType.seal
)

var (
	TestIsSealedSchema   = func(s Schema) bool { return s.sealed }
	TestIsSealedType     = func(t Type) bool { return t.sealed }
	TestIsSealedRelation = func(r Relation) bool { return r.sealed }
)

var (
	TestSetSchemaTypes     = Schema.setTypes
	TestSetSchemaDataTypes = Schema.setDataTypes
	TestSetSchemaImports   = Schema.setImports
	TestSetSchemaSources   = Schema.setSources
)

var (
	TestSetTypeSchemaName            = Type.setSchemaName
	TestSetTypeProperties            = Type.setProperties
	TestSetTypeAssociations          = Type.setAssociations
	TestSetTypeCompositions          = Type.setCompositions
	TestSetTypeInvariants            = Type.setInvariants
	TestSetTypeAnnotations           = Type.setAnnotations
	TestSetTypeAllAnnotations        = Type.setAllAnnotations
	TestSetTypeInherits              = Type.setInherits
	TestSetTypeAllProperties         = Type.setAllProperties
	TestSetTypePrimaryKeys           = Type.setPrimaryKeys
	TestSetTypeAllAssociations       = Type.setAllAssociations
	TestSetTypeAllCompositions       = Type.setAllCompositions
	TestSetTypeSuppressedAnnotations = Type.setSuppressedAnnotations
	TestSetTypeSuperTypes            = Type.setSuperTypes
	TestSetTypeSubTypes              = Type.setSubTypes
)

var TestSetRelationTargetID = Relation.setTargetID

var TestSetPropertyConstraint = Property.setConstraint

var TestSetDataTypeConstraint = DataType.setConstraint

// Import mutators.
var (
	TestSetImportSchema = Import.setSchema
)

var (
	TestNewStringConstraint     = newStringConstraint
	TestStringMinLen            = stringMinLen
	TestStringMaxLen            = stringMaxLen
	TestStringLenBetween        = stringLenBetween
	TestNewIntegerConstraint    = newIntegerConstraint
	TestIntegerMin              = integerMin
	TestIntegerMax              = integerMax
	TestIntegerBetween          = integerBetween
	TestNewFloatConstraint      = newFloatConstraint
	TestFloatMin                = floatMin
	TestFloatMax                = floatMax
	TestFloatBetween            = floatBetween
	TestNewBooleanConstraint    = newBooleanConstraint
	TestNewTimestampConstraint  = newTimestampConstraint
	TestNewDateConstraint       = newDateConstraint
	TestNewUUIDConstraint       = newUUIDConstraint
	TestNewVectorConstraint     = newVectorConstraint
	TestNewListConstraint       = newListConstraint
	TestListMinLen              = listMinLen
	TestListMaxLen              = listMaxLen
	TestListLenBetween          = listLenBetween
	TestNewAliasConstraint      = newAliasConstraint
	TestParsedEnumConstraint    = func(values []string) EnumConstraint { return parsedEnumConstraint(values, 0) }
	TestParsedPatternConstraint = parsedPatternConstraint
)

var (
	TestConstraintEqual       = func(a, b Constraint) bool { return a.equal(b) }
	TestConstraintNarrowsTo   = func(parent, child Constraint) bool { return parent.narrowsTo(child) }
	TestConstraintIsResolved  = func(c Constraint) bool { return c.isResolved() }
	TestPropertyEqual         = Property.equal
	TestPropertyCanNarrowFrom = Property.canNarrowFrom
	TestRelationEqual         = Relation.equal
)

var (
	TestNewTypeRef     = newTypeRef
	TestLocalTypeRef   = localTypeRef
	TestTypeScope      = typeScope
	TestRelationScope  = relationScope
	TestNewSources     = newSources
	TestNewDataTypeRef = func(qualifier, name string, span location.Span) DataTypeRef {
		return DataTypeRef{qualifier: qualifier, name: name, span: span}
	}
)

var (
	TestCompleteModel       = completeModel
	TestNewParser           = newParser
	TestDeriveAliasFromPath = deriveAliasFromPath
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
