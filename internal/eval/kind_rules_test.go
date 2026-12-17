package eval_test

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/simon-lentz/yammm/internal/expr"
)

// These rows pin the clamp at the int64 edges. Only a 32-bit build can show the narrowing.
func TestSubstring_ClampsInInt64(t *testing.T) {
	t.Parallel()
	sub := func(args ...any) expr.Expression {
		exprs := make([]expr.Expression, len(args))
		for i, a := range args {
			exprs[i] = lit(a)
		}
		return makeBuiltinCall(lit("hello"), "Substring", exprs, nil, nil)
	}
	evalEq(t, sub(int64(math.MaxInt64)), "")
	evalEq(t, sub(int64(0), int64(math.MaxInt64)), "hello")
	evalEq(t, sub(int64(math.MinInt64)), "hello")
	evalEq(t, sub(int64(0), int64(math.MinInt64)), "")
	evalEq(t, sub(int64(-3)), "llo")
	evalEq(t, sub(int64(1), int64(-1)), "ell")
}

// The guards for zero and for overflow are in [expr.DivInt64] alone.
func TestDiv_IntegerDomainThroughNumericOp(t *testing.T) {
	t.Parallel()
	evalErr(t, sx("/", lit(int64(1)), lit(int64(0))), "integer division by zero")
	evalErr(t, sx("/", lit(int64(math.MinInt64)), lit(int64(-1))), "integer overflow in /")
	evalEq(t, sx("/", lit(int64(7)), lit(int64(2))), int64(3))
	evalEq(t, sx("/", lit(int64(1)), lit(0.0)), math.Inf(1))
	evalEq(t, sx("/", lit(uint8(6)), lit(int64(3))), int64(2))
}

func TestTypeOf_ReadsCarriers(t *testing.T) {
	t.Parallel()
	type carrier string
	type count int32
	type flag bool
	for _, r := range []struct {
		val  any
		want string
	}{
		{json.Number("1"), "integer"},
		{json.Number("1.5"), "float"},
		{carrier("x"), "string"},
		{count(3), "integer"},
		{flag(true), "boolean"},
	} {
		evalEq(t, makeBuiltinCall(lit(r.val), "TypeOf", nil, nil, nil), r.want)
	}
}

// The parser places an Op only at the head of an SExpr.
func TestEvaluate_OpIsNotAnExpression(t *testing.T) {
	t.Parallel()
	evalErr(t, expr.Op("test"), "unknown expression type")
}

// The order would rank a list above every scalar.
func TestMinMax_WithArgumentRefuseAListReceiver(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"Min", "Max"} {
		evalErr(t, makeBuiltinCall(list("a", "b"), name, []expr.Expression{lit("z")}, nil, nil), "list")
		evalErr(t, makeBuiltinCall(lit([]any{int64(1)}), name, []expr.Expression{lit(int64(2))}, nil, nil), "list")
	}
	evalEq(t, makeBuiltinCall(lit("a"), "Max", []expr.Expression{lit("z")}, nil, nil), "z")
	evalEq(t, makeBuiltinCall(lit(nil), "Max", []expr.Expression{lit("z")}, nil, nil), "z")
}
