package instance_test

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

const operandKindSchema = `schema "s"

type Order {
	id String primary
	name String
	n Integer
	f Float
	t Boolean
	tags List<String>
	ints List<Integer>
	vec Vector[3]
	note String
`

func operandKindOrder() instance.RawInstance {
	return instance.RawInstance{Properties: map[string]any{
		"id": "o", "name": "north", "n": int64(7), "f": 4.0, "t": true,
		"tags": []any{"alpha", "beta"}, "ints": []any{int64(1), int64(2)}, "vec": []any{1.0, 2.0, 3.0},
	}}
}

// An operand the check does not know to be of a refused kind loads, and the evaluator answers it.
func TestOperandKinds_WhatTheCheckDoesNotKnowLoadsAndHolds(t *testing.T) {
	t.Parallel()
	for _, inv := range []string{
		`(n -> Default(1.5)) % 2 == 1`,
		`(n -> Default(1.5)) > 0`,
		`(t ? { n : f }) % 2 == 1`,
		`([1, "a"][0]) % 2 == 1`,
		`[true, "a"][0]`,
		`tags[(tags -> Reduce(0) |$a, $b| { 0 }) - 0] == "alpha"`,
		`tags[-(tags -> Reduce(0) |$a, $b| { 0 })] == "alpha"`,
		`tags[(tags -> Reduce(0) |$a, $b| { 0 }) -> Abs] == "alpha"`,
		`tags[n % 2] == "beta"`,
		`(name -> Len) % 2 == 1`,
		`tags[(name -> Len) - 4] == "beta"`,
		`tags[f -> Compare(1.0)] == "beta"`,
		`(ints -> Sum) % 2 == 1`,
		`([] -> Sum) % 2 == 0`,
		`[] -> Sum == 0`,
		`f - 1.5 > 0`,
		`(-f) > -9.0`,
		`name >= "a"`,
		`name <= "z"`,
		// A list function over nil gives the empty list.
		`(nil -> Compact)[0] == nil`,
		`(nil -> Sort) -> TypeOf == "list"`,
		`([nil -> Unique, true][0] + [[1], 2][0]) -> Len == 1`,
		`((nil -> Reverse) + [1]) -> Len == 1`,
		`((nil -> Filter { true }) + ints) -> Len == 2`,
	} {
		t.Run(inv, func(t *testing.T) {
			t.Parallel()
			s, err := schema.LoadString(t.Context(), operandKindSchema+"\t! \"m\" "+inv+"\n}\n", "s.yammm")
			if err != nil {
				t.Fatalf("the check refused it: %v", err)
			}
			if _, err := instance.NewValidator(s).ValidateOne(t.Context(), "Order", operandKindOrder()); err != nil {
				t.Errorf("the invariant does not hold: %v", err)
			}
		})
	}
}

// One issue for each mistake.
func TestOperandKinds_AKnownKindIsRefused(t *testing.T) {
	t.Parallel()
	const integerLeft = "% takes an integer as its left operand, and it is not one"
	for _, row := range []struct {
		inv  string
		want []string
	}{
		{`f % 2 == 0`, []string{integerLeft}},
		{`n % f == 0`, []string{"% takes an integer as its right operand, and it is not one"}},
		{`tags[f] == nil`, []string{"indexing takes an integer as its index, and it is not one"}},
		{`name -> Substring(f) == ""`, []string{"Substring takes an integer as its argument, and argument 1 is not one"}},
		{`vec[0] % 2 == 0`, []string{integerLeft}},
		{`(f * 2) % 2 == 0`, []string{integerLeft}},
		{`(2 * f) % 2 == 0`, []string{integerLeft}},
		{`(-f) % 2 == 0`, []string{integerLeft}},
		{`(f -> Abs) % 2 == 0`, []string{integerLeft}},
		{`(f -> Floor) % 2 == 0`, []string{integerLeft}},
		{`(f -> Ceil) % 2 == 0`, []string{integerLeft}},
		{`(f -> Round) % 2 == 0`, []string{integerLeft}},
		{`f[0] == nil`, []string{"a number cannot be indexed"}},
		{`vec[0][0] == nil`, []string{"a number cannot be indexed"}},
		{`(n -> Default(1.5))[0] == nil`, []string{"a number cannot be indexed"}},
		{`(name =~ /n/) -> Upper != ""`, []string{"Upper takes a string, and its receiver is not one"}},
		{`(n > 0) -> Upper != ""`, []string{"Upper takes a string, and its receiver is not one"}},
		{`(!t) -> Upper != ""`, []string{"Upper takes a string, and its receiver is not one"}},
		{`(name + name) -> Abs == 1`, []string{"Abs takes a number, and its receiver is not one"}},
		{`[1, 1.5] -> First -> Upper == ""`, []string{"Upper takes a string, and its receiver is not one"}},
		// A boolean has no + arm, whatever stands beside it.
		{`(t + ([] -> First)) == 1`, []string{"+ takes two numbers, two strings or two lists"}},
		{`([1, "a"][0] + t) == 1`, []string{"+ takes two numbers, two strings or two lists"}},
		{`(ints -> Filter |$x| { true })[0] -> Upper == ""`, []string{"Upper takes a string, and its receiver is not one"}},
		{`(ints -> Compact)[0] -> Upper == ""`, []string{"Upper takes a string, and its receiver is not one"}},
		{`(ints -> Unique)[0] -> Upper == ""`, []string{"Upper takes a string, and its receiver is not one"}},
		{`(ints -> Sort)[0] -> Upper == ""`, []string{"Upper takes a string, and its receiver is not one"}},
		{`(ints -> Reverse)[0] -> Upper == ""`, []string{"Upper takes a string, and its receiver is not one"}},
		// A list function over nil gives a list, and a refused receiver gives its result no kind.
		{`(nil -> Compact) -> Default(true)`, []string{"Default takes a fallback of its receiver's kind"}},
		{`(nil -> Reverse).x == 1`, []string{`"x" is read from a list`}},
		{`((t -> Sort) + 1) == 1`, []string{"Sort takes a list, and its receiver is not one"}},
		{`(name -> Compact) -> Abs == 1`, []string{"Compact takes a list, and its receiver is not one"}},
		// Min of a float and a boolean is the boolean.
		{`(f -> Min(true)) -> Abs == 1`, []string{"Abs takes a number, and its receiver is not one"}},
		{`name -> Reduce(0) |$a, $b| { $a } == 0`, []string{"Reduce takes a list, and its receiver is not one"}},
		{`name -> Match("a") != nil`, []string{"Match takes a pattern literal as its argument, and argument 1 is not one"}},
		{`name =~ nonexistent`, []string{"=~ takes a pattern literal as its right operand", `unknown property "nonexistent"`}},
		// A literal with no value is of no known kind, so it draws its own issue alone.
		{`tags[99999999999999999999] == nil`, []string{"invalid integer literal"}},
		{`tags[1.5e999] == nil`, []string{"invalid float literal"}},
		{`1.0e999 % 2 == 0`, []string{"invalid float literal"}},
		{`(t -> Max(nil -> Reverse)) != nil`, []string{"Max takes a scalar the total order ranks as its argument, and argument 1 is not one"}},
		{`/a/.x == 1`, []string{"a pattern literal stands only on the right of =~ or !~ and as the argument of Match"}},
	} {
		t.Run(row.inv, func(t *testing.T) {
			t.Parallel()
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadString(t.Context(), operandKindSchema+"\t! \"m\" "+row.inv+"\n}\n", "s.yammm", schema.WithWarnings(warn))
			})
			var got []string
			for is := range res.Issues() {
				got = append(got, is.Message())
			}
			if len(got) != len(row.want) {
				t.Fatalf("got %d issues %q, want %d", len(got), got, len(row.want))
			}
			for i, want := range row.want {
				if !strings.Contains(got[i], want) {
					t.Errorf("issue %d is %q, want it to hold %q", i, got[i], want)
				}
			}
		})
	}
}

func TestOperandKinds_ANilRootLoadsAndFails(t *testing.T) {
	t.Parallel()
	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), operandKindSchema+"\t! \"m\" nil\n}\n", "s.yammm", schema.WithWarnings(warn))
	})
	if diagtest.Err(res) != nil {
		t.Fatalf("the check refused it: %v", res)
	}
	_, res = diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return instance.NewValidator(s).ValidateOne(t.Context(), "Order", operandKindOrder())
	})
	if got := codes(res); len(got) != 1 || got[0] != "E_INVARIANT_FAIL" {
		t.Errorf("got %v, want one E_INVARIANT_FAIL", got)
	}
}
