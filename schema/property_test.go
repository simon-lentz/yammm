package schema_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

func TestDeclaringScopeKind_String_Type(t *testing.T) {
	kind := schema.ScopeType

	assert.Equal(t, "type", kind.String())
}

func TestDeclaringScopeKind_String_Relation(t *testing.T) {
	kind := schema.ScopeRelation

	assert.Equal(t, "relation", kind.String())
}

func TestDeclaringScopeKind_String_OutOfRange(t *testing.T) {
	for kind, want := range map[schema.DeclaringScopeKind]string{
		0:  "DeclaringScopeKind(0)",
		99: "DeclaringScopeKind(99)",
	} {
		assert.Equal(t, want, kind.String())
	}
}

func TestTypeScope(t *testing.T) {
	id := schema.NewTypeID(yammmtest.Must(location.NewSourceID("test://people")), "Person")

	scope := schema.TestTypeScope(id)

	assert.Equal(t, schema.ScopeType, scope.Kind())
	assert.Equal(t, id, scope.TypeID())
}

func TestRelationScope(t *testing.T) {
	scope := schema.TestRelationScope("WORKS_AT")

	assert.Equal(t, schema.ScopeRelation, scope.Kind())
	assert.Equal(t, "WORKS_AT", scope.RelationName())
}

func TestDeclaringScope_Kind(t *testing.T) {
	typeScope := schema.TestTypeScope(schema.NewTypeID(location.SourceID{}, "Test"))
	relScope := schema.TestRelationScope("REL")

	assert.Equal(t, schema.ScopeType, typeScope.Kind())
	assert.Equal(t, schema.ScopeRelation, relScope.Kind())
}

func TestDeclaringScope_TypeID_ZeroForRelation(t *testing.T) {
	scope := schema.TestRelationScope("REL")

	assert.True(t, scope.TypeID().IsZero())
}

func TestDeclaringScope_RelationName(t *testing.T) {
	scope := schema.TestRelationScope("MANAGES")

	assert.Equal(t, "MANAGES", scope.RelationName())
}

func TestDeclaringScope_RelationName_EmptyForType(t *testing.T) {
	scope := schema.TestTypeScope(schema.NewTypeID(location.SourceID{}, "Test"))

	assert.Empty(t, scope.RelationName())
}

func TestDeclaringScope_String_TypeWritesItsIdentity(t *testing.T) {
	id := schema.NewTypeID(yammmtest.Must(location.NewSourceID("test://people")), "Person")
	scope := schema.TestTypeScope(id)

	assert.Equal(t, id.String(), scope.String())
}

func TestDeclaringScope_String_Relation(t *testing.T) {
	scope := schema.TestRelationScope("EMPLOYS")

	assert.Equal(t, "EMPLOYS", scope.String())
}

func TestDeclaringScope_String_Unknown(t *testing.T) {
	scope := schema.DeclaringScope{}

	assert.Equal(t, "unknown", scope.String())
}

func TestNewProperty(t *testing.T) {
	constraint := schema.TestNewStringConstraint()
	span := location.Span{
		Source: yammmtest.Must(location.NewSourceID("test://property")),
		Start:  location.Position{Line: 5, Column: 3, Offset: 50},
		End:    location.Position{Line: 5, Column: 20, Offset: 67},
	}
	doc := "The user's name"
	scope := schema.TestTypeScope(schema.NewTypeID(yammmtest.Must(location.NewSourceID("test://property")), "User"))

	p := schema.TestNewProperty("name", span, doc, constraint, schema.DataTypeRef{}, false, false, scope, nil)

	assert.False(t, p.IsZero())
	assert.Equal(t, "name", p.Name())
	assert.Equal(t, span, p.Span())
	assert.Equal(t, doc, p.Documentation())
	assert.Equal(t, constraint, p.Constraint())
	assert.False(t, p.IsOptional())
	assert.True(t, p.IsRequired())
	assert.False(t, p.IsPrimaryKey())
	assert.Equal(t, scope, p.DeclaringScope())
}

func TestProperty_Accessors(t *testing.T) {
	constraint := schema.TestNewIntegerConstraint()
	span := location.Span{
		Source: yammmtest.Must(location.NewSourceID("test://accessors")),
		Start:  location.Position{Line: 10, Column: 1, Offset: 100},
		End:    location.Position{Line: 10, Column: 15, Offset: 115},
	}
	scope := schema.TestRelationScope("OWNS")

	p := schema.TestNewProperty("quantity", span, "Item count", constraint, schema.DataTypeRef{}, true, true, scope, nil)

	assert.Equal(t, "quantity", p.Name())
	assert.Equal(t, span, p.Span())
	assert.Equal(t, "Item count", p.Documentation())
	assert.Equal(t, constraint, p.Constraint())
	assert.True(t, p.IsOptional())
	assert.False(t, p.IsRequired())
	assert.True(t, p.IsPrimaryKey())
	assert.Equal(t, scope, p.DeclaringScope())
}

func TestProperty_IsOptional(t *testing.T) {
	optionalProp := schema.TestNewProperty("opt", location.Span{}, "", nil, schema.DataTypeRef{}, true, false, schema.DeclaringScope{}, nil)
	requiredProp := schema.TestNewProperty("req", location.Span{}, "", nil, schema.DataTypeRef{}, false, false, schema.DeclaringScope{}, nil)

	assert.True(t, optionalProp.IsOptional())
	assert.False(t, requiredProp.IsOptional())
}

func TestProperty_IsRequired(t *testing.T) {
	optionalProp := schema.TestNewProperty("opt", location.Span{}, "", nil, schema.DataTypeRef{}, true, false, schema.DeclaringScope{}, nil)
	requiredProp := schema.TestNewProperty("req", location.Span{}, "", nil, schema.DataTypeRef{}, false, false, schema.DeclaringScope{}, nil)

	assert.False(t, optionalProp.IsRequired())
	assert.True(t, requiredProp.IsRequired())
}

func TestProperty_IsPrimaryKey(t *testing.T) {
	pkProp := schema.TestNewProperty("id", location.Span{}, "", nil, schema.DataTypeRef{}, false, true, schema.DeclaringScope{}, nil)
	normalProp := schema.TestNewProperty("name", location.Span{}, "", nil, schema.DataTypeRef{}, false, false, schema.DeclaringScope{}, nil)

	assert.True(t, pkProp.IsPrimaryKey())
	assert.False(t, normalProp.IsPrimaryKey())
}

func TestProperty_Equal_Identical(t *testing.T) {
	constraint := schema.TestNewStringConstraint()
	p1 := schema.TestNewProperty("name", location.Span{}, "", constraint, schema.DataTypeRef{}, false, false, schema.DeclaringScope{}, nil)
	p2 := schema.TestNewProperty("name", location.Span{}, "", constraint, schema.DataTypeRef{}, false, false, schema.DeclaringScope{}, nil)

	assert.True(t, schema.TestPropertyEqual(p1, p2))
	assert.True(t, schema.TestPropertyEqual(p2, p1))
}

func TestProperty_Equal_DifferentName(t *testing.T) {
	constraint := schema.TestNewStringConstraint()
	p1 := schema.TestNewProperty("name", location.Span{}, "", constraint, schema.DataTypeRef{}, false, false, schema.DeclaringScope{}, nil)
	p2 := schema.TestNewProperty("title", location.Span{}, "", constraint, schema.DataTypeRef{}, false, false, schema.DeclaringScope{}, nil)

	assert.False(t, schema.TestPropertyEqual(p1, p2))
}

func TestProperty_Equal_DifferentOptional(t *testing.T) {
	constraint := schema.TestNewStringConstraint()
	p1 := schema.TestNewProperty("name", location.Span{}, "", constraint, schema.DataTypeRef{}, true, false, schema.DeclaringScope{}, nil)
	p2 := schema.TestNewProperty("name", location.Span{}, "", constraint, schema.DataTypeRef{}, false, false, schema.DeclaringScope{}, nil)

	assert.False(t, schema.TestPropertyEqual(p1, p2))
}

func TestProperty_Equal_DifferentPrimaryKey(t *testing.T) {
	constraint := schema.TestNewStringConstraint()
	p1 := schema.TestNewProperty("id", location.Span{}, "", constraint, schema.DataTypeRef{}, false, true, schema.DeclaringScope{}, nil)
	p2 := schema.TestNewProperty("id", location.Span{}, "", constraint, schema.DataTypeRef{}, false, false, schema.DeclaringScope{}, nil)

	assert.False(t, schema.TestPropertyEqual(p1, p2))
}

func TestProperty_Equal_DifferentConstraint(t *testing.T) {
	p1 := schema.TestNewProperty("value", location.Span{}, "", schema.TestNewStringConstraint(), schema.DataTypeRef{}, false, false, schema.DeclaringScope{}, nil)
	p2 := schema.TestNewProperty("value", location.Span{}, "", schema.TestNewIntegerConstraint(), schema.DataTypeRef{}, false, false, schema.DeclaringScope{}, nil)

	assert.False(t, schema.TestPropertyEqual(p1, p2))
}

func TestProperty_Equal_NilConstraints(t *testing.T) {
	p1 := schema.TestNewProperty("value", location.Span{}, "", nil, schema.DataTypeRef{}, false, false, schema.DeclaringScope{}, nil)
	p2 := schema.TestNewProperty("value", location.Span{}, "", nil, schema.DataTypeRef{}, false, false, schema.DeclaringScope{}, nil)

	assert.True(t, schema.TestPropertyEqual(p1, p2))
}

func TestProperty_Equal_OneNilConstraint(t *testing.T) {
	p1 := schema.TestNewProperty("value", location.Span{}, "", nil, schema.DataTypeRef{}, false, false, schema.DeclaringScope{}, nil)
	p2 := schema.TestNewProperty("value", location.Span{}, "", schema.TestNewStringConstraint(), schema.DataTypeRef{}, false, false, schema.DeclaringScope{}, nil)

	assert.False(t, schema.TestPropertyEqual(p1, p2))
}

func TestProperty_Equal_NilProperty(t *testing.T) {
	p1 := schema.TestNewProperty("name", location.Span{}, "", nil, schema.DataTypeRef{}, false, false, schema.DeclaringScope{}, nil)
	var p2 schema.Property

	assert.False(t, schema.TestPropertyEqual(p1, p2))
	assert.False(t, schema.TestPropertyEqual(p2, p1))
}

func TestProperty_Equal_BothNil(t *testing.T) {
	var p1 schema.Property
	var p2 schema.Property

	assert.True(t, schema.TestPropertyEqual(p1, p2))
}

func TestProperty_Equal_IgnoresSpanAndDoc(t *testing.T) {
	constraint := schema.TestNewStringConstraint()
	span1 := location.Span{Start: location.Position{Line: 1}}
	span2 := location.Span{Start: location.Position{Line: 99}}

	p1 := schema.TestNewProperty("name", span1, "Doc 1", constraint, schema.DataTypeRef{}, false, false, schema.DeclaringScope{}, nil)
	p2 := schema.TestNewProperty("name", span2, "Doc 2", constraint, schema.DataTypeRef{}, false, false, schema.DeclaringScope{}, nil)

	// Equal ignores span and doc, which are specific to the declaration site.
	assert.True(t, schema.TestPropertyEqual(p1, p2))
}

func narrowProp(name string, constraint schema.Constraint, optional, pk bool) schema.Property {
	return schema.TestNewProperty(name, location.Span{}, "", constraint, schema.DataTypeRef{}, optional, pk, schema.DeclaringScope{}, nil)
}

func TestProperty_CanNarrowFrom(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		child  schema.Property
		parent schema.Property
		want   bool
	}{
		{
			name:   "identical properties same constraint same modifier",
			child:  narrowProp("age", schema.TestIntegerBetween(0, 150), false, false),
			parent: narrowProp("age", schema.TestIntegerBetween(0, 150), false, false),
			want:   true,
		},
		{
			name:   "narrow bounds parent Integer[0,150] child Integer[18,150]",
			child:  narrowProp("age", schema.TestIntegerBetween(18, 150), false, false),
			parent: narrowProp("age", schema.TestIntegerBetween(0, 150), false, false),
			want:   true,
		},
		{
			name:   "optional to required valid narrowing",
			child:  narrowProp("name", schema.TestNewStringConstraint(), false, false),
			parent: narrowProp("name", schema.TestNewStringConstraint(), true, false),
			want:   true,
		},
		{
			name:   "required to optional rejected",
			child:  narrowProp("name", schema.TestNewStringConstraint(), true, false),
			parent: narrowProp("name", schema.TestNewStringConstraint(), false, false),
			want:   false,
		},
		{
			name:   "narrow bounds AND promote required both at once",
			child:  narrowProp("age", schema.TestIntegerBetween(18, 150), false, false),
			parent: narrowProp("age", schema.TestIntegerBetween(0, 150), true, false),
			want:   true,
		},
		{
			name:   "widen bounds rejected",
			child:  narrowProp("age", schema.TestIntegerBetween(0, 200), false, false),
			parent: narrowProp("age", schema.TestIntegerBetween(0, 150), false, false),
			want:   false,
		},
		{
			name:   "PK change rejected child adds PK",
			child:  narrowProp("id", schema.TestNewStringConstraint(), false, true),
			parent: narrowProp("id", schema.TestNewStringConstraint(), false, false),
			want:   false,
		},
		{
			name:   "PK change rejected child removes PK",
			child:  narrowProp("id", schema.TestNewStringConstraint(), false, false),
			parent: narrowProp("id", schema.TestNewStringConstraint(), false, true),
			want:   false,
		},
		{
			name:   "different name rejected",
			child:  narrowProp("first_name", schema.TestNewStringConstraint(), false, false),
			parent: narrowProp("last_name", schema.TestNewStringConstraint(), false, false),
			want:   false,
		},
		{
			name:   "nil constraints both ok",
			child:  narrowProp("data", nil, false, false),
			parent: narrowProp("data", nil, false, false),
			want:   true,
		},
		{
			name:   "nil parent constraint non-nil child rejected",
			child:  narrowProp("data", schema.TestNewStringConstraint(), false, false),
			parent: narrowProp("data", nil, false, false),
			want:   false,
		},
		{
			name:   "non-nil parent constraint nil child rejected",
			child:  narrowProp("data", nil, false, false),
			parent: narrowProp("data", schema.TestNewStringConstraint(), false, false),
			want:   false,
		},
		{
			name:   "nil properties both",
			child:  schema.Property{},
			parent: schema.Property{},
			want:   true,
		},
		{
			name:   "nil child non-nil parent",
			child:  schema.Property{},
			parent: narrowProp("x", schema.TestNewStringConstraint(), false, false),
			want:   false,
		},
		{
			name:   "non-nil child nil parent",
			child:  narrowProp("x", schema.TestNewStringConstraint(), false, false),
			parent: schema.Property{},
			want:   false,
		},
		{
			name:   "narrow string bounds",
			child:  narrowProp("code", schema.TestStringLenBetween(2, 5), false, false),
			parent: narrowProp("code", schema.TestStringLenBetween(1, 10), false, false),
			want:   true,
		},
		{
			name:   "widen string min rejected",
			child:  narrowProp("code", schema.TestStringLenBetween(0, 10), false, false),
			parent: narrowProp("code", schema.TestStringLenBetween(1, 10), false, false),
			want:   false,
		},
		{
			name:   "narrow float bounds",
			child:  narrowProp("score", schema.TestFloatBetween(0.1, 0.9), false, false),
			parent: narrowProp("score", schema.TestFloatBetween(0.0, 1.0), false, false),
			want:   true,
		},
		{
			name:   "narrow enum subset",
			child:  narrowProp("status", schema.TestParsedEnumConstraint([]string{"active"}), false, false),
			parent: narrowProp("status", schema.TestParsedEnumConstraint([]string{"active", "inactive"}), false, false),
			want:   true,
		},
		{
			name:   "widen enum superset rejected",
			child:  narrowProp("status", schema.TestParsedEnumConstraint([]string{"active", "inactive", "pending"}), false, false),
			parent: narrowProp("status", schema.TestParsedEnumConstraint([]string{"active", "inactive"}), false, false),
			want:   false,
		},
		{
			name:   "different constraint kinds rejected",
			child:  narrowProp("val", schema.TestNewIntegerConstraint(), false, false),
			parent: narrowProp("val", schema.TestNewStringConstraint(), false, false),
			want:   false,
		},
		{
			name:   "boolean same ok",
			child:  narrowProp("flag", schema.TestNewBooleanConstraint(), false, false),
			parent: narrowProp("flag", schema.TestNewBooleanConstraint(), false, false),
			want:   true,
		},
		{
			name:   "optional to optional same constraint ok",
			child:  narrowProp("x", schema.TestNewStringConstraint(), true, false),
			parent: narrowProp("x", schema.TestNewStringConstraint(), true, false),
			want:   true,
		},
		{
			name:   "required to required same constraint ok",
			child:  narrowProp("x", schema.TestNewStringConstraint(), false, false),
			parent: narrowProp("x", schema.TestNewStringConstraint(), false, false),
			want:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := schema.TestPropertyCanNarrowFrom(tt.child, tt.parent)
			assert.Equal(t, tt.want, got)
		})
	}
}
