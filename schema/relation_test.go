package schema_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/schema"
)

func TestRelationKind_String(t *testing.T) {
	t.Parallel()
	for kind, want := range map[schema.RelationKind]string{
		0:                          "RelationKind(0)",
		schema.RelationAssociation: "association",
		schema.RelationComposition: "composition",
		99:                         "RelationKind(99)",
	} {
		assert.Equal(t, want, kind.String())
	}
}

func TestRelationKind_CanTarget(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		rel    schema.RelationKind
		target schema.TypeKind
		want   bool
	}{
		{schema.RelationAssociation, schema.TypeConcrete, true},
		{schema.RelationAssociation, schema.TypeAbstract, false},
		{schema.RelationAssociation, schema.TypePart, false},
		{schema.RelationComposition, schema.TypePart, true},
		{schema.RelationComposition, schema.TypeConcrete, false},
		{schema.RelationComposition, schema.TypeAbstract, false},
		{0, schema.TypeConcrete, false},
	} {
		assert.Equal(t, row.want, row.rel.CanTarget(row.target), "%v.CanTarget(%v)", row.rel, row.target)
	}
}

// A name that carries digits is where a field name split into words would differ from the lower-case name.
func TestRelation_AnswersWhatItsSourceStates(t *testing.T) {
	t.Parallel()
	s := loadModel(t)
	order := schemaType(t, s, "Order")
	for _, tt := range []struct {
		name, field    string
		kind           schema.RelationKind
		target, owner  string
		optional, many bool
		doc            string
		properties     []string
		text           string
	}{
		{"PLACED_BY", "placed_by", schema.RelationAssociation, "Person", "Order", false, false, "", []string{"since", "role"}, "--> PLACED_BY (one) Person {\n\t\tsince Date required\n\t\trole  String\n\t}"},
		{"HAS_2_PARTS", "has_2_parts", schema.RelationAssociation, "Part", "Order", false, true, "", nil, "--> HAS_2_PARTS (one:many) parts.Part"},
		{"OWNED_BY", "owned_by", schema.RelationAssociation, "Person", "Named", true, false, "Who answers for it.", nil, "--> OWNED_BY (_) Person"},
		{"LINE2", "line2", schema.RelationComposition, "Note", "Order", true, false, "", nil, "*-> LINE2       (_:one) Note"},
		{"NOTES", "notes", schema.RelationComposition, "Note", "Named", true, true, "", nil, "*-> NOTES    (many) Note"},
	} {
		r, ok := order.Relation(tt.name)
		require.True(t, ok, tt.name)
		target, ok := s.TypeByID(r.TargetID())
		require.True(t, ok, tt.name)
		assert.Equal(t, tt.name, r.Name())
		assert.Equal(t, tt.field, r.FieldName())
		assert.Equal(t, tt.kind, r.Kind(), tt.name)
		assert.Equal(t, tt.kind == schema.RelationAssociation, r.IsAssociation(), tt.name)
		assert.Equal(t, tt.kind == schema.RelationComposition, r.IsComposition(), tt.name)
		assert.Equal(t, tt.target, r.Target().Name(), tt.name)
		assert.Equal(t, tt.target, target.Name(), tt.name)
		assert.Equal(t, schemaType(t, s, tt.owner).ID(), r.OwnerID(), tt.name)
		assert.Equal(t, tt.optional, r.IsOptional(), tt.name)
		assert.Equal(t, tt.many, r.IsMany(), tt.name)
		assert.Equal(t, tt.doc, r.Documentation(), tt.name)
		assert.Equal(t, tt.properties, memberNames(r.Properties()), tt.name)
		assert.Equal(t, len(tt.properties) > 0, r.HasProperties(), tt.name)
		for p := range r.Properties() {
			got, ok := r.Property(p.Name())
			assert.True(t, ok && got == p, p.Name())
		}
		p, ok := r.Property("Since")
		assert.True(t, !ok && p.IsZero())
		assert.Equal(t, tt.text, modelText(t, s, r.Span()))
	}
}

func TestLoad_RelationNameIsUpperSnake(t *testing.T) {
	t.Parallel()
	wantCounts(t, issuesOf(t, targetB+"type C {\n\tid String primary\n\t--> worksAt (one) B\n}\n"), map[diagnostic.Code]int{schema.E_INVALID_NAME: 1})
}

// [TestProperty_Equal] holds the equality of an edge property.
func TestRelation_Equal(t *testing.T) {
	t.Parallel()
	const others = "type D {\n\tid String primary\n}\npart type K {\n\tid String primary\n}\n"
	collision := map[diagnostic.Code]int{schema.E_RELATION_COLLISION: 1}
	for _, tt := range []struct {
		a, b string
		want map[diagnostic.Code]int
	}{
		{"--> LINK (one) B", "--> LINK (one) B", nil},
		{"--> LINK (one) B", "/* Another doc. */\n\t--> LINK (one) B", nil},
		{"*-> LINK (many) K", "*-> LINK (many) K", nil},
		{"--> LINK (one) B", "--> Link (one) B", map[diagnostic.Code]int{schema.E_RELATION_COLLISION: 1, schema.E_INVALID_NAME: 1}},
		{"--> LINK (one) B", "--> LINK (one) D", collision},
		{"--> LINK (one) B", "--> LINK (_) B", collision},
		{"--> LINK (_) B", "--> LINK (many) B", collision},
		{"--> LINK (one) B", "*-> LINK (one) K", collision},
		{"--> LINK (one) B", "*-> LINK (one) B", map[diagnostic.Code]int{schema.E_RELATION_COLLISION: 1, schema.E_INVALID_COMPOSITION_TARGET: 1}},
		{link("w String"), "--> LINK (one) B", collision},
		{link("w String"), link("w String  v String"), collision},
		{link("w String  v Integer"), link("v Integer  w String"), nil},
	} {
		t.Run(tt.a+" and "+tt.b, func(t *testing.T) {
			t.Parallel()
			wantCounts(t, issuesOf(t, others+redeclares(tt.a, tt.b)), tt.want)
			wantCounts(t, issuesOf(t, others+redeclares(tt.b, tt.a)), tt.want)
		})
	}
}

// The two relations write one target, B, and each schema declares its own.
func TestRelation_EqualComparesTheResolvedTarget(t *testing.T) {
	t.Parallel()
	const child = "type C extends a.P {\n\tid String primary\n\t--> LINK (one) %s\n}\n"
	for target, want := range map[string]map[diagnostic.Code]int{
		"B":   {schema.E_RELATION_COLLISION: 1},
		"a.B": {},
	} {
		_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
				"main.yammm": []byte("schema \"main\"\nimport \"./a\" as a\n" + targetB + fmt.Sprintf(child, target)),
				"a.yammm":    []byte("schema \"a\"\n" + targetB + "abstract type P {\n\t--> LINK (one) B\n}\n"),
			}, "main.yammm", schema.WithModuleRoot(t.TempDir()), schema.WithWarnings(warn))
		})
		wantCounts(t, res, want)
	}
}

// Were the two unresolved definitions equal, C would meet no new pair and the second collision would be lost.
func TestRelation_TwoUnresolvedTargetsAreTwoDefinitions(t *testing.T) {
	t.Parallel()
	body := targetB +
		"abstract type M1 {\n\t--> LINK (one) Missing\n}\n" +
		"abstract type M2 {\n\t--> LINK (_) B\n}\n" +
		"abstract type S extends M1, M2 {\n}\n" +
		"abstract type M3 {\n\t--> LINK (one) Gone\n}\n" + extends("S, M3")
	wantCounts(t, issuesOf(t, body), map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 2, schema.E_RELATION_COLLISION: 2})
}

// The unresolved target already carries its own diagnostic.
func TestRelation_AnUnresolvedTargetIsNoCollision(t *testing.T) {
	t.Parallel()
	const missing, found = "--> LINK (one) Missing", "--> LINK (one) B"
	for _, tt := range []struct {
		parent, child string
		unknown       int
	}{{missing, found, 1}, {found, missing, 1}, {missing, missing, 2}} {
		wantCounts(t, issuesOf(t, redeclares(tt.parent, tt.child)), map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: tt.unknown})
	}
}
