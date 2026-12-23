package schema_test

import (
	"iter"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/schema"
)

func TestType_AnswersWhatItsSourceStates(t *testing.T) {
	t.Parallel()
	s := loadModel(t)
	for name, want := range map[string]struct {
		doc  string
		kind schema.TypeKind
	}{
		"Named":  {"", schema.TypeAbstract},
		"Person": {"A person who orders.", schema.TypeConcrete},
		"Note":   {"", schema.TypePart},
		"Order":  {"", schema.TypeConcrete},
	} {
		ty := schemaType(t, s, name)
		assert.False(t, ty.IsZero())
		assert.Equal(t, name, ty.Name())
		assert.Equal(t, want.doc, ty.Documentation(), name)
		assert.Equal(t, want.kind, ty.Kind(), name)
		assert.Equal(t, "orders", ty.SchemaName())
		assert.Equal(t, s.SourceID(), ty.SourceID())
		assert.Equal(t, s.SourceID(), ty.ID().SourceID())
		assert.Equal(t, "orders", ty.ID().SchemaName())
		assert.Equal(t, name, ty.ID().Name())
		assert.Equal(t, name, modelText(t, s, ty.NameSpan()))
	}
	assert.Equal(t, "part type Note {\n\ttext String primary\n}", modelText(t, s, schemaType(t, s, "Note").Span()))
}

func TestType_HoldsItsOwnMembersThenTheInheritedOnes(t *testing.T) {
	t.Parallel()
	s := loadModel(t)
	order := schemaType(t, s, "Order")
	assert.Equal(t, []string{"number", "day", "total", "price", "prices"}, memberNames(order.Properties()))
	assert.Equal(t, []string{"number", "day", "total", "price", "prices", "name", "tracked_at"}, memberNames(order.AllProperties()))
	assert.Equal(t, []string{"number", "day"}, memberNames(order.PrimaryKeys()))
	assert.Equal(t, []string{"PLACED_BY", "HAS_2_PARTS"}, memberNames(order.Associations()))
	assert.Equal(t, []string{"PLACED_BY", "HAS_2_PARTS", "OWNED_BY"}, memberNames(order.AllAssociations()))
	assert.Equal(t, []string{"LINE2"}, memberNames(order.Compositions()))
	assert.Equal(t, []string{"LINE2", "NOTES"}, memberNames(order.AllCompositions()))
	assert.Equal(t, []string{"positive"}, memberNames(order.Invariants()))
	assert.Equal(t, []string{"positive", "named"}, memberNames(order.AllInvariants()))
	assert.Equal(t, []string{"Named", "Tracked"}, memberNames(order.Inherits()))
	assert.Equal(t, []string{"Named", "Tracked"}, memberNames(order.SuperTypes()))
	assert.Empty(t, memberNames(order.SubTypes()))

	named := schemaType(t, s, "Named")
	assert.Equal(t, []string{"Person", "Order"}, memberNames(named.SubTypes()))
	assert.True(t, order.HasPrimaryKey())
	assert.False(t, named.HasPrimaryKey())
	assert.Empty(t, memberNames(named.PrimaryKeys()))
}

func TestType_FindsAMemberByItsExactName(t *testing.T) {
	t.Parallel()
	order := schemaType(t, loadModel(t), "Order")
	for _, properties := range []iter.Seq[schema.Property]{order.Properties(), order.AllProperties(), order.PrimaryKeys()} {
		for p := range properties {
			got, ok := order.Property(p.Name())
			assert.True(t, ok && got == p, p.Name())
		}
	}
	for _, relations := range []iter.Seq[schema.Relation]{
		order.Associations(), order.AllAssociations(), order.Compositions(), order.AllCompositions(),
	} {
		for r := range relations {
			byName, ok := order.Relation(r.Name())
			assert.True(t, ok && byName == r, r.Name())
			byField, ok := order.RelationByField(r.FieldName())
			assert.True(t, ok && byField == r, r.FieldName())
		}
	}
	p, ok := order.Property("Number")
	assert.True(t, !ok && p.IsZero())
	r, ok := order.Relation("placed_by")
	assert.True(t, !ok && r.IsZero())
	r, ok = order.RelationByField("PLACED_BY")
	assert.True(t, !ok && r.IsZero())
}

func TestType_ListsItsOwnKeyThenTheInheritedOnesInLinearizationOrder(t *testing.T) {
	t.Parallel()
	s := loadOK(t, "schema \"s\"\nabstract type A {\n\ta String primary\n}\nabstract type B {\n\tb String primary\n}\ntype K extends B, A {\n\tz String primary\n\ty String primary\n}\n")
	assert.Equal(t, []string{"z", "y", "b", "a"}, memberNames(schemaType(t, s, "K").PrimaryKeys()))
}

func TestType_TheExtendsClauseHoldsEachSpelling(t *testing.T) {
	t.Parallel()
	a := schemaType(t, loadOK(t, "schema \"m\"\ntype B { id String primary }\ntype C { id String primary }\ntype A extends B, C, B { }\n"), "A")
	clause := slices.Collect(a.ExtendsClause())
	assert.Equal(t, []string{"B", "C", "B"}, memberNames(slices.Values(clause)))
	assert.Equal(t, clause[:2], slices.Collect(a.Inherits()), "Inherits holds the first spelling of each name")
}

func TestType_ABareAndAQualifiedNameAreTwoSupertypes(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"/virtual/f.yammm": []byte(fSchema),
		"/virtual/e.yammm": []byte("schema \"e\"\nimport \"./f\" as a\ntype R { id String primary }\ntype X extends R, a.R, R { }\n"),
	}, "/virtual/e.yammm", schema.WithModuleRoot("/virtual"))
	require.NoError(t, err)
	x := schemaType(t, s, "X")
	var inherits []string
	for ref := range x.Inherits() {
		inherits = append(inherits, ref.String())
	}
	assert.Equal(t, []string{"R", "a.R"}, inherits)
	assert.Len(t, slices.Collect(x.SuperTypes()), 2)
}

const memberLookupSrc = `schema "m"

type Company {
    id String primary
}

part type Line {
    id String primary
}

abstract type Base {
    id String primary
    --> AUDITED_BY (one) Company
}

type Person extends Base {
    --> WORKS_AT (one) Company {
        title String
        startDate String
    }
    *-> LINES (many) Line
}
`

// RelationByField reads the field name that instance data carries a relation under, and Relation the DSL
// name.
func TestType_RelationByField(t *testing.T) {
	typ := schemaType(t, loadOK(t, memberLookupSrc), "Person")
	for _, field := range []string{"works_at", "lines", "audited_by"} {
		r, ok := typ.RelationByField(field)
		require.True(t, ok, "RelationByField(%q)", field)
		assert.Equal(t, field, r.FieldName())
	}
	_, ok := typ.RelationByField("WORKS_AT")
	assert.False(t, ok, "the field-name index is exact; the DSL spelling is Relation's")
	_, ok = typ.RelationByField("nope")
	assert.False(t, ok, "an unknown field resolved")
}

func TestTypeKind_ASupertypeIsAbstractOrOfTheSubtypesKind(t *testing.T) {
	t.Parallel()
	kinds := []schema.TypeKind{0, schema.TypeConcrete, schema.TypeAbstract, schema.TypePart, 9}
	allowed := map[[2]schema.TypeKind]bool{
		{schema.TypeConcrete, schema.TypeConcrete}: true,
		{schema.TypeConcrete, schema.TypeAbstract}: true,
		{schema.TypePart, schema.TypePart}:         true,
		{schema.TypePart, schema.TypeAbstract}:     true,
		{schema.TypeAbstract, schema.TypeAbstract}: true,
	}
	for _, sub := range kinds {
		for _, super := range kinds {
			assert.Equal(t, allowed[[2]schema.TypeKind{sub, super}], sub.CanExtend(super), "%v.CanExtend(%v)", sub, super)
		}
	}
}

func TestTypeKind_APartTypeHoldsNoAssociation(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		holder schema.TypeKind
		rel    schema.RelationKind
		want   bool
	}{
		{schema.TypePart, schema.RelationAssociation, false},
		{schema.TypePart, schema.RelationComposition, true},
		{schema.TypeConcrete, schema.RelationAssociation, true},
		{schema.TypeAbstract, schema.RelationAssociation, true},
		{schema.TypeKind(0), schema.RelationAssociation, false},
		{schema.TypeKind(9), schema.RelationComposition, false},
		{schema.TypePart, schema.RelationKind(0), false},
		{schema.TypeConcrete, schema.RelationKind(9), false},
	} {
		assert.Equal(t, row.want, row.holder.CanHold(row.rel), "%v.CanHold(%v)", row.holder, row.rel)
	}
}

func TestTypeKind_String(t *testing.T) {
	t.Parallel()
	for kind, want := range map[schema.TypeKind]string{
		schema.TypeConcrete: "concrete",
		schema.TypeAbstract: "abstract",
		schema.TypePart:     "part",
		0:                   "TypeKind(0)",
	} {
		assert.Equal(t, want, kind.String())
	}
}
