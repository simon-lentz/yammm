package schema_test

import (
	"testing"

	"github.com/simon-lentz/yammm/schema"
)

// TestEnum_OptionsAreComparedByTheirBytes pins that two options differing only
// in case, or only in Unicode normalization, are two options.
func TestEnum_OptionsAreComparedByTheirBytes(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), "schema \"e\"\n\ntype T {\n\tid String primary\n"+
		"\tcomposed Enum[\"é\", \"é\"]\n\tcased Enum[\"a\", \"A\"]\n}\n", "e.yammm")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	typ, _ := s.Type("T")
	for _, name := range []string{"composed", "cased"} {
		p, ok := typ.Property(name)
		if !ok {
			t.Fatalf("no property %s", name)
		}
		ec, ok := schema.ResolveAlias(p.Constraint()).(schema.EnumConstraint)
		if !ok || len(ec.Values()) != 2 {
			t.Errorf("%s holds %v, want two options", name, p.Constraint())
		}
	}
}
