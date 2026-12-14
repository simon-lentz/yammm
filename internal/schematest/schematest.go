// Package schematest builds schema values from their DSL form, for tests outside the schema package, which
// alone constructs a constraint. Only test code imports it.
package schematest

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/schema"
)

// Constraint returns the constraint the DSL text c states, such as "String[1, 10]" or "List<Timestamp>", as a
// loaded schema's property holds it. decls are declarations c may name, such as "type Name = String". It
// fails tb when the schema does not load.
func Constraint(tb testing.TB, c string, decls ...string) schema.Constraint {
	tb.Helper()
	var src strings.Builder
	src.WriteString("schema \"schematest\"\n\n")
	for _, d := range decls {
		src.WriteString(d)
		src.WriteString("\n\n")
	}
	src.WriteString("type T {\n\tid String primary\n\tv " + c + "\n}\n")
	s, err := schema.LoadString(tb.Context(), src.String(), "schematest.yammm")
	if err != nil {
		tb.Fatalf("schematest.Constraint(%q): %s\n%s", c, err, src.String())
	}
	t, _ := s.Type("T")
	p, _ := t.Property("v")
	return p.Constraint()
}
