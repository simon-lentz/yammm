package eval_test

import (
	"regexp"
	"testing"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance/internal/eval"
	"github.com/simon-lentz/yammm/internal/expr"
)

// An evaluation error names a value's kind in the words TypeOf reports, never
// a Go type, and in the static check's form: what the position takes, then
// what stands there. One row per site that names a kind, the order's refusal
// included, which internal/value reports as a pair the evaluator names.
func TestEvaluationErrors_NameTheLanguagesKinds(t *testing.T) {
	t.Parallel()
	call := func(recv expr.Expression, name string, args ...expr.Expression) expr.SExpr {
		return makeBuiltinCall(recv, name, args, nil, nil)
	}
	body := func(recv expr.Expression, name string, b expr.Expression) expr.SExpr {
		return makeBuiltinCall(recv, name, nil, nil, b)
	}
	pattern := lit(regexp.MustCompile(`a`))
	rows := []struct {
		e    expr.Expression
		want string
	}{
		// receivers
		{call(lit(true), "Len"), "Len takes a string, a list or a map, and its receiver is a boolean"},
		{call(lit(struct{}{}), "Len"), "Len takes a string, a list or a map, and its receiver is a value of unknown kind"},
		{call(lit("a"), "Abs"), "Abs takes a number, and its receiver is a string"},
		{call(lit(true), "Floor"), "Floor takes a number, and its receiver is a boolean"},
		{call(list(int64(1)), "Ceil"), "Ceil takes a number, and its receiver is a list"},
		{call(lit(nil), "Round"), "Round takes a number, and its receiver is nil"},
		{call(lit(int64(1)), "Upper"), "Upper takes a string, and its receiver is an integer"},
		{call(lit(1.5), "Lower"), "Lower takes a string, and its receiver is a float"},
		{call(lit(true), "Trim"), "Trim takes a string, and its receiver is a boolean"},
		{call(lit(int64(1)), "TrimPrefix", lit("a")), "TrimPrefix takes a string, and its receiver is an integer"},
		{call(lit(int64(1)), "TrimSuffix", lit("a")), "TrimSuffix takes a string, and its receiver is an integer"},
		{call(lit(int64(1)), "Split", lit(",")), "Split takes a string, and its receiver is an integer"},
		{call(lit(int64(1)), "StartsWith", lit("a")), "StartsWith takes a string, and its receiver is an integer"},
		{call(lit(int64(1)), "EndsWith", lit("a")), "EndsWith takes a string, and its receiver is an integer"},
		{call(lit(int64(1)), "Replace", lit("a"), lit("b")), "Replace takes a string, and its receiver is an integer"},
		{call(lit(int64(1)), "Substring", lit(int64(0))), "Substring takes a string, and its receiver is an integer"},
		{call(lit(int64(1)), "Match", pattern), "Match takes a string, and its receiver is an integer"},
		{call(lit("a"), "First"), "First takes a list, and its receiver is a string"},
		{call(list(int64(1)), "Max", lit(int64(1))), "Max takes a scalar when it has an argument, and its receiver is a list"},
		// arguments
		{call(lit("a"), "TrimPrefix", lit(int64(1))), "TrimPrefix takes a string as its argument, and argument 1 is an integer"},
		{call(lit("a"), "TrimSuffix", lit(nil)), "TrimSuffix takes a string as its argument, and argument 1 is nil"},
		{call(lit("a"), "Split", lit(true)), "Split takes a string as its argument, and argument 1 is a boolean"},
		{call(list("a"), "Join", lit(int64(1))), "Join takes a string as its argument, and argument 1 is an integer"},
		{call(lit("a"), "StartsWith", list("a")), "StartsWith takes a string as its argument, and argument 1 is a list"},
		{call(lit("a"), "EndsWith", lit(1.5)), "EndsWith takes a string as its argument, and argument 1 is a float"},
		{call(lit("a"), "Replace", lit(int64(1)), lit("b")), "Replace takes a string as its argument, and argument 1 is an integer"},
		{call(lit("a"), "Replace", lit("a"), lit(int64(1))), "Replace takes a string as its argument, and argument 2 is an integer"},
		{call(lit("abc"), "Substring", lit(1.5)), "Substring takes an integer as its argument, and argument 1 is a float"},
		{call(lit("abc"), "Substring", lit(int64(0)), lit("x")), "Substring takes an integer as its argument, and argument 2 is a string"},
		{call(lit("a"), "Match", lit("a")), "Match takes a pattern literal as its argument, and argument 1 is a string"},
		{call(lit("a"), "Min", list(int64(1))), "Min takes a scalar the total order ranks as its argument, and argument 1 is a list"},
		{call(lit(nil), "Max", list(int64(1))), "Max takes a scalar the total order ranks as its argument, and argument 1 is a list"},
		{call(lit("a"), "Max", list()), "Max takes a scalar the total order ranks as its argument, and argument 1 is a list"},
		{call(lit("a"), "Min", list()), "Min takes a scalar the total order ranks as its argument, and argument 1 is a list"},
		{call(list(), "Min", lit(int64(1))), "Min takes a scalar when it has an argument, and its receiver is a list"},
		{call(list(int64(1)), "Max", list(int64(2))), "Max takes a scalar when it has an argument, and its receiver is a list"},
		// elements
		{call(list(int64(1), "a"), "Sum"), "Sum takes a list of numbers, and element 1 of its receiver is a string"},
		{call(list("a", int64(1)), "Join", lit(",")), "Join takes a list of strings, and element 1 of its receiver is an integer"},
		// predicate bodies
		{body(list("a"), "Filter", lit(int64(1))), "Filter takes a boolean as its body, and it is an integer"},
		{body(list("a"), "Count", lit("x")), "Count takes a boolean as its body, and it is a string"},
		{body(list("a"), "All", list(true)), "All takes a boolean as its body, and it is a list"},
		{body(list("a"), "Any", lit(nil)), "Any takes a boolean as its body, and it is nil"},
		{body(list("a"), "AllOrNone", lit(1.5)), "AllOrNone takes a boolean as its body, and it is a float"},
		// operators
		{sx("&&", lit(true), lit("x")), "&& takes a boolean as its right operand, and it is a string"},
		{sx("||", lit(int64(1)), lit(true)), "|| takes a boolean as its left operand, and it is an integer"},
		{sx("||", lit(false), lit("x")), "|| takes a boolean as its right operand, and it is a string"},
		{sx("&&", lit(nil), lit(true)), "&& takes a boolean as its left operand, and it is nil"},
		{sx("?", lit("x"), lit(int64(1)), lit(int64(2))), "a conditional takes a boolean as its condition, and it is a string"},
		{sx("!", lit(1.5)), "! takes a boolean as its operand, and it is a float"},
		{sx("=~", lit("a"), lit("a")), "=~ takes a pattern literal as its right operand, and it is a string"},
		{sx("!~", lit(int64(1)), pattern), "!~ takes a string as its left operand, and it is an integer"},
		{sx("in", lit("a"), lit("abc")), "in takes a list as its right operand, and it is a string"},
		{sx("@", list("a"), lit("x")), "indexing takes an integer as its index, and it is a string"},
		{sx("@", lit(int64(42)), lit(int64(0))), "an integer cannot be indexed"},
		{sx(".", lit(true), lit("field")), `"field" is read from a boolean, which has no members`},
		// the order ranks no pair that holds a map or a value of no known kind
		{sx("<", lit(struct{}{}), lit(int64(1))), "< cannot rank a value of unknown kind against an integer"},
		{call(lit(struct{}{}), "Max", lit(int64(1))), "Max cannot rank a value of unknown kind against an integer"},
		{call(lit(int64(1)), "Compare", lit(struct{}{})), "Compare cannot rank an integer against a value of unknown kind"},
		{call(list(int64(1), struct{}{}), "Min"), "Min cannot rank a value of unknown kind against an integer"},
		{call(list(int64(1), struct{}{}), "Sort"), "Sort cannot rank a value of unknown kind against an integer"},
		{sx("<", lit(immutable.WrapProperties(map[string]any{"a": int64(1)})), lit(struct{}{})), "< cannot rank a map against a value of unknown kind"},
		{sx(">", lit(struct{}{}), lit(immutable.WrapProperties(map[string]any{"a": int64(1)}))), "> cannot rank a value of unknown kind against a map"},
	}
	for _, row := range rows {
		t.Run(row.want, func(t *testing.T) {
			t.Parallel()
			evalErrIs(t, row.e, row.want)
		})
	}
}

// An invariant's root is a boolean, and EvaluateBool names the kind it got.
func TestEvaluateBool_NamesTheRootsKind(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		e    expr.Expression
		want string
	}{
		{lit(int64(6)), "evaluates to an integer, and an invariant evaluates to a boolean"},
		{list("a"), "evaluates to a list, and an invariant evaluates to a boolean"},
		{lit(immutable.WrapProperties(map[string]any{"a": int64(1)})), "evaluates to a map, and an invariant evaluates to a boolean"},
	} {
		t.Run(row.want, func(t *testing.T) {
			t.Parallel()
			_, err := eval.NewEvaluator().EvaluateBool(t.Context(), row.e, eval.EmptyScope())
			if err == nil || err.Error() != row.want {
				t.Errorf("EvaluateBool(%v) error = %v; want %q", row.e, err, row.want)
			}
		})
	}
}

// Min and Max with an argument rank a scalar against a scalar, nil among
// them, and hand back a scalar.
func TestMinMax_RankAScalarAgainstAScalar(t *testing.T) {
	t.Parallel()
	evalEq(t, makeBuiltinCall(lit("b"), "Min", []expr.Expression{lit("a")}, nil, nil), "a")
	evalEq(t, makeBuiltinCall(lit("b"), "Max", []expr.Expression{lit(nil)}, nil, nil), "b")
	evalEq(t, makeBuiltinCall(lit(nil), "Min", []expr.Expression{lit("a")}, nil, nil), nil)
}
