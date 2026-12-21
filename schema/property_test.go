package schema_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/schema"
)

func mustEdgeProperty(t *testing.T, s schema.Schema, typeName, relation, property string) schema.Property {
	t.Helper()
	r, ok := schemaType(t, s, typeName).Relation(relation)
	require.True(t, ok, relation)
	p, ok := r.Property(property)
	require.True(t, ok, property)
	return p
}

func TestDeclaringScopeKind_String(t *testing.T) {
	t.Parallel()
	for kind, want := range map[schema.DeclaringScopeKind]string{
		0:                    "DeclaringScopeKind(0)",
		schema.ScopeType:     "type",
		schema.ScopeRelation: "relation",
		99:                   "DeclaringScopeKind(99)",
	} {
		assert.Equal(t, want, kind.String())
	}
}

func TestDeclaringScope_NamesTheDeclaringTypeOrRelation(t *testing.T) {
	t.Parallel()
	s := loadModel(t)
	order := schemaType(t, s, "Order")
	for name, declarer := range map[string]string{"number": "Order", "name": "Named"} {
		scope := typeProperty(t, order, name).DeclaringScope()
		id := schemaType(t, s, declarer).ID()
		assert.Equal(t, schema.ScopeType, scope.Kind())
		assert.Equal(t, id, scope.TypeID())
		assert.Equal(t, id.String(), scope.String())
		assert.Empty(t, scope.RelationName())
	}
	scope := mustEdgeProperty(t, s, "Order", "PLACED_BY", "since").DeclaringScope()
	assert.Equal(t, schema.ScopeRelation, scope.Kind())
	assert.Equal(t, "PLACED_BY", scope.RelationName())
	assert.Equal(t, "PLACED_BY", scope.String())
	assert.True(t, scope.TypeID().IsZero())
	assert.Equal(t, "unknown", schema.DeclaringScope{}.String())
}

func TestProperty_AnswersWhatItsSourceStates(t *testing.T) {
	t.Parallel()
	s := loadModel(t)
	order := schemaType(t, s, "Order")
	for _, tt := range []struct {
		p             schema.Property
		name, doc     string
		constraint    string
		required, key bool
		text          string
	}{
		{typeProperty(t, order, "number"), "number", "", "Code", true, true, "number Code primary"},
		{typeProperty(t, order, "total"), "total", "", "Float", false, false, "total  Float"},
		{typeProperty(t, order, "name"), "name", "The name people read.", "String", true, false, "name String required"},
		{mustEdgeProperty(t, s, "Order", "PLACED_BY", "since"), "since", "", "Date", true, false, "since Date required"},
		{mustEdgeProperty(t, s, "Order", "PLACED_BY", "role"), "role", "", "String", false, false, "role  String"},
	} {
		assert.False(t, tt.p.IsZero())
		assert.Equal(t, tt.name, tt.p.Name())
		assert.Equal(t, tt.doc, tt.p.Documentation(), tt.name)
		assert.Equal(t, tt.constraint, tt.p.Constraint().String(), tt.name)
		assert.Equal(t, tt.required, tt.p.IsRequired(), tt.name)
		assert.Equal(t, !tt.required, tt.p.IsOptional(), tt.name)
		assert.Equal(t, tt.key, tt.p.IsPrimaryKey(), tt.name)
		assert.Equal(t, tt.text, modelText(t, s, tt.p.Span()))
	}
}

// [TestConstraint_Narrows] holds the narrowing of each kind of constraint.
func TestProperty_Narrows(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		parent, child string
		narrows       bool
	}{
		{"x Integer[0, 150]", "x Integer[0, 150]", true},
		{"x Integer[0, 150]", "x Integer[18, 150]", true},
		{"x Integer[0, 150] required", "x Integer[18, 150] required", true},
		{"x Integer[0, 150]", "x Integer[18, 150] required", true},
		{"x String", "x String required", true},
		{"x String required", "x String", false},
		{"x Integer[0, 150] required", "x Integer[18, 150]", false},
		{"x Integer[0, 150] required", "x Integer[0, 200] required", false},
		{"x String primary", "x String primary", true},
		{"x String[1, 9] primary", "x String[2, 9] primary", true},
		{"x String required", "x String primary", false},
		{"x String primary", "x String required", false},
	} {
		t.Run(tt.parent+" to "+tt.child, func(t *testing.T) {
			t.Parallel()
			want := map[diagnostic.Code]int{}
			if !tt.narrows {
				want[schema.E_PROPERTY_CONFLICT] = 1
			}
			wantCounts(t, issuesOf(t, redeclares(tt.parent, tt.child)), want)
		})
	}
}

// An edge property does not narrow, so a relation declared again in a subtype collides unless the two are
// equal. [TestConstraint_Equal] holds the equality of each kind of constraint.
func TestProperty_Equal(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		a, b  string
		equal bool
	}{
		{"w String", "w String", true},
		{"w String", "/* Another doc. */\n\tw String", true},
		{"w String required", "w String required", true},
		{"w String", "w String required", false},
		{"w String", "v String", false},
		{"w String", "w Integer", false},
	} {
		t.Run(tt.a+" and "+tt.b, func(t *testing.T) {
			t.Parallel()
			want := map[diagnostic.Code]int{}
			if !tt.equal {
				want[schema.E_RELATION_COLLISION] = 1
			}
			wantCounts(t, issuesOf(t, redeclares(link(tt.a), link(tt.b))), want)
			wantCounts(t, issuesOf(t, redeclares(link(tt.b), link(tt.a))), want)
		})
	}
}

// The LSP navigates from the span, so a span of the name alone would move go-to-definition off the qualifier.
func TestProperty_DataTypeRefSpanCoversTheQualifier(t *testing.T) {
	t.Parallel()

	for _, ref := range []string{"Email", "types.Email"} {
		src := "schema \"main\"\nimport \"types.yammm\" as types\ntype Email = String[3, 200]\n" +
			"type Person {\n\tid String primary\n\taddress " + ref + "\n}\n"
		s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
			"main.yammm":  []byte(src),
			"types.yammm": []byte("schema \"types\"\ntype Email = String[3, 200]\n"),
		}, "main.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
		require.NoError(t, err)

		got := typeProperty(t, schemaType(t, s, "Person"), "address").DataTypeRef()
		require.False(t, got.IsZero(), "%s: no DataTypeRef", ref)
		assert.Equal(t, ref, src[got.Span().Start.Offset:got.Span().End.Offset])
	}
}
