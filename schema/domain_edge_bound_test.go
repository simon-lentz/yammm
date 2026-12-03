package schema_test

import (
	"testing"

	"github.com/simon-lentz/yammm/schema"
)

const (
	minInt64 = "-9223372036854775808"
	maxInt64 = "9223372036854775807"
	maxFloat = "1.7976931348623157e308"
)

// A bound equal to its domain's edge admits every value the unbounded
// constraint admits, so the two are one constraint: each narrows the other,
// both print and hash alike, and the edge bound reads as absent.
func TestLoad_ABoundAtItsDomainsEdgeIsNoBound(t *testing.T) {
	t.Parallel()
	tests := map[string]struct{ edge, plain, printed string }{
		"a String length min of 0":        {"String[0, _]", "String", "String"},
		"a String length max of MaxInt64": {"String[_, " + maxInt64 + "]", "String", "String"},
		"a String length min of 0 beside a max": {
			"String[0, 10]", "String[_, 10]", "String[_, 10]",
		},
		"an Integer min of MinInt64":      {"Integer[" + minInt64 + ", _]", "Integer", "Integer"},
		"an Integer max of MaxInt64":      {"Integer[_, " + maxInt64 + "]", "Integer", "Integer"},
		"both Integer edges":              {"Integer[" + minInt64 + ", " + maxInt64 + "]", "Integer", "Integer"},
		"a Float min of -MaxFloat64":      {"Float[-" + maxFloat + ", _]", "Float", "Float"},
		"a Float max of MaxFloat64":       {"Float[_, " + maxFloat + "]", "Float", "Float"},
		"a List length min of 0":          {"List<String>[0, _]", "List<String>", "List<String>"},
		"a List length max of MaxInt64":   {"List<String>[_, " + maxInt64 + "]", "List<String>", "List<String>"},
		"a nested List length min of 0":   {"List<List<String>[0, 3]>", "List<List<String>[_, 3]>", "List<List<String>[_, 3]>"},
		"a datatype's String length of 0": {"Edge", "String", "Edge"},
		"a Float bound of -0":             {"Float[-0.0, 5.0]", "Float[0.0, 5.0]", "Float[0, 5]"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src := func(parent, child string) string {
				return "schema \"e\"\ntype Edge = String[0, _]\nabstract type P {\n    x " + parent + "\n}\n" +
					"type C extends P {\n    id String primary\n    x " + child + "\n}\n"
			}
			for _, pair := range [][2]string{{tt.edge, tt.plain}, {tt.plain, tt.edge}} {
				s := mustLoad(t, src(pair[0], pair[1]))
				c, _ := s.Type("C")
				x, _ := c.Property("x")
				if got := x.Constraint().String(); pair[1] == tt.edge && got != tt.printed {
					t.Errorf("%s prints %q, want %q", tt.edge, got, tt.printed)
				}
			}
			alone := func(con string) string {
				return "schema \"e\"\ntype Edge = String[0, _]\ntype C {\n    id String primary\n    x " + con + "\n}\n"
			}
			if schema.StructuralHash(mustLoad(t, alone(tt.edge))) != schema.StructuralHash(mustLoad(t, alone(tt.plain))) {
				t.Errorf("%s and %s hash apart", tt.edge, tt.plain)
			}
		})
	}
}

// An edge bound reads as absent through the accessors, so a caller that reads
// a bound never meets one that constrains nothing.
func TestLoad_ABoundAtItsDomainsEdgeReadsAsAbsent(t *testing.T) {
	t.Parallel()
	s := mustLoad(t, "schema \"e\"\ntype C {\n    id String primary\n"+
		"    s String[0, 10]\n    n Integer["+minInt64+", 5]\n    f Float[-"+maxFloat+", "+maxFloat+"]\n    l List<String>[0, "+maxInt64+"]\n}\n")
	c, _ := s.Type("C")
	prop := func(name string) schema.Constraint {
		p, _ := c.Property(name)
		return p.Constraint()
	}
	if _, has := prop("s").(schema.StringConstraint).MinLen(); has {
		t.Error("String[0, 10] holds a min length")
	}
	if hi, has := prop("s").(schema.StringConstraint).MaxLen(); !has || hi != 10 {
		t.Errorf("String[0, 10] max length = %d, %v; want 10, true", hi, has)
	}
	if _, has := prop("n").(schema.IntegerConstraint).Min(); has {
		t.Error("Integer[MinInt64, 5] holds a min")
	}
	f := prop("f").(schema.FloatConstraint)
	if _, has := f.Min(); has {
		t.Error("Float[-MaxFloat64, _] holds a min")
	}
	if _, has := f.Max(); has {
		t.Error("Float[_, MaxFloat64] holds a max")
	}
	l := prop("l").(schema.ListConstraint)
	if _, has := l.MinLen(); has {
		t.Error("List[0, _] holds a min length")
	}
	if _, has := l.MaxLen(); has {
		t.Error("List[_, MaxInt64] holds a max length")
	}
}
