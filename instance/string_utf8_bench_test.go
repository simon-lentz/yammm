package instance_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/value"
)

// The check and the coercion each read every byte of a string. These time one long string, its length in
// multibyte text, and a row of many short strings.

func benchCheckString(b *testing.B, s string) {
	b.Helper()
	c := schematest.Constraint(b, "String")
	b.SetBytes(int64(len(s)))
	for b.Loop() {
		if err := value.Check(s, c); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCheck_String1KiBASCII(b *testing.B) {
	benchCheckString(b, strings.Repeat("abcdefgh", 128))
}

func BenchmarkCheck_String1KiBMultibyte(b *testing.B) {
	benchCheckString(b, strings.Repeat("éé", 256))
}

func BenchmarkValidateOne_TwentyStringProperties(b *testing.B) {
	var decls strings.Builder
	props := map[string]any{"id": "row-0001"}
	for i := range 20 {
		fmt.Fprintf(&decls, "\tp%02d String\n", i)
		props[fmt.Sprintf("p%02d", i)] = fmt.Sprintf("value %02d of a short text property", i)
	}
	s := benchValidatorSchema(b, decls.String(), "")
	benchValidate(b, s, props)
}

func BenchmarkValidateOne_One1KiBStringProperty(b *testing.B) {
	s := benchValidatorSchema(b, "\tbody String\n", "")
	benchValidate(b, s, map[string]any{"id": "row-0001", "body": strings.Repeat("abcdefgh", 128)})
}
