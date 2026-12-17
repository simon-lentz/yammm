package schema_test

import (
	"context"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/schema"
)

// The LSP navigates from the span, so a span of the name alone would move go-to-definition off the qualifier.
func TestAdapter_DataTypeRefSpanCoversTheQualifier(t *testing.T) {
	t.Parallel()

	const src = "schema \"main\"\n" +
		"type Email = String[3, 200]\n" +
		"type Person {\n" +
		"\tid String primary\n" +
		"\taddress Email\n" +
		"}\n"

	s, err := schema.LoadString(context.Background(), src, "ref.yammm")
	if s.IsZero() {
		t.Fatalf("fixture does not load: %v", err)
	}

	prop := findProperty(t, s, "Person", "address")
	ref := prop.DataTypeRef()
	if ref.IsZero() {
		t.Fatal("an alias-typed property carries no DataTypeRef")
	}

	span := ref.Span()
	got := src[span.Start.Offset:span.End.Offset]
	if got != "Email" {
		t.Errorf("DataTypeRef span slices to %q, want the whole reference %q", got, "Email")
	}
}

// This runs through the parser because an import cannot resolve from a string.
func TestAdapter_DataTypeRefSpanCoversTheQualifier_Qualified(t *testing.T) {
	t.Parallel()

	const src = "schema \"main\"\n" +
		"import \"types.yammm\" as types\n" +
		"type Person {\n" +
		"\tid String primary\n" +
		"\taddress types.Email\n" +
		"}\n"

	parser := schema.TestNewParser(yammmtest.Must(location.NewSourceID("test://ref.yammm")), diag.NewCollector(0))
	model := parser.Parse([]byte(src))
	if model == nil || len(model.Types) != 1 || len(model.Types[0].Properties) != 2 {
		t.Fatalf("fixture did not parse into one type with two properties: %+v", model)
	}

	ref := model.Types[0].Properties[1].DataTypeRef
	if ref.IsZero() {
		t.Fatal("the qualified reference recorded no DataTypeRef")
	}
	span := ref.Span()
	if got := src[span.Start.Offset:span.End.Offset]; got != "types.Email" {
		t.Errorf("DataTypeRef span slices to %q, want the whole reference %q", got, "types.Email")
	}
}

// The body is deliberately incomplete: one that completes cleanly cannot tell a load that stopped early from
// one that ran completion and found nothing.
func TestAdapter_NoSchemaNameStopsBeforeCompletion(t *testing.T) {
	t.Parallel()

	const src = "type Alpha {\n\tid Missing\n\tname String required\n}\n"

	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(context.Background(), src, "headerless.yammm", schema.WithWarnings(warn))
	})
	if !s.IsZero() {
		t.Fatal("a source with no schema name must not produce a schema")
	}

	var codes []string
	for iss := range res.Issues() {
		codes = append(codes, iss.Code().String())
		if iss.Code() != diag.E_SYNTAX {
			t.Errorf("completion ran on a nameless model: %s %s", iss.Code(), iss.Message())
		}
	}
	if len(codes) != 1 {
		t.Errorf("diagnostics = %v, want exactly one E_SYNTAX", codes)
	}
	if !strings.Contains(strings.Join(codes, ","), "E_SYNTAX") {
		t.Errorf("diagnostics = %v, want the header syntax error", codes)
	}
}

func findProperty(t *testing.T, s schema.Schema, typeName, propName string) schema.Property {
	t.Helper()
	for typ := range s.Types() {
		if typ.Name() != typeName {
			continue
		}
		for p := range typ.Properties() {
			if p.Name() == propName {
				return p
			}
		}
	}
	t.Fatalf("property %s.%s not found", typeName, propName)
	return schema.Property{}
}
