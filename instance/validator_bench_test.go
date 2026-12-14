package instance_test

import (
	"testing"

	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/schema"
)

// Property checking, scalar invariants and list invariants each have a benchmark, so a regression names its
// own cause.

// benchValidatorSchema loads a one-type schema carrying decls and invs.
func benchValidatorSchema(b *testing.B, decls, invs string) schema.Schema {
	b.Helper()
	src := "schema \"vbench\"\n\ntype T {\n\tid String primary\n" + decls + invs + "}\n"
	s, err := schema.LoadString(b.Context(), src, "vbench.yammm")
	if err != nil {
		b.Fatalf("benchmark schema did not load: %s", err)
	}
	return s
}

// benchValidate fails on an instance that does not validate, since the error path costs other work.
func benchValidate(b *testing.B, s schema.Schema, props map[string]any) {
	b.Helper()
	v := instance.NewValidator(s)
	ctx := b.Context()
	b.ResetTimer()
	for b.Loop() {
		if _, err := v.ValidateOne(ctx, "T", instance.RawInstance{Properties: props}); err != nil {
			b.Fatalf("instance did not validate: %s", err)
		}
	}
}

const benchDecls = "\tname String required\n\tcount Integer\n\tratio Float\n\ttags List<String>\n"

// BenchmarkValidateOne_NoInvariants is the baseline: property checking and coercion with no expression
// evaluated.
func BenchmarkValidateOne_NoInvariants(b *testing.B) {
	s := benchValidatorSchema(b, benchDecls, "")
	benchValidate(b, s, benchValidatorProps())
}

// BenchmarkValidateOne_ScalarInvariants adds the scope's construction and three scalar evaluations to the
// baseline.
func BenchmarkValidateOne_ScalarInvariants(b *testing.B) {
	const invs = "\t! \"named\" name != \"\"\n" +
		"\t! \"counted\" count > 0\n" +
		"\t! \"bounded\" ratio < 1.0\n"
	s := benchValidatorSchema(b, benchDecls, invs)
	benchValidate(b, s, benchValidatorProps())
}

// BenchmarkValidateOne_ListInvariants evaluates over a List property, which leaves the scope as an
// immutable.Slice.
func BenchmarkValidateOne_ListInvariants(b *testing.B) {
	const invs = "\t! \"first_tag\" tags[0] == \"alpha\"\n" +
		"\t! \"tag_count\" tags -> Len == 3\n" +
		"\t! \"tags_unique\" tags -> Unique -> Len == 3\n"
	s := benchValidatorSchema(b, benchDecls, invs)
	benchValidate(b, s, benchValidatorProps())
}

func benchValidatorProps() map[string]any {
	return map[string]any{
		"id":    "a",
		"name":  "Alice",
		"count": int64(7),
		"ratio": 0.5,
		"tags":  []any{"alpha", "beta", "gamma"},
	}
}

// The two benchmarks below differ only in whether the invariants name a relation.

func relationBenchSchema(b *testing.B, invariants string) schema.Schema {
	b.Helper()
	src := `schema "vbench"

type Company { id String primary }

part type Item {
    sku String primary
    qty Integer
}

type Order {
    id String primary
    --> WORKS_AT (_:one) Company
    *-> ITEMS (_:many) Item
` + invariants + `}
`
	s, err := schema.LoadString(b.Context(), src, "vbench.yammm")
	if err != nil {
		b.Fatalf("benchmark schema did not load: %s", err)
	}
	return s
}

func relationBenchProps() map[string]any {
	return map[string]any{
		"id":       "o1",
		"works_at": map[string]any{"_target_id": "c1"},
		"items": []any{
			map[string]any{"sku": "s1", "qty": int64(2)},
			map[string]any{"sku": "s2", "qty": int64(3)},
		},
	}
}

func benchOrder(b *testing.B, s schema.Schema) {
	b.Helper()
	v := instance.NewValidator(s)
	ctx := b.Context()
	props := relationBenchProps()
	b.ResetTimer()
	for b.Loop() {
		if _, err := v.ValidateOne(ctx, "Order", instance.RawInstance{Properties: props}); err != nil {
			b.Fatalf("instance did not validate: %s", err)
		}
	}
}

// BenchmarkValidateOne_RelationsPropertyInvariants is the control: no invariant names a relation.
func BenchmarkValidateOne_RelationsPropertyInvariants(b *testing.B) {
	benchOrder(b, relationBenchSchema(b, "\n    ! \"has_id\" id != \"\"\n"))
}

// BenchmarkValidateOne_RelationInvariants names relations in three invariants.
func BenchmarkValidateOne_RelationInvariants(b *testing.B) {
	benchOrder(b, relationBenchSchema(b, `
    ! "has_company" WORKS_AT != nil
    ! "has_items" ITEMS -> Len > 0
    ! "positive" ITEMS -> All |$i| { $i.qty > 0 }
`))
}
