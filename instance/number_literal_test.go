package instance_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/value"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/schema"
)

// notLiterals are spellings strconv reads as numbers and no JSON reader does.
var notLiterals = []string{
	"+5", "007", "-007", "-01", "1_000", "0x1p4", "0x10", ".5", "5.", "-.5",
	"NaN", "Inf", "infinity", "0x1p5000", "1_0e400", "", " 5", "5 ", "1e", "-",
}

func TestCheck_AJSONNumberThatIsNoLiteralIsRefused(t *testing.T) {
	t.Parallel()
	for _, text := range notLiterals {
		for _, c := range []schema.Constraint{schematest.Constraint(t, "Integer"), schematest.Constraint(t, "Float")} {
			err := value.Check(json.Number(text), c)
			if err == nil || !strings.Contains(err.Error(), "a json.Number that is no JSON number literal") {
				t.Errorf("%q at %s: %v, want a refusal naming no JSON number literal", text, c.Kind(), err)
			}
		}
	}
}

func TestValidateOne_AJSONNumberThatIsNoLiteralIsRefused(t *testing.T) {
	t.Parallel()
	s := loadT(t, "schema \"p\"\n\ntype T {\n\tid String primary\n\tn Integer\n\tf Float\n\tns List<Integer>\n}\n")
	v := instance.NewValidator(s)
	for _, c := range []struct {
		prop    string
		bad, ok any
	}{
		{"n", json.Number("+5"), json.Number("5")},
		{"n", json.Number("007"), json.Number("7")},
		{"f", json.Number("0x1p4"), json.Number("16")},
		{"f", json.Number("1_000"), json.Number("1000")},
		{"f", json.Number(".5"), json.Number("0.5")},
		{"ns", []any{json.Number("+5")}, []any{json.Number("5")}},
	} {
		_, res := diagtest.Issues(t, func() (instance.ValidInstance, error) {
			return v.ValidateOne(t.Context(), "T", instance.RawInstance{Properties: map[string]any{"id": "x", c.prop: c.bad}})
		})
		if !res.HasCode(diag.E_TYPE_MISMATCH) {
			t.Errorf("%s = %#v: want E_TYPE_MISMATCH, got %v", c.prop, c.bad, codes(res))
		}
		if _, err := v.ValidateOne(t.Context(), "T", instance.RawInstance{Properties: map[string]any{"id": "x", c.prop: c.ok}}); err != nil {
			t.Errorf("control %s = %#v refused: %v", c.prop, c.ok, err)
		}
	}
}

// Text that is no literal is named so, even where no float64 would hold its value.
func TestCheck_OnlyALiteralIsCalledANumberNoFloat64Holds(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ text, want string }{
		{"1e400", "expected float, got a number no float64 holds: 1e400"},
		{"0x1p5000", `expected float, got a json.Number that is no JSON number literal: "0x1p5000"`},
		{"1_0e400", `expected float, got a json.Number that is no JSON number literal: "1_0e400"`},
	} {
		if err := value.Check(json.Number(c.text), schematest.Constraint(t, "Float")); err == nil || err.Error() != c.want {
			t.Errorf("%q at a Float: %v, want %q", c.text, err, c.want)
		}
	}
}
