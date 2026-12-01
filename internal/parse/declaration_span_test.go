package parse

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/location"
)

// A declaration's span starts at its first token, never at its doc comment, as
// go/ast leaves Doc out of a node's position; the doc comment is still kept.
func TestParse_ADeclarationSpanStartsAtItsFirstTokenNotItsDocComment(t *testing.T) {
	t.Parallel()
	src := "/* S. */\nschema \"s\"\n\n/* D. */\ntype D = Integer\n\n/* T. */\nabstract type T {\n" +
		"    /* A. */\n    @@index(id)\n    /* P. */\n    id String primary\n    /* R. */\n    --> R (one) T {\n" +
		"        /* E. */\n        w Integer\n    }\n    /* C. */\n    *-> C (many) T\n    /* I. */\n    ! \"m\" id != \"\"\n}\n"
	file, issues := issuesAt(t, src)
	if len(issues) != 0 {
		t.Fatalf("issues = %q, want none", issues)
	}
	typ := file.Types[0]
	for _, tc := range []struct {
		what, first, doc, gotDoc string
		span                     location.Span
	}{
		{"the datatype", "type D", "D.", file.DataTypes[0].Doc, file.DataTypes[0].Span},
		{"the type", "abstract type T", "T.", typ.Doc, typ.Span},
		{"the type annotation", "@@index", "A.", typ.Annotations[0].Doc, typ.Annotations[0].Span},
		{"the property", "id String", "P.", typ.Properties[0].Doc, typ.Properties[0].Span},
		{"the association", "--> R", "R.", typ.Relations[0].Doc, typ.Relations[0].Span},
		{"the edge property", "w Integer", "E.", typ.Relations[0].Properties[0].Doc, typ.Relations[0].Properties[0].Span},
		{"the composition", "*-> C", "C.", typ.Relations[1].Doc, typ.Relations[1].Span},
		{"the invariant", "! \"m\"", "I.", typ.Invariants[0].Doc, typ.Invariants[0].Span},
	} {
		if want := strings.Index(src, tc.first); tc.span.Start.Offset != want {
			t.Errorf("%s's span starts at %d, want %d, where %q begins", tc.what, tc.span.Start.Offset, want, tc.first)
		}
		if tc.gotDoc != tc.doc {
			t.Errorf("%s's doc = %q, want %q", tc.what, tc.gotDoc, tc.doc)
		}
	}
	if file.Doc != "S." {
		t.Errorf("the schema's doc = %q, want %q", file.Doc, "S.")
	}
}
