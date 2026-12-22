package schema_test

import (
	"iter"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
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

func issuesOfSource(t *testing.T, src string) []diagnostic.Issue {
	t.Helper()
	_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), src, "m.yammm", schema.WithWarnings(warn))
	})
	return slices.Collect(res.Issues())
}

// A walk that visits a shared import once per route takes 2^depth steps, so at this depth a regression never
// ends and the package's timeout reports it.
const deepDiamondDepth = 44

func breakAfterTheFirst[T any](t *testing.T, name string, seq iter.Seq[T]) {
	t.Helper()
	var n int
	for range seq {
		n++
		break
	}
	assert.Equal(t, 1, n, "%s: the fixture must hold two", name)
}

func TestRecordIterators_AnEarlyBreakStopsEachOne(t *testing.T) {
	t.Parallel()
	const src = `schema "b"

abstract type P1 {
	p1 String @index
	p1b String
	! "p1" p1 != ""
	! "p1b" p1b != ""
	--> A1 (one) X
	--> A1B (one) X
	*-> C1 (one) L
	*-> C1B (one) L
	@@index(p1, p1b)
	@@fulltext(p1, p1b)
}

abstract type P2 extends P1 {
}

part type L {
	n String
}

type X {
	id String primary
}

type K extends P1, P2 {
	id String primary
	note String
	! "k" id != ""
	! "kb" note != ""
	--> A2 (one) X {
		e1 String
		e2 String
	}
	--> A2B (one) X
	*-> C2 (one) L
	*-> C2B (one) L
	@@index(id, note)
	@@fulltext(note, id)
}

type Sub1 extends K {
}

type Sub2 extends K {
}
`
	s, err := schema.LoadString(t.Context(), src, "b.yammm")
	require.NoError(t, err)
	k, ok := s.Type("K")
	require.True(t, ok, "no type K")
	breakAfterTheFirst(t, "Properties", k.Properties())
	breakAfterTheFirst(t, "AllProperties", k.AllProperties())
	breakAfterTheFirst(t, "Associations", k.Associations())
	breakAfterTheFirst(t, "AllAssociations", k.AllAssociations())
	breakAfterTheFirst(t, "Compositions", k.Compositions())
	breakAfterTheFirst(t, "AllCompositions", k.AllCompositions())
	breakAfterTheFirst(t, "Invariants", k.Invariants())
	breakAfterTheFirst(t, "AllInvariants", k.AllInvariants())
	breakAfterTheFirst(t, "AllAnnotations", k.AllAnnotations())
	breakAfterTheFirst(t, "Inherits", k.Inherits())
	breakAfterTheFirst(t, "SuperTypes", k.SuperTypes())
	breakAfterTheFirst(t, "SubTypes", k.SubTypes())
	breakAfterTheFirst(t, "Annotations", k.Annotations())
	rel, ok := k.Relation("A2")
	require.True(t, ok, "no relation A2")
	breakAfterTheFirst(t, "Relation.Properties", rel.Properties())
}

func TestSchema_ImportsHoldDeclarationOrder(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	key := filepath.Join(dir, "main.yammm")
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		key:                           []byte("schema \"main\"\n\nimport \"./z\" as z\nimport \"./a\" as a\n\ntype M {\n\tid String primary\n}\n"),
		filepath.Join(dir, "a.yammm"): []byte("schema \"a\"\n\ntype A {\n\tid String primary\n}\n"),
		filepath.Join(dir, "z.yammm"): []byte("schema \"z\"\n\ntype Z {\n\tid String primary\n}\n"),
	}, key, schema.WithModuleRoot(dir))
	require.NoError(t, err)
	var aliases []string
	for imp := range s.Imports() {
		aliases = append(aliases, imp.Alias())
	}
	yammmtest.Diff(t, []string{"z", "a"}, aliases)
}

func TestHandles_IsZeroTellsARecordFromTheZeroValue(t *testing.T) {
	s, err := schema.LoadString(t.Context(), `schema "h"

type T {
	id String primary
	state String required @index
	! "has_id" id != ""
}

type Word = String
`, "h.yammm")
	require.NoError(t, err)
	typ, ok := s.Type("T")
	require.True(t, ok, "no type T")
	prop, ok := typ.Property("state")
	require.True(t, ok, "no property state")
	ann, ok := prop.Annotation("index")
	require.True(t, ok, "no annotation index")
	dt, ok := s.DataType("Word")
	require.True(t, ok, "no datatype Word")
	var inv schema.Invariant
	for inv = range typ.Invariants() {
		break
	}

	for name, zero := range map[string]bool{
		"Schema":     s.IsZero(),
		"Type":       typ.IsZero(),
		"Property":   prop.IsZero(),
		"Annotation": ann.IsZero(),
		"DataType":   dt.IsZero(),
		"Invariant":  inv.IsZero(),
		"Sources":    s.Sources().IsZero(),
	} {
		assert.False(t, zero, "a loaded %s must not be zero", name)
	}
	for name, zero := range map[string]bool{
		"Schema":     schema.Schema{}.IsZero(),
		"Type":       schema.Type{}.IsZero(),
		"Property":   schema.Property{}.IsZero(),
		"Relation":   schema.Relation{}.IsZero(),
		"DataType":   schema.DataType{}.IsZero(),
		"Invariant":  schema.Invariant{}.IsZero(),
		"Annotation": schema.Annotation{}.IsZero(),
		"Import":     schema.Import{}.IsZero(),
		"Sources":    schema.Sources{}.IsZero(),
	} {
		assert.True(t, zero, "the zero %s must report zero", name)
	}
}

func TestLookups_AMissReturnsTheZeroHandleAndFalse(t *testing.T) {
	s, err := schema.LoadString(t.Context(), mSchema, "m.yammm")
	require.NoError(t, err)
	real, ok := s.Type("T")
	require.True(t, ok, "no type T")
	check := func(name string, zero, ok bool) {
		t.Helper()
		assert.True(t, zero, "%s: zero = %v, ok = %v, want true and false", name, zero, ok)
		assert.False(t, ok, "%s: zero = %v, ok = %v, want true and false", name, zero, ok)
	}
	typ, ok := s.Type("Absent")
	check("Schema.Type", typ.IsZero(), ok)
	dt, ok := s.DataType("Absent")
	check("Schema.DataType", dt.IsZero(), ok)
	imp, ok := s.ImportByAlias("absent")
	check("Schema.ImportByAlias", imp.IsZero(), ok)
	prop, ok := real.Property("absent")
	check("Type.Property", prop.IsZero(), ok)
	rel, ok := real.Relation("ABSENT")
	check("Type.Relation", rel.IsZero(), ok)
	ann, ok := typeProperty(t, real, "id").Annotation("absent")
	check("Property.Annotation", ann.IsZero(), ok)
}

var rangedElements int

// Each row writes the range out, since a helper's parameter would move the iterator to the heap. Every
// collection holds elements, because a copy of an empty slice allocates nothing.
func TestRecordIterators_ARangeAllocatesNothing(t *testing.T) {
	sources := map[string][]byte{
		"/virtual/f.yammm": []byte(fSchema),
		"/virtual/e.yammm": []byte(`schema "e"
import "./f" as a
type Name = String
type D { did String primary }
part type K { v String }
abstract type Base {
	b String
	@@index(b)
}
type X extends Base, a.R, Base {
	name Name required @index
	! "named" name != ""
	@@index(name)
	--> EMPLOYER (one) D { since Integer }
	*-> PARTS (many) K
}
type Y extends X { }
`),
	}
	s, err := schema.LoadSourcesWithEntry(t.Context(), sources, "/virtual/e.yammm", schema.WithModuleRoot("/virtual"))
	require.NoError(t, err)
	x, ok := s.Type("X")
	require.True(t, ok, "no type X")
	name, ok := x.Property("name")
	require.True(t, ok, "no property name")
	employer, ok := x.Relation("EMPLOYER")
	require.True(t, ok, "no relation EMPLOYER")

	for row, ranged := range map[string]func(){
		"Schema.Types": func() {
			n := 0
			for range s.Types() {
				n++
			}
			rangedElements = n
		},
		"Schema.DataTypes": func() {
			n := 0
			for range s.DataTypes() {
				n++
			}
			rangedElements = n
		},
		"Schema.Imports": func() {
			n := 0
			for range s.Imports() {
				n++
			}
			rangedElements = n
		},
		"Type.Properties": func() {
			n := 0
			for range x.Properties() {
				n++
			}
			rangedElements = n
		},
		"Type.AllProperties": func() {
			n := 0
			for range x.AllProperties() {
				n++
			}
			rangedElements = n
		},
		"Type.PrimaryKeys": func() {
			n := 0
			for range x.PrimaryKeys() {
				n++
			}
			rangedElements = n
		},
		"Type.Associations": func() {
			n := 0
			for range x.Associations() {
				n++
			}
			rangedElements = n
		},
		"Type.AllAssociations": func() {
			n := 0
			for range x.AllAssociations() {
				n++
			}
			rangedElements = n
		},
		"Type.Compositions": func() {
			n := 0
			for range x.Compositions() {
				n++
			}
			rangedElements = n
		},
		"Type.AllCompositions": func() {
			n := 0
			for range x.AllCompositions() {
				n++
			}
			rangedElements = n
		},
		"Type.Invariants": func() {
			n := 0
			for range x.Invariants() {
				n++
			}
			rangedElements = n
		},
		"Type.AllInvariants": func() {
			n := 0
			for range x.AllInvariants() {
				n++
			}
			rangedElements = n
		},
		"Type.Annotations": func() {
			n := 0
			for range x.Annotations() {
				n++
			}
			rangedElements = n
		},
		"Type.AllAnnotations": func() {
			n := 0
			for range x.AllAnnotations() {
				n++
			}
			rangedElements = n
		},
		"Type.Inherits": func() {
			n := 0
			for range x.Inherits() {
				n++
			}
			rangedElements = n
		},
		"Type.ExtendsClause": func() {
			n := 0
			for range x.ExtendsClause() {
				n++
			}
			rangedElements = n
		},
		"Type.SuperTypes": func() {
			n := 0
			for range x.SuperTypes() {
				n++
			}
			rangedElements = n
		},
		"Type.SubTypes": func() {
			n := 0
			for range x.SubTypes() {
				n++
			}
			rangedElements = n
		},
		"Property.Annotations": func() {
			n := 0
			for range name.Annotations() {
				n++
			}
			rangedElements = n
		},
		"Relation.Properties": func() {
			n := 0
			for range employer.Properties() {
				n++
			}
			rangedElements = n
		},
	} {
		assert.Zero(t, testing.AllocsPerRun(10, ranged), row)
		assert.NotZero(t, rangedElements, "%s holds no element, so the row cannot see a copy", row)
	}
}

const recordLookupSource = `schema "main"

type Word = String

type Words = List<Word>

abstract type Named {
	name String required
}

part type Line {
	sku String primary
}

type Company extends Named {
	id String primary
	state String required @index
	tag Word
	tags List<Word>
	@@index(id, name)
}

type Person extends Named {
	id String primary
	note String
	--> WORKS_AT (one) Company
	*-> LINES (many) Line
}
`

func TestSchema_EveryLookupNamesOneRecord(t *testing.T) {
	s, err := schema.LoadString(t.Context(), recordLookupSource, "main.yammm")
	require.NoError(t, err)

	company := schemaType(t, s, "Company")
	byID, ok := s.TypeByID(company.ID())
	require.True(t, ok, "TypeByID missed Company")
	assert.True(t, company == byID, "a lookup by name and a lookup by identity name one record") //nolint:testifylint // == on a record handle compares identity; assert.Equal compares content

	state, ok := company.Property("state")
	require.True(t, ok, "no property state")
	_, ok = state.Annotation("index")
	assert.True(t, ok, "no annotation index on state")
	for _, name := range []string{"tag", "tags"} {
		prop, ok := company.Property(name)
		require.True(t, ok, "no property %s", name)
		dt, ok := s.ResolveDataType(prop.DataTypeRef().String())
		require.True(t, ok, name)
		assert.Equal(t, "Word", dt.Name(), name)
	}

	rel, ok := schemaType(t, s, "Person").Relation("WORKS_AT")
	require.True(t, ok, "no relation WORKS_AT")
	byField, ok := schemaType(t, s, "Person").RelationByField(rel.FieldName())
	require.True(t, ok, "RelationByField missed WORKS_AT")
	assert.True(t, rel == byField, "a lookup by name and a lookup by field name one record") //nolint:testifylint // == on a record handle compares identity; assert.Equal compares content
}

func TestSchema_TypesAndDataTypesYieldDeclarationOrder(t *testing.T) {
	s, err := schema.LoadString(t.Context(), `schema "order"

type Zebra {
	id String primary
}

type Apple {
	id String primary
}

type Mango {
	id String primary
}

type Word = String

type Alpha = Integer
`, "order.yammm")
	require.NoError(t, err)

	var types, dataTypes []string
	for typ := range s.Types() {
		types = append(types, typ.Name())
	}
	for dt := range s.DataTypes() {
		dataTypes = append(dataTypes, dt.Name())
	}
	yammmtest.Diff(t, []string{"Zebra", "Apple", "Mango"}, types)
	yammmtest.Diff(t, []string{"Word", "Alpha"}, dataTypes)
}

func TestSchema_EveryPropertyFormNamesItsDataType(t *testing.T) {
	s, err := schema.LoadString(t.Context(), `schema "b"

type Code = String[1, 3]

type Doc {
	id Code primary
	required Code required
	optional Code
}
`, "b.yammm")
	require.NoError(t, err)
	doc := schemaType(t, s, "Doc")
	for _, name := range []string{"id", "required", "optional"} {
		prop, ok := doc.Property(name)
		require.True(t, ok, "no property %s", name)
		dt, ok := s.ResolveDataType(prop.DataTypeRef().String())
		require.True(t, ok, name)
		assert.Equal(t, "Code", dt.Name(), name)
	}
}
