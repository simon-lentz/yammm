// Package schematest builds schema and instance values for the tests of several packages, each through a real
// load and a real validator, and guards a test's disk loads against a stray module root. Only test code imports
// it.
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

// TypeID returns the identity of a type named typeName in a schema loaded under sourceName.
func TypeID(tb testing.TB, sourceName, typeName string) schema.TypeID {
	tb.Helper()
	s, err := schema.LoadString(tb.Context(), "schema \"identity\"\n\ntype "+typeName+" {\n\tid String primary\n}\n", sourceName)
	if err != nil {
		tb.Fatalf("schematest.TypeID: load %s: %s", typeName, err)
	}
	typ, ok := s.Type(typeName)
	if !ok {
		tb.Fatalf("schematest.TypeID: the schema declares no type %s", typeName)
	}
	return typ.ID()
}
