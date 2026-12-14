package schema_test

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/schema"
)

func TestValidateInvariant_ValidProperty(t *testing.T) {
	t.Parallel()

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
				Invariants: []*schema.TestInvariantDecl{
					{
						Name: "name_not_empty",
						// name != ""
						Expr: expr.SExpr{
							expr.Op("!="),
							expr.SExpr{expr.Op("p"), &expr.Literal{Val: "name"}},
							&expr.Literal{Val: ""},
						},
					},
				},
			},
		},
	}

	collector := diag.NewCollector(0)
	srcID := sourceID(t, "valid_prop.yammm")

	s := schema.TestCompleteModel(model, srcID, collector, nil, nil)

	require.False(t, s.IsZero(), "schema should compile")
	assert.False(t, collector.HasErrors(), "no errors expected for valid property reference")
}

func TestValidateInvariant_UnknownProperty(t *testing.T) {
	t.Parallel()

	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name: "Person",
				Properties: []*schema.TestPropertyDecl{
					{
						Name:       "name",
						Constraint: schema.TestNewStringConstraint(),
					},
				},
				Invariants: []*schema.TestInvariantDecl{
					{
						Name: "bad_invariant",
						// fake_property != ""
						Expr: expr.SExpr{
							expr.Op("!="),
							expr.SExpr{expr.Op("p"), &expr.Literal{Val: "fake_property"}},
							&expr.Literal{Val: ""},
						},
					},
				},
			},
		},
	}

	collector := diag.NewCollector(0)
	srcID := sourceID(t, "unknown_prop.yammm")

	s := schema.TestCompleteModel(model, srcID, collector, nil, nil)

	require.True(t, s.IsZero(), "schema should fail to compile")
	require.True(t, collector.HasErrors())

	issues := slices.Collect(collector.Result().Issues())
	require.NotEmpty(t, issues)

	found := false
	for _, issue := range issues {
		if issue.Code() == diag.E_UNKNOWN_PROPERTY {
			found = true
			assert.Contains(t, issue.Message(), "fake_property")
			assert.Contains(t, issue.Message(), "Person")
		}
	}
	assert.True(t, found, "expected E_UNKNOWN_PROPERTY diagnostic")
}

func TestValidateInvariant_LambdaValidProperty(t *testing.T) {
	t.Parallel()

	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name:   "LineItem",
				IsPart: true,
				Properties: []*schema.TestPropertyDecl{
					{
						Name:       "quantity",
						Constraint: schema.TestNewIntegerConstraint(),
					},
				},
			},
			{
				Name: "Order",
				Properties: []*schema.TestPropertyDecl{
					{
						Name:         "id",
						Constraint:   schema.TestNewStringConstraint(),
						IsPrimaryKey: true,
					},
				},
				Relations: []*schema.TestRelationDecl{
					{
						Name:   "ITEMS",
						Kind:   schema.RelationComposition,
						Target: &schema.TestASTTypeRef{Name: "LineItem"},
						Many:   true,
					},
				},
				Invariants: []*schema.TestInvariantDecl{
					{
						Name: "all_positive",
						// ITEMS -> All |$item| { $item.quantity > 0 }
						Expr: expr.SExpr{
							expr.Op("All"),
							expr.SExpr{expr.Op("p"), &expr.Literal{Val: "ITEMS"}},
							&expr.Literal{Val: []string{"item"}},
							expr.SExpr{
								expr.Op(">"),
								expr.SExpr{
									expr.Op("."),
									expr.SExpr{expr.Op("$"), &expr.Literal{Val: "item"}},
									&expr.Literal{Val: "quantity"},
								},
								&expr.Literal{Val: int64(0)},
							},
						},
					},
				},
			},
		},
	}

	collector := diag.NewCollector(0)
	srcID := sourceID(t, "lambda_valid.yammm")

	s := schema.TestCompleteModel(model, srcID, collector, nil, nil)

	require.False(t, s.IsZero(), "schema should compile")
	assert.False(t, collector.HasErrors(), "no errors expected for valid lambda property")
}

func TestValidateInvariant_LambdaUnknownProperty(t *testing.T) {
	t.Parallel()

	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name:   "LineItem",
				IsPart: true,
				Properties: []*schema.TestPropertyDecl{
					{
						Name:       "quantity",
						Constraint: schema.TestNewIntegerConstraint(),
					},
				},
			},
			{
				Name: "Order",
				Properties: []*schema.TestPropertyDecl{
					{
						Name:         "id",
						Constraint:   schema.TestNewStringConstraint(),
						IsPrimaryKey: true,
					},
				},
				Relations: []*schema.TestRelationDecl{
					{
						Name:   "ITEMS",
						Kind:   schema.RelationComposition,
						Target: &schema.TestASTTypeRef{Name: "LineItem"},
						Many:   true,
					},
				},
				Invariants: []*schema.TestInvariantDecl{
					{
						Name: "bad_lambda",
						// ITEMS -> All |$item| { $item.nonexistent > 0 }
						Expr: expr.SExpr{
							expr.Op("All"),
							expr.SExpr{expr.Op("p"), &expr.Literal{Val: "ITEMS"}},
							&expr.Literal{Val: []string{"item"}},
							expr.SExpr{
								expr.Op(">"),
								expr.SExpr{
									expr.Op("."),
									expr.SExpr{expr.Op("$"), &expr.Literal{Val: "item"}},
									&expr.Literal{Val: "nonexistent"},
								},
								&expr.Literal{Val: int64(0)},
							},
						},
					},
				},
			},
		},
	}

	collector := diag.NewCollector(0)
	srcID := sourceID(t, "lambda_bad.yammm")

	s := schema.TestCompleteModel(model, srcID, collector, nil, nil)

	require.True(t, s.IsZero(), "schema should fail to compile")
	require.True(t, collector.HasErrors())

	found := false
	for _, issue := range slices.Collect(collector.Result().Issues()) {
		if issue.Code() == diag.E_UNKNOWN_PROPERTY {
			found = true
			assert.Contains(t, issue.Message(), "nonexistent")
			assert.Contains(t, issue.Message(), "LineItem")
		}
	}
	assert.True(t, found, "expected E_UNKNOWN_PROPERTY for nonexistent on LineItem")
}

func TestValidateInvariant_SelfDotProperty(t *testing.T) {
	t.Parallel()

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
				Invariants: []*schema.TestInvariantDecl{
					{
						Name: "self_name_not_empty",
						// $self.name != ""
						Expr: expr.SExpr{
							expr.Op("!="),
							expr.SExpr{
								expr.Op("."),
								expr.SExpr{expr.Op("$"), &expr.Literal{Val: "self"}},
								&expr.Literal{Val: "name"},
							},
							&expr.Literal{Val: ""},
						},
					},
				},
			},
		},
	}

	collector := diag.NewCollector(0)
	srcID := sourceID(t, "self_dot_prop.yammm")

	s := schema.TestCompleteModel(model, srcID, collector, nil, nil)

	require.False(t, s.IsZero(), "schema should compile")
	assert.False(t, collector.HasErrors(), "no errors expected for $self.name reference")
}

func TestValidateInvariant_SelfDotUnknownProperty(t *testing.T) {
	t.Parallel()

	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name: "Person",
				Properties: []*schema.TestPropertyDecl{
					{
						Name:       "name",
						Constraint: schema.TestNewStringConstraint(),
					},
				},
				Invariants: []*schema.TestInvariantDecl{
					{
						Name: "self_bad_prop",
						// $self.fake_prop != ""
						Expr: expr.SExpr{
							expr.Op("!="),
							expr.SExpr{
								expr.Op("."),
								expr.SExpr{expr.Op("$"), &expr.Literal{Val: "self"}},
								&expr.Literal{Val: "fake_prop"},
							},
							&expr.Literal{Val: ""},
						},
					},
				},
			},
		},
	}

	collector := diag.NewCollector(0)
	srcID := sourceID(t, "self_dot_unknown.yammm")

	s := schema.TestCompleteModel(model, srcID, collector, nil, nil)

	require.True(t, s.IsZero(), "schema should fail to compile")
	require.True(t, collector.HasErrors())

	found := false
	for _, issue := range slices.Collect(collector.Result().Issues()) {
		if issue.Code() == diag.E_UNKNOWN_PROPERTY {
			found = true
			assert.Contains(t, issue.Message(), "fake_prop")
		}
	}
	assert.True(t, found, "expected E_UNKNOWN_PROPERTY for $self.fake_prop")
}

func TestValidateInvariant_InheritedProperty(t *testing.T) {
	t.Parallel()

	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name:       "Auditable",
				IsAbstract: true,
				Properties: []*schema.TestPropertyDecl{
					{
						Name:       "created_at",
						Constraint: schema.TestNewTimestampConstraint(),
					},
				},
			},
			{
				Name:     "Account",
				Inherits: []*schema.TestASTTypeRef{{Name: "Auditable"}},
				Properties: []*schema.TestPropertyDecl{
					{
						Name:         "id",
						Constraint:   schema.TestNewStringConstraint(),
						IsPrimaryKey: true,
					},
				},
				Invariants: []*schema.TestInvariantDecl{
					{
						Name: "created_at_set",
						// created_at != nil
						Expr: expr.SExpr{
							expr.Op("!="),
							expr.SExpr{expr.Op("p"), &expr.Literal{Val: "created_at"}},
							&expr.Literal{Val: nil},
						},
					},
				},
			},
		},
	}

	collector := diag.NewCollector(0)
	srcID := sourceID(t, "inherited_prop.yammm")

	s := schema.TestCompleteModel(model, srcID, collector, nil, nil)

	require.False(t, s.IsZero(), "schema should compile")
	assert.False(t, collector.HasErrors(), "no errors expected for inherited property reference")
}

func TestValidateInvariant_RelationNameValid(t *testing.T) {
	t.Parallel()

	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name:   "LineItem",
				IsPart: true,
				Properties: []*schema.TestPropertyDecl{
					{
						Name:       "quantity",
						Constraint: schema.TestNewIntegerConstraint(),
					},
				},
			},
			{
				Name: "Order",
				Properties: []*schema.TestPropertyDecl{
					{
						Name:         "id",
						Constraint:   schema.TestNewStringConstraint(),
						IsPrimaryKey: true,
					},
				},
				Relations: []*schema.TestRelationDecl{
					{
						Name:   "ITEMS",
						Kind:   schema.RelationComposition,
						Target: &schema.TestASTTypeRef{Name: "LineItem"},
						Many:   true,
					},
				},
				Invariants: []*schema.TestInvariantDecl{
					{
						Name: "has_items",
						// ITEMS -> Len > 0
						Expr: expr.SExpr{
							expr.Op(">"),
							expr.SExpr{
								expr.Op("Len"),
								expr.SExpr{expr.Op("p"), &expr.Literal{Val: "ITEMS"}},
							},
							&expr.Literal{Val: int64(0)},
						},
					},
				},
			},
		},
	}

	collector := diag.NewCollector(0)
	srcID := sourceID(t, "relation_name.yammm")

	s := schema.TestCompleteModel(model, srcID, collector, nil, nil)

	require.False(t, s.IsZero(), "schema should compile")
	assert.False(t, collector.HasErrors(), "no errors expected for relation name reference in invariant")
}

func TestValidateInvariant_ReduceBuiltin(t *testing.T) {
	t.Parallel()

	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name:   "LineItem",
				IsPart: true,
				Properties: []*schema.TestPropertyDecl{
					{
						Name:       "quantity",
						Constraint: schema.TestNewIntegerConstraint(),
					},
				},
			},
			{
				Name: "Order",
				Properties: []*schema.TestPropertyDecl{
					{
						Name:         "id",
						Constraint:   schema.TestNewStringConstraint(),
						IsPrimaryKey: true,
					},
				},
				Relations: []*schema.TestRelationDecl{
					{
						Name:   "ITEMS",
						Kind:   schema.RelationComposition,
						Target: &schema.TestASTTypeRef{Name: "LineItem"},
						Many:   true,
					},
				},
				Invariants: []*schema.TestInvariantDecl{
					{
						Name: "total_quantity",
						// ITEMS -> Reduce(0) |$acc, $item| { $acc + $item.quantity }
						Expr: expr.SExpr{
							expr.Op("Reduce"),
							expr.SExpr{expr.Op("p"), &expr.Literal{Val: "ITEMS"}},
							&expr.Literal{Val: []string{"acc", "item"}},
							expr.SExpr{
								expr.Op("+"),
								expr.SExpr{expr.Op("$"), &expr.Literal{Val: "acc"}},
								expr.SExpr{
									expr.Op("."),
									expr.SExpr{expr.Op("$"), &expr.Literal{Val: "item"}},
									&expr.Literal{Val: "quantity"},
								},
							},
						},
					},
				},
			},
		},
	}

	collector := diag.NewCollector(0)
	srcID := sourceID(t, "reduce_builtin.yammm")

	s := schema.TestCompleteModel(model, srcID, collector, nil, nil)

	require.False(t, s.IsZero(), "schema should compile")
	assert.False(t, collector.HasErrors(), "no errors expected for valid Reduce builtin")
}

func TestValidateInvariant_ReduceUnknownProperty(t *testing.T) {
	t.Parallel()

	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name:   "LineItem",
				IsPart: true,
				Properties: []*schema.TestPropertyDecl{
					{
						Name:       "quantity",
						Constraint: schema.TestNewIntegerConstraint(),
					},
				},
			},
			{
				Name: "Order",
				Properties: []*schema.TestPropertyDecl{
					{
						Name:         "id",
						Constraint:   schema.TestNewStringConstraint(),
						IsPrimaryKey: true,
					},
				},
				Relations: []*schema.TestRelationDecl{
					{
						Name:   "ITEMS",
						Kind:   schema.RelationComposition,
						Target: &schema.TestASTTypeRef{Name: "LineItem"},
						Many:   true,
					},
				},
				Invariants: []*schema.TestInvariantDecl{
					{
						Name: "bad_reduce",
						// ITEMS -> Reduce(0) |$acc, $item| { $acc + $item.fake_field }
						Expr: expr.SExpr{
							expr.Op("Reduce"),
							expr.SExpr{expr.Op("p"), &expr.Literal{Val: "ITEMS"}},
							&expr.Literal{Val: []string{"acc", "item"}},
							expr.SExpr{
								expr.Op("+"),
								expr.SExpr{expr.Op("$"), &expr.Literal{Val: "acc"}},
								expr.SExpr{
									expr.Op("."),
									expr.SExpr{expr.Op("$"), &expr.Literal{Val: "item"}},
									&expr.Literal{Val: "fake_field"},
								},
							},
						},
					},
				},
			},
		},
	}

	collector := diag.NewCollector(0)
	srcID := sourceID(t, "reduce_bad.yammm")

	s := schema.TestCompleteModel(model, srcID, collector, nil, nil)

	require.True(t, s.IsZero(), "schema should fail to compile")
	require.True(t, collector.HasErrors())

	found := false
	for _, issue := range slices.Collect(collector.Result().Issues()) {
		if issue.Code() == diag.E_UNKNOWN_PROPERTY {
			found = true
			assert.Contains(t, issue.Message(), "fake_field")
			assert.Contains(t, issue.Message(), "LineItem")
		}
	}
	assert.True(t, found, "expected E_UNKNOWN_PROPERTY for fake_field on LineItem")
}

func TestValidateInvariant_ThenBuiltin(t *testing.T) {
	t.Parallel()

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
				Invariants: []*schema.TestInvariantDecl{
					{
						Name: "name_then_check",
						// name -> Then |$n| { $n -> Len > 0 }
						Expr: expr.SExpr{
							expr.Op("Then"),
							expr.SExpr{expr.Op("p"), &expr.Literal{Val: "name"}},
							&expr.Literal{Val: []string{"n"}},
							expr.SExpr{
								expr.Op(">"),
								expr.SExpr{
									expr.Op("Len"),
									expr.SExpr{expr.Op("$"), &expr.Literal{Val: "n"}},
								},
								&expr.Literal{Val: int64(0)},
							},
						},
					},
				},
			},
		},
	}

	collector := diag.NewCollector(0)
	srcID := sourceID(t, "then_builtin.yammm")

	s := schema.TestCompleteModel(model, srcID, collector, nil, nil)

	require.False(t, s.IsZero(), "schema should compile")
	assert.False(t, collector.HasErrors(), "no errors expected for valid Then builtin")
}

func TestValidateInvariant_NestedCollectionBuiltins(t *testing.T) {
	t.Parallel()

	// Both $i and $j resolve to LineItem.
	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name:   "LineItem",
				IsPart: true,
				Properties: []*schema.TestPropertyDecl{
					{
						Name:       "quantity",
						Constraint: schema.TestNewIntegerConstraint(),
					},
					{
						Name:       "active",
						Constraint: schema.TestNewBooleanConstraint(),
					},
				},
			},
			{
				Name: "Order",
				Properties: []*schema.TestPropertyDecl{
					{
						Name:         "id",
						Constraint:   schema.TestNewStringConstraint(),
						IsPrimaryKey: true,
					},
				},
				Relations: []*schema.TestRelationDecl{
					{
						Name:   "ITEMS",
						Kind:   schema.RelationComposition,
						Target: &schema.TestASTTypeRef{Name: "LineItem"},
						Many:   true,
					},
				},
				Invariants: []*schema.TestInvariantDecl{
					{
						Name: "filtered_all_positive",
						// ITEMS -> Filter |$i| { $i.active } -> All |$j| { $j.quantity > 0 }
						Expr: expr.SExpr{
							expr.Op("All"),
							expr.SExpr{
								expr.Op("Filter"),
								expr.SExpr{expr.Op("p"), &expr.Literal{Val: "ITEMS"}},
								&expr.Literal{Val: []string{"i"}},
								expr.SExpr{
									expr.Op("."),
									expr.SExpr{expr.Op("$"), &expr.Literal{Val: "i"}},
									&expr.Literal{Val: "active"},
								},
							},
							&expr.Literal{Val: []string{"j"}},
							expr.SExpr{
								expr.Op(">"),
								expr.SExpr{
									expr.Op("."),
									expr.SExpr{expr.Op("$"), &expr.Literal{Val: "j"}},
									&expr.Literal{Val: "quantity"},
								},
								&expr.Literal{Val: int64(0)},
							},
						},
					},
				},
			},
		},
	}

	collector := diag.NewCollector(0)
	srcID := sourceID(t, "nested_builtins.yammm")

	s := schema.TestCompleteModel(model, srcID, collector, nil, nil)

	require.False(t, s.IsZero(), "schema should compile")
	assert.False(t, collector.HasErrors(), "no errors expected for nested collection builtins")
}

func TestInvariantInheritance_SingleParent(t *testing.T) {
	t.Parallel()

	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name:       "Auditable",
				IsAbstract: true,
				Properties: []*schema.TestPropertyDecl{
					{
						Name:       "is_active",
						Constraint: schema.TestNewBooleanConstraint(),
					},
				},
				Invariants: []*schema.TestInvariantDecl{
					{
						Name: "must_be_active",
						Expr: expr.NewLiteral(true),
					},
				},
			},
			{
				Name: "Account",
				Inherits: []*schema.TestASTTypeRef{
					{Name: "Auditable"},
				},
				Properties: []*schema.TestPropertyDecl{
					{
						Name:         "account_id",
						Constraint:   schema.TestNewStringConstraint(),
						IsPrimaryKey: true,
					},
				},
			},
		},
	}

	collector := diag.NewCollector(0)
	srcID := sourceID(t, "inv_single_parent.yammm")

	s := schema.TestCompleteModel(model, srcID, collector, nil, nil)

	require.False(t, s.IsZero(), "schema should compile")
	require.False(t, collector.HasErrors(), "no errors expected")

	account, ok := s.Type("Account")
	require.True(t, ok)

	assert.Empty(t, slices.Collect(account.Invariants()), "Account should have no own invariants")

	allInvs := slices.Collect(account.AllInvariants())
	require.Len(t, allInvs, 1, "Account should inherit 1 invariant")
	assert.Equal(t, "must_be_active", allInvs[0].Name())
}

func TestInvariantInheritance_ChildOverride(t *testing.T) {
	t.Parallel()

	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name:       "Base",
				IsAbstract: true,
				Properties: []*schema.TestPropertyDecl{
					{
						Name:       "value",
						Constraint: schema.TestNewIntegerConstraint(),
					},
				},
				Invariants: []*schema.TestInvariantDecl{
					{
						Name: "check",
						Expr: expr.NewLiteral(true),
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
						Name:         "child_id",
						Constraint:   schema.TestNewStringConstraint(),
						IsPrimaryKey: true,
					},
				},
				Invariants: []*schema.TestInvariantDecl{
					{
						Name: "check",
						Expr: expr.NewLiteral(false),
					},
					{
						Name: "extra",
						Expr: expr.NewLiteral(true),
					},
				},
			},
		},
	}

	collector := diag.NewCollector(0)
	srcID := sourceID(t, "inv_child_override.yammm")

	s := schema.TestCompleteModel(model, srcID, collector, nil, nil)

	require.False(t, s.IsZero(), "schema should compile")
	require.False(t, collector.HasErrors(), "no errors expected")

	child, ok := s.Type("Child")
	require.True(t, ok)

	ownInvs := slices.Collect(child.Invariants())
	require.Len(t, ownInvs, 2, "Child should have 2 own invariants")

	allInvs := slices.Collect(child.AllInvariants())
	require.Len(t, allInvs, 2, "Child should have 2 total invariants (parent's check deduplicated)")
	assert.Equal(t, "check", allInvs[0].Name())
	assert.Equal(t, "extra", allInvs[1].Name())
}

func TestInvariantInheritance_Diamond(t *testing.T) {
	t.Parallel()

	model := &schema.TestModel{
		Name: "test",
		Types: []*schema.TestTypeDecl{
			{
				Name:       "Root",
				IsAbstract: true,
				Properties: []*schema.TestPropertyDecl{
					{
						Name:         "id",
						Constraint:   schema.TestNewStringConstraint(),
						IsPrimaryKey: true,
					},
				},
				Invariants: []*schema.TestInvariantDecl{
					{
						Name: "root_check",
						Expr: expr.NewLiteral(true),
					},
				},
			},
			{
				Name:       "Left",
				IsAbstract: true,
				Inherits: []*schema.TestASTTypeRef{
					{Name: "Root"},
				},
				Invariants: []*schema.TestInvariantDecl{
					{
						Name: "left_check",
						Expr: expr.NewLiteral(true),
					},
				},
			},
			{
				Name:       "Right",
				IsAbstract: true,
				Inherits: []*schema.TestASTTypeRef{
					{Name: "Root"},
				},
				Invariants: []*schema.TestInvariantDecl{
					{
						Name: "right_check",
						Expr: expr.NewLiteral(true),
					},
				},
			},
			{
				Name: "Bottom",
				Inherits: []*schema.TestASTTypeRef{
					{Name: "Left"},
					{Name: "Right"},
				},
				Properties: []*schema.TestPropertyDecl{
					{
						Name:       "bottom_field",
						Constraint: schema.TestNewStringConstraint(),
					},
				},
			},
		},
	}

	collector := diag.NewCollector(0)
	srcID := sourceID(t, "inv_diamond.yammm")

	s := schema.TestCompleteModel(model, srcID, collector, nil, nil)

	require.False(t, s.IsZero(), "schema should compile")
	require.False(t, collector.HasErrors(), "no errors expected")

	left, ok := s.Type("Left")
	require.True(t, ok)
	leftAll := slices.Collect(left.AllInvariants())
	require.Len(t, leftAll, 2, "Left should have left_check + root_check")

	right, ok := s.Type("Right")
	require.True(t, ok)
	rightAll := slices.Collect(right.AllInvariants())
	require.Len(t, rightAll, 2, "Right should have right_check + root_check")

	bottom, ok := s.Type("Bottom")
	require.True(t, ok)

	assert.Empty(t, slices.Collect(bottom.Invariants()), "Bottom should have no own invariants")

	allInvs := slices.Collect(bottom.AllInvariants())
	require.Len(t, allInvs, 3, "Bottom should have 3 invariants (root_check deduplicated)")

	names := make([]string, len(allInvs))
	for i, inv := range allInvs {
		names[i] = inv.Name()
	}
	assert.Contains(t, names, "root_check")
	assert.Contains(t, names, "left_check")
	assert.Contains(t, names, "right_check")
}
