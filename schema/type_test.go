package schema_test

import (
	"iter"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

const modelPath = "testdata/model/orders.yammm"

// loadModel loads the schema of testdata/model, whose Order holds each kind of member.
func loadModel(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.Load(t.Context(), modelPath)
	require.NoError(t, err)
	return s
}

// modelText returns the text of [modelPath] that span covers, and checks the span's source, line and column.
func modelText(t *testing.T, s schema.Schema, span location.Span) string {
	t.Helper()
	raw, err := os.ReadFile(modelPath)
	require.NoError(t, err)
	require.Less(t, span.Start.Offset, span.End.Offset)
	src := string(raw)
	assert.Equal(t, s.SourceID(), span.Source)
	for _, pos := range []location.Position{span.Start, span.End} {
		before := src[:pos.Offset]
		assert.Equal(t, strings.Count(before, "\n")+1, pos.Line)
		assert.Equal(t, len(before)-strings.LastIndex(before, "\n"), pos.Column)
	}
	return src[span.Start.Offset:span.End.Offset]
}

func memberNames[T interface{ Name() string }](members iter.Seq[T]) []string {
	var names []string
	for m := range members {
		names = append(names, m.Name())
	}
	return names
}

func TestType_AnswersWhatItsSourceStates(t *testing.T) {
	t.Parallel()
	s := loadModel(t)
	for name, want := range map[string]struct {
		doc            string
		abstract, part bool
	}{
		"Named":  {"", true, false},
		"Person": {"A person who orders.", false, false},
		"Note":   {"", false, true},
		"Order":  {"", false, false},
	} {
		ty := schemaType(t, s, name)
		assert.False(t, ty.IsZero())
		assert.Equal(t, name, ty.Name())
		assert.Equal(t, want.doc, ty.Documentation(), name)
		assert.Equal(t, want.abstract, ty.IsAbstract(), name)
		assert.Equal(t, want.part, ty.IsPart(), name)
		assert.Equal(t, "orders", ty.SchemaName())
		assert.Equal(t, s.SourceID(), ty.SourceID())
		assert.Equal(t, s.SourceID(), ty.ID().SchemaPath())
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
		"/virtual/f.yammm": []byte("schema \"f\"\ntype R { rid String primary }\n"),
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
