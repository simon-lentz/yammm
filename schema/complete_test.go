package schema_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/yammmtest/sourcetest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

func sourceID(t *testing.T, name string) location.SourceID {
	t.Helper()
	return sourcetest.ID("test://" + name)
}

// buildAndComplete completes a model that needs no loaded schemas or resolved imports.
func buildAndComplete(t *testing.T, model *schema.TestModel) (schema.Schema, diag.Result) {
	t.Helper()
	collector := diag.NewCollector(0)
	srcID := sourcetest.ID("test://" + strings.ReplaceAll(t.Name(), "/", "_") + ".yammm")
	s := schema.TestCompleteModel(model, srcID, collector, nil, schema.TestResolvedImportMap{})
	return s, collector.Result()
}

func projectSchema(s schema.Schema) map[string]any {
	project := func(props []schema.Property) []map[string]any {
		out := make([]map[string]any, 0, len(props))
		for _, p := range props {
			constraint := "(none)"
			if c := p.Constraint(); c != nil {
				constraint = c.String()
			}
			out = append(out, map[string]any{
				"Name":       p.Name(),
				"Constraint": constraint,
				"Optional":   p.IsOptional(),
				"PrimaryKey": p.IsPrimaryKey(),
			})
		}
		return out
	}
	relations := func(rels []schema.Relation) []map[string]any {
		out := make([]map[string]any, 0, len(rels))
		for _, r := range rels {
			out = append(out, map[string]any{
				"Name":      r.Name(),
				"FieldName": r.FieldName(),
				"Target":    r.Target().Name(),
				"Optional":  r.IsOptional(),
				"Many":      r.IsMany(),
				"EdgeProps": project(slices.Collect(r.Properties())),
			})
		}
		return out
	}

	types := make([]map[string]any, 0)
	for typ := range s.Types() {
		var supers []string
		for ref := range typ.SuperTypes() {
			supers = append(supers, ref.Name())
		}
		// Every sibling field projects the merged view, and own-only invariants would hide inheritance from
		// the goldens.
		var invariants []string
		for inv := range typ.AllInvariants() {
			invariants = append(invariants, inv.Name())
		}
		types = append(types, map[string]any{
			"Name":          typ.Name(),
			"Abstract":      typ.IsAbstract(),
			"Part":          typ.IsPart(),
			"SuperTypes":    supers,
			"AllProperties": project(slices.Collect(typ.AllProperties())),
			"Associations":  relations(slices.Collect(typ.AllAssociations())),
			"Compositions":  relations(slices.Collect(typ.AllCompositions())),
			"Invariants":    invariants,
		})
	}

	dataTypes := make([]map[string]any, 0)
	for dt := range s.DataTypes() {
		constraint := "(none)"
		if c := dt.Constraint(); c != nil {
			constraint = c.String()
		}
		dataTypes = append(dataTypes, map[string]any{"Name": dt.Name(), "Constraint": constraint})
	}

	imports := make([]map[string]any, 0)
	for imp := range s.Imports() {
		imports = append(imports, map[string]any{"Path": imp.Path(), "Alias": imp.Alias()})
	}

	return map[string]any{
		"Name":      s.Name(),
		"Types":     types,
		"DataTypes": dataTypes,
		"Imports":   imports,
	}
}

func completeGolden(t *testing.T, model *schema.TestModel) {
	t.Helper()
	s, result := buildAndComplete(t, model)
	require.False(t, s.IsZero())
	require.NoError(t, diagtest.Err(result), "unexpected errors: %v", result)
	name := strings.ToLower(strings.TrimPrefix(t.Name(), "Test"))
	yammmtest.GoldenJSON(t, name, projectSchema(s))
}

func TestComplete_EmptySchema(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
	}

	completeGolden(t, model)
}

func TestComplete_SingleType(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name: "Person",
				Properties: []*schema.TestPropertyDecl{
					{
						Name:         "name",
						Constraint:   schema.TestNewStringConstraint(),
						IsPrimaryKey: true,
					},
				},
			},
		},
	}

	completeGolden(t, model)
}

func TestComplete_SimpleInheritance(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name: "Base",
				Properties: []*schema.TestPropertyDecl{
					{
						Name:         "id",
						Constraint:   schema.TestNewStringConstraint(),
						IsPrimaryKey: true,
					},
				},
			},
			{
				Name: "Derived",
				Inherits: []*schema.TestASTTypeRef{
					{Name: "Base"},
				},
				Properties: []*schema.TestPropertyDecl{
					{
						Name:       "name",
						Constraint: schema.TestNewStringConstraint(),
					},
				},
			},
		},
	}

	completeGolden(t, model)
}

func TestComplete_Errors(t *testing.T) {
	tests := []struct {
		name         string
		model        *schema.TestModel
		wantCode     diag.Code
		wantMsgParts []string
	}{
		{
			name: "duplicate type",
			model: &schema.TestModel{
				Name: "test",
				Types: []*schema.TestTypeDecl{
					{Name: "Person"},
					{Name: "Person"},
				},
			},
		},
		{
			name: "inheritance cycle",
			model: &schema.TestModel{
				Name: "test",
				Types: []*schema.TestTypeDecl{
					{
						Name: "A",
						Inherits: []*schema.TestASTTypeRef{
							{Name: "B"},
						},
					},
					{
						Name: "B",
						Inherits: []*schema.TestASTTypeRef{
							{Name: "A"},
						},
					},
				},
			},
		},
		{
			name: "case collision",
			model: &schema.TestModel{
				Name: "test",
				Types: []*schema.TestTypeDecl{
					{
						Name: "Base",
						Properties: []*schema.TestPropertyDecl{
							{
								Name:       "name",
								Constraint: schema.TestNewStringConstraint(),
							},
						},
					},
					{
						Name: "Derived",
						Inherits: []*schema.TestASTTypeRef{
							{Name: "Base"},
						},
						Properties: []*schema.TestPropertyDecl{
							{
								Name:       "Name",
								Constraint: schema.TestNewStringConstraint(),
							},
						},
					},
				},
			},
			wantCode: diag.E_CASE_COLLISION,
		},
		{
			name: "composition target must be part",
			model: &schema.TestModel{
				Name: "test",
				Types: []*schema.TestTypeDecl{
					{
						Name: "Regular",
					},
					{
						Name: "Container",
						Relations: []*schema.TestRelationDecl{
							{
								Kind:   schema.RelationComposition,
								Name:   "ITEM",
								Target: &schema.TestASTTypeRef{Name: "Regular"},
							},
						},
					},
				},
			},
		},
		{
			name: "composition target cannot be abstract",
			model: &schema.TestModel{
				Name: "test",
				Types: []*schema.TestTypeDecl{
					{
						Name:       "AbstractPart",
						IsPart:     true,
						IsAbstract: true,
					},
					{
						Name: "Container",
						Relations: []*schema.TestRelationDecl{
							{
								Kind:   schema.RelationComposition,
								Name:   "ITEM",
								Target: &schema.TestASTTypeRef{Name: "AbstractPart"},
							},
						},
					},
				},
			},
		},
		{
			name: "datatype duplicate",
			model: &schema.TestModel{
				Name: "test",
				DataTypes: []*schema.TestDataTypeDecl{
					{Name: "Email", Constraint: schema.TestNewStringConstraint()},
					{Name: "Email", Constraint: schema.TestNewStringConstraint()},
				},
			},
		},
		{
			name: "inherited association and composition under one name",
			model: &schema.TestModel{
				Name: "test",
				Types: []*schema.TestTypeDecl{
					{Name: "RegularType"},
					{Name: "PartType", IsPart: true},
					{
						Name:       "HasAssoc",
						IsAbstract: true,
						Relations: []*schema.TestRelationDecl{
							{
								Kind:   schema.RelationAssociation,
								Name:   "ITEMS",
								Target: &schema.TestASTTypeRef{Name: "RegularType"},
							},
						},
					},
					{
						Name:       "HasComp",
						IsAbstract: true,
						Relations: []*schema.TestRelationDecl{
							{
								Kind:   schema.RelationComposition,
								Name:   "ITEMS",
								Target: &schema.TestASTTypeRef{Name: "PartType"},
							},
						},
					},
					{
						Name:     "Container",
						Inherits: []*schema.TestASTTypeRef{{Name: "HasAssoc"}, {Name: "HasComp"}},
					},
				},
			},
			wantCode: diag.E_RELATION_COLLISION,
		},
		{
			name: "property relation collision association",
			model: &schema.TestModel{
				Name: "test",
				Types: []*schema.TestTypeDecl{
					{Name: "Target"},
					{
						Name: "Person",
						Properties: []*schema.TestPropertyDecl{
							{Name: "friend", Constraint: schema.TestNewStringConstraint()},
						},
						Relations: []*schema.TestRelationDecl{
							{
								Kind:   schema.RelationAssociation,
								Name:   "Friend",
								Target: &schema.TestASTTypeRef{Name: "Target"},
							},
						},
					},
				},
			},
			wantCode: diag.E_PROPERTY_RELATION_COLLISION,
		},
		{
			name: "property relation collision composition",
			model: &schema.TestModel{
				Name: "test",
				Types: []*schema.TestTypeDecl{
					{Name: "PartType", IsPart: true},
					{
						Name: "Container",
						Properties: []*schema.TestPropertyDecl{
							{Name: "items", Constraint: schema.TestNewStringConstraint()},
						},
						Relations: []*schema.TestRelationDecl{
							{
								Kind:   schema.RelationComposition,
								Name:   "Items",
								Target: &schema.TestASTTypeRef{Name: "PartType"},
							},
						},
					},
				},
			},
			wantCode: diag.E_PROPERTY_RELATION_COLLISION,
		},
		{
			name: "association target unknown type",
			model: &schema.TestModel{
				Name: "test",
				Types: []*schema.TestTypeDecl{
					{
						Name: "Person",
						Relations: []*schema.TestRelationDecl{
							{
								Kind:   schema.RelationAssociation,
								Name:   "friend",
								Target: &schema.TestASTTypeRef{Name: "NonExistent"},
							},
						},
					},
				},
			},
			wantCode: diag.E_UNKNOWN_TYPE,
		},
		{
			name: "relation inheritance conflicting optional",
			model: &schema.TestModel{
				Name: "test",
				Types: []*schema.TestTypeDecl{
					{Name: "Target"},
					{
						Name: "BaseA",
						Relations: []*schema.TestRelationDecl{
							{
								Kind:     schema.RelationAssociation,
								Name:     "ref",
								Target:   &schema.TestASTTypeRef{Name: "Target"},
								Optional: false,
							},
						},
					},
					{
						Name: "BaseB",
						Relations: []*schema.TestRelationDecl{
							{
								Kind:     schema.RelationAssociation,
								Name:     "ref",
								Target:   &schema.TestASTTypeRef{Name: "Target"},
								Optional: true,
							},
						},
					},
					{
						Name: "Derived",
						Inherits: []*schema.TestASTTypeRef{
							{Name: "BaseA"},
							{Name: "BaseB"},
						},
					},
				},
			},
			wantCode: diag.E_RELATION_COLLISION,
		},
		{
			name: "import duplicate alias",
			model: &schema.TestModel{
				Name: "test",
				Imports: []*schema.TestImportDecl{
					{Path: "first", Alias: "other"},
					{Path: "second", Alias: "other"},
				},
			},
		},
		{
			name: "import collides with local type",
			model: &schema.TestModel{
				Name: "test",
				Imports: []*schema.TestImportDecl{
					{Path: "other", Alias: "Person"},
				},
				Types: []*schema.TestTypeDecl{
					{Name: "Person"},
				},
			},
		},
		{
			name: "unknown type in extends",
			model: &schema.TestModel{
				Name: "test",
				Types: []*schema.TestTypeDecl{
					{
						Name: "Derived",
						Inherits: []*schema.TestASTTypeRef{
							{Name: "NonExistent"},
						},
					},
				},
			},
		},
		{
			name: "part type cannot declare association",
			model: &schema.TestModel{
				Name: "test",
				Types: []*schema.TestTypeDecl{
					{Name: "Target"},
					{
						Name:   "PartType",
						IsPart: true,
						Relations: []*schema.TestRelationDecl{
							{
								Kind:   schema.RelationAssociation,
								Name:   "ref",
								Target: &schema.TestASTTypeRef{Name: "Target"},
							},
						},
					},
				},
			},
			wantCode:     diag.E_INVALID_ASSOCIATION_TARGET,
			wantMsgParts: []string{"part type", "cannot declare association"},
		},
		{
			name: "association cannot target part type",
			model: &schema.TestModel{
				Name: "test",
				Types: []*schema.TestTypeDecl{
					{
						Name:   "PartType",
						IsPart: true,
					},
					{
						Name: "Container",
						Relations: []*schema.TestRelationDecl{
							{
								Kind:   schema.RelationAssociation,
								Name:   "ref",
								Target: &schema.TestASTTypeRef{Name: "PartType"},
							},
						},
					},
				},
			},
			wantCode:     diag.E_INVALID_ASSOCIATION_TARGET,
			wantMsgParts: []string{"cannot target part type"},
		},
		{
			name: "association cannot target abstract type",
			model: &schema.TestModel{
				Name: "test",
				Types: []*schema.TestTypeDecl{
					{
						Name:       "Base",
						IsAbstract: true,
						Properties: []*schema.TestPropertyDecl{
							{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
						},
					},
					{
						Name: "Container",
						Properties: []*schema.TestPropertyDecl{
							{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
						},
						Relations: []*schema.TestRelationDecl{
							{
								Kind:   schema.RelationAssociation,
								Name:   "ref",
								Target: &schema.TestASTTypeRef{Name: "Base"},
							},
						},
					},
				},
			},
			wantCode:     diag.E_INVALID_ASSOCIATION_TARGET,
			wantMsgParts: []string{"cannot target abstract type"},
		},
		{
			name: "narrowing widening rejected",
			model: &schema.TestModel{
				Name: "test",
				Types: []*schema.TestTypeDecl{
					{
						Name:       "Entity",
						IsAbstract: true,
						Properties: []*schema.TestPropertyDecl{
							{
								Name:         "id",
								Constraint:   schema.TestNewStringConstraint(),
								IsPrimaryKey: true,
							},
							{
								Name:       "age",
								Constraint: schema.TestIntegerBetween(0, 150),
								Optional:   true,
							},
						},
					},
					{
						Name: "BadChild",
						Inherits: []*schema.TestASTTypeRef{
							{Name: "Entity"},
						},
						Properties: []*schema.TestPropertyDecl{
							{
								Name:       "age",
								Constraint: schema.TestIntegerBetween(0, 200),
								Optional:   true,
							},
						},
					},
				},
			},
			wantCode: diag.E_PROPERTY_CONFLICT,
		},
		{
			name: "narrowing required to optional rejected",
			model: &schema.TestModel{
				Name: "test",
				Types: []*schema.TestTypeDecl{
					{
						Name:       "Base",
						IsAbstract: true,
						Properties: []*schema.TestPropertyDecl{
							{
								Name:         "id",
								Constraint:   schema.TestNewStringConstraint(),
								IsPrimaryKey: true,
							},
							{
								Name:       "field",
								Constraint: schema.TestNewStringConstraint(),
								Optional:   false,
							},
						},
					},
					{
						Name: "Child",
						Inherits: []*schema.TestASTTypeRef{
							{Name: "Base"},
						},
						Properties: []*schema.TestPropertyDecl{
							{
								Name:       "field",
								Constraint: schema.TestNewStringConstraint(),
								Optional:   true,
							},
						},
					},
				},
			},
			wantCode: diag.E_PROPERTY_CONFLICT,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, result := buildAndComplete(t, tt.model)
			assert.True(t, s.IsZero(), "completion must fail")
			require.Error(t, diagtest.Err(result), "completion must produce error diagnostics")
			if tt.wantCode != (diag.Code{}) {
				assert.True(t, result.HasCode(tt.wantCode), "expected %v in: %s", tt.wantCode, result.String())
			}
			if len(tt.wantMsgParts) > 0 {
				issues := slices.Collect(result.Issues())
				require.NotEmpty(t, issues)
				for _, part := range tt.wantMsgParts {
					assert.Contains(t, issues[0].Message(), part)
				}
			}
		})
	}
}

func TestComplete_NilModel(t *testing.T) {
	collector := diag.NewCollector(0)
	srcID := sourceID(t, "nil.yammm")

	s := schema.TestCompleteModel(nil, srcID, collector, nil, nil)

	assert.True(t, s.IsZero())
	assert.True(t, collector.HasErrors())
}

func TestComplete_DiamondInheritance(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name: "A",
				Properties: []*schema.TestPropertyDecl{
					{
						Name:         "id",
						Constraint:   schema.TestNewStringConstraint(),
						IsPrimaryKey: true,
					},
				},
			},
			{
				Name: "B",
				Inherits: []*schema.TestASTTypeRef{
					{Name: "A"},
				},
			},
			{
				Name: "C",
				Inherits: []*schema.TestASTTypeRef{
					{Name: "A"},
				},
			},
			{
				Name: "D",
				Inherits: []*schema.TestASTTypeRef{
					{Name: "B"},
					{Name: "C"},
				},
			},
		},
	}

	completeGolden(t, model)
}

func TestComplete_ForwardReferenceInheritance(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name: "Derived",
				Inherits: []*schema.TestASTTypeRef{
					{Name: "Base"},
				},
				Properties: []*schema.TestPropertyDecl{
					{
						Name:       "name",
						Constraint: schema.TestNewStringConstraint(),
					},
				},
			},
			{
				Name: "Base",
				Properties: []*schema.TestPropertyDecl{
					{
						Name:         "id",
						Constraint:   schema.TestNewStringConstraint(),
						IsPrimaryKey: true,
					},
				},
			},
		},
	}

	completeGolden(t, model)
}

func TestComplete_DeepChainForwardReference(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name: "D",
				Inherits: []*schema.TestASTTypeRef{
					{Name: "C"},
				},
				Properties: []*schema.TestPropertyDecl{
					{
						Name:       "d_prop",
						Constraint: schema.TestNewStringConstraint(),
					},
				},
			},
			{
				Name: "C",
				Inherits: []*schema.TestASTTypeRef{
					{Name: "B"},
				},
				Properties: []*schema.TestPropertyDecl{
					{
						Name:       "c_prop",
						Constraint: schema.TestNewStringConstraint(),
					},
				},
			},
			{
				Name: "B",
				Inherits: []*schema.TestASTTypeRef{
					{Name: "A"},
				},
				Properties: []*schema.TestPropertyDecl{
					{
						Name:       "b_prop",
						Constraint: schema.TestNewStringConstraint(),
					},
				},
			},
			{
				Name: "A",
				Properties: []*schema.TestPropertyDecl{
					{
						Name:         "a_prop",
						Constraint:   schema.TestNewStringConstraint(),
						IsPrimaryKey: true,
					},
				},
			},
		},
	}

	completeGolden(t, model)
}

func TestComplete_CompositionTarget_Valid(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name:   "Part",
				IsPart: true,
			},
			{
				Name: "Container",
				Properties: []*schema.TestPropertyDecl{
					{
						Name:         "id",
						Constraint:   schema.TestNewStringConstraint(),
						IsPrimaryKey: true,
					},
				},
				Relations: []*schema.TestRelationDecl{
					{
						Kind:   schema.RelationComposition,
						Name:   "ITEM",
						Target: &schema.TestASTTypeRef{Name: "Part"},
					},
				},
			},
		},
	}

	completeGolden(t, model)
}

func TestComplete_CrossSchemaInheritance_ThroughTheLoadedSchemas(t *testing.T) {
	baseSourceID := sourceID(t, "base.yammm")
	baseModel := &schema.TestModel{
		Name: "base",
		Types: []*schema.TestTypeDecl{
			{
				Name: "BaseType",
				Properties: []*schema.TestPropertyDecl{
					{
						Name:         "id",
						Constraint:   schema.TestNewStringConstraint(),
						IsPrimaryKey: true,
					},
				},
			},
		},
	}
	baseCollector := diag.NewCollector(0)
	baseSchema := schema.TestCompleteModel(baseModel, baseSourceID, baseCollector, nil, nil)
	require.False(t, baseSchema.IsZero())
	require.False(t, baseCollector.HasErrors())

	loaded := map[location.SourceID]schema.Schema{baseSourceID: baseSchema}

	derivedSourceID := sourceID(t, "derived.yammm")
	derivedModel := &schema.TestModel{
		Name: "derived",
		Imports: []*schema.TestImportDecl{
			{
				Path:  "base",
				Alias: "base",
			},
		},
		Types: []*schema.TestTypeDecl{
			{
				Name: "DerivedType",
				Inherits: []*schema.TestASTTypeRef{
					{Qualifier: "base", Name: "BaseType"},
				},
				Properties: []*schema.TestPropertyDecl{
					{
						Name:       "name",
						Constraint: schema.TestNewStringConstraint(),
					},
				},
			},
		},
	}

	resolvedImports := schema.TestResolvedImportMap{
		"base": schema.TestResolvedImport(baseSourceID),
	}

	derivedCollector := diag.NewCollector(0)
	derivedSchema := schema.TestCompleteModel(derivedModel, derivedSourceID, derivedCollector, loaded, resolvedImports)

	require.False(t, derivedSchema.IsZero(), "cross-schema inheritance should succeed through the loaded schemas")
	assert.False(t, derivedCollector.HasErrors())

	derived, ok := derivedSchema.Type("DerivedType")
	require.True(t, ok)

	propCount := 0
	for range derived.AllProperties() {
		propCount++
	}
	assert.Equal(t, 2, propCount, "DerivedType should have 2 properties (id + name)")

	_, hasID := derived.Property("id")
	assert.True(t, hasID, "inherited property 'id' should be accessible")

	_, hasName := derived.Property("name")
	assert.True(t, hasName, "own property 'name' should be accessible")
}

func TestComplete_DataType_Simple(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		DataTypes: []*schema.TestDataTypeDecl{
			{
				Name:       "Email",
				Constraint: schema.TestNewStringConstraint(),
			},
		},
	}

	completeGolden(t, model)
}

func TestComplete_DataType_Multiple(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		DataTypes: []*schema.TestDataTypeDecl{
			{Name: "Email", Constraint: schema.TestNewStringConstraint()},
			{Name: "Phone", Constraint: schema.TestNewStringConstraint()},
			{Name: "Age", Constraint: schema.TestNewIntegerConstraint()},
		},
	}

	completeGolden(t, model)
}

func TestComplete_DataType_NilSkipped(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		DataTypes: []*schema.TestDataTypeDecl{
			nil,
			{Name: "Email", Constraint: schema.TestNewStringConstraint()},
		},
	}

	completeGolden(t, model)
}

func TestComplete_Invariant_Single(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name: "Person",
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
					{Name: "age", Constraint: schema.TestNewIntegerConstraint()},
				},
				Invariants: []*schema.TestInvariantDecl{
					{Name: "valid_age", Expr: expr.NewLiteral(true)},
				},
			},
		},
	}

	completeGolden(t, model)
}

// The expected order is child-first by distance: C's own, then B's, then A's.
func TestComplete_InvariantInheritanceChain(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name:       "A",
				IsAbstract: true,
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
					{Name: "n", Constraint: schema.TestNewIntegerConstraint()},
				},
				Invariants: []*schema.TestInvariantDecl{{Name: "a_rule", Expr: expr.NewLiteral(true)}},
			},
			{
				Name:       "B",
				Inherits:   []*schema.TestASTTypeRef{{Name: "A"}},
				Invariants: []*schema.TestInvariantDecl{{Name: "b_rule", Expr: expr.NewLiteral(true)}},
			},
			{
				Name:       "C",
				Inherits:   []*schema.TestASTTypeRef{{Name: "B"}},
				Invariants: []*schema.TestInvariantDecl{{Name: "c_rule", Expr: expr.NewLiteral(true)}},
			},
		},
	}

	completeGolden(t, model)
}

func TestComplete_Invariant_Multiple(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name: "Person",
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
					{Name: "min", Constraint: schema.TestNewIntegerConstraint()},
					{Name: "max", Constraint: schema.TestNewIntegerConstraint()},
				},
				Invariants: []*schema.TestInvariantDecl{
					{Name: "min_valid", Expr: expr.NewLiteral(true)},
					{Name: "max_valid", Expr: expr.NewLiteral(true)},
				},
			},
		},
	}

	completeGolden(t, model)
}

func TestComplete_Invariant_NilSkipped(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name: "Person",
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
				},
				Invariants: []*schema.TestInvariantDecl{
					nil,
					{Name: "check", Expr: expr.NewLiteral(true)},
				},
			},
		},
	}

	completeGolden(t, model)
}

// The completer is the one layer that constructs an Invariant, so nothing downstream tolerates a nil
// expression.
func TestComplete_Invariant_NilExpressionRefused(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name: "Person",
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
				},
				Invariants: []*schema.TestInvariantDecl{{Name: "check", Expr: nil}},
			},
		},
	}
	_, result := buildAndComplete(t, model)
	var found bool
	for is := range result.Issues() {
		found = found || (is.Code() == diag.E_INVALID_INVARIANT && strings.Contains(is.Message(), "has no expression"))
	}
	if !found {
		t.Errorf("want E_INVALID_INVARIANT naming the absent expression; got %v", result)
	}
}

func TestComplete_Association_ValidTarget(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name: "Target",
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
				},
			},
			{
				Name: "Person",
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
				},
				Relations: []*schema.TestRelationDecl{
					{
						Kind:   schema.RelationAssociation,
						Name:   "myFriend",
						Target: &schema.TestASTTypeRef{Name: "Target"},
					},
				},
			},
		},
	}

	completeGolden(t, model)
}

func TestComplete_Composition_ValidTarget(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{Name: "PartType", IsPart: true},
			{
				Name: "Container",
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
				},
				Relations: []*schema.TestRelationDecl{
					{
						Kind:   schema.RelationComposition,
						Name:   "MyPart",
						Target: &schema.TestASTTypeRef{Name: "PartType"},
					},
				},
			},
		},
	}

	completeGolden(t, model)
}

func TestComplete_AssociationTarget_Valid(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name: "Person",
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
				},
			},
			{
				Name: "Company",
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
				},
			},
			{
				Name: "Employee",
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
				},
				Relations: []*schema.TestRelationDecl{
					{
						Kind:   schema.RelationAssociation,
						Name:   "EMPLOYER",
						Target: &schema.TestASTTypeRef{Name: "Company"},
					},
				},
			},
		},
	}

	completeGolden(t, model)
}

func TestComplete_AssociationTarget_CrossSchema_DeferredWithoutRegistry(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Imports: []*schema.TestImportDecl{
			{Path: "other", Alias: "other"},
		},
		Types: []*schema.TestTypeDecl{
			{
				Name: "Person",
				Relations: []*schema.TestRelationDecl{
					{
						Kind:   schema.RelationAssociation,
						Name:   "external",
						Target: &schema.TestASTTypeRef{Qualifier: "other", Name: "ExternalType"},
					},
				},
			},
		},
	}

	collector := diag.NewCollector(0)
	srcID := sourceID(t, "assoc_cross.yammm")

	s := schema.TestCompleteModel(model, srcID, collector, nil, nil)

	if !s.IsZero() {
		assert.False(t, collector.HasErrors())
	}
}

func TestComplete_RelationInheritance_Associations(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name: "Target",
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
				},
			},
			{
				Name: "Base",
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
				},
				Relations: []*schema.TestRelationDecl{
					{
						Kind:   schema.RelationAssociation,
						Name:   "parent",
						Target: &schema.TestASTTypeRef{Name: "Target"},
					},
				},
			},
			{
				Name: "Derived",
				Inherits: []*schema.TestASTTypeRef{
					{Name: "Base"},
				},
				Relations: []*schema.TestRelationDecl{
					{
						Kind:   schema.RelationAssociation,
						Name:   "child",
						Target: &schema.TestASTTypeRef{Name: "Target"},
					},
				},
			},
		},
	}

	completeGolden(t, model)
}

func TestComplete_RelationInheritance_Compositions(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{Name: "PartA", IsPart: true},
			{Name: "PartB", IsPart: true},
			{
				Name: "Base",
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
				},
				Relations: []*schema.TestRelationDecl{
					{
						Kind:   schema.RelationComposition,
						Name:   "partA",
						Target: &schema.TestASTTypeRef{Name: "PartA"},
					},
				},
			},
			{
				Name: "Derived",
				Inherits: []*schema.TestASTTypeRef{
					{Name: "Base"},
				},
				Relations: []*schema.TestRelationDecl{
					{
						Kind:   schema.RelationComposition,
						Name:   "partB",
						Target: &schema.TestASTTypeRef{Name: "PartB"},
					},
				},
			},
		},
	}

	completeGolden(t, model)
}

func TestComplete_Import_MissingResolution(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Imports: []*schema.TestImportDecl{
			{Path: "other", Alias: "other"},
		},
	}

	resolvedImports := schema.TestResolvedImportMap{}

	collector := diag.NewCollector(0)
	srcID := sourceID(t, "import_missing_res.yammm")

	s := schema.TestCompleteModel(model, srcID, collector, nil, resolvedImports)

	assert.True(t, s.IsZero())
	res := collector.Result()
	assert.True(t, res.HasFatal(), "a loader defect is Fatal: %s", res)
	assert.True(t, res.HasCode(diag.E_INTERNAL), "%s", res)
}

// Completion with no model is a loader defect.
func TestComplete_NoModelIsAnInternalFault(t *testing.T) {
	collector := diag.NewCollector(0)
	s := schema.TestCompleteModel(nil, sourceID(t, "no_model.yammm"), collector, nil, schema.TestResolvedImportMap{})

	assert.True(t, s.IsZero())
	res := collector.Result()
	assert.True(t, res.HasFatal(), "a loader defect is Fatal: %s", res)
	assert.True(t, res.HasCode(diag.E_INTERNAL), "%s", res)
}

func TestComplete_Association_WithEdgeProperties(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name: "Target",
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
				},
			},
			{
				Name: "Person",
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
				},
				Relations: []*schema.TestRelationDecl{
					{
						Kind:   schema.RelationAssociation,
						Name:   "friend",
						Target: &schema.TestASTTypeRef{Name: "Target"},
						Properties: []*schema.TestPropertyDecl{
							{Name: "since", Constraint: schema.TestNewDateConstraint()},
							{Name: "closeness", Constraint: schema.TestNewIntegerConstraint()},
						},
					},
				},
			},
		},
	}

	completeGolden(t, model)
}

func TestComplete_Association_EdgePropertyNilSkipped(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name: "Target",
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
				},
			},
			{
				Name: "Person",
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
				},
				Relations: []*schema.TestRelationDecl{
					{
						Kind:   schema.RelationAssociation,
						Name:   "friend",
						Target: &schema.TestASTTypeRef{Name: "Target"},
						Properties: []*schema.TestPropertyDecl{
							nil,
							{Name: "since", Constraint: schema.TestNewDateConstraint()},
						},
					},
				},
			},
		},
	}

	completeGolden(t, model)
}

func TestComplete_NilTypeDecl_Skipped(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			nil,
			{
				Name: "Valid",
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
				},
			},
		},
	}

	completeGolden(t, model)
}

func TestComplete_NilPropertyDecl_Skipped(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name: "Person",
				Properties: []*schema.TestPropertyDecl{
					nil,
					{Name: "name", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
				},
			},
		},
	}

	completeGolden(t, model)
}

func TestComplete_NilRelationDecl_Skipped(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name: "Target",
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
				},
			},
			{
				Name: "Person",
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
				},
				Relations: []*schema.TestRelationDecl{
					nil,
					{
						Kind:   schema.RelationAssociation,
						Name:   "friend",
						Target: &schema.TestASTTypeRef{Name: "Target"},
					},
				},
			},
		},
	}

	completeGolden(t, model)
}

func TestComplete_NilInheritsRef_Skipped(t *testing.T) {
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name: "Base",
				Properties: []*schema.TestPropertyDecl{
					{Name: "id", Constraint: schema.TestNewStringConstraint(), IsPrimaryKey: true},
				},
			},
			{
				Name: "Derived",
				Inherits: []*schema.TestASTTypeRef{
					nil,
					{Name: "Base"},
				},
			},
		},
	}

	completeGolden(t, model)
}

func TestNarrowing_ValidConstraintNarrowing(t *testing.T) {
	t.Parallel()

	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name:       "Entity",
				IsAbstract: true,
				Properties: []*schema.TestPropertyDecl{
					{
						Name:         "id",
						Constraint:   schema.TestNewStringConstraint(),
						IsPrimaryKey: true,
					},
					{
						Name:       "age",
						Constraint: schema.TestIntegerBetween(0, 150),
						Optional:   true,
					},
				},
			},
			{
				Name: "Adult",
				Inherits: []*schema.TestASTTypeRef{
					{Name: "Entity"},
				},
				Properties: []*schema.TestPropertyDecl{
					{
						Name:       "age",
						Constraint: schema.TestIntegerBetween(18, 150),
						Optional:   true,
					},
				},
			},
		},
	}

	completeGolden(t, model)
}

func TestNarrowing_ValidModifierOverride(t *testing.T) {
	t.Parallel()

	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name:       "Base",
				IsAbstract: true,
				Properties: []*schema.TestPropertyDecl{
					{
						Name:         "id",
						Constraint:   schema.TestNewStringConstraint(),
						IsPrimaryKey: true,
					},
					{
						Name:       "name",
						Constraint: schema.TestStringLenBetween(1, 100),
						Optional:   true,
					},
				},
			},
			{
				Name: "Child",
				Inherits: []*schema.TestASTTypeRef{
					{Name: "Base"},
				},
				Properties: []*schema.TestPropertyDecl{
					{
						Name:       "name",
						Constraint: schema.TestStringLenBetween(1, 100),
						Optional:   false,
					},
				},
			},
		},
	}

	completeGolden(t, model)
}

func TestNarrowing_EnumSubset(t *testing.T) {
	t.Parallel()

	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name:       "Base",
				IsAbstract: true,
				Properties: []*schema.TestPropertyDecl{
					{
						Name:         "id",
						Constraint:   schema.TestNewStringConstraint(),
						IsPrimaryKey: true,
					},
					{
						Name:       "status",
						Constraint: schema.TestParsedEnumConstraint([]string{"a", "b", "c"}),
						Optional:   true,
					},
				},
			},
			{
				Name: "Restricted",
				Inherits: []*schema.TestASTTypeRef{
					{Name: "Base"},
				},
				Properties: []*schema.TestPropertyDecl{
					{
						Name:       "status",
						Constraint: schema.TestParsedEnumConstraint([]string{"a", "b"}),
						Optional:   true,
					},
				},
			},
		},
	}

	completeGolden(t, model)
}
