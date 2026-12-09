package schema_test

import (
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/schema"
)

// Every constraint's String is its DSL source form: a property declared with
// it loads to a constraint that prints the same and holds the same values.
// Enum and pattern values hold the characters Go's %q writes as escapes no
// yammm literal accepts: a bell, a vertical tab, a tag character, a NUL.
func TestConstraint_StringIsSourceTheLoaderReadsBack(t *testing.T) {
	t.Parallel()
	declared := []string{
		"Boolean", "Timestamp", "Date", "UUID",
		"String", "String[1, 10]", "Integer[-5, 5]", "Float[0.5, 2.5]",
		"Vector[3]", "List<Integer[0, 9]>[1, 4]",
		`Enum["a\x07b", "c\x0bd", "e\xf3\xa0\x80\x81f", "q\"\\", "n\0l", "x\ny"]`,
		`Pattern["^\x07[a-z]\\d\x0b\xf3\xa0\x80\x81$"]`,
	}
	for _, d := range declared {
		t.Run(d, func(t *testing.T) {
			t.Parallel()
			first := constraintOf(t, d)
			written := first.String()
			again := constraintOf(t, written)
			if again.String() != written {
				t.Errorf("%s prints %s, which reloads to print %s", d, written, again.String())
			}
			if e, ok := first.(schema.EnumConstraint); ok {
				if got := again.(schema.EnumConstraint).Values(); !slices.Equal(got, e.Values()) {
					t.Errorf("%s reloads values %q, want %q", written, got, e.Values())
				}
			}
			if p, ok := first.(schema.PatternConstraint); ok {
				if got := again.(schema.PatternConstraint).Pattern(); got != p.Pattern() {
					t.Errorf("%s reloads pattern %q, want %q", written, got, p.Pattern())
				}
			}
		})
	}
}

func constraintOf(t *testing.T, declared string) schema.Constraint {
	t.Helper()
	s := loadOK(t, "schema \"s\"\ntype T {\n\tid String primary\n\tp "+declared+"\n}\n")
	ty, _ := s.Type("T")
	p, ok := ty.Property("p")
	if !ok {
		t.Fatalf("no property p in a schema declaring it %s", declared)
	}
	return p.Constraint()
}
