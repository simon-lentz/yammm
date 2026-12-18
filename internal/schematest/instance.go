package schematest

import (
	"testing"

	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/schema"
)

// Valid validates props as one typeName instance over s, and fails tb when the validator refuses them. An
// edge or a composition is written under the relation's field name: a target object, a child object, or an
// array of them.
func Valid(tb testing.TB, s schema.Schema, typeName string, props map[string]any) instance.ValidInstance {
	tb.Helper()
	return ValidRaw(tb, s, typeName, instance.RawInstance{Properties: props})
}

// ValidRaw is [Valid] over a whole raw instance, for a fixture that states a provenance.
func ValidRaw(tb testing.TB, s schema.Schema, typeName string, raw instance.RawInstance) instance.ValidInstance {
	tb.Helper()
	valid, err := instance.NewValidator(s).ValidateOne(tb.Context(), typeName, raw)
	if err != nil || valid.IsZero() {
		tb.Fatalf("schematest: validate %s: %v", typeName, err)
	}
	return valid
}
