package schema_test

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

func modelParts(t *testing.T, s schema.Schema) schema.Import {
	t.Helper()
	imp, ok := s.ImportByAlias("parts")
	require.True(t, ok)
	return imp
}

func TestSchema_AnswersWhatItsSourceStates(t *testing.T) {
	t.Parallel()
	s := loadModel(t)
	assert.False(t, s.IsZero())
	assert.Equal(t, "orders", s.Name())
	assert.Equal(t, "Orders and the people who place them.", s.Documentation())
	assert.Equal(t, `schema "orders"`, modelText(t, s, s.Span()))
	assert.Equal(t, []string{"Named", "Person", "Note", "Order"}, memberNames(s.Types()))
	assert.Equal(t, []string{"Code"}, memberNames(s.DataTypes()))
	imports := slices.Collect(s.Imports())
	assert.True(t, len(imports) == 1 && imports[0] == modelParts(t, s))
}

func TestSchema_FindsADeclarationByItsExactName(t *testing.T) {
	t.Parallel()
	s := loadModel(t)
	for ty := range s.Types() {
		got, ok := s.Type(ty.Name())
		assert.True(t, ok && got == ty, ty.Name())
	}
	for dt := range s.DataTypes() {
		got, ok := s.DataType(dt.Name())
		assert.True(t, ok && got == dt, dt.Name())
	}
	ty, ok := s.Type("order")
	assert.True(t, !ok && ty.IsZero())
	dt, ok := s.DataType("code")
	assert.True(t, !ok && dt.IsZero())
	imp, ok := s.ImportByAlias("Parts")
	assert.True(t, !ok && imp.IsZero())
}

func TestSchema_FindsTheAliasOfAnImportedSchemaAlone(t *testing.T) {
	t.Parallel()
	s := loadModel(t)
	alias, ok := s.FindImportAlias(modelParts(t, s).Schema().SourceID())
	assert.True(t, ok)
	assert.Equal(t, "parts", alias)
	for _, id := range []location.SourceID{s.SourceID(), {}} {
		alias, ok = s.FindImportAlias(id)
		assert.False(t, ok)
		assert.Empty(t, alias)
	}
}

func TestSchema_ResolvesAReferenceAsItsDeclarerReadsIt(t *testing.T) {
	t.Parallel()
	s := loadModel(t)
	parts := modelParts(t, s).Schema()
	order := schemaType(t, s, "Order")
	for relation, want := range map[string]schema.Type{
		"PLACED_BY":   schemaType(t, s, "Person"),
		"HAS_2_PARTS": schemaType(t, parts, "Part"),
	} {
		r, ok := order.Relation(relation)
		require.True(t, ok)
		got, ok := s.ResolveType(r.Target())
		assert.True(t, ok && got == want, relation)
		// parts declares no Person, and imports nothing under the alias parts.
		got, ok = parts.ResolveType(r.Target())
		assert.True(t, !ok && got.IsZero(), relation)
	}
}

func TestSchema_ResolveTypeName(t *testing.T) {
	t.Parallel()
	s := loadClosureFixture(t)
	for name, want := range map[string]string{"Root": "Root", "a.Alpha": "Alpha", "b.Beta": "Beta"} {
		ty, ok := s.ResolveTypeName(name)
		assert.True(t, ok && ty.Name() == want, name)
	}
	for _, name := range []string{
		"Alpha",         // an imported type is not addressable bare
		"base.Ground",   // a transitively imported type has no name form
		"a.base.Ground", // a qualifier is one alias
		".Root",         // a leading dot is not an empty alias
		"Root.", "", "absent.Root", "a.Absent",
	} {
		ty, ok := s.ResolveTypeName(name)
		assert.True(t, !ok && ty.IsZero(), name)
	}
}

func TestSchema_ResolveDataType(t *testing.T) {
	t.Parallel()
	s := loadModel(t)
	code, _ := s.DataType("Code")
	money, _ := modelParts(t, s).Schema().DataType("Money")
	for name, want := range map[string]schema.DataType{"Code": code, "parts.Money": money} {
		got, ok := s.ResolveDataType(name)
		assert.True(t, ok && got == want, name)
	}
	for _, name := range []string{"Money", "parts.Code", "absent.Money", ".Code", "Code.", ""} {
		got, ok := s.ResolveDataType(name)
		assert.True(t, !ok && got.IsZero(), name)
	}
}
