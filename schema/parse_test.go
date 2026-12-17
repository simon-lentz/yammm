package schema_test

import (
	"fmt"
	"testing"

	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/yammmtest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

func registerSource(t *testing.T, reg *source.Registry, content, name string) location.SourceID {
	t.Helper()
	sourceID := yammmtest.Must(location.NewSourceID("test://" + name))
	err := reg.Register(sourceID, []byte(content))
	require.NoError(t, err)
	return sourceID
}

func TestParser_SimpleSchema(t *testing.T) {
	schemaSource := `schema "test"

type Person {
	name String required
}`

	reg := source.NewRegistry()
	sourceID := registerSource(t, reg, schemaSource, "test.yammm")
	collector := diag.NewCollector(0)

	parser := schema.TestNewParser(sourceID, collector)
	model := parser.Parse([]byte(schemaSource))

	require.NotNil(t, model)
	assert.Equal(t, "test", model.Name)
	require.Len(t, model.Types, 1)
	assert.Equal(t, "Person", model.Types[0].Name)
	require.Len(t, model.Types[0].Properties, 1)
	assert.Equal(t, "name", model.Types[0].Properties[0].Name)
	assert.False(t, model.Types[0].Properties[0].Optional)

	result := collector.Result()
	assert.NoError(t, diagtest.Err(result), "expected no errors, got: %v", result)
}

func TestParser_TypeWithInheritance(t *testing.T) {
	schemaSource := `schema "test"

type Animal {
	species String
}

type Pet extends Animal {
	nickname String
}`

	reg := source.NewRegistry()
	sourceID := registerSource(t, reg, schemaSource, "test.yammm")
	collector := diag.NewCollector(0)

	parser := schema.TestNewParser(sourceID, collector)
	model := parser.Parse([]byte(schemaSource))

	require.NotNil(t, model)
	require.Len(t, model.Types, 2)

	pet := model.Types[1]
	assert.Equal(t, "Pet", pet.Name)
	require.Len(t, pet.Inherits, 1)
	assert.Equal(t, "Animal", pet.Inherits[0].Name)
	assert.Empty(t, pet.Inherits[0].Qualifier)

	result := collector.Result()
	assert.NoError(t, diagtest.Err(result), "expected no errors, got: %v", result)
}

func TestParser_Association(t *testing.T) {
	schemaSource := `schema "test"

type Person {
	name String required
	--> FRIENDS Car
}`

	reg := source.NewRegistry()
	sourceID := registerSource(t, reg, schemaSource, "test.yammm")
	collector := diag.NewCollector(0)

	parser := schema.TestNewParser(sourceID, collector)
	model := parser.Parse([]byte(schemaSource))

	require.NotNil(t, model)
	require.Len(t, model.Types, 1)

	person := model.Types[0]
	require.Len(t, person.Relations, 1)

	rel := person.Relations[0]
	assert.Equal(t, schema.RelationAssociation, rel.Kind)
	assert.Equal(t, "FRIENDS", rel.Name)
	assert.Equal(t, "Car", rel.Target.Name)

	result := collector.Result()
	assert.NoError(t, diagtest.Err(result), "expected no errors, got: %v", result)
}

func TestParser_Composition(t *testing.T) {
	schemaSource := `schema "test"

part type Wheel {
	size Integer
}

type Car {
	*-> WHEELS Wheel
}`

	reg := source.NewRegistry()
	sourceID := registerSource(t, reg, schemaSource, "test.yammm")
	collector := diag.NewCollector(0)

	parser := schema.TestNewParser(sourceID, collector)
	model := parser.Parse([]byte(schemaSource))

	require.NotNil(t, model)
	require.Len(t, model.Types, 2)

	wheel := model.Types[0]
	assert.True(t, wheel.IsPart)
	assert.Equal(t, "Wheel", wheel.Name)

	car := model.Types[1]
	require.Len(t, car.Relations, 1)

	rel := car.Relations[0]
	assert.Equal(t, schema.RelationComposition, rel.Kind)
	assert.Equal(t, "WHEELS", rel.Name)
	assert.Equal(t, "Wheel", rel.Target.Name)

	result := collector.Result()
	assert.NoError(t, diagtest.Err(result), "expected no errors, got: %v", result)
}

func TestParser_AbstractType(t *testing.T) {
	schemaSource := `schema "test"

abstract type Entity {
	id UUID primary
}`

	reg := source.NewRegistry()
	sourceID := registerSource(t, reg, schemaSource, "test.yammm")
	collector := diag.NewCollector(0)

	parser := schema.TestNewParser(sourceID, collector)
	model := parser.Parse([]byte(schemaSource))

	require.NotNil(t, model)
	require.Len(t, model.Types, 1)

	entity := model.Types[0]
	assert.True(t, entity.IsAbstract)
	assert.Equal(t, "Entity", entity.Name)

	require.Len(t, entity.Properties, 1)
	assert.True(t, entity.Properties[0].IsPrimaryKey)

	result := collector.Result()
	assert.NoError(t, diagtest.Err(result), "expected no errors, got: %v", result)
}

func TestParser_DataType(t *testing.T) {
	schemaSource := `schema "test"

type Name = String[1, 100]

type Person {
	name Name required
}`

	reg := source.NewRegistry()
	sourceID := registerSource(t, reg, schemaSource, "test.yammm")
	collector := diag.NewCollector(0)

	parser := schema.TestNewParser(sourceID, collector)
	model := parser.Parse([]byte(schemaSource))

	require.NotNil(t, model)
	require.Len(t, model.DataTypes, 1)

	dt := model.DataTypes[0]
	assert.Equal(t, "Name", dt.Name)

	require.Len(t, model.Types, 1)
	require.Len(t, model.Types[0].Properties, 1)

	prop := model.Types[0].Properties[0]
	assert.Equal(t, "name", prop.Name)

	alias, ok := prop.Constraint.(schema.AliasConstraint)
	require.True(t, ok, "property constraint should be an AliasConstraint")
	assert.Equal(t, "Name", alias.DataTypeName(),
		"AliasConstraint must preserve datatype reference case")

	result := collector.Result()
	assert.NoError(t, diagtest.Err(result), "expected no errors, got: %v", result)
}

func TestParser_QualifiedDataTypeReference_PreservesCase(t *testing.T) {
	schemaSource := `schema "test"

import "types.yammm" as types

type Person {
	email types.Email required
}`

	reg := source.NewRegistry()
	sourceID := registerSource(t, reg, schemaSource, "test.yammm")
	collector := diag.NewCollector(0)

	parser := schema.TestNewParser(sourceID, collector)
	model := parser.Parse([]byte(schemaSource))

	require.NotNil(t, model)
	require.Len(t, model.Types, 1)
	require.Len(t, model.Types[0].Properties, 1)

	prop := model.Types[0].Properties[0]
	alias, ok := prop.Constraint.(schema.AliasConstraint)
	require.True(t, ok, "property constraint should be an AliasConstraint")

	assert.Equal(t, "types.Email", alias.DataTypeName(),
		"qualified datatype reference must preserve case")

	result := collector.Result()
	assert.NoError(t, diagtest.Err(result), "expected no errors, got: %v", result)
}

func TestParser_Import(t *testing.T) {
	schemaSource := `schema "test"

import "parts.yammm" as parts

type Car {
	*-> WHEELS parts.Wheel
}`

	reg := source.NewRegistry()
	sourceID := registerSource(t, reg, schemaSource, "car.yammm")
	collector := diag.NewCollector(0)

	parser := schema.TestNewParser(sourceID, collector)
	model := parser.Parse([]byte(schemaSource))

	require.NotNil(t, model)
	require.Len(t, model.Imports, 1)

	imp := model.Imports[0]
	assert.Equal(t, "parts.yammm", imp.Path)
	assert.Equal(t, "parts", imp.Alias)

	require.Len(t, model.Types, 1)
	require.Len(t, model.Types[0].Relations, 1)

	rel := model.Types[0].Relations[0]
	assert.Equal(t, "parts", rel.Target.Qualifier)
	assert.Equal(t, "Wheel", rel.Target.Name)

	result := collector.Result()
	assert.NoError(t, diagtest.Err(result), "expected no errors, got: %v", result)
}

func TestParser_ImportDerivedAlias(t *testing.T) {
	schemaSource := `schema "test"

import "parts.yammm"
`

	reg := source.NewRegistry()
	sourceID := registerSource(t, reg, schemaSource, "main.yammm")
	collector := diag.NewCollector(0)

	parser := schema.TestNewParser(sourceID, collector)
	model := parser.Parse([]byte(schemaSource))

	require.NotNil(t, model)
	require.Len(t, model.Imports, 1)

	imp := model.Imports[0]
	assert.Equal(t, "parts.yammm", imp.Path)
	assert.Equal(t, "parts", imp.Alias) // Derived from path

	result := collector.Result()
	assert.NoError(t, diagtest.Err(result), "expected no errors, got: %v", result)
}

// The alias position refuses every reserved spelling a source writes after as, and importDecl checks only a
// derived alias.
func TestParser_EveryWrittenReservedAliasIsASyntaxError(t *testing.T) {
	reserved := []string{
		"schema", "type", "datatype", "required", "primary", "extends", "includes",
		"abstract", "one", "many", "import", "as", "part", "in", "nil", "true", "false",
		"Integer", "Float", "Boolean", "String", "Enum", "Pattern", "Timestamp", "Date",
		"UUID", "Vector", "List",
	}
	for _, word := range reserved {
		t.Run(word, func(t *testing.T) {
			src := "schema \"test\"\n\nimport \"foo.yammm\" as " + word + "\n"
			reg := source.NewRegistry()
			sourceID := registerSource(t, reg, src, "test.yammm")
			collector := diag.NewCollector(0)

			model := schema.TestNewParser(sourceID, collector).Parse([]byte(src))

			result := collector.Result()
			assert.True(t, result.HasCode(diag.E_SYNTAX), "want E_SYNTAX, got: %v", result)
			for _, imp := range model.Imports {
				assert.NotEqual(t, word, imp.Alias, "a reserved alias reached the model")
			}
		})
	}
}

func TestLoad_RefusesAReservedDeclaredName(t *testing.T) {
	const car = "schema \"fleet\"\n\ntype Car {\n\tvin String primary\n\tschema String\n\t--> %s (one) Car\n}\n\n"
	_, err := schema.LoadString(t.Context(), fmt.Sprintf(car, "LIST"), "fleet.yammm")
	require.NoError(t, err)
	for _, src := range []string{
		fmt.Sprintf(car, "UUID"),
		fmt.Sprintf(car, "LIST") + "type String = Integer\n",
		fmt.Sprintf(car, "LIST") + "type List {\n\tid String primary\n}\n",
	} {
		_, err := schema.LoadString(t.Context(), src, "fleet.yammm")
		require.Error(t, err, src)
	}
}

func TestParser_ReservedKeywordAlias(t *testing.T) {
	tests := []struct {
		name     string
		source   string
		wantCode diag.Code
		wantPath string
	}{
		{
			name:     "derived from the path",
			source:   "schema \"test\"\n\nimport \"type.yammm\"\n",
			wantCode: diag.E_INVALID_ALIAS,
			wantPath: "type.yammm",
		},
		{
			name:     "written out",
			source:   "schema \"test\"\n\nimport \"foo.yammm\" as type\n",
			wantCode: diag.E_SYNTAX,
			wantPath: "foo.yammm",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := source.NewRegistry()
			sourceID := registerSource(t, reg, tt.source, "test.yammm")
			collector := diag.NewCollector(0)

			parser := schema.TestNewParser(sourceID, collector)
			model := parser.Parse([]byte(tt.source))

			result := collector.Result()
			require.Error(t, diagtest.Err(result), "expected an error")
			assert.True(t, result.HasCode(tt.wantCode), "want %s, got: %v", tt.wantCode, result)

			require.NotNil(t, model)
			require.Len(t, model.Imports, 1, "a refused alias keeps its import for its path")
			assert.Equal(t, tt.wantPath, model.Imports[0].Path)
			assert.Empty(t, model.Imports[0].Alias, "the import declares no alias, written or derived")
		})
	}
}

// The loader binds the alias [parse.Import.DeclaredAlias] reports, so the outline and the load agree.
func TestParser_AnImportBindsTheAliasItDeclares(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, decl          string
		alias, refusedAlias string
		invalidAlias        bool
	}{
		{name: "a written alias", decl: `import "./parts" as p`, alias: "p"},
		{name: "a derived alias", decl: `import "./parts"`, alias: "parts"},
		{name: "a written alias on a path refused on its text", decl: `import "./a?" as p`, alias: "p"},
		{name: "a refused as clause", decl: `import "./parts" as type`},
		{name: "a refused as clause on a path whose derived alias is reserved", decl: `import "./type" as 3b`},
		{name: "a refused as clause on a path refused on its text", decl: `import "./a?" as 3b`},
		{name: "a path with no value", decl: `import "\xZZ"`},
		{name: "a path refused on its text", decl: `import "./a?"`, refusedAlias: "a_"},
		{name: "a path that names no file", decl: `import "./"`},
		{name: "a reserved derived alias", decl: `import "./type"`, invalidAlias: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			src := []byte("schema \"s\"\n" + tt.decl + "\n")
			id := yammmtest.Must(location.NewSourceID("test://s.yammm"))
			f, _ := parse.Parse(src, id)
			require.Len(t, f.Imports, 1)
			declared, _ := f.Imports[0].DeclaredAlias()

			collector := diag.NewCollector(0)
			model := schema.TestNewParser(id, collector).Parse(src)
			require.NotNil(t, model)
			require.Len(t, model.Imports, 1)
			imp := model.Imports[0]
			assert.Equal(t, declared, imp.Alias, "the bound alias is the declared one")
			assert.Equal(t, tt.alias, imp.Alias)
			assert.Equal(t, tt.refusedAlias, imp.RefusedAlias)
			assert.Equal(t, tt.invalidAlias, collector.Result().HasCode(diag.E_INVALID_ALIAS))
		})
	}
}

func TestParser_Invariant(t *testing.T) {
	schemaSource := `schema "test"

type Person {
	age Integer
	! "Age must be positive" age > 0
}`

	reg := source.NewRegistry()
	sourceID := registerSource(t, reg, schemaSource, "test.yammm")
	collector := diag.NewCollector(0)

	parser := schema.TestNewParser(sourceID, collector)
	model := parser.Parse([]byte(schemaSource))

	require.NotNil(t, model)
	require.Len(t, model.Types, 1)
	require.Len(t, model.Types[0].Invariants, 1)

	inv := model.Types[0].Invariants[0]
	assert.Equal(t, "Age must be positive", inv.Name)

	require.NotNil(t, inv.Expr, "invariant expression should be compiled")
	sexpr, ok := inv.Expr.(expr.SExpr)
	require.True(t, ok, "the expression is %T; want an expr.SExpr", inv.Expr)
	assert.Equal(t, ">", sexpr.Op(), "expression should be a > comparison")

	result := collector.Result()
	assert.NoError(t, diagtest.Err(result), "expected no errors, got: %v", result)
}

func TestParser_EnumConstraint(t *testing.T) {
	schemaSource := `schema "test"

type Order {
	status Enum["pending", "shipped", "delivered"] required
}`

	reg := source.NewRegistry()
	sourceID := registerSource(t, reg, schemaSource, "test.yammm")
	collector := diag.NewCollector(0)

	parser := schema.TestNewParser(sourceID, collector)
	model := parser.Parse([]byte(schemaSource))

	require.NotNil(t, model)
	require.Len(t, model.Types, 1)
	require.Len(t, model.Types[0].Properties, 1)

	prop := model.Types[0].Properties[0]
	assert.NotNil(t, prop.Constraint)

	result := collector.Result()
	assert.NoError(t, diagtest.Err(result), "expected no errors, got: %v", result)
}

func TestParser_SyntaxError(t *testing.T) {
	schemaSource := `schema "test"

type Person {
	name String required
	invalid syntax here
}`

	reg := source.NewRegistry()
	sourceID := registerSource(t, reg, schemaSource, "test.yammm")
	collector := diag.NewCollector(0)

	parser := schema.TestNewParser(sourceID, collector)
	_ = parser.Parse([]byte(schemaSource))

	result := collector.Result()
	assert.Error(t, diagtest.Err(result), "expected syntax error")
}

func TestParser_SyntaxError_HasByteOffset(t *testing.T) {
	schemaSource := `schema "test"

type Person {
	name String required
	invalid syntax here
}`

	reg := source.NewRegistry()
	sourceID := registerSource(t, reg, schemaSource, "test.yammm")
	collector := diag.NewCollector(0)

	parser := schema.TestNewParser(sourceID, collector)
	_ = parser.Parse([]byte(schemaSource))

	result := collector.Result()
	require.Error(t, diagtest.Err(result), "expected syntax error")

	var syntaxErr diag.Issue
	found := false
	for issue := range result.Issues() {
		if issue.Code() == diag.E_SYNTAX {
			syntaxErr = issue
			found = true
			break
		}
	}
	require.True(t, found, "expected E_SYNTAX issue")

	span := syntaxErr.Span()
	assert.True(t, span.Start.IsValid(),
		"syntax error span should have byte offset, got Byte=%d", span.Start.Offset)
	assert.GreaterOrEqual(t, span.Start.Offset, 0,
		"syntax error span byte offset should be >= 0, got %d", span.Start.Offset)
}

func TestTypeRef_String(t *testing.T) {
	tests := []struct {
		name      string
		ref       schema.TestASTTypeRef
		expected  string
		qualified bool
	}{
		{
			name:      "local type",
			ref:       schema.TestASTTypeRef{Name: "Person"},
			expected:  "Person",
			qualified: false,
		},
		{
			name:      "qualified type",
			ref:       schema.TestASTTypeRef{Qualifier: "parts", Name: "Wheel"},
			expected:  "parts.Wheel",
			qualified: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.ref.String())
			assert.Equal(t, tt.qualified, tt.ref.Qualifier != "")
		})
	}
}
