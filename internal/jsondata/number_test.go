package jsondata

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/schema"
)

// numberSchemaless parses a document with no schema, so a value arrives as the parser normalized it.
func numberSchemaless(t *testing.T, doc string) map[string]any {
	t.Helper()
	parsed, res := Parse(context.Background(), yammmtest.Must(location.NewSourceID("numbers.json")), []byte(doc))
	if err := diagtest.Err(res); err != nil {
		t.Fatalf("parse %s: %v", doc, err)
	}
	items := parsed["T"]
	if len(items.Elements) != 1 {
		t.Fatalf("parse %s: %d instances, want 1", doc, len(items.Elements))
	}
	return items.Elements[0].Properties
}

// A literal with a float indicator is a float64, however long its digit run. An integer literal no int64
// holds, and -0, keep their text.
func TestParse_ReadsANumberByTheModuleRule(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, literal string
		want          any
	}{
		{name: "an int-shaped literal is int64", literal: "7", want: int64(7)},
		{name: "a negative int-shaped literal is int64", literal: "-7", want: int64(-7)},
		{name: "a decimal point means float64", literal: "7.5", want: 7.5},
		{name: "a whole value with a point is float64", literal: "7.0", want: 7.0},
		{name: "an exponent means float64 even when the value is whole", literal: "1e2", want: 100.0},
		{name: "a capital exponent means float64", literal: "1E2", want: 100.0},
		{name: "past int64 keeps its exact text", literal: "99999999999999999999", want: json.Number("99999999999999999999")},
		{name: "below int64 keeps its exact text", literal: "-9223372036854775809", want: json.Number("-9223372036854775809")},
		{name: "zero is int64", literal: "0", want: int64(0)},
		{name: "negative zero keeps its text", literal: "-0", want: json.Number("-0")},
		{name: "a long digit run with an exponent is float64", literal: "20000000000000000000e-18", want: 20.0},
		{name: "a long digit run with a point is float64", literal: "100000000000000000000.5", want: 1e20},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			doc := fmt.Sprintf(`{"T":[{"v":%s}]}`, c.literal)
			got := numberSchemaless(t, doc)["v"]
			if got != c.want {
				t.Errorf("%s parsed as %#v, want %#v", c.literal, got, c.want)
			}
		})
	}
}

// [value.Classify] reads a string as StringKind, so a string here could not be told from a declared String.
func TestParse_KeepsANumberNoFloatHolds(t *testing.T) {
	t.Parallel()
	got := numberSchemaless(t, `{"T":[{"v":1e400}]}`)["v"]
	n, ok := got.(json.Number)
	if !ok {
		t.Fatalf("1e400 parsed as %T (%#v), want json.Number", got, got)
	}
	if n.String() != "1e400" {
		t.Errorf("1e400 parsed as %q, want the literal unchanged", n)
	}
}

// encoding/json refuses a document past 10,000 levels, so the walk needs no cap of its own.
func TestParse_NormalizesANumberBelowTheDecodersNestingLimit(t *testing.T) {
	t.Parallel()
	const depth = 5000
	doc := `{"T":[{"v":` + strings.Repeat("[", depth) + "7" + strings.Repeat("]", depth) + `}]}`

	cur := numberSchemaless(t, doc)["v"]
	for range depth {
		next, ok := cur.([]any)
		if !ok || len(next) != 1 {
			t.Fatalf("the nesting did not survive the parse at %#v", cur)
		}
		cur = next[0]
	}
	if cur != int64(7) {
		t.Errorf("the innermost value is %#v (%T), want int64(7)", cur, cur)
	}
}

// This bound makes the uncapped walk safe.
func TestParse_RefusesWhatTheDecoderWillNotNest(t *testing.T) {
	t.Parallel()
	const depth = 10000
	doc := `{"T":[{"v":` + strings.Repeat("[", depth) + "1" + strings.Repeat("]", depth) + `}]}`

	_, res := Parse(context.Background(), yammmtest.Must(location.NewSourceID("deep.json")), []byte(doc))

	if diagtest.Err(res) == nil {
		t.Fatal("a document nested 10,000 levels parsed; want a diagnostic")
	}
}

const integerRangeSchema = `schema "r"

type T {
	id String primary
	n Integer
	f Float
}
`

// The nearest float64 of a literal just below MinInt64 is exactly -2^63, so reading it through float64 would
// store a different integer.
func TestParse_IntegerLiteralOutsideInt64IsRefusedAtAnInteger(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, loadErr := schema.LoadString(ctx, integerRangeSchema, "r.yammm")
	if err := loadErr; err != nil {
		t.Fatalf("load: %v", err)
	}
	for _, literal := range []string{
		"9223372036854775808",
		"-9223372036854775809",
		"-9223372036854776832",
		"99999999999999999999",
	} {
		t.Run(literal, func(t *testing.T) {
			t.Parallel()
			doc := fmt.Sprintf(`{"T":[{"id":"a","n":%s,"f":1.5}]}`, literal)
			parsed, pres := Parse(ctx, yammmtest.Must(location.NewSourceID("r.json")), []byte(doc))
			if err := diagtest.Err(pres); err != nil {
				t.Fatalf("parse: %v", err)
			}
			_, vres := diagtest.Issues(t, func() ([]instance.ValidInstance, error) {
				return instance.NewValidator(s).Validate(ctx, "T", rawsOf(parsed["T"].Elements))
			})
			if diagtest.Err(vres) == nil {
				t.Fatalf("%s validated at an Integer property", literal)
			}
			if !strings.Contains(vres.String(), "E_TYPE_MISMATCH") || !strings.Contains(vres.String(), "outside the int64 range") {
				t.Errorf("%s drew %s, want E_TYPE_MISMATCH naming the int64 range", literal, vres.String())
			}
		})
	}
}

// Each refusal is an E_TYPE_MISMATCH that names a float, never the int64 range.
func TestParse_AFloatLiteralIsRefusedAtAnInteger(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, loadErr := schema.LoadString(ctx, integerRangeSchema, "r.yammm")
	if err := loadErr; err != nil {
		t.Fatalf("load: %v", err)
	}
	for _, literal := range []string{
		"5.0",
		"1e2",
		"5E0",
		"100000000000000000000e-19",
		"-9223372036854775809.0",
		"-9.223372036854775809e18",
	} {
		t.Run(literal, func(t *testing.T) {
			t.Parallel()
			doc := fmt.Sprintf(`{"T":[{"id":"a","n":%s,"f":1.5}]}`, literal)
			parsed, pres := Parse(ctx, yammmtest.Must(location.NewSourceID("r.json")), []byte(doc))
			if err := diagtest.Err(pres); err != nil {
				t.Fatalf("parse: %v", err)
			}
			_, vres := diagtest.Issues(t, func() ([]instance.ValidInstance, error) {
				return instance.NewValidator(s).Validate(ctx, "T", rawsOf(parsed["T"].Elements))
			})
			if !vres.HasCode(diag.E_TYPE_MISMATCH) || !strings.Contains(vres.String(), "got float") ||
				strings.Contains(vres.String(), "int64 range") {
				t.Errorf("%s drew %s, want E_TYPE_MISMATCH naming a float", literal, vres.String())
			}
		})
	}
}

func TestParse_IntegerLiteralOutsideInt64IsAFloatAtAFloat(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, loadErr := schema.LoadString(ctx, integerRangeSchema, "r.yammm")
	if err := loadErr; err != nil {
		t.Fatalf("load: %v", err)
	}
	parsed, pres := Parse(ctx, yammmtest.Must(location.NewSourceID("r.json")),
		[]byte(`{"T":[{"id":"a","n":1,"f":99999999999999999999}]}`))
	if err := diagtest.Err(pres); err != nil {
		t.Fatalf("parse: %v", err)
	}
	valid, validateErr := instance.NewValidator(s).Validate(ctx, "T", rawsOf(parsed["T"].Elements))
	if validateErr != nil {
		t.Fatalf("validate: %s", validateErr)
	}
	got, _ := valid[0].Property("f")
	if f, ok := got.Any().(float64); !ok || f != 1e20 {
		t.Errorf("f = %#v, want float64(1e20)", got.Any())
	}
}

func rawsOf(elements []Element) []instance.RawInstance {
	raws := make([]instance.RawInstance, len(elements))
	for i, e := range elements {
		raws[i] = e.RawInstance
	}
	return raws
}
