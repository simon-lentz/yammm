package instance_test

import (
	"testing"

	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/schema"
)

// Each spelling is a literal the lexer admits, and an invariant must read it as a property's enum or pattern
// does.
func TestInvariant_StringLiteralsResolveTheLexerVocabulary(t *testing.T) {
	cases := []struct {
		name    string
		literal string
		value   string // what it must resolve to
	}{
		{"single-quoted multi-character", `'abc'`, "abc"},
		{"double-quoted", `"abc"`, "abc"},
		{"escaped apostrophe in double quotes", `"don\'t"`, "don't"},
		{"escaped apostrophe in single quotes", `'don\'t'`, "don't"},
		{"unescaped double quote in single quotes", `'say "hi"'`, `say "hi"`},
		{"named escapes", `"a\tb"`, "a\tb"},
		{"hex escape", `"\x41"`, "A"},
		{"unicode escape", `"café"`, "café"},
		{"zero escape is not octal", `"\012"`, "\x0012"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := "schema \"lit\"\n\ntype T {\n\tname String primary\n\t! \"m\" name == " +
				tc.literal + "\n}\n"
			s, err := schema.LoadString(t.Context(), src, "lit.yammm")
			if err != nil {
				t.Fatalf("schema carrying %s did not load: %s", tc.literal, err)
			}

			v := instance.NewValidator(s)
			if _, err := v.ValidateOne(t.Context(), "T", instance.RawInstance{
				Properties: map[string]any{"name": tc.value},
			}); err != nil {
				t.Errorf("%s did not resolve to %q: %s", tc.literal, tc.value, err)
			}

			// An invariant that always held would prove nothing about the value.
			if _, err := v.ValidateOne(t.Context(), "T", instance.RawInstance{
				Properties: map[string]any{"name": tc.value + "x"},
			}); err == nil {
				t.Errorf("%s accepted a value it should reject — the invariant cannot fail", tc.literal)
			}
		})
	}
}
