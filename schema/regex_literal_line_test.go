package schema_test

import (
	"errors"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/schema"
)

// A backslash before a raw newline must not extend the literal onto the next line.
func TestLoad_RegexLiteralCannotCrossALine(t *testing.T) {
	t.Parallel()
	_, err := schema.LoadString(t.Context(), "schema \"s\"\n\ntype T {\n\tid String primary\n\tcode String\n\t! \"code shape\" code =~ /a\\\nb/\n}\n", "re.yammm")
	if !errors.Is(err, diag.E_SYNTAX) {
		t.Fatalf("a regex literal spanning two lines must be a syntax error; got %v", err)
	}
}
