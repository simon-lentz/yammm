package schema_test

import (
	"context"
	"errors"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/schema"
)

// A dropped supertype would strip the child of every inherited member with no diagnostic.
func TestLoad_QualifiedExtends_UndefinedAlias_Errors(t *testing.T) {
	_, err := schema.LoadString(context.Background(),
		"schema \"geo\"\n\ntype Doc extends nope.Base {\n\tid String primary\n}\n", "doc.yammm")
	if err == nil || !errors.Is(err, diag.E_UNKNOWN_TYPE) {
		t.Fatalf("expected E_UNKNOWN_TYPE for an extends clause with an undefined qualifier; got: %v", err)
	}
}

func TestLoad_QualifiedExtends_MissingType_Errors(t *testing.T) {
	sources := map[string][]byte{
		"main.yammm": []byte("schema \"main\"\n\nimport \"base.yammm\" as base\n\ntype Doc extends base.Missing {\n\tid String primary\n}\n"),
		"base.yammm": []byte("schema \"base\"\n\nabstract type Entity {\n\tid String primary\n}\n"),
	}
	_, err := schema.LoadSourcesWithEntry(context.Background(), sources, "main.yammm", schema.WithModuleRoot("."))
	if err == nil || !errors.Is(err, diag.E_UNKNOWN_TYPE) {
		t.Fatalf("expected E_UNKNOWN_TYPE for an extends clause referencing a missing imported type; got: %v", err)
	}
}

func TestLoad_QualifiedExtends_Resolvable_OK(t *testing.T) {
	sources := map[string][]byte{
		"main.yammm": []byte("schema \"main\"\n\nimport \"base.yammm\" as base\n\ntype Doc extends base.Entity {\n\ttitle String required\n}\n"),
		"base.yammm": []byte("schema \"base\"\n\nabstract type Entity {\n\tid String primary\n}\n"),
	}
	_, err := schema.LoadSourcesWithEntry(context.Background(), sources, "main.yammm", schema.WithModuleRoot("."))
	if err != nil {
		t.Fatalf("a resolvable qualified extends must load cleanly; got: %v", err)
	}
}
