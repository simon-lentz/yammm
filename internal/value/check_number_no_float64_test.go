package value_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/schematest"

	"github.com/simon-lentz/yammm/internal/value"
)

// The Float's own message is the wanted text, with the kind's name in place of "float".
func TestCheck_ALiteralNoFloat64HoldsReadsAlikeAtAnIntegerAndAFloat(t *testing.T) {
	t.Parallel()
	for _, lit := range []string{
		"1e400", "-1e400", "1E400", "1.5e999", "0.1e500",
		strings.Repeat("9", 40) + ".5e400",
	} {
		val := json.Number(lit)
		atFloat := value.Check(val, schematest.Constraint(t, "Float"))
		if atFloat == nil || !strings.Contains(atFloat.Error(), "a number no float64 holds") {
			t.Fatalf("%s at a Float: %v, want a refusal naming a number no float64 holds", lit, atFloat)
		}
		want := strings.Replace(atFloat.Error(), "expected float", "expected integer", 1)

		atInteger := value.Check(val, schematest.Constraint(t, "Integer"))
		if atInteger == nil || atInteger.Error() != want {
			t.Errorf("%s at an Integer: %v, want %q", lit, atInteger, want)
		}
		var checkErr *value.CheckError
		if !errors.As(atInteger, &checkErr) || checkErr.Kind != value.KindTypeMismatch {
			t.Errorf("%s at an Integer: %v is not a type mismatch", lit, atInteger)
		}
	}
}

func TestCoerce_ALiteralNoFloat64HoldsReadsAlikeAtAnIntegerAndAFloat(t *testing.T) {
	t.Parallel()
	for _, lit := range []string{"1e400", "-1.5e999", strings.Repeat("9", 40) + ".5e400"} {
		_, atFloat := value.Coerce(json.Number(lit), schematest.Constraint(t, "Float"))
		if atFloat == nil || !strings.Contains(atFloat.Error(), "no finite float64 holds it") {
			t.Fatalf("%s at a Float: %v, want a refusal naming that no finite float64 holds it", lit, atFloat)
		}
		want := strings.Replace(atFloat.Error(), "to float64", "to int64", 1)
		if _, atInteger := value.Coerce(json.Number(lit), schematest.Constraint(t, "Integer")); atInteger == nil || atInteger.Error() != want {
			t.Errorf("%s at an Integer: %v, want %q", lit, atInteger, want)
		}
	}
}

func TestCheck_AnIntegerRefusalNamesWhatTheLiteralIs(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ lit, want string }{
		{strings.Repeat("9", 400), "expected integer, got an integer outside the int64 range: 99999999999999999999999999999999… (400 bytes)"},
		{"9223372036854775808", "expected integer, got an integer outside the int64 range: 9223372036854775808"},
		{"1.5", "expected integer, got float 1.5"},
		{"1e2", "expected integer, got float 100.0"},
		{"abc", `expected integer, got a json.Number that is no JSON number literal: "abc"`},
		{"99999999999999999999x", `expected integer, got a json.Number that is no JSON number literal: "99999999999999999999x"`},
		{"99999999999999999999\x1b[2J", `expected integer, got a json.Number that is no JSON number literal: "99999999999999999999\x1b[2J"`},
		{"", `expected integer, got a json.Number that is no JSON number literal: ""`},
	} {
		if err := value.Check(json.Number(c.lit), schematest.Constraint(t, "Integer")); err == nil || err.Error() != c.want {
			t.Errorf("%q at an Integer: %v, want %q", c.lit, err, c.want)
		}
	}
}
