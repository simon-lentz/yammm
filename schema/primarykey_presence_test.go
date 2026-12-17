package schema_test

import (
	"context"
	"errors"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/schema"
)

// A node needs identity, so the load refuses the type before the graph layer's E_GRAPH_MISSING_PK would.
func TestCompletion_ConcreteTypeRequiresPrimaryKey(t *testing.T) {
	_, err := schema.LoadString(context.Background(),
		"schema \"geo\"\n\ntype Tag {\n\tlabel String required\n}\n", "t.yammm")
	if err == nil || !errors.Is(err, diag.E_NO_PRIMARY_KEY) {
		t.Fatalf("expected E_NO_PRIMARY_KEY for a PK-less concrete type; got: %v", err)
	}
}

// An abstract type is not instantiable, and a part has no independent identity.
func TestCompletion_PrimaryKeyExemptions(t *testing.T) {
	cases := map[string]string{
		"abstract_parent_concrete_child_has_own_pk": "schema \"s\"\n\nabstract type Base {\n\tname String required\n}\n\ntype Doc extends Base {\n\tid String primary\n}\n",
		"part_type_is_exempt":                       "schema \"s\"\n\npart type Note {\n\tbody String required\n}\n\ntype Doc {\n\tid String primary\n\t*-> HAS_NOTE (many) Note\n}\n",
		"concrete_inherits_local_pk":                "schema \"s\"\n\nabstract type Base {\n\tid String primary\n}\n\ntype Doc extends Base {\n\ttitle String required\n}\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := schema.LoadString(context.Background(), src, name+".yammm"); err != nil {
				t.Errorf("%s: load refused: %v", name, err)
			}
		})
	}
}

// The loader resolves imports first, so the inherited key is present when the presence check runs.
func TestCompletion_PrimaryKeyInheritedCrossSchema(t *testing.T) {
	sources := map[string][]byte{
		"main.yammm": []byte("schema \"main\"\n\nimport \"base.yammm\" as base\n\ntype Doc extends base.Entity {\n\ttitle String required\n}\n"),
		"base.yammm": []byte("schema \"base\"\n\nabstract type Entity {\n\tid String primary\n}\n"),
	}
	if _, err := schema.LoadSourcesWithEntry(context.Background(), sources, "main.yammm", schema.WithModuleRoot(".")); err != nil {
		t.Errorf("a concrete type inheriting a cross-schema primary key was refused: %v", err)
	}
}

// The key may be inherited from the parent that the unresolved reference hides.
func TestCompletion_PrimaryKeyDeferredCrossSchemaSupertype_NotFlagged(t *testing.T) {
	model := &schema.TestModel{
		Name: "main",
		Imports: []*schema.TestImportDecl{
			{Path: "base", Alias: "base"},
		},
		Types: []*schema.TestTypeDecl{
			{
				Name: "Doc",
				Inherits: []*schema.TestASTTypeRef{
					{Qualifier: "base", Name: "Entity"},
				},
			},
		},
	}

	collector := diag.NewCollector(0)
	schema.TestCompleteModel(model, sourceID(t, "deferred_pk.yammm"), collector, nil, nil)

	if collector.Result().HasCode(diag.E_NO_PRIMARY_KEY) {
		t.Errorf("unexpected E_NO_PRIMARY_KEY for a concrete type whose supertype is a deferred cross-schema reference; got: %v", collector.Err())
	}
}

// Leaf's own supertype resolves, and the unresolved reference lies one level up, so a guard that read only
// direct supertypes would blame Leaf.
func TestCompletion_PrimaryKeyDeferredTransitiveSupertype_NotFlagged(t *testing.T) {
	model := &schema.TestModel{
		Name: "main",
		Imports: []*schema.TestImportDecl{
			{Path: "base", Alias: "base"},
		},
		Types: []*schema.TestTypeDecl{
			{
				Name: "Mid",
				Inherits: []*schema.TestASTTypeRef{
					{Qualifier: "base", Name: "Entity"},
				},
			},
			{
				Name: "Leaf",
				Inherits: []*schema.TestASTTypeRef{
					{Qualifier: "", Name: "Mid"},
				},
			},
		},
	}

	collector := diag.NewCollector(0)
	schema.TestCompleteModel(model, sourceID(t, "deferred_transitive_pk.yammm"), collector, nil, nil)

	if collector.Result().HasCode(diag.E_NO_PRIMARY_KEY) {
		t.Errorf("unexpected E_NO_PRIMARY_KEY for a concrete type whose key is deferred through a transitive cross-schema supertype; got: %v", collector.Err())
	}
}
