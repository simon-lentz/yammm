package instance_test

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/schema"
)

// benchValidate fails on props that do not validate, since a refusal costs other work.
func benchValidate(b *testing.B, s schema.Schema, typeName string, props object) {
	b.Helper()
	v := instance.NewValidator(s)
	ctx := b.Context()
	for b.Loop() {
		if _, err := v.ValidateOne(ctx, typeName, instance.RawInstance{Properties: props}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkValidateOne_Properties(b *testing.B) {
	props := object{"id": "v", "text": "Alice", "count": int64(7), "share": 0.5, "tags": []any{"alpha", "beta", "gamma"}}
	b.Run("none", func(b *testing.B) {
		benchValidate(b, loadSchema(b, "values"), "Values", props)
	})
	b.Run("scalar invariants", func(b *testing.B) {
		benchValidate(b, probe(b, "values", "Values", `text != "" && count > 0 && share < 1.0`), "Values", props)
	})
	b.Run("list invariants", func(b *testing.B) {
		benchValidate(b, probe(b, "values", "Values", `tags[0] == "alpha" && tags -> Len == 3 && tags -> Unique -> Len == 3`), "Values", props)
	})
	b.Run("a 1 KiB string", func(b *testing.B) {
		benchValidate(b, loadSchema(b, "values"), "Values", object{"id": "v", "text": strings.Repeat("abcdefgh", 128)})
	})
}

// The two differ in whether an invariant names a relation.
func BenchmarkValidateOne_Relations(b *testing.B) {
	props := object{"id": "b", "head": []any{line("1")}, "pages": []any{line("2"), line("3")}}
	b.Run("unnamed", func(b *testing.B) {
		benchValidate(b, probe(b, "documents", "Book", `id != ""`), "Book", props)
	})
	b.Run("named", func(b *testing.B) {
		benchValidate(b, probe(b, "documents", "Book", `HEAD != nil && PAGES -> Len > 0 && PAGES -> All |$p| { $p.n != "" }`), "Book", props)
	})
}
